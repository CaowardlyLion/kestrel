package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallAndUninstallClientConfig_PreservesKeysAndBacksUp(t *testing.T) {
	home := t.TempDir()
	claudePath := filepath.Join(home, ".claude.json")

	orig := `{
  "theme": "dark",
  "numStartups": 12,
  "mcpServers": {
    "other-server": {
      "command": "/usr/local/bin/other",
      "args": ["--stdio"]
    }
  }
}
`
	if err := os.WriteFile(claudePath, []byte(orig), 0o600); err != nil {
		t.Fatalf("WriteFile orig: %v", err)
	}

	gotPath, err := InstallClientConfig(home, "claude-code", "/usr/local/bin/kestrel", "kcap_test123", "http://127.0.0.1:18789")
	if err != nil {
		t.Fatalf("InstallClientConfig: %v", err)
	}
	if gotPath != claudePath {
		t.Fatalf("expected path %q, got %q", claudePath, gotPath)
	}

	// Verify .bak backup matches original bytes.
	bakBytes, err := os.ReadFile(claudePath + ".bak")
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(bakBytes) != orig {
		t.Fatalf("backup mismatch:\ngot:\n%s\nwant:\n%s", string(bakBytes), orig)
	}

	// Verify installed config preserves existing keys and other mcpServers.
	updatedBytes, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("read updated config: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(updatedBytes, &parsed); err != nil {
		t.Fatalf("unmarshal updated config: %v", err)
	}
	if parsed["theme"] != "dark" {
		t.Fatalf("expected preserved theme=dark, got %v", parsed["theme"])
	}
	servers := parsed["mcpServers"].(map[string]any)
	if _, ok := servers["other-server"]; !ok {
		t.Fatalf("expected other-server to be preserved")
	}
	kestrelCfg := servers["kestrel-memory"].(map[string]any)
	if kestrelCfg["command"] != "/usr/local/bin/kestrel" {
		t.Fatalf("unexpected command: %v", kestrelCfg["command"])
	}
	env := kestrelCfg["env"].(map[string]any)
	if env["KESTREL_SESSION_CAPABILITY"] != "kcap_test123" {
		t.Fatalf("unexpected capability env: %v", env["KESTREL_SESSION_CAPABILITY"])
	}

	// Uninstall should remove only kestrel-memory and preserve other-server + theme.
	uninstalledPath, err := UninstallClientConfig(home, "claude-code")
	if err != nil {
		t.Fatalf("UninstallClientConfig: %v", err)
	}
	if uninstalledPath != claudePath {
		t.Fatalf("expected path %q, got %q", claudePath, uninstalledPath)
	}

	afterBytes, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("read config after uninstall: %v", err)
	}
	var after map[string]any
	if err := json.Unmarshal(afterBytes, &after); err != nil {
		t.Fatalf("unmarshal after uninstall: %v", err)
	}
	if after["theme"] != "dark" {
		t.Fatalf("expected preserved theme=dark after uninstall")
	}
	afterServers := after["mcpServers"].(map[string]any)
	if _, ok := afterServers["kestrel-memory"]; ok {
		t.Fatalf("expected kestrel-memory to be removed")
	}
	if _, ok := afterServers["other-server"]; !ok {
		t.Fatalf("expected other-server to remain after uninstall")
	}
}

func TestInstallClientConfig_AllClientPathsAndErrors(t *testing.T) {
	home := t.TempDir()

	cases := []struct {
		client   string
		wantPath string
	}{
		{"claude-code", filepath.Join(home, ".claude.json")},
		{"cursor", filepath.Join(home, ".cursor", "mcp.json")},
		{"antigravity", filepath.Join(home, ".gemini", "config", "mcp_config.json")},
	}

	for _, tc := range cases {
		got, err := InstallClientConfig(home, tc.client, "/bin/kestrel", "kcap_abc", "")
		if err != nil {
			t.Fatalf("InstallClientConfig(%s): %v", tc.client, err)
		}
		if got != tc.wantPath {
			t.Fatalf("client %s: got %q, want %q", tc.client, got, tc.wantPath)
		}
		if _, err := os.Stat(tc.wantPath); err != nil {
			t.Fatalf("expected file %s to exist: %v", tc.wantPath, err)
		}
	}

	if _, err := InstallClientConfig(home, "unknown-client", "/bin/kestrel", "kcap_abc", ""); err == nil {
		t.Fatalf("expected error for unsupported client")
	}

	// Idempotent uninstall when file does not exist.
	otherHome := t.TempDir()
	p, err := UninstallClientConfig(otherHome, "cursor")
	if err != nil {
		t.Fatalf("UninstallClientConfig missing file: %v", err)
	}
	if p != filepath.Join(otherHome, ".cursor", "mcp.json") {
		t.Fatalf("unexpected path: %q", p)
	}
}
