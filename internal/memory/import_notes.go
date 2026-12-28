package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/ericcao/kestrel/internal/db"
)

const (
	minImportBlockLen  = 20
	maxImportProposals = 50
)

// ImportReport summarizes the result of importing Markdown notes into memory proposals.
type ImportReport struct {
	ProposalsCreated int `json:"proposals_created"`
	SecretsRedacted  int `json:"secrets_redacted"`
}

type noteChunk struct {
	topicKey string
	content  string
}

// ImportTextToProposals splits rawText (Markdown headings/paragraphs) into candidate notes,
// filters trivial lines (< 20 chars), caps at 50 proposals, redacts secrets with RedactSecrets,
// and saves pending db.MemoryProposal rows without writing directly to memories.
func ImportTextToProposals(
	ctx context.Context,
	store *db.Store,
	drawerKind, drawerKey, sourceLabel, rawText string,
) (*ImportReport, error) {
	if store == nil {
		return nil, errors.New("memory: store is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	drawerKind = strings.TrimSpace(drawerKind)
	if drawerKind == "" {
		drawerKind = "project"
	}
	switch drawerKind {
	case "owner", "project", "experience", "task", "people":
	default:
		return nil, fmt.Errorf("memory: invalid drawer_kind %q", drawerKind)
	}

	source := strings.TrimSpace(sourceLabel)
	if source == "" {
		source = "import"
	}
	reason := "Imported from " + source

	chunks := splitMarkdownNotes(rawText)
	report := &ImportReport{}

	for _, ch := range chunks {
		if report.ProposalsCreated >= maxImportProposals {
			break
		}
		if ctx.Err() != nil {
			return report, ctx.Err()
		}

		redacted, foundTypes := RedactSecrets(ch.content)
		report.SecretsRedacted += len(foundTypes)

		prop := &db.MemoryProposal{
			DrawerKind: drawerKind,
			DrawerKey:  drawerKey,
			TopicKey:   ch.topicKey,
			Content:    redacted,
			Reason:     reason,
			Source:     source,
			Status:     "pending",
		}
		if err := store.CreateMemoryProposal(ctx, prop); err != nil {
			return report, fmt.Errorf("memory: create proposal: %w", err)
		}
		report.ProposalsCreated++
	}

	return report, nil
}

func splitMarkdownNotes(rawText string) []noteChunk {
	normalized := strings.ReplaceAll(rawText, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	var chunks []noteChunk
	currentTopic := "imported_note"
	var paraLines []string

	flush := func() {
		if len(paraLines) == 0 {
			return
		}
		text := strings.TrimSpace(strings.Join(paraLines, "\n"))
		paraLines = nil
		if len(text) < minImportBlockLen || isMarkdownRule(text) {
			return
		}
		chunks = append(chunks, noteChunk{
			topicKey: currentTopic,
			content:  text,
		})
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}
		if heading, ok := parseMarkdownHeading(trimmed); ok {
			flush()
			if slug := slugifyTopic(heading); slug != "" {
				currentTopic = slug
			}
			continue
		}
		paraLines = append(paraLines, trimmed)
	}
	flush()

	return chunks
}

func parseMarkdownHeading(line string) (string, bool) {
	if !strings.HasPrefix(line, "#") {
		return "", false
	}
	i := 0
	for i < len(line) && line[i] == '#' {
		i++
	}
	if i == 0 || i > 6 || i >= len(line) || line[i] != ' ' {
		return "", false
	}
	return strings.TrimSpace(line[i:]), true
}

func isMarkdownRule(s string) bool {
	if len(s) < 3 {
		return false
	}
	ch := s[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != ch && s[i] != ' ' {
			return false
		}
	}
	return true
}

func slugifyTopic(heading string) string {
	var b strings.Builder
	lastUnderscore := false
	for _, r := range strings.ToLower(heading) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastUnderscore = false
		case !lastUnderscore && b.Len() > 0:
			b.WriteByte('_')
			lastUnderscore = true
		}
		if b.Len() >= 64 {
			break
		}
	}
	return strings.Trim(b.String(), "_")
}
