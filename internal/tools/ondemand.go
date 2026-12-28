package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ericcao/kestrel/internal/llm"
)

// ToolLoadName is the meta-tool name used to load full tool definitions on demand.
const ToolLoadName = "tool_load"

// BuildOnDemandTools partitions tools into full definitions (for memory_* tools,
// tool_load, and any tool marked true in loaded) and a compact 1-line index prompt
// for all remaining tools.
func BuildOnDemandTools(all []llm.ToolDef, loaded map[string]bool) (defs []llm.ToolDef, indexPrompt string) {
	defs = make([]llm.ToolDef, 0, len(all))
	var indexLines []string

	for _, t := range all {
		if strings.HasPrefix(t.Name, "memory_") || t.Name == ToolLoadName || loaded[t.Name] {
			defs = append(defs, t)
			continue
		}
		desc := oneLineDesc(t.Description)
		if desc != "" {
			indexLines = append(indexLines, fmt.Sprintf("- %s: %s", t.Name, desc))
		} else {
			indexLines = append(indexLines, fmt.Sprintf("- %s:", t.Name))
		}
	}

	if len(indexLines) > 0 {
		var b strings.Builder
		b.WriteString("## On-Demand Tools\n")
		b.WriteString(fmt.Sprintf("Call `%s` with `{\"name\": \"<tool>\"}` or `{\"names\": [...]}` to load full tool schemas before calling them:\n", ToolLoadName))
		for _, line := range indexLines {
			b.WriteString(line)
			b.WriteString("\n")
		}
		indexPrompt = b.String()
	}

	return defs, indexPrompt
}

type toolLoadArgs struct {
	Name  string   `json:"name"`
	Names []string `json:"names"`
}

// HandleToolLoad parses {"name": "..."} or {"names": [...]}, marks valid tools
// in loaded, and returns their full JSON definitions.
func HandleToolLoad(all []llm.ToolDef, loaded map[string]bool, rawArgs json.RawMessage) (string, error) {
	var args toolLoadArgs
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "", fmt.Errorf("parse %s arguments: %w", ToolLoadName, err)
		}
	}

	requested := make([]string, 0, 1+len(args.Names))
	seen := make(map[string]bool)
	addName := func(n string) {
		n = strings.TrimSpace(n)
		if n == "" || seen[n] {
			return
		}
		seen[n] = true
		requested = append(requested, n)
	}
	addName(args.Name)
	for _, n := range args.Names {
		addName(n)
	}

	if len(requested) == 0 {
		return "", errors.New("tool_load requires name or names")
	}

	byName := make(map[string]llm.ToolDef, len(all))
	for _, t := range all {
		byName[t.Name] = t
	}

	var found []llm.ToolDef
	var notFound []string
	for _, name := range requested {
		def, ok := byName[name]
		if !ok {
			notFound = append(notFound, name)
			continue
		}
		if loaded != nil {
			loaded[name] = true
		}
		found = append(found, def)
	}

	if len(found) == 0 {
		return "", fmt.Errorf("unknown tool(s): %s", strings.Join(notFound, ", "))
	}

	if len(notFound) > 0 {
		resp := struct {
			Tools   []llm.ToolDef `json:"tools"`
			Warning string        `json:"warning"`
		}{
			Tools:   found,
			Warning: fmt.Sprintf("unknown tool(s): %s", strings.Join(notFound, ", ")),
		}
		out, err := json.Marshal(resp)
		if err != nil {
			return "", fmt.Errorf("marshal tool definitions: %w", err)
		}
		return string(out), nil
	}

	out, err := json.Marshal(found)
	if err != nil {
		return "", fmt.Errorf("marshal tool definitions: %w", err)
	}
	return string(out), nil
}

func oneLineDesc(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}
