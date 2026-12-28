# Kestrel

A personal, local-first multi-agent worker OS built from scratch in **Go** (single binary, pure-Go SQLite) and **React 19 + TypeScript + Tailwind CSS v4**.

## Features
- **Multi-Agent Workers**: Configure specialized agents with roles, personalities, skills (`guide_read`), tool grants (`allow` / `ask` / `deny`), and any model backend (**Ollama / OpenAI-compatible**, **Anthropic**, **OpenAI**, **Gemini**, or **CLI subscriptions** wrapping `claude`, `codex`, `agy`).
- **Interactive SSE Chat & Durable Task Board**: Stream conversations live or run background Kanban/cron tasks with lease-based crash recovery, step replay (`task_run_steps`), approval pausing/resuming, and automatic structured handoffs.
- **Shared Hybrid Local Memory**: Drawer-isolated (`owner`, `project`, `experience`, `task`, `people`) versioned memory with BM25 + local `qwen3-embedding:0.6b` (with automatic `hash-v2` fallback), temporal superseding, learning triage proposals, secret redaction, and local-only privacy locks.
- **Built-in Coding-Tool MCP Bridge (`kestrel mcp`)**: Stdio JSON-RPC 2.0 MCP server with project-scoped `KESTREL_SESSION_CAPABILITY` tokens and atomic `AGENTS.md` / `CLAUDE.md` / `GEMINI.md` / `.kestrel/brief.md` file sync.
- **Fail-Closed Docker Sandbox**: Isolated shell execution in ephemeral containers (`--network=none`, `--read-only`, CPU/RAM/PID limits, zero host fallback).

## Quick Start

```bash
# Build frontend + single Go binary (embeds web/dist)
make build

# Run health diagnostics
./bin/kestrel doctor

# Start local server (http://127.0.0.1:41522)
./bin/kestrel serve
```

### Development Mode
```bash
# Terminal 1: Go backend (no-auth loopback dev mode)
KESTREL_NO_AUTH=1 go run ./cmd/kestrel serve

# Terminal 2: Vite frontend with /api proxy
cd web && npm install && npm run dev
```

### Coding Tool MCP Configuration
Mint a project capability token in **Projects & MCP**, then add to Claude Code / Cursor / Antigravity:
```json
{
  "mcpServers": {
    "kestrel-memory": {
      "command": "/path/to/kestrel",
      "args": ["mcp", "--client", "claude-code"],
      "env": {
        "KESTREL_SESSION_CAPABILITY": "kcap_..."
      }
    }
  }
}
```
