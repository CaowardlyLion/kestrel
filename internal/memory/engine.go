package memory

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/google/uuid"
)

var (
	// ErrVersionConflict is returned when an expected memory version does not match the current active version.
	ErrVersionConflict = errors.New("memory version conflict")
	// ErrLocalOnlyDenied is returned when a cloud model attempts to access local-only project data.
	ErrLocalOnlyDenied = errors.New("local-only memory cannot be accessed by cloud model")
)

var provenanceRe = regexp.MustCompile(`<!--\s*kestrel:m=([^\s]+)\s+v=(\d+)\s*-->`)

// Engine coordinates secret redaction, hybrid recall, temporal versioning,
// learning triage proposals, handoffs, and project brief generation.
type Engine struct {
	store *db.Store
	embed *EmbedService
	index *RecallIndex
}

// NewEngine initializes an Engine and loads all active memories into the RecallIndex.
func NewEngine(store *db.Store, embedder llm.Embedder) (*Engine, error) {
	if store == nil {
		return nil, errors.New("store is nil")
	}
	e := &Engine{
		store: store,
		embed: NewEmbedService(embedder),
		index: NewRecallIndex(),
	}
	if err := e.index.LoadFromStore(context.Background(), store); err != nil {
		return nil, fmt.Errorf("load recall index: %w", err)
	}
	return e, nil
}

// RecallRequest configures a hybrid memory search.
type RecallRequest struct {
	Query        string
	History      []string
	ProjectID    string
	TaskID       string
	IsLocalModel bool
	Limit        int
}

// RecallResult pairs a retrieved Memory with its hybrid relevance scores.
type RecallResult struct {
	Memory   *db.Memory
	Score    float64
	Lexical  float64
	Semantic float64
}

// SaveRequest configures saving or proposing a memory.
type SaveRequest struct {
	DrawerKind      string
	DrawerKey       string
	TopicKey        string
	Layer           string
	Content         string
	Importance      int
	Source          string
	Trust           string
	ExpectedVersion int
	ForceDirect     bool
	ChangedBy       string
	Reason          string
}

// SaveResult indicates whether the memory was saved directly or triaged as a proposal.
type SaveResult struct {
	Memory   *db.Memory
	Proposal *db.MemoryProposal
	Proposed bool
}

// FileOccurrence records where a memory provenance marker appears in synced project files.
type FileOccurrence struct {
	FilePath string
	Line     int
	Version  int
	Text     string
}

// AuthorizedDrawers returns the set of allowed drawer keys ("kind:key") for a recall or context build.
// Any drawer marked local_only in memory_place_settings (or projects.local_only) is stripped when !isLocalModel.
func (e *Engine) AuthorizedDrawers(ctx context.Context, projectID, taskID string, isLocalModel bool) (map[string]bool, error) {
	allowed := map[string]bool{
		"owner:":      true,
		"experience:": true,
		"people:*":    true,
	}
	if projectID != "" {
		allowed["project:"+projectID] = true
	}
	if taskID != "" {
		allowed["task:"+taskID] = true
	}

	if isLocalModel {
		return allowed, nil
	}

	settings, err := e.store.ListMemoryPlaceSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("list place settings: %w", err)
	}
	for _, s := range settings {
		if !s.LocalOnly {
			continue
		}
		if s.DrawerKey == "" {
			prefix := s.DrawerKind + ":"
			for k := range allowed {
				if strings.HasPrefix(k, prefix) {
					delete(allowed, k)
				}
			}
		} else {
			delete(allowed, s.DrawerKind+":"+s.DrawerKey)
		}
	}

	if projectID != "" {
		proj, err := e.store.GetProject(ctx, projectID)
		if err == nil && proj.LocalOnly {
			delete(allowed, "project:"+projectID)
		} else if err != nil && !errors.Is(err, db.ErrNotFound) {
			return nil, fmt.Errorf("get project %s: %w", projectID, err)
		}
	}

	return allowed, nil
}

