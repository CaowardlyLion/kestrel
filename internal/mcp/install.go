package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	kestrelMCPServerKey = "kestrel-memory"
	defaultBackendURL   = "http://127.0.0.1:18789"
	codexSectionPrefix  = "mcp_servers." + kestrelMCPServerKey
)

// InstallClientConfig registers or updates the "kestrel-memory" MCP server entry
// for the given client ("claude-code", "cursor", "antigravity", "codex", "copilot",
// or "gemini") under homeDir.
// It preserves all existing keys/sections and other MCP server entries, creates a .bak
// backup before overwriting an existing file, and writes atomically.
func InstallClientConfig(homeDir, client, binaryPath, capToken, backendURL string) (string, error) {
	configPath, err := clientConfigPath(homeDir, client)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(binaryPath) == "" {
		return "", errors.New("mcp: binaryPath is required")
	}
	if strings.TrimSpace(capToken) == "" {
		return "", errors.New("mcp: capToken is required")
	}
	if strings.TrimSpace(backendURL) == "" {
		backendURL = defaultBackendURL
	}

	if client == "codex" {
		return installCodexTOMLConfig(configPath, binaryPath, capToken, backendURL)
	}

	root, origBytes, existed, mode, err := readConfigJSON(configPath)
	if err != nil {
		return "", err
	}

	servers, err := getOrInitMCPServers(root)
	if err != nil {
		return "", err
	}

	servers[kestrelMCPServerKey] = map[string]any{
		"command": binaryPath,
		"args":    []string{"mcp", "--client", client, "--url", backendURL},
		"env": map[string]string{
			"KESTREL_SESSION_CAPABILITY": capToken,
		},
	}
	root["mcpServers"] = servers

	if err := writeConfigAtomically(configPath, root, origBytes, existed, mode); err != nil {
		return "", err
	}
	return configPath, nil
}

// UninstallClientConfig removes the "kestrel-memory" entry from the client's MCP
// configuration under homeDir, preserving all other keys and mcpServers entries.
func UninstallClientConfig(homeDir, client string) (string, error) {
	configPath, err := clientConfigPath(homeDir, client)
	if err != nil {
		return "", err
	}
	if client == "codex" {
		return uninstallCodexTOMLConfig(configPath)
	}

	root, origBytes, existed, mode, err := readConfigJSON(configPath)
	if err != nil {
		return "", err
	}
	if !existed {
		return configPath, nil
	}

	rawServers, ok := root["mcpServers"]
	if !ok || rawServers == nil {
		return configPath, nil
	}
	servers, ok := rawServers.(map[string]any)
	if !ok {
		return "", fmt.Errorf("mcp: %s has non-object mcpServers", configPath)
	}
	if _, present := servers[kestrelMCPServerKey]; !present {
		return configPath, nil
	}

	delete(servers, kestrelMCPServerKey)
	root["mcpServers"] = servers

	if err := writeConfigAtomically(configPath, root, origBytes, existed, mode); err != nil {
		return "", err
	}
	return configPath, nil
}

func clientConfigPath(homeDir, client string) (string, error) {
	if strings.TrimSpace(homeDir) == "" {
		return "", errors.New("mcp: homeDir is required")
	}
	switch client {
	case "claude-code":
		return filepath.Join(homeDir, ".claude.json"), nil
	case "cursor":
		return filepath.Join(homeDir, ".cursor", "mcp.json"), nil
	case "antigravity":
		return filepath.Join(homeDir, ".gemini", "config", "mcp_config.json"), nil
	case "codex":
		return filepath.Join(homeDir, ".codex", "config.toml"), nil
	case "copilot":
		return filepath.Join(homeDir, ".copilot", "mcp-config.json"), nil
	case "gemini":
		return filepath.Join(homeDir, ".gemini", "settings.json"), nil
	default:
		return "", fmt.Errorf("mcp: unsupported client %q", client)
	}
}

func readConfigJSON(path string) (map[string]any, []byte, bool, os.FileMode, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{}, nil, false, 0o600, nil
		}
		return nil, nil, false, 0, fmt.Errorf("mcp: stat %s: %w", path, err)
	}

	origBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, false, 0, fmt.Errorf("mcp: read %s: %w", path, err)
	}

	root := map[string]any{}
	if len(bytes.TrimSpace(origBytes)) > 0 {
		if err := json.Unmarshal(origBytes, &root); err != nil {
			return nil, nil, false, 0, fmt.Errorf("mcp: parse %s: %w", path, err)
		}
	}
	return root, origBytes, true, info.Mode().Perm(), nil
}

func getOrInitMCPServers(root map[string]any) (map[string]any, error) {
	raw, ok := root["mcpServers"]
	if !ok || raw == nil {
		return map[string]any{}, nil
	}
	servers, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("mcp: existing mcpServers field is not a JSON object")
	}
	return servers, nil
}

