package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestHelperProcess runs a tiny fake stdio JSON-RPC 2.0 MCP server when
// GO_WANT_HELPER_PROCESS=1 is set.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	defer os.Exit(0)

	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		if len(req.ID) == 0 {
			continue // notification
		}

		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "fake-mcp", "version": "0.1.0"},
			}
		case "tools/list":
			result = map[string]any{
				"tools": []map[string]any{
					{
						"name":        "echo",
						"description": "Echo input text",
						"inputSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"text": map[string]any{"type": "string"},
							},
						},
					},
					{
						"name":        "slow",
						"description": "Sleep for testing timeouts",
						"inputSchema": map[string]any{"type": "object"},
					},
					{
						"name":        "fail",
						"description": "Return isError=true",
						"inputSchema": map[string]any{"type": "object"},
					},
				},
			}
		case "tools/call":
			var p struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			switch p.Name {
			case "echo":
				text, _ := p.Arguments["text"].(string)
				result = map[string]any{
					"content": []map[string]any{{"type": "text", "text": "echo:" + text}},
				}
			case "slow":
				time.Sleep(300 * time.Millisecond)
				result = map[string]any{
					"content": []map[string]any{{"type": "text", "text": "done"}},
				}
			case "fail":
				result = map[string]any{
					"content": []map[string]any{{"type": "text", "text": "boom"}},
					"isError": true,
				}
			}
		}

		resp := map[string]any{
			"jsonrpc": "2.0",
			"id":      json.RawMessage(req.ID),
			"result":  result,
		}
		b, _ := json.Marshal(resp)
		fmt.Printf("%s\n", b)
	}
}

func helperConfig(name string) ServerConfig {
	return ServerConfig{
		Name:    name,
		Command: os.Args[0],
		Args:    []string{"-test.run=TestHelperProcess"},
		Env:     map[string]string{"GO_WANT_HELPER_PROCESS": "1"},
	}
}

func TestManagerConnectListCallAndClose(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(2 * time.Second)
	defer func() {
		if err := mgr.Close(); err != nil {
			t.Fatalf("close manager: %v", err)
		}
	}()

	tools, err := mgr.Connect(ctx, helperConfig("demo"))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if len(tools) != 3 {
		t.Fatalf("expected 3 tools, got %d", len(tools))
	}

	defs := mgr.ToolDefs()
	if len(defs) != 3 || defs[0].Name != "mcp__demo__echo" {
		t.Fatalf("unexpected tool defs: %+v", defs)
	}

	out, err := mgr.CallTool(ctx, "mcp__demo__echo", map[string]any{"text": "hello"})
	if err != nil {
		t.Fatalf("call echo: %v", err)
	}
	if out != "echo:hello" {
		t.Fatalf("expected echo:hello, got %q", out)
	}

	if _, err := mgr.CallTool(ctx, "mcp__demo__fail", nil); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected boom error, got %v", err)
	}

	if _, err := mgr.CallTool(ctx, "mcp__demo__missing", nil); err == nil {
		t.Fatal("expected error for unknown tool")
	}

	if err := mgr.Disconnect("demo"); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	if len(mgr.Tools()) != 0 {
		t.Fatalf("expected 0 tools after disconnect, got %d", len(mgr.Tools()))
	}
}

func TestManagerCallTimeout(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(50 * time.Millisecond)
	defer func() { _ = mgr.Close() }()

	if _, err := mgr.Connect(ctx, helperConfig("timeout")); err != nil {
		// Connect with 50ms might be tight on slow CI; if so, use a longer manager timeout
		// and pass a 50ms context deadline for the CallTool call instead.
		t.Fatalf("connect: %v", err)
	}
	if _, err := mgr.CallTool(ctx, "mcp__timeout__slow", nil); err == nil {
		t.Fatal("expected timeout error on slow tool")
	}
}
