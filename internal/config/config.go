package config

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultHost              = "127.0.0.1"
	DefaultPort              = 41522
	DefaultDataDir           = "~/.kestrel"
	DefaultOllamaURL         = "http://127.0.0.1:11434"
	DefaultEmbedModel        = "qwen3-embedding:0.6b"
	DefaultSandboxImage      = "alpine:3.20"
	DefaultSandboxTimeoutSec = 30
	MasterKeySize            = 32
	masterKeyFile            = "master.key"
)

// Config holds runtime configuration for Kestrel.
type Config struct {
	Host              string
	Port              int
	DataDir           string
	NoAuth            bool
	OllamaURL         string
	EmbedModel        string
	OMLXURL           string
	OMLXAPIKey        string
	AnthropicAPIKey   string
	OpenAIAPIKey      string
	GeminiAPIKey      string
	SandboxImage      string
	SandboxTimeoutSec int
}

// Load reads configuration from environment variables, optionally loading a .env
// file from the current working directory first (without overriding existing env vars).
func Load() (*Config, error) {
	if err := loadDotEnv(".env"); err != nil {
		return nil, err
	}

	cfg := &Config{
		Host:              envOrDefault("KESTREL_HOST", DefaultHost),
		Port:              DefaultPort,
		DataDir:           envOrDefault("KESTREL_DATA_DIR", DefaultDataDir),
		OllamaURL:         envOrDefault("OLLAMA_URL", DefaultOllamaURL),
		EmbedModel:        envOrDefault("KESTREL_EMBED_MODEL", DefaultEmbedModel),
		OMLXURL:           strings.TrimSpace(os.Getenv("KESTREL_OMLX_URL")),
		OMLXAPIKey:        strings.TrimSpace(os.Getenv("KESTREL_OMLX_API_KEY")),
		AnthropicAPIKey:   os.Getenv("ANTHROPIC_API_KEY"),
		OpenAIAPIKey:      os.Getenv("OPENAI_API_KEY"),
		GeminiAPIKey:      os.Getenv("GEMINI_API_KEY"),
		SandboxImage:      envOrDefault("KESTREL_SANDBOX_IMAGE", DefaultSandboxImage),
		SandboxTimeoutSec: DefaultSandboxTimeoutSec,
	}

	if v := strings.TrimSpace(os.Getenv("KESTREL_PORT")); v != "" {
		port, err := strconv.Atoi(v)
		if err != nil || port <= 0 || port > 65535 {
			return nil, fmt.Errorf("invalid KESTREL_PORT %q", v)
		}
		cfg.Port = port
	}

	if v := strings.TrimSpace(os.Getenv("KESTREL_NO_AUTH")); v != "" {
		b, err := parseBool(v)
		if err != nil {
			return nil, fmt.Errorf("invalid KESTREL_NO_AUTH %q: %w", v, err)
		}
		cfg.NoAuth = b
	}

	if v := strings.TrimSpace(os.Getenv("KESTREL_SANDBOX_TIMEOUT_SEC")); v != "" {
		sec, err := strconv.Atoi(v)
		if err != nil || sec <= 0 {
			return nil, fmt.Errorf("invalid KESTREL_SANDBOX_TIMEOUT_SEC %q", v)
		}
		cfg.SandboxTimeoutSec = sec
	}

	expanded, err := expandHome(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("expand data dir: %w", err)
	}
	cfg.DataDir = expanded

	return cfg, nil
}

// EnsureDataDir creates DataDir with 0700 permissions and loads or generates
// a 32-byte random master key at <DataDir>/master.key (0600).
func (c *Config) EnsureDataDir() ([]byte, error) {
	if c.DataDir == "" {
		return nil, errors.New("data dir is empty")
	}
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	keyPath := filepath.Join(c.DataDir, masterKeyFile)
	data, err := os.ReadFile(keyPath)
	if err == nil {
		if len(data) != MasterKeySize {
			return nil, fmt.Errorf("invalid master key length in %s: got %d, want %d", keyPath, len(data), MasterKeySize)
		}
		return data, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read master key: %w", err)
	}

	key := make([]byte, MasterKeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}
	if err := os.WriteFile(keyPath, key, 0o600); err != nil {
		return nil, fmt.Errorf("write master key: %w", err)
	}
	return key, nil
}

// EncryptSecret encrypts plaintext with AES-256-GCM bound to aad and returns base64.
func EncryptSecret(masterKey []byte, aad, plaintext string) (string, error) {
	if len(masterKey) != MasterKeySize {
		return "", fmt.Errorf("invalid master key length: got %d, want %d", len(masterKey), MasterKeySize)
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return "", fmt.Errorf("new aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("new gcm: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}

	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), []byte(aad))
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptSecret decodes base64 and decrypts AES-256-GCM ciphertext bound to aad.
func DecryptSecret(masterKey []byte, aad, encoded string) (string, error) {
	if len(masterKey) != MasterKeySize {
		return "", fmt.Errorf("invalid master key length: got %d, want %d", len(masterKey), MasterKeySize)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode base64: %w", err)
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return "", fmt.Errorf("new aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("new gcm: %w", err)
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("ciphertext too short")
	}

	nonce, ct := raw[:nonceSize], raw[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ct, []byte(aad))
	if err != nil {
		return "", fmt.Errorf("decrypt secret: %w", err)
	}
	return string(plaintext), nil
}

func envOrDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func parseBool(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "t", "true", "y", "yes", "on":
		return true, nil
	case "0", "f", "false", "n", "no", "off":
		return false, nil
	default:
		return strconv.ParseBool(v)
	}
}

func expandHome(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if path == "~" {
			return home, nil
		}
		return filepath.Join(home, path[2:]), nil
	}
	return path, nil
}

func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	return scanner.Err()
}
