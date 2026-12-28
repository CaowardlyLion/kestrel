package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/google/uuid"
)

const (
	maxDocFileBytes = 2 << 20 // 2 MB
	maxDocFiles     = 300
	docChunkTarget  = 1200
)

var allowedDocExts = map[string]bool{
	".md":   true,
	".txt":  true,
	".csv":  true,
	".json": true,
	".yaml": true,
	".yml":  true,
	".pdf":  true,
	".docx": true,
	".xlsx": true,
	".pptx": true,
	".odt":  true,
	".ods":  true,
	".odp":  true,
}

var skippedDocDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	".kestrel":     true,
}

// DocIndexReport summarizes a project documentation indexing run.
type DocIndexReport struct {
	ProjectID    string
	FilesScanned int
	FilesIndexed int
	FilesSkipped int
	ChunksStored int
	FilesRemoved int
}

// DocChunkHit represents a scored document chunk returned by SearchProjectDocs.
type DocChunkHit struct {
	ID         string
	ProjectID  string
	RelPath    string
	Heading    string
	Content    string
	ChunkIndex int
	Score      float64
}

type docChunk struct {
	heading string
	content string
}

// IndexProjectDocs walks the project's RootPath, indexes supported doc files,
// redacts secrets, chunks content, computes embeddings, and syncs doc_chunks.
func (e *Engine) IndexProjectDocs(ctx context.Context, projectID string) (*DocIndexReport, error) {
	proj, err := e.store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}

	report := &DocIndexReport{ProjectID: projectID}
	if proj.RootPath == "" {
		return report, nil
	}

	absRoot, err := filepath.Abs(proj.RootPath)
	if err != nil {
		return nil, fmt.Errorf("abs root path: %w", err)
	}

	existingHashes, err := e.loadDocHashes(ctx, projectID)
	if err != nil {
		return nil, err
	}
	seenPaths := make(map[string]bool)

	walkErr := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		// Never follow symlinks.
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}

		name := d.Name()
		if d.IsDir() {
			if path != absRoot && (skippedDocDirs[name] || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}

		// Skip hidden files as well as unsupported extensions.
		if strings.HasPrefix(name, ".") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if !allowedDocExts[ext] {
			return nil
		}

		if report.FilesScanned >= maxDocFiles {
			return filepath.SkipAll
		}
		report.FilesScanned++

		info, err := d.Info()
		if err != nil {
			report.FilesSkipped++
			return nil
		}
		if info.Size() > maxDocFileBytes {
			report.FilesSkipped++
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			report.FilesSkipped++
			return nil
		}

		sum := sha256.Sum256(data)
		fileHash := hex.EncodeToString(sum[:])

		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			return err
		}
		relPath := filepath.ToSlash(rel)
		seenPaths[relPath] = true

		if existingHashes[relPath] == fileHash {
			report.FilesSkipped++
			return nil
		}

		var docText string
		switch ext {
		case ".pdf":
			extracted, err := ExtractPDFText(data)
			if err != nil {
				report.FilesSkipped++
				return nil
			}
			docText = extracted
		case ".docx", ".xlsx", ".pptx", ".odt", ".ods", ".odp":
			extracted, err := ExtractOfficeText(ext, data)
			if err != nil {
				report.FilesSkipped++
				return nil
			}
			docText = extracted
		default:
			docText = string(data)
		}

		redacted, _ := RedactSecrets(docText)
		chunks := chunkDocContent(redacted, ext == ".md")

		now := time.Now().UTC().Format(time.RFC3339Nano)
		if err := e.replaceFileChunks(ctx, projectID, relPath, fileHash, now, chunks); err != nil {
			return err
		}

		report.FilesIndexed++
		report.ChunksStored += len(chunks)
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}

	for relPath := range existingHashes {
		if seenPaths[relPath] {
			continue
		}
		if _, err := e.store.DB().ExecContext(ctx,
			`DELETE FROM doc_chunks WHERE project_id = ? AND rel_path = ?`,
			projectID, relPath,
		); err != nil {
			return nil, fmt.Errorf("remove deleted doc %s: %w", relPath, err)
		}
		report.FilesRemoved++
	}

	return report, nil
}