// Recall embeds the query, searches the RecallIndex within AuthorizedDrawers, and returns full Memory rows.
func (e *Engine) Recall(ctx context.Context, req RecallRequest) ([]RecallResult, error) {
	allowed, err := e.AuthorizedDrawers(ctx, req.ProjectID, req.TaskID, req.IsLocalModel)
	if err != nil {
		return nil, err
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 10
	}

	if len(req.History) > 0 {
		req.Query = e.RewriteFollowUpQuery(req.History, req.Query)
	}
	includeReplaced := isPastQuery(req.Query)

	qVec, qModel := e.embed.Embed(ctx, req.Query)
	hits := e.index.SearchWithReplaced(req.Query, qVec, qModel, allowed, limit, includeReplaced)

	results := make([]RecallResult, 0, len(hits))
	for _, h := range hits {
		mem, err := e.store.GetMemory(ctx, h.MemoryID)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				continue
			}
			return nil, err
		}
		if mem.Status != "active" && (!includeReplaced || mem.Status != "replaced") {
			continue
		}
		score := h.Score + e.TemporalRankBoost(req.Query, mem)
		results = append(results, RecallResult{
			Memory:   mem,
			Score:    score,
			Lexical:  h.Lexical,
			Semantic: h.Semantic,
		})
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].Memory.ID < results[j].Memory.ID
	})
	return results, nil
}

func isPastQuery(query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return false
	}
	hasPast := false
	for _, phrase := range pastTemporalPhrases {
		if containsWordOrPhrase(q, phrase) {
			hasPast = true
			break
		}
	}
	if !hasPast {
		return false
	}
	for _, phrase := range currentTemporalPhrases {
		if containsWordOrPhrase(q, phrase) {
			return false
		}
	}
	return true
}

// Save redacts secrets, applies learning triage for agent/coding_app writes,
// and otherwise writes or supersedes the memory while updating the RecallIndex.
func (e *Engine) Save(ctx context.Context, req SaveRequest) (*SaveResult, error) {
	redacted, foundTypes := RedactSecrets(req.Content)

	layer := req.Layer
	if layer == "" {
		layer = "factual"
	}
	importance := req.Importance
	if importance == 0 {
		importance = 5
	}
	source := req.Source
	if source == "" {
		source = "owner"
	}
	trust := req.Trust
	if trust == "" {
		if source == "owner" {
			trust = "verified"
		} else {
			trust = "unchecked"
		}
	}
	changedBy := req.ChangedBy
	if changedBy == "" {
		changedBy = source
	}

	var existing *db.Memory
	if req.TopicKey != "" {
		var err error
		existing, err = e.findActiveByTopic(ctx, req.DrawerKind, req.DrawerKey, req.TopicKey)
		if err != nil {
			return nil, err
		}
	}

	// Learning triage for agent / coding_app writes unless ForceDirect is set.
	if !req.ForceDirect && (source == "agent" || source == "coding_app") {
		var reasons []string
		if importance > 7 {
			reasons = append(reasons, "high_importance")
		}
		if req.DrawerKind == "people" {
			reasons = append(reasons, "people_drawer")
		}
		if len(foundTypes) > 0 {
			reasons = append(reasons, "secret_redacted")
		}
		if existing != nil && existing.Content != redacted {
			reasons = append(reasons, "potential_contradiction")
		}

		if len(reasons) > 0 {
			reason := req.Reason
			if reason == "" {
				reason = strings.Join(reasons, ", ")
			}
			p := &db.MemoryProposal{
				DrawerKind: req.DrawerKind,
				DrawerKey:  req.DrawerKey,
				TopicKey:   req.TopicKey,
				Content:    redacted,
				Reason:     reason,
				Source:     source,
				Status:     "pending",
			}
			if existing != nil {
				p.TargetMemoryID = existing.ID
			}
			if err := e.store.CreateMemoryProposal(ctx, p); err != nil {
				return nil, fmt.Errorf("create memory proposal: %w", err)
			}
			return &SaveResult{Proposal: p, Proposed: true}, nil
		}
	}

	// Optimistic version check when ExpectedVersion is provided.
	if req.ExpectedVersion > 0 {
		if existing == nil {
			return nil, ErrVersionConflict
		}
		if existing.Version != req.ExpectedVersion {
			return nil, ErrVersionConflict
		}
		vec, model := e.embed.Embed(ctx, redacted)
		existing.Layer = layer
		existing.Content = redacted
		existing.Importance = importance
		existing.Source = source
		existing.Trust = trust
		existing.Embedding = EncodeVector(vec)
		existing.EmbeddingModel = model
		existing.EmbeddingDims = len(vec)
		existing.Version++

		if err := e.store.UpdateMemory(ctx, existing); err != nil {
			return nil, err
		}
		if err := e.store.AddMemoryVersion(ctx, &db.MemoryVersion{
			MemoryID:  existing.ID,
			Version:   existing.Version,
			Content:   redacted,
			ChangedBy: changedBy,
			Reason:    req.Reason,
		}); err != nil {
			return nil, err
		}
		e.index.Upsert(existing, vec)
		_ = e.ExtractAndLinkEntities(ctx, existing)
		return &SaveResult{Memory: existing}, nil
	}

	vec, model := e.embed.Embed(ctx, redacted)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	version := 1
	if existing != nil {
		version = existing.Version + 1
	}

	mem := &db.Memory{
		ID:             uuid.NewString(),
		DrawerKind:     req.DrawerKind,
		DrawerKey:      req.DrawerKey,
		TopicKey:       req.TopicKey,
		Layer:          layer,
		Content:        redacted,
		Importance:     importance,
		Source:         source,
		Trust:          trust,
		Status:         "active",
		ValidFrom:      now,
		Embedding:      EncodeVector(vec),
		EmbeddingModel: model,
		EmbeddingDims:  len(vec),
		Version:        version,
	}

	if err := e.store.CreateMemory(ctx, mem); err != nil {
		return nil, err
	}
	if err := e.store.AddMemoryVersion(ctx, &db.MemoryVersion{
		MemoryID:  mem.ID,
		Version:   mem.Version,
		Content:   redacted,
		ChangedBy: changedBy,
		Reason:    req.Reason,
	}); err != nil {
		return nil, err
	}

	if existing != nil {
		existing.Status = "replaced"
		existing.ValidTo = now
		existing.SupersededBy = mem.ID
		if err := e.store.UpdateMemory(ctx, existing); err != nil {
			return nil, err
		}
		e.index.Upsert(existing, nil)
	}

	e.index.Upsert(mem, vec)
	_ = e.ExtractAndLinkEntities(ctx, mem)
	return &SaveResult{Memory: mem}, nil
}

