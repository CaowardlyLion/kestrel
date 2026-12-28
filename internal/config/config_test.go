package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("KESTREL_HOST", "")
	t.Setenv("KESTREL_PORT", "")
	t.Setenv("KESTREL_DATA_DIR", "")
	t.Setenv("KESTREL_NO_AUTH", "")
	t.Setenv("OLLAMA_URL", "")
	t.Setenv("KESTREL_EMBED_MODEL", "")
	t.Setenv("KESTREL_SANDBOX_IMAGE", "")
	t.Setenv("KESTREL_SANDBOX_TIMEOUT_SEC", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Host != DefaultHost {
		t.Errorf("Host = %q, want %q", cfg.Host, DefaultHost)
	}
	if cfg.Port != DefaultPort {
		t.Errorf("Port = %d, want %d", cfg.Port, DefaultPort)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	wantDir := filepath.Join(home, ".kestrel")
	if cfg.DataDir != wantDir {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, wantDir)
	}
	if cfg.OllamaURL != DefaultOllamaURL {
		t.Errorf("OllamaURL = %q, want %q", cfg.OllamaURL, DefaultOllamaURL)
	}
	if cfg.EmbedModel != DefaultEmbedModel {
		t.Errorf("EmbedModel = %q, want %q", cfg.EmbedModel, DefaultEmbedModel)
	}
	if cfg.SandboxImage != DefaultSandboxImage {
		t.Errorf("SandboxImage = %q, want %q", cfg.SandboxImage, DefaultSandboxImage)
	}
	if cfg.SandboxTimeoutSec != DefaultSandboxTimeoutSec {
		t.Errorf("SandboxTimeoutSec = %d, want %d", cfg.SandboxTimeoutSec, DefaultSandboxTimeoutSec)
	}
	if cfg.NoAuth {
		t.Errorf("NoAuth = true, want false")
	}
}

func TestLoadFromDotEnvAndOverrides(t *testing.T) {
	tmp := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })

	envContent := "KESTREL_HOST=0.0.0.0\nKESTREL_PORT=\"49999\"\nKESTREL_NO_AUTH=true\nANTHROPIC_API_KEY='sk-ant-test'\n"
	if err := os.WriteFile(filepath.Join(tmp, ".env"), []byte(envContent), 0o600); err != nil {
		t.Fatal(err)
	}

	// Ensure existing env var overrides .env
	t.Setenv("KESTREL_HOST", "10.0.0.1")
	// Clear others so loadDotEnv populates them, and register cleanup via t.Setenv
	for _, k := range []string{"KESTREL_PORT", "KESTREL_NO_AUTH", "ANTHROPIC_API_KEY"} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Host != "10.0.0.1" {
		t.Errorf("Host = %q, want 10.0.0.1", cfg.Host)
	}
	if cfg.Port != 49999 {
		t.Errorf("Port = %d, want 49999", cfg.Port)
	}
	if !cfg.NoAuth {
		t.Errorf("NoAuth = false, want true")
	}
	if cfg.AnthropicAPIKey != "sk-ant-test" {
		t.Errorf("AnthropicAPIKey = %q, want sk-ant-test", cfg.AnthropicAPIKey)
	}
}

func TestEnsureDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "kestrel-data")
	cfg := &Config{DataDir: dir}

	key1, err := cfg.EnsureDataDir()
	if err != nil {
		t.Fatalf("EnsureDataDir() error: %v", err)
	}
	if len(key1) != MasterKeySize {
		t.Fatalf("key1 len = %d, want %d", len(key1), MasterKeySize)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("dir perm = %o, want 0700", info.Mode().Perm())
	}

	keyInfo, err := os.Stat(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	if keyInfo.Mode().Perm() != 0o600 {
		t.Errorf("key perm = %o, want 0600", keyInfo.Mode().Perm())
	}

	// Second call must return the same key
	key2, err := cfg.EnsureDataDir()
	if err != nil {
		t.Fatalf("EnsureDataDir() second call error: %v", err)
	}
	if !bytes.Equal(key1, key2) {
		t.Fatal("second EnsureDataDir() returned different master key")
	}
}

func TestEncryptDecryptSecret(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, MasterKeySize)
	aad := "setting:openai_api_key"
	plaintext := "sk-super-secret-value"

	enc, err := EncryptSecret(key, aad, plaintext)
	if err != nil {
		t.Fatalf("EncryptSecret error: %v", err)
	}
	if enc == plaintext || enc == "" {
		t.Fatalf("unexpected encoded value: %q", enc)
	}

	dec, err := DecryptSecret(key, aad, enc)
	if err != nil {
		t.Fatalf("DecryptSecret error: %v", err)
	}
	if dec != plaintext {
		t.Errorf("decrypted = %q, want %q", dec, plaintext)
	}

	// Wrong AAD must fail
	if _, err := DecryptSecret(key, "setting:other", enc); err == nil {
		t.Error("expected error when decrypting with wrong AAD")
	}

	// Wrong key must fail
	wrongKey := bytes.Repeat([]byte{0x99}, MasterKeySize)
	if _, err := DecryptSecret(wrongKey, aad, enc); err == nil {
		t.Error("expected error when decrypting with wrong key")
	}
}