func writeConfigAtomically(path string, root map[string]any, origBytes []byte, existed bool, mode os.FileMode) error {
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return fmt.Errorf("mcp: marshal config: %w", err)
	}
	encoded = append(encoded, '\n')
	return writeBytesAtomically(path, encoded, origBytes, existed, mode)
}

func writeBytesAtomically(path string, encoded, origBytes []byte, existed bool, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mcp: create config dir %s: %w", dir, err)
	}

	if existed {
		bakPath := path + ".bak"
		if err := os.WriteFile(bakPath, origBytes, mode); err != nil {
			return fmt.Errorf("mcp: write backup %s: %w", bakPath, err)
		}
	}

	tmp, err := os.CreateTemp(dir, ".kestrel-mcp-*.tmp")
	if err != nil {
		return fmt.Errorf("mcp: create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("mcp: chmod temp file: %w", err)
	}
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("mcp: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("mcp: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("mcp: close temp file: %w", err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("mcp: rename config to %s: %w", path, err)
	}
	cleanup = false
	return nil
}

func installCodexTOMLConfig(configPath, binaryPath, capToken, backendURL string) (string, error) {
	origBytes, existed, mode, err := readConfigBytes(configPath)
	if err != nil {
		return "", err
	}

	cleaned, _ := removeTOMLSection(string(origBytes), codexSectionPrefix)
	cleaned = strings.TrimRight(cleaned, "\r\n")

	block := renderCodexTOMLBlock(binaryPath, capToken, backendURL)
	var updated string
	if cleaned == "" {
		updated = block
	} else {
		updated = cleaned + "\n\n" + block
	}

	if err := writeBytesAtomically(configPath, []byte(updated), origBytes, existed, mode); err != nil {
		return "", err
	}
	return configPath, nil
}

func uninstallCodexTOMLConfig(configPath string) (string, error) {
	origBytes, existed, mode, err := readConfigBytes(configPath)
	if err != nil {
		return "", err
	}
	if !existed {
		return configPath, nil
	}

	cleaned, removed := removeTOMLSection(string(origBytes), codexSectionPrefix)
	if !removed {
		return configPath, nil
	}

	if err := writeBytesAtomically(configPath, []byte(cleaned), origBytes, existed, mode); err != nil {
		return "", err
	}
	return configPath, nil
}

func readConfigBytes(path string) ([]byte, bool, os.FileMode, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, 0o600, nil
		}
		return nil, false, 0, fmt.Errorf("mcp: stat %s: %w", path, err)
	}
	origBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, false, 0, fmt.Errorf("mcp: read %s: %w", path, err)
	}
	return origBytes, true, info.Mode().Perm(), nil
}

func renderCodexTOMLBlock(binaryPath, capToken, backendURL string) string {
	return fmt.Sprintf(
		"[%s]\ncommand = %s\nargs = [\"mcp\", \"--client\", \"codex\", \"--url\", %s]\nenv = { KESTREL_SESSION_CAPABILITY = %s }\n",
		codexSectionPrefix,
		strconv.Quote(binaryPath),
		strconv.Quote(backendURL),
		strconv.Quote(capToken),
	)
}

func removeTOMLSection(content, sectionPrefix string) (string, bool) {
	if content == "" {
		return "", false
	}
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	var kept []string
	inTarget := false
	removed := false

	for _, line := range lines {
		if name, ok := tomlTableHeaderName(line); ok {
			unquoted := strings.ReplaceAll(name, "\"", "")
			if unquoted == sectionPrefix || strings.HasPrefix(unquoted, sectionPrefix+".") {
				inTarget = true
				removed = true
				continue
			}
			inTarget = false
		}
		if inTarget {
			continue
		}
		kept = append(kept, line)
	}

	if !removed {
		return content, false
	}

	// Collapse trailing blank lines and ensure single trailing newline if non-empty.
	out := strings.TrimRight(strings.Join(kept, "\n"), "\n")
	if out == "" {
		return "", true
	}
	return out + "\n", true
}

func tomlTableHeaderName(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "[") {
		return "", false
	}
	isArrayTable := strings.HasPrefix(trimmed, "[[")
	openLen := 1
	closeToken := "]"
	if isArrayTable {
		openLen = 2
		closeToken = "]]"
	}
	endIdx := strings.Index(trimmed[openLen:], closeToken)
	if endIdx < 0 {
		return "", false
	}
	name := strings.TrimSpace(trimmed[openLen : openLen+endIdx])
	rest := strings.TrimSpace(trimmed[openLen+endIdx+len(closeToken):])
	if rest != "" && !strings.HasPrefix(rest, "#") {
		return "", false
	}
	return name, name != ""
}
