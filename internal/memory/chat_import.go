package memory

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ericcao/kestrel/internal/db"
)

type chatTurn struct {
	role    string
	content string
}

// ImportCodingHistory parses coding assistant transcripts ("claude-code" JSONL,
// "codex" JSONL, or "chatgpt" JSON export), extracts substantive user/assistant
// facts, redacts secrets via RedactSecrets, and inserts pending memory_proposals
// capped at 50.
func ImportCodingHistory(
	ctx context.Context,
	store *db.Store,
	drawerKind, drawerKey, format string,
	raw []byte,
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

	normFormat := strings.ToLower(strings.TrimSpace(format))
	var turns []chatTurn
	var err error

	switch normFormat {
	case "claude-code", "codex":
		turns, err = parseJSONLChatHistory(raw)
	case "chatgpt":
		turns, err = parseChatGPTExport(raw)
	default:
		return nil, fmt.Errorf("memory: unsupported chat import format %q", format)
	}
	if err != nil {
		return nil, err
	}

	report := &ImportReport{}
	reason := "Imported from " + normFormat + " chat history"
	idx := 0

	for _, turn := range turns {
		if report.ProposalsCreated >= maxImportProposals {
			break
		}
		if ctx.Err() != nil {
			return report, ctx.Err()
		}

		if turn.role != "user" && turn.role != "assistant" {
			continue
		}
		text := strings.TrimSpace(turn.content)
		if !isSubstantiveChatFact(text) {
			continue
		}

		redacted, foundTypes := RedactSecrets(text)
		report.SecretsRedacted += len(foundTypes)

		idx++
		prop := &db.MemoryProposal{
			DrawerKind: drawerKind,
			DrawerKey:  drawerKey,
			TopicKey:   fmt.Sprintf("chat_%s_%d", strings.ReplaceAll(normFormat, "-", "_"), idx),
			Content:    redacted,
			Reason:     reason,
			Source:     normFormat,
			Status:     "pending",
		}
		if err := store.CreateMemoryProposal(ctx, prop); err != nil {
			return report, fmt.Errorf("memory: create proposal: %w", err)
		}
		report.ProposalsCreated++
	}

	return report, nil
}

func isSubstantiveChatFact(text string) bool {
	if len(text) < minImportBlockLen {
		return false
	}
	low := strings.ToLower(text)
	switch low {
	case "ok", "okay", "thanks", "thank you", "sounds good", "got it", "sure":
		return false
	}
	return true
}

func parseJSONLChatHistory(raw []byte) ([]chatTurn, error) {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var turns []chatTurn
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			return nil, fmt.Errorf("memory: parse jsonl line %d: %w", lineNum, err)
		}

		if turn, ok := extractTurnFromObject(obj); ok {
			turns = append(turns, turn)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("memory: scan jsonl: %w", err)
	}
	return turns, nil
}

func parseChatGPTExport(raw []byte) ([]chatTurn, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}

	var turns []chatTurn
	if trimmed[0] == '[' {
		var items []map[string]any
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("memory: parse chatgpt array: %w", err)
		}
		for _, item := range items {
			turns = append(turns, extractTurnsFromChatGPTItem(item)...)
		}
		return turns, nil
	}

	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, fmt.Errorf("memory: parse chatgpt object: %w", err)
	}
	turns = append(turns, extractTurnsFromChatGPTItem(obj)...)
	return turns, nil
}

func extractTurnsFromChatGPTItem(item map[string]any) []chatTurn {
	var turns []chatTurn

	if mapping, ok := item["mapping"].(map[string]any); ok {
		for _, nodeRaw := range mapping {
			node, ok := nodeRaw.(map[string]any)
			if !ok {
				continue
			}
			msg, ok := node["message"].(map[string]any)
			if !ok || msg == nil {
				continue
			}
			role := ""
			if author, ok := msg["author"].(map[string]any); ok {
				role, _ = author["role"].(string)
			}
			text := extractContentText(msg["content"])
			if role != "" && text != "" {
				turns = append(turns, chatTurn{role: strings.ToLower(role), content: text})
			}
		}
		return turns
	}

	if msgs, ok := item["messages"].([]any); ok {
		for _, mRaw := range msgs {
			if mObj, ok := mRaw.(map[string]any); ok {
				if turn, ok := extractTurnFromObject(mObj); ok {
					turns = append(turns, turn)
				}
			}
		}
		return turns
	}

	if turn, ok := extractTurnFromObject(item); ok {
		turns = append(turns, turn)
	}
	return turns
}

func extractTurnFromObject(obj map[string]any) (chatTurn, bool) {
	// Nested {"message": {"role": ..., "content": ...}} (Claude Code)
	if msg, ok := obj["message"].(map[string]any); ok {
		if turn, ok := extractTurnFromObject(msg); ok {
			return turn, true
		}
	}
	// Nested {"item": {"role": ..., "content": ...}} (Codex item wrapper)
	if item, ok := obj["item"].(map[string]any); ok {
		if turn, ok := extractTurnFromObject(item); ok {
			return turn, true
		}
	}

	role, _ := obj["role"].(string)
	if role == "" {
		if t, ok := obj["type"].(string); ok && (t == "user" || t == "assistant") {
			role = t
		}
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		return chatTurn{}, false
	}

	text := extractContentText(obj["content"])
	if text == "" {
		text, _ = obj["text"].(string)
	}
	if strings.TrimSpace(text) == "" {
		return chatTurn{}, false
	}
	return chatTurn{role: role, content: text}, true
}

func extractContentText(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, elem := range v {
			switch item := elem.(type) {
			case string:
				if strings.TrimSpace(item) != "" {
					parts = append(parts, item)
				}
			case map[string]any:
				if t, ok := item["text"].(string); ok && strings.TrimSpace(t) != "" {
					parts = append(parts, t)
				}
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if partsRaw, ok := v["parts"].([]any); ok {
			return extractContentText(partsRaw)
		}
		if t, ok := v["text"].(string); ok {
			return t
		}
	}
	return ""
}
