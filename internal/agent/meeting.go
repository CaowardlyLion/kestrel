package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/llm"
	"github.com/ericcao/kestrel/internal/memory"
	"github.com/google/uuid"
)

// Meeting represents a multi-agent discussion room with transcript and extracted decisions.
type Meeting struct {
	ID             string            `json:"id"`
	Title          string            `json:"title"`
	Topic          string            `json:"topic"`
	ProjectID      string            `json:"project_id,omitempty"`
	Status         string            `json:"status"`
	CreatedAt      string            `json:"created_at"`
	UpdatedAt      string            `json:"updated_at"`
	ParticipantIDs []string          `json:"participant_ids"`
	Messages       []MeetingMessage  `json:"messages"`
	Decisions      []MeetingDecision `json:"decisions"`
}

// MeetingMessage is a single utterance in a meeting transcript.
type MeetingMessage struct {
	ID          string `json:"id"`
	SpeakerType string `json:"speaker_type"`
	AgentID     string `json:"agent_id,omitempty"`
	AgentName   string `json:"agent_name"`
	Content     string `json:"content"`
	CreatedAt   string `json:"created_at"`
}

// MeetingDecision is an action item or decision extracted from a meeting round.
type MeetingDecision struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	TaskID string `json:"task_id,omitempty"`
	Status string `json:"status"`
}

// MeetingService manages multi-agent meetings persisted in SQLite.
type MeetingService struct {
	store  *db.Store
	router *llm.Router
	mem    *memory.Engine
}

// NewMeetingService creates a MeetingService and ensures the meetings table exists.
func NewMeetingService(store *db.Store, router *llm.Router, mem *memory.Engine) *MeetingService {
	if store != nil && store.DB() != nil {
		_, _ = store.DB().Exec(`
			CREATE TABLE IF NOT EXISTS meetings (
				id TEXT PRIMARY KEY,
				title TEXT NOT NULL,
				topic TEXT NOT NULL DEFAULT '',
				project_id TEXT NOT NULL DEFAULT '',
				status TEXT NOT NULL DEFAULT 'active',
				participant_ids_json TEXT NOT NULL DEFAULT '[]',
				messages_json TEXT NOT NULL DEFAULT '[]',
				decisions_json TEXT NOT NULL DEFAULT '[]',
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			);
		`)
	}
	return &MeetingService{
		store:  store,
		router: router,
		mem:    mem,
	}
}

// Create creates and persists a new meeting.
func (s *MeetingService) Create(ctx context.Context, title, topic, projectID string, participantIDs []string) (*Meeting, error) {
	if s.store == nil || s.store.DB() == nil {
		return nil, errors.New("meeting service: store is not configured")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, errors.New("meeting title is required")
	}

	pids := make([]string, 0, len(participantIDs))
	for _, id := range participantIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			pids = append(pids, trimmed)
		}
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	m := &Meeting{
		ID:             uuid.NewString(),
		Title:          title,
		Topic:          strings.TrimSpace(topic),
		ProjectID:      strings.TrimSpace(projectID),
		Status:         "open",
		CreatedAt:      now,
		UpdatedAt:      now,
		ParticipantIDs: pids,
		Messages:       []MeetingMessage{},
		Decisions:      []MeetingDecision{},
	}

	pidsJSON, err := json.Marshal(m.ParticipantIDs)
	if err != nil {
		return nil, fmt.Errorf("marshal participant_ids: %w", err)
	}
	msgsJSON, err := json.Marshal(m.Messages)
	if err != nil {
		return nil, fmt.Errorf("marshal messages: %w", err)
	}
	decsJSON, err := json.Marshal(m.Decisions)
	if err != nil {
		return nil, fmt.Errorf("marshal decisions: %w", err)
	}

	var projArg any
	if m.ProjectID != "" {
		projArg = m.ProjectID
	}

	_, err = s.store.DB().ExecContext(ctx, `
		INSERT INTO meetings (
			id, title, topic, project_id, status,
			participant_ids_json, messages_json, decisions_json,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, m.ID, m.Title, m.Topic, projArg, m.Status,
		string(pidsJSON), string(msgsJSON), string(decsJSON),
		m.CreatedAt, m.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("insert meeting: %w", err)
	}

	return m, nil
}

// List returns all meetings ordered by creation time descending.
func (s *MeetingService) List(ctx context.Context) ([]Meeting, error) {
	if s.store == nil || s.store.DB() == nil {
		return nil, errors.New("meeting service: store is not configured")
	}

	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, title, topic, project_id, status,
			participant_ids_json, messages_json, decisions_json,
			created_at, updated_at
		FROM meetings
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list meetings: %w", err)
	}
	defer rows.Close()

	var out []Meeting
	for rows.Next() {
		m, err := scanMeeting(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Get retrieves a meeting by ID.
func (s *MeetingService) Get(ctx context.Context, id string) (*Meeting, error) {
	if s.store == nil || s.store.DB() == nil {
		return nil, errors.New("meeting service: store is not configured")
	}

	m, err := scanMeeting(s.store.DB().QueryRowContext(ctx, `
		SELECT id, title, topic, project_id, status,
			participant_ids_json, messages_json, decisions_json,
			created_at, updated_at
		FROM meetings
		WHERE id = ?
	`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("meeting %q: %w", id, db.ErrNotFound)
		}
		return nil, err
	}
	return m, nil
}

// Delete removes a meeting by ID.
func (s *MeetingService) Delete(ctx context.Context, id string) error {
	if s.store == nil || s.store.DB() == nil {
		return errors.New("meeting service: store is not configured")
	}

	res, err := s.store.DB().ExecContext(ctx, `DELETE FROM meetings WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete meeting %q: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("meeting %q: %w", id, db.ErrNotFound)
	}
	return nil
}