func (e *Engine) loadDocHashes(ctx context.Context, projectID string) (map[string]string, error) {
	rows, err := e.store.DB().QueryContext(ctx,
		`SELECT DISTINCT rel_path, file_hash FROM doc_chunks WHERE project_id = ?`,
		projectID,
	)
	if err != nil {
		return nil, fmt.Errorf("query doc hashes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	hashes := make(map[string]string)
	for rows.Next() {
		var relPath, fileHash string
		if err := rows.Scan(&relPath, &fileHash); err != nil {
			return nil, err
		}
		hashes[relPath] = fileHash
	}
	return hashes, rows.Err()
}

func (e *Engine) replaceFileChunks(ctx context.Context, projectID, relPath, fileHash, updatedAt string, chunks []docChunk) error {
	tx, err := e.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM doc_chunks WHERE project_id = ? AND rel_path = ?`,
		projectID, relPath,
	); err != nil {
		return fmt.Errorf("delete old chunks for %s: %w", relPath, err)
	}

	for i, ch := range chunks {
		vec, model := e.embed.Embed(ctx, ch.content)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO doc_chunks (
				id, project_id, rel_path, file_hash, heading, chunk_index,
				content, embedding, embedding_model, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			uuid.NewString(),
			projectID,
			relPath,
			fileHash,
			ch.heading,
			i,
			ch.content,
			EncodeVector(vec),
			model,
			updatedAt,
		); err != nil {
			return fmt.Errorf("insert doc chunk %s#%d: %w", relPath, i, err)
		}
	}

	return tx.Commit()
}

// ListProjectDocs returns distinct rel_path, file_hash, chunk_count, and updated_at for a project.
func (e *Engine) ListProjectDocs(ctx context.Context, projectID string) ([]map[string]any, error) {
	rows, err := e.store.DB().QueryContext(ctx, `
		SELECT rel_path, file_hash, COUNT(*) AS chunk_count, MAX(updated_at) AS updated_at
		FROM doc_chunks
		WHERE project_id = ?
		GROUP BY rel_path, file_hash
		ORDER BY rel_path ASC
	`, projectID)
	if err != nil {
		return nil, fmt.Errorf("list project docs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	docs := make([]map[string]any, 0)
	for rows.Next() {
		var relPath, fileHash, updatedAt string
		var chunkCount int
		if err := rows.Scan(&relPath, &fileHash, &chunkCount, &updatedAt); err != nil {
			return nil, err
		}
		docs = append(docs, map[string]any{
			"rel_path":    relPath,
			"file_hash":   fileHash,
			"chunk_count": chunkCount,
			"updated_at":  updatedAt,
		})
	}
	return docs, rows.Err()
}

// SearchProjectDocs searches indexed project doc chunks using lexical overlap + cosine similarity.
// It denies access to local-only projects when !isLocalModel.
func (e *Engine) SearchProjectDocs(ctx context.Context, projectID, query string, isLocalModel bool, limit int) ([]DocChunkHit, error) {
	proj, err := e.store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}

	if !isLocalModel {
		if proj.LocalOnly {
			return nil, ErrLocalOnlyDenied
		}
		mps, err := e.store.GetMemoryPlaceSetting(ctx, "project", projectID)
		if err == nil && mps.LocalOnly {
			return nil, ErrLocalOnlyDenied
		} else if err != nil && !errors.Is(err, db.ErrNotFound) {
			return nil, err
		}
	}

	if limit <= 0 {
		limit = 10
	}
	if strings.TrimSpace(query) == "" {
		return nil, nil
	}

	qVec, qModel := e.embed.Embed(ctx, query)
	qTokens := tokenize(query)
	qTerms := make(map[string]struct{}, len(qTokens))
	for _, t := range qTokens {
		qTerms[t] = struct{}{}
	}

	rows, err := e.store.DB().QueryContext(ctx, `
		SELECT id, project_id, rel_path, heading, chunk_index, content, embedding, embedding_model
		FROM doc_chunks
		WHERE project_id = ?
	`, projectID)
	if err != nil {
		return nil, fmt.Errorf("query doc chunks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	isHashFallback := qModel == HashEmbedModel || qModel == ""
	var hits []DocChunkHit

	for rows.Next() {
		var h DocChunkHit
		var embBytes []byte
		var embModel string
		if err := rows.Scan(&h.ID, &h.ProjectID, &h.RelPath, &h.Heading, &h.ChunkIndex, &h.Content, &embBytes, &embModel); err != nil {
			return nil, err
		}

		lexical := lexicalOverlap(qTerms, h.Heading+" "+h.Content)
		cos := 0.0
		if qModel != "" && embModel == qModel && len(embBytes) > 0 {
			vec := DecodeVector(embBytes)
			if len(vec) == len(qVec) {
				cos = cosineSimilarity(qVec, vec)
				if cos < 0 {
					cos = 0
				}
			}
		}

		if isHashFallback {
			h.Score = 0.60*lexical + 0.40*cos
		} else {
			h.Score = 0.40*lexical + 0.60*cos
		}

		if h.Score <= 0 {
			continue
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].RelPath != hits[j].RelPath {
			return hits[i].RelPath < hits[j].RelPath
		}
		return hits[i].ChunkIndex < hits[j].ChunkIndex
	})

	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func lexicalOverlap(qTerms map[string]struct{}, text string) float64 {
	if len(qTerms) == 0 {
		return 0
	}
	docTokens := tokenize(text)
	if len(docTokens) == 0 {
		return 0
	}
	docSet := make(map[string]struct{}, len(docTokens))
	for _, t := range docTokens {
		docSet[t] = struct{}{}
	}
	matched := 0
	for term := range qTerms {
		if _, ok := docSet[term]; ok {
			matched++
		}
	}
	return float64(matched) / float64(len(qTerms))
}

func chunkDocContent(text string, isMarkdown bool) []docChunk {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}

	if !isMarkdown {
		return splitWindows("", trimmed, docChunkTarget)
	}

	lines := strings.Split(trimmed, "\n")
	var sections []docChunk
	var curHeading string
	var curLines []string
	inCodeBlock := false

	flush := func() {
		body := strings.TrimSpace(strings.Join(curLines, "\n"))
		if body == "" {
			return
		}
		sections = append(sections, splitWindows(curHeading, body, docChunkTarget)...)
	}

	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			inCodeBlock = !inCodeBlock
		}
		if !inCodeBlock && isMarkdownHeading(t) {
			flush()
			curHeading = strings.TrimSpace(strings.TrimLeft(t, "#"))
			curLines = []string{line}
			continue
		}
		curLines = append(curLines, line)
	}
	flush()
	return sections
}

func isMarkdownHeading(line string) bool {
	if !strings.HasPrefix(line, "#") {
		return false
	}
	rest := strings.TrimLeft(line, "#")
	return len(rest) > 0 && (rest[0] == ' ' || rest[0] == '\t')
}

func splitWindows(heading, text string, maxRunes int) []docChunk {
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return []docChunk{{heading: heading, content: text}}
	}

	var out []docChunk
	start := 0
	for start < len(runes) {
		end := start + maxRunes
		if end >= len(runes) {
			part := strings.TrimSpace(string(runes[start:]))
			if part != "" {
				out = append(out, docChunk{heading: heading, content: part})
			}
			break
		}

		// Prefer breaking on a newline or space in the second half of the window.
		cut := end
		minCut := start + maxRunes/2
		for i := end; i > minCut; i-- {
			if runes[i-1] == '\n' {
				cut = i
				break
			}
			if runes[i-1] == ' ' && cut == end {
				cut = i
			}
		}

		part := strings.TrimSpace(string(runes[start:cut]))
		if part != "" {
			out = append(out, docChunk{heading: heading, content: part})
		}
		start = cut
		for start < len(runes) && (runes[start] == ' ' || runes[start] == '\n' || runes[start] == '\r') {
			start++
		}
	}
	return out
}