func (e *Engine) findActiveByTopic(ctx context.Context, drawerKind, drawerKey, topicKey string) (*db.Memory, error) {
	mems, err := e.store.ListMemories(ctx, drawerKind, drawerKey, "active")
	if err != nil {
		return nil, err
	}
	for i := range mems {
		if mems[i].TopicKey == topicKey {
			return &mems[i], nil
		}
	}
	return nil, nil
}

// Supersede marks memoryID as replaced by a new active memory with newContent and incremented version.
func (e *Engine) Supersede(ctx context.Context, memoryID, newContent, changedBy, reason string) (*db.Memory, error) {
	old, err := e.store.GetMemory(ctx, memoryID)
	if err != nil {
		return nil, err
	}

	redacted, _ := RedactSecrets(newContent)
	vec, model := e.embed.Embed(ctx, redacted)
	now := time.Now().UTC().Format(time.RFC3339Nano)

	if changedBy == "" {
		changedBy = "owner"
	}

	newMem := &db.Memory{
		ID:             uuid.NewString(),
		DrawerKind:     old.DrawerKind,
		DrawerKey:      old.DrawerKey,
		TopicKey:       old.TopicKey,
		Layer:          old.Layer,
		Content:        redacted,
		Importance:     old.Importance,
		Source:         old.Source,
		Trust:          old.Trust,
		Status:         "active",
		ValidFrom:      now,
		Embedding:      EncodeVector(vec),
		EmbeddingModel: model,
		EmbeddingDims:  len(vec),
		Version:        old.Version + 1,
	}

	if err := e.store.CreateMemory(ctx, newMem); err != nil {
		return nil, err
	}
	if err := e.store.AddMemoryVersion(ctx, &db.MemoryVersion{
		MemoryID:  newMem.ID,
		Version:   newMem.Version,
		Content:   redacted,
		ChangedBy: changedBy,
		Reason:    reason,
	}); err != nil {
		return nil, err
	}

	old.Status = "replaced"
	old.ValidTo = now
	old.SupersededBy = newMem.ID
	if err := e.store.UpdateMemory(ctx, old); err != nil {
		return nil, err
	}

	e.index.Upsert(old, nil)
	e.index.Upsert(newMem, vec)
	_ = e.ExtractAndLinkEntities(ctx, newMem)
	return newMem, nil
}

