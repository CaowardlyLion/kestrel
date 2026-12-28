package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"github.com/ericcao/kestrel/internal/memory"
)

func newTestBridge(t *testing.T) (*db.Store, *memory.Engine, *Bridge, *db.Project) {
	t.Helper()
	store, err := db.Open(":memory:", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	memEng, err := memory.NewEngine(store, nil)
	if err != nil {
		t.Fatalf("memory.NewEngine: %v", err)
	}

	proj := &db.Project{
		Name:     "MCPProj",
		Slug:     "mcpproj",
		RootPath: t.TempDir(),
	}
	if err := store.CreateProject(context.Background(), proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	return store, memEng, NewBridge(store, memEng), proj
}

func TestBridge_MintVerifyAndCall(t *testing.T) {
	store, _, bridge, proj := newTestBridge(t)
	ctx := context.Background()

	rawToken, cap, err := bridge.MintCapability(ctx, proj.ID, "default", "claude-code", []string{"memory:read", "memory:write"}, time.Hour)
	if err != nil {
		t.Fatalf("MintCapability: %v", err)
	}
	if !strings.HasPrefix(rawToken, "kcap_") || len(rawToken) != 5+64 {
		t.Fatalf("unexpected token format: %q", rawToken)
	}
	if cap.TokenHash == rawToken {
		t.Fatalf("token hash must not equal raw token")
	}

	// Save a memory directly via MCP.
	saveRes, err := bridge.Call(ctx, rawToken, "memory_save", json.RawMessage(`{
		"topic_key":"arch",
		"content":"Kestrel uses SQLite WAL.",
		"force_direct":true
	}`))
	if err != nil {
		t.Fatalf("memory_save: %v", err)
	}
	sr, ok := saveRes.(*memory.SaveResult)
	if !ok || sr.Memory == nil {
		t.Fatalf("unexpected saveRes: %#v", saveRes)
	}

	// Recall it.
	recRes, err := bridge.Call(ctx, rawToken, "memory_recall", json.RawMessage(`{"query":"SQLite WAL"}`))
	if err != nil {
		t.Fatalf("memory_recall: %v", err)
	}
	recMap := recRes.(map[string]any)
	results := recMap["results"].([]memory.RecallResult)
	if len(results) == 0 {
		t.Fatalf("expected recall results")
	}

	// Write and read handoff.
	if _, err := bridge.Call(ctx, rawToken, "memory_handoff", json.RawMessage(`{"done":["built mcp bridge"]}`)); err != nil {
		t.Fatalf("memory_handoff: %v", err)
	}
	if _, err := bridge.Call(ctx, rawToken, "latest_handoff", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("latest_handoff: %v", err)
	}

	// Read-only capability cannot write.
	readToken, _, err := bridge.MintCapability(ctx, proj.ID, "default", "reader", []string{"memory:read"}, time.Hour)
	if err != nil {
		t.Fatalf("MintCapability read-only: %v", err)
	}
	if _, err := bridge.Call(ctx, readToken, "memory_save", json.RawMessage(`{"content":"blocked"}`)); err == nil {
		t.Fatalf("expected scope error for read-only token on memory_save")
	}

	// Revoked capability is rejected.
	if err := store.RevokeSessionCapability(ctx, cap.ID); err != nil {
		t.Fatalf("RevokeSessionCapability: %v", err)
	}
	if _, err := bridge.Call(ctx, rawToken, "project_brief", json.RawMessage(`{}`)); err == nil {
		t.Fatalf("expected error for revoked capability")
	}
}

func TestRunStdio(t *testing.T) {
	_, _, bridge, proj := newTestBridge(t)
	ctx := context.Background()

	rawToken, _, err := bridge.MintCapability(ctx, proj.ID, "default", "codex", []string{"memory:read", "memory:write"}, time.Hour)
	if err != nil {
		t.Fatalf("MintCapability: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/mcp/call" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		tok := r.Header.Get("X-Kestrel-Capability")
		var body struct {
			Tool string          `json:"tool"`
			Args json.RawMessage `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := bridge.Call(r.Context(), tok, body.Tool, body.Args)
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(res)
	}))
	defer srv.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"project_brief","arguments":{}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := RunStdio(ctx, srv.URL, rawToken, "codex", strings.NewReader(input), &out); err != nil {
		t.Fatalf("RunStdio: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses (notification produces none), got %d: %s", len(lines), out.String())
	}

	var initResp jsonRPCResponse
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatalf("unmarshal init: %v", err)
	}
	initMap := initResp.Result.(map[string]any)
	if initMap["protocolVersion"] != "2024-11-05" {
		t.Fatalf("unexpected protocolVersion: %v", initMap["protocolVersion"])
	}

	var listResp jsonRPCResponse
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	toolsList := listResp.Result.(map[string]any)["tools"].([]any)
	if len(toolsList) != 9 {
		t.Fatalf("expected 9 MCP tools, got %d", len(toolsList))
	}

	var callResp jsonRPCResponse
	if err := json.Unmarshal([]byte(lines[2]), &callResp); err != nil {
		t.Fatalf("unmarshal tools/call: %v", err)
	}
	callMap := callResp.Result.(map[string]any)
	if callMap["isError"] == true {
		t.Fatalf("expected tools/call to succeed, got error: %v", callMap)
	}
}
