package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	mcpProtocolVersion = "2024-11-05"
	mcpServerName      = "kestrel-memory"
	mcpServerVersion   = "1.0.0"
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// RunStdio runs a JSON-RPC 2.0 line-delimited stdio MCP server forwarding tool calls
// to <backendURL>/api/mcp/call with the X-Kestrel-Capability header.
func RunStdio(ctx context.Context, backendURL, capabilityToken, clientName string, r io.Reader, w io.Writer) error {
	backendURL = strings.TrimRight(strings.TrimSpace(backendURL), "/")
	client := &http.Client{Timeout: 30 * time.Second}

	var writeMu sync.Mutex
	writeResp := func(resp jsonRPCResponse) error {
		b, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, err = fmt.Fprintf(w, "%s\n", b)
		return err
	}

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var req jsonRPCRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = writeResp(jsonRPCResponse{
				JSONRPC: "2.0",
				Error:   &jsonRPCError{Code: -32700, Message: "parse error"},
			})
			continue
		}

		isNotification := len(req.ID) == 0 || string(req.ID) == "null"

		switch req.Method {
		case "initialize":
			if !isNotification {
				_ = writeResp(jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"protocolVersion": mcpProtocolVersion,
						"capabilities": map[string]any{
							"tools": map[string]any{},
						},
						"serverInfo": map[string]any{
							"name":    mcpServerName,
							"version": mcpServerVersion,
						},
					},
				})
			}

		case "notifications/initialized":
			// Notification; no response required.

		case "tools/list":
			if !isNotification {
				_ = writeResp(jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"tools": mcpToolSpecs(),
					},
				})
			}

		case "tools/call":
			var params struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(req.Params, &params); err != nil {
				if !isNotification {
					_ = writeResp(jsonRPCResponse{
						JSONRPC: "2.0",
						ID:      req.ID,
						Error:   &jsonRPCError{Code: -32602, Message: "invalid params"},
					})
				}
				continue
			}

			resultText, isErr, callErr := callBackendMCP(ctx, client, backendURL, capabilityToken, clientName, params.Name, params.Arguments)
			if callErr != nil {
				if !isNotification {
					_ = writeResp(jsonRPCResponse{
						JSONRPC: "2.0",
						ID:      req.ID,
						Result: map[string]any{
							"content": []map[string]any{
								{"type": "text", "text": callErr.Error()},
							},
							"isError": true,
						},
					})
				}
				continue
			}

			if !isNotification {
				_ = writeResp(jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"content": []map[string]any{
							{"type": "text", "text": resultText},
						},
						"isError": isErr,
					},
				})
			}

		default:
			if !isNotification {
				_ = writeResp(jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &jsonRPCError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
				})
			}
		}
	}

	return scanner.Err()
}

func callBackendMCP(
	ctx context.Context,
	client *http.Client,
	backendURL, capabilityToken, clientName, toolName string,
	args json.RawMessage,
) (string, bool, error) {
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	payload, err := json.Marshal(map[string]any{
		"tool": toolName,
		"args": json.RawMessage(args),
	})
	if err != nil {
		return "", true, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, backendURL+"/api/mcp/call", bytes.NewReader(payload))
	if err != nil {
		return "", true, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Kestrel-Capability", capabilityToken)
	if clientName != "" {
		httpReq.Header.Set("X-Kestrel-Client", clientName)
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		return "", true, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", true, err
	}
	if resp.StatusCode >= 400 {
		return string(body), true, nil
	}
	return string(body), false, nil
}

func mcpToolSpecs() []mcpToolSpec {
	return []mcpToolSpec{
		{
			Name:        "project_brief",
			Description: "Build the markdown project brief including pinned facts, approved memories, and latest handoff.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id":     map[string]any{"type": "string"},
					"is_local_model": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "pinned_facts",
			Description: "List global and project pinned facts.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope_kind": map[string]any{"type": "string", "enum": []string{"global", "project"}},
					"scope_key":  map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "latest_handoff",
			Description: "Get the most recent handoff for a project, task, or conversation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope_kind": map[string]any{"type": "string", "enum": []string{"project", "task", "conversation"}},
					"scope_id":   map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "memory_where",
			Description: "Find where a memory provenance marker appears in synced project files.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"memory_id"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": "string"},
					"memory_id":  map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "memory_recall",
			Description: "Search authorized memories using hybrid lexical and semantic recall.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query":          map[string]any{"type": "string"},
					"project_id":     map[string]any{"type": "string"},
					"task_id":        map[string]any{"type": "string"},
					"is_local_model": map[string]any{"type": "boolean"},
					"limit":          map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "memory_save",
			Description: "Save a memory (subject to secret redaction and learning triage).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"content"},
				"properties": map[string]any{
					"drawer_kind":  map[string]any{"type": "string"},
					"drawer_key":   map[string]any{"type": "string"},
					"topic_key":    map[string]any{"type": "string"},
					"layer":        map[string]any{"type": "string"},
					"content":      map[string]any{"type": "string"},
					"importance":   map[string]any{"type": "integer"},
					"force_direct": map[string]any{"type": "boolean"},
					"reason":       map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "memory_supersede",
			Description: "Replace an existing memory with updated content and an incremented version.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"memory_id", "new_content"},
				"properties": map[string]any{
					"memory_id":   map[string]any{"type": "string"},
					"new_content": map[string]any{"type": "string"},
					"reason":      map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "memory_propose",
			Description: "Propose a memory update for owner review.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"content"},
				"properties": map[string]any{
					"drawer_kind": map[string]any{"type": "string"},
					"drawer_key":  map[string]any{"type": "string"},
					"topic_key":   map[string]any{"type": "string"},
					"content":     map[string]any{"type": "string"},
					"reason":      map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "memory_handoff",
			Description: "Write a structured handoff entry for a project, task, or conversation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope_kind": map[string]any{"type": "string"},
					"scope_id":   map[string]any{"type": "string"},
					"done":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"left":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"next":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"blockers":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"files":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"questions":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
	}
}