// UpdateParticipants replaces the participant agent IDs on a meeting.
func (s *MeetingService) UpdateParticipants(ctx context.Context, meetingID string, participantIDs []string) (*Meeting, error) {
	if s.store == nil || s.store.DB() == nil {
		return nil, errors.New("meeting service: store is not configured")
	}

	pids := make([]string, 0, len(participantIDs))
	for _, id := range participantIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			pids = append(pids, trimmed)
		}
	}
	pidsJSON, err := json.Marshal(pids)
	if err != nil {
		return nil, fmt.Errorf("marshal participant_ids: %w", err)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.store.DB().ExecContext(ctx, `
		UPDATE meetings
		SET participant_ids_json = ?, updated_at = ?
		WHERE id = ?
	`, string(pidsJSON), now, meetingID)
	if err != nil {
		return nil, fmt.Errorf("update meeting participants %q: %w", meetingID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, fmt.Errorf("meeting %q: %w", meetingID, db.ErrNotFound)
	}
	return s.Get(ctx, meetingID)
}

// RunRound appends userPrompt (if non-empty) and invokes each participating agent
// in order with its personality and the current room transcript.
// Lines starting with "DECISION:" or "- [decision]" are extracted into Decisions.
func (s *MeetingService) RunRound(ctx context.Context, meetingID, userPrompt string) (*Meeting, error) {
	return s.RunRoundStream(ctx, meetingID, userPrompt, nil)
}

// RunRoundStream runs a meeting round, emitting agent_start, delta, agent_done, and done events.
func (s *MeetingService) RunRoundStream(ctx context.Context, meetingID, userPrompt string, onEvent func(ChatEvent)) (*Meeting, error) {
	emit := func(typ string, data map[string]any) {
		if onEvent != nil {
			onEvent(ChatEvent{Type: typ, Data: data})
		}
	}
	fail := func(err error) (*Meeting, error) {
		emit("error", map[string]any{"error": err.Error()})
		return nil, err
	}

	if s.store == nil || s.store.DB() == nil {
		return fail(errors.New("meeting service: store is not configured"))
	}
	if s.router == nil {
		return fail(errors.New("meeting service: llm router is not configured"))
	}

	m, err := s.Get(ctx, meetingID)
	if err != nil {
		return fail(err)
	}

	if trimmed := strings.TrimSpace(userPrompt); trimmed != "" {
		m.Messages = append(m.Messages, MeetingMessage{
			ID:          uuid.NewString(),
			SpeakerType: "user",
			AgentName:   "User",
			Content:     trimmed,
			CreatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
		})
	}

	for _, agentID := range m.ParticipantIDs {
		ag, err := s.store.GetAgent(ctx, agentID)
		if err != nil {
			return fail(fmt.Errorf("get participant agent %q: %w", agentID, err))
		}

		prov, err := s.router.Get(ag.Provider)
		if err != nil {
			return fail(fmt.Errorf("get provider %q for agent %q: %w", ag.Provider, ag.ID, err))
		}

		query := strings.TrimSpace(m.Topic + " " + userPrompt)
		sysPrompt, _, err := BuildSystemPrompt(ctx, s.store, s.mem, ag, m.ProjectID, "", prov.IsLocal(), query)
		if err != nil {
			return fail(fmt.Errorf("build system prompt for agent %q: %w", ag.ID, err))
		}

		sysPrompt += buildMeetingPromptSuffix(m, ag)
		transcript := formatMeetingTranscript(m, ag)

		emit("agent_start", map[string]any{
			"agent_id":   ag.ID,
			"agent_name": ag.Name,
			"provider":   ag.Provider,
			"model":      ag.Model,
		})

		start := time.Now()
		resp, err := prov.StreamChat(ctx, llm.ChatRequest{
			Model:        ag.Model,
			SystemPrompt: sysPrompt,
			Messages: []llm.Message{
				{
					Role:    llm.RoleUser,
					Content: transcript,
				},
			},
			Temperature: ag.Temperature,
			MaxTokens:   ag.MaxTokens,
		}, func(se llm.StreamEvent) {
			if se.Type == llm.EventDelta && se.Delta != "" {
				emit("delta", map[string]any{
					"agent_id":   ag.ID,
					"agent_name": ag.Name,
					"delta":      se.Delta,
				})
			}
		})
		durMs := time.Since(start).Milliseconds()
		if err != nil {
			return fail(fmt.Errorf("agent %q stream chat: %w", ag.ID, err))
		}
		_ = (&Engine{store: s.store}).RecordUsage(ctx, "", "", ag.ID, ag.Provider, ag.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, durMs)

		content := strings.TrimSpace(resp.Content)
		msg := MeetingMessage{
			ID:          uuid.NewString(),
			SpeakerType: "agent",
			AgentID:     ag.ID,
			AgentName:   ag.Name,
			Content:     content,
			CreatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
		}
		m.Messages = append(m.Messages, msg)

		var newDecisions []MeetingDecision
		for _, decText := range extractDecisions(content) {
			dec := MeetingDecision{
				ID:     uuid.NewString(),
				Text:   decText,
				Status: "open",
			}
			m.Decisions = append(m.Decisions, dec)
			newDecisions = append(newDecisions, dec)
		}

		emit("agent_done", map[string]any{
			"agent_id":   ag.ID,
			"agent_name": ag.Name,
			"message":    msg,
			"decisions":  newDecisions,
		})
	}

	m.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := s.saveMeetingState(ctx, m); err != nil {
		return fail(err)
	}
	emit("done", map[string]any{"meeting": m})
	return m, nil
}

// PromoteDecisionToTask creates a task on the board for a meeting decision and links decision.TaskID.
func (s *MeetingService) PromoteDecisionToTask(ctx context.Context, meetingID, decisionID, assignAgentID string) (*db.Task, error) {
	if s.store == nil || s.store.DB() == nil {
		return nil, errors.New("meeting service: store is not configured")
	}

	m, err := s.Get(ctx, meetingID)
	if err != nil {
		return nil, err
	}

	idx := -1
	for i := range m.Decisions {
		if m.Decisions[i].ID == decisionID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("decision %q in meeting %q: %w", decisionID, meetingID, db.ErrNotFound)
	}

	if m.Decisions[idx].TaskID != "" {
		return nil, fmt.Errorf("decision %q is already promoted to task %q", decisionID, m.Decisions[idx].TaskID)
	}

	task := &db.Task{
		ProjectID:   m.ProjectID,
		AgentID:     strings.TrimSpace(assignAgentID),
		Title:       m.Decisions[idx].Text,
		Description: fmt.Sprintf("Promoted from meeting %q (%s)", m.Title, m.ID),
		Status:      "todo",
		Priority:    2,
	}
	if err := s.store.CreateTask(ctx, task); err != nil {
		return nil, fmt.Errorf("create task for decision %q: %w", decisionID, err)
	}

	m.Decisions[idx].TaskID = task.ID
	m.Decisions[idx].Status = "promoted"
	m.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)

	if err := s.saveMeetingState(ctx, m); err != nil {
		return nil, err
	}
	return task, nil
}