// ApproveProposal approves a pending memory proposal and writes or supersedes the target memory.
func (e *Engine) ApproveProposal(ctx context.Context, proposalID string) (*db.Memory, error) {
	p, err := e.store.GetMemoryProposal(ctx, proposalID)
	if err != nil {
		return nil, err
	}
	if p.Status != "pending" {
		return nil, fmt.Errorf("proposal %s is %s, not pending", proposalID, p.Status)
	}
	if err := e.store.DecideMemoryProposal(ctx, proposalID, "approved"); err != nil {
		return nil, err
	}

	if p.TargetMemoryID != "" {
		return e.Supersede(ctx, p.TargetMemoryID, p.Content, "owner", p.Reason)
	}

	res, err := e.Save(ctx, SaveRequest{
		DrawerKind:  p.DrawerKind,
		DrawerKey:   p.DrawerKey,
		TopicKey:    p.TopicKey,
		Content:     p.Content,
		Source:      p.Source,
		Trust:       "verified",
		ForceDirect: true,
		ChangedBy:   "owner",
		Reason:      p.Reason,
	})
	if err != nil {
		return nil, err
	}
	return res.Memory, nil
}

// RejectProposal marks a pending memory proposal as rejected.
func (e *Engine) RejectProposal(ctx context.Context, proposalID string) error {
	return e.store.DecideMemoryProposal(ctx, proposalID, "rejected")
}

// WriteHandoff redacts secrets from all handoff JSON slices and persists the handoff.
func (e *Engine) WriteHandoff(ctx context.Context, h db.Handoff) (*db.Handoff, error) {
	h.DoneJSON = redactJSONSlice(h.DoneJSON)
	h.LeftJSON = redactJSONSlice(h.LeftJSON)
	h.NextJSON = redactJSONSlice(h.NextJSON)
	h.BlockersJSON = redactJSONSlice(h.BlockersJSON)
	h.FilesJSON = redactJSONSlice(h.FilesJSON)
	h.QuestionsJSON = redactJSONSlice(h.QuestionsJSON)

	if err := e.store.CreateHandoff(ctx, &h); err != nil {
		return nil, err
	}
	return &h, nil
}

func redactJSONSlice(raw string) string {
	if raw == "" {
		return "[]"
	}
	var items []string
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		redacted, _ := RedactSecrets(raw)
		return redacted
	}
	for i, item := range items {
		items[i], _ = RedactSecrets(item)
	}
	b, err := json.Marshal(items)
	if err != nil {
		return raw
	}
	return string(b)
}

// LatestHandoff returns the most recent handoff for the given scope.
func (e *Engine) LatestHandoff(ctx context.Context, scopeKind, scopeID string) (*db.Handoff, error) {
	list, err := e.store.ListHandoffs(ctx, scopeKind, scopeID)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, db.ErrNotFound
	}
	return &list[0], nil
}

