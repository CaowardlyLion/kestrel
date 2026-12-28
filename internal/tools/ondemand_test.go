package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/llm"
)

func sampleToolDefs() []llm.ToolDef {
	return []llm.ToolDef{
		{
			Name:        "memory_recall",
			Description: "Recall relevant memories.",
			Parameters:  map[string]any{"type": "object"},
		},
		{
			Name:        "memory_save",
			Description: "Save a memory.",
			Parameters:  map[string]any{"type": "object"},
		},
		{
			Name:        ToolLoadName,
			Description: "Load full definitions for on-demand tools.",
			Parameters:  map[string]any{"type": "object"},
		},
		{
			Name:        "shell_exec",
			Description: "Execute a command\nin the sandbox.",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}}},
		},
		{
			Name:        "file_read",
			Description: "Read a file from the workspace.",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}},
		},
	}
}

func TestBuildOnDemandTools(t *testing.T) {
	all := sampleToolDefs()
	loaded := map[string]bool{}

	defs, indexPrompt := BuildOnDemandTools(all, loaded)
	if len(defs) != 3 {
		t.Fatalf("expected 3 full defs (memory_* and tool_load), got %d", len(defs))
	}
	for _, d := range defs {
		if !strings.HasPrefix(d.Name, "memory_") && d.Name != ToolLoadName {
			t.Fatalf("unexpected tool in initial full defs: %q", d.Name)
		}
	}

	if !strings.Contains(indexPrompt, "- shell_exec: Execute a command in the sandbox.") {
		t.Fatalf("expected 1-line shell_exec summary in indexPrompt, got:\n%s", indexPrompt)
	}
	if !strings.Contains(indexPrompt, "- file_read: Read a file from the workspace.") {
		t.Fatalf("expected file_read summary in indexPrompt, got:\n%s", indexPrompt)
	}
	if strings.Contains(indexPrompt, "- memory_recall:") || strings.Contains(indexPrompt, "- "+ToolLoadName+":") {
		t.Fatalf("did not expect memory_* or tool_load in indexPrompt, got:\n%s", indexPrompt)
	}

	// Mark file_read as loaded.
	loaded["file_read"] = true
	defs, indexPrompt = BuildOnDemandTools(all, loaded)
	if len(defs) != 4 {
		t.Fatalf("expected 4 full defs after loading file_read, got %d", len(defs))
	}
	if strings.Contains(indexPrompt, "file_read") {
		t.Fatalf("did not expect loaded tool file_read in indexPrompt, got:\n%s", indexPrompt)
	}
	if !strings.Contains(indexPrompt, "- shell_exec:") {
		t.Fatalf("expected unloaded tool shell_exec in indexPrompt, got:\n%s", indexPrompt)
	}

	// Mark shell_exec as loaded too -> indexPrompt should be empty.
	loaded["shell_exec"] = true
	defs, indexPrompt = BuildOnDemandTools(all, loaded)
	if len(defs) != len(all) {
		t.Fatalf("expected all %d defs, got %d", len(all), len(defs))
	}
	if indexPrompt != "" {
		t.Fatalf("expected empty indexPrompt when all tools loaded, got:\n%s", indexPrompt)
	}
}

func TestHandleToolLoad(t *testing.T) {
	all := sampleToolDefs()
	loaded := map[string]bool{}

	// Load single tool by "name".
	out, err := HandleToolLoad(all, loaded, json.RawMessage(`{"name":"shell_exec"}`))
	if err != nil {
		t.Fatalf("HandleToolLoad single: %v", err)
	}
	if !loaded["shell_exec"] {
		t.Fatal("expected shell_exec to be marked loaded")
	}
	var got []llm.ToolDef
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if len(got) != 1 || got[0].Name != "shell_exec" {
		t.Fatalf("unexpected loaded defs: %+v", got)
	}

	// Load multiple tools by "names".
	out, err = HandleToolLoad(all, loaded, json.RawMessage(`{"names":["file_read","memory_save"]}`))
	if err != nil {
		t.Fatalf("HandleToolLoad multiple: %v", err)
	}
	if !loaded["file_read"] || !loaded["memory_save"] {
		t.Fatal("expected file_read and memory_save to be marked loaded")
	}
	got = nil
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal multiple output: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 defs, got %d", len(got))
	}

	// Empty args should fail.
	if _, err := HandleToolLoad(all, loaded, json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected error for empty tool_load args")
	}

	// Unknown tool should fail.
	if _, err := HandleToolLoad(all, loaded, json.RawMessage(`{"name":"does_not_exist"}`)); err == nil {
		t.Fatal("expected error for unknown tool")
	}
}