func (s *MeetingService) saveMeetingState(ctx context.Context, m *Meeting) error {
	msgsJSON, err := json.Marshal(m.Messages)
	if err != nil {
		return fmt.Errorf("marshal messages: %w", err)
	}
	decsJSON, err := json.Marshal(m.Decisions)
	if err != nil {
		return fmt.Errorf("marshal decisions: %w", err)
	}
	res, err := s.store.DB().ExecContext(ctx, `
		UPDATE meetings
		SET messages_json = ?, decisions_json = ?, updated_at = ?
		WHERE id = ?
	`, string(msgsJSON), string(decsJSON), m.UpdatedAt, m.ID)
	if err != nil {
		return fmt.Errorf("update meeting %q: %w", m.ID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("meeting %q: %w", m.ID, db.ErrNotFound)
	}
	return nil
}

type meetingRowScanner interface {
	Scan(dest ...any) error
}

func scanMeeting(rs meetingRowScanner) (*Meeting, error) {
	var m Meeting
	var projectID sql.NullString
	var pidsJSON, msgsJSON, decsJSON string
	err := rs.Scan(
		&m.ID, &m.Title, &m.Topic, &projectID, &m.Status,
		&pidsJSON, &msgsJSON, &decsJSON,
		&m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	m.ProjectID = projectID.String
	if err := json.Unmarshal([]byte(pidsJSON), &m.ParticipantIDs); err != nil {
		return nil, fmt.Errorf("unmarshal participant_ids: %w", err)
	}
	if err := json.Unmarshal([]byte(msgsJSON), &m.Messages); err != nil {
		return nil, fmt.Errorf("unmarshal messages: %w", err)
	}
	if err := json.Unmarshal([]byte(decsJSON), &m.Decisions); err != nil {
		return nil, fmt.Errorf("unmarshal decisions: %w", err)
	}
	if m.ParticipantIDs == nil {
		m.ParticipantIDs = []string{}
	}
	if m.Messages == nil {
		m.Messages = []MeetingMessage{}
	}
	if m.Decisions == nil {
		m.Decisions = []MeetingDecision{}
	}
	return &m, nil
}

func buildMeetingPromptSuffix(m *Meeting, ag *db.Agent) string {
	var b strings.Builder
	b.WriteString("\n## Meeting Room Context\n")
	b.WriteString("Title: " + m.Title + "\n")
	if m.Topic != "" {
		b.WriteString("Topic: " + m.Topic + "\n")
	}
	b.WriteString(fmt.Sprintf("You are participating in this meeting as %s.\n", ag.Name))
	b.WriteString("Respond concisely based on your role and personality.\n")
	b.WriteString("For any concrete decision or action item, place it on its own line starting with `DECISION:` or `- [decision]`.\n")
	return b.String()
}

func formatMeetingTranscript(m *Meeting, ag *db.Agent) string {
	var b strings.Builder
	b.WriteString("Meeting: " + m.Title + "\n")
	if m.Topic != "" {
		b.WriteString("Topic: " + m.Topic + "\n")
	}
	b.WriteString("\nTranscript:\n")
	if len(m.Messages) == 0 {
		b.WriteString("(No messages yet.)\n")
	} else {
		for _, msg := range m.Messages {
			speaker := msg.AgentName
			if speaker == "" {
				speaker = msg.SpeakerType
			}
			b.WriteString(fmt.Sprintf("[%s]: %s\n", speaker, msg.Content))
		}
	}
	b.WriteString(fmt.Sprintf("\nPlease provide %s's response:", ag.Name))
	return b.String()
}

func extractDecisions(content string) []string {
	var decisions []string
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		var extracted string
		switch {
		case strings.HasPrefix(line, "DECISION:"):
			extracted = strings.TrimSpace(strings.TrimPrefix(line, "DECISION:"))
		case strings.HasPrefix(strings.ToLower(line), "- [decision]"):
			extracted = strings.TrimSpace(line[len("- [decision]"):])
			extracted = strings.TrimSpace(strings.TrimPrefix(extracted, ":"))
		}
		if extracted != "" {
			decisions = append(decisions, extracted)
		}
	}
	return decisions
}