// BuildProjectBrief compiles pinned facts, top approved project memories (with provenance markers),
// and the latest project handoff into a markdown brief.
// It refuses local-only projects when !isLocalModel.
func (e *Engine) BuildProjectBrief(ctx context.Context, projectID string, isLocalModel bool) (string, error) {
	proj, err := e.store.GetProject(ctx, projectID)
	if err != nil {
		return "", err
	}

	if !isLocalModel {
		if proj.LocalOnly {
			return "", ErrLocalOnlyDenied
		}
		mps, err := e.store.GetMemoryPlaceSetting(ctx, "project", projectID)
		if err == nil && mps.LocalOnly {
			return "", ErrLocalOnlyDenied
		} else if err != nil && !errors.Is(err, db.ErrNotFound) {
			return "", err
		}
	}

	globalFacts, err := e.store.ListPinnedFacts(ctx, "global", "")
	if err != nil {
		return "", err
	}
	projectFacts, err := e.store.ListPinnedFacts(ctx, "project", projectID)
	if err != nil {
		return "", err
	}
	memories, err := e.store.ListMemories(ctx, "project", projectID, "active")
	if err != nil {
		return "", err
	}
	handoff, err := e.LatestHandoff(ctx, "project", projectID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return "", err
	}

	var b strings.Builder
	b.WriteString("# Project Brief: ")
	b.WriteString(proj.Name)
	b.WriteString("\n\n")
	if proj.Description != "" {
		b.WriteString(proj.Description)
		b.WriteString("\n\n")
	}

	if len(globalFacts) > 0 || len(projectFacts) > 0 {
		b.WriteString("## Pinned Facts\n")
		for _, f := range globalFacts {
			b.WriteString("- ")
			b.WriteString(f.Content)
			b.WriteString("\n")
		}
		for _, f := range projectFacts {
			b.WriteString("- ")
			b.WriteString(f.Content)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	// Include top approved/verified memories (up to 20).
	var approved []db.Memory
	for _, m := range memories {
		if m.Trust == "verified" || m.Source == "owner" {
			approved = append(approved, m)
			if len(approved) >= 20 {
				break
			}
		}
	}
	if len(approved) > 0 {
		b.WriteString("## Project Memories\n")
		for _, m := range approved {
			b.WriteString(fmt.Sprintf("- %s <!-- kestrel:m=%s v=%d -->\n", m.Content, m.ID, m.Version))
		}
		b.WriteString("\n")
	}

	if handoff != nil {
		b.WriteString("## Latest Handoff\n")
		writeHandoffSection(&b, "Done", handoff.DoneJSON)
		writeHandoffSection(&b, "Left", handoff.LeftJSON)
		writeHandoffSection(&b, "Next", handoff.NextJSON)
		writeHandoffSection(&b, "Blockers", handoff.BlockersJSON)
	}

	return strings.TrimRight(b.String(), "\n") + "\n", nil
}

func writeHandoffSection(b *strings.Builder, label, rawJSON string) {
	var items []string
	if err := json.Unmarshal([]byte(rawJSON), &items); err != nil || len(items) == 0 {
		return
	}
	b.WriteString("### ")
	b.WriteString(label)
	b.WriteString("\n")
	for _, item := range items {
		b.WriteString("- ")
		b.WriteString(item)
		b.WriteString("\n")
	}
}

// WhereAppears scans .kestrel/brief.md and AGENTS.md in the project's root directory
// for provenance markers matching memoryID.
func (e *Engine) WhereAppears(ctx context.Context, projectID, memoryID string) ([]FileOccurrence, error) {
	proj, err := e.store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if proj.RootPath == "" {
		return nil, nil
	}

	candidates := []string{
		filepath.Join(".kestrel", "brief.md"),
		"AGENTS.md",
	}

	var occurrences []FileOccurrence
	for _, rel := range candidates {
		full := filepath.Join(proj.RootPath, rel)
		f, err := os.Open(full)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}

		scanner := bufio.NewScanner(f)
		lineNum := 0
		for scanner.Scan() {
			lineNum++
			line := scanner.Text()
			matches := provenanceRe.FindAllStringSubmatch(line, -1)
			for _, m := range matches {
				if len(m) == 3 && m[1] == memoryID {
					ver, _ := strconv.Atoi(m[2])
					occurrences = append(occurrences, FileOccurrence{
						FilePath: rel,
						Line:     lineNum,
						Version:  ver,
						Text:     strings.TrimSpace(line),
					})
				}
			}
		}
		scanErr := scanner.Err()
		_ = f.Close()
		if scanErr != nil {
			return nil, scanErr
		}
	}

	return occurrences, nil
}
