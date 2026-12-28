package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ericcao/kestrel/internal/db"
	"golang.org/x/crypto/bcrypt"
)

const (
	settingOwnerPasswordHash = "owner_password_hash"
	settingSessionSigningKey = "session_signing_key"
	SessionCookieName        = "kestrel_session"
	SessionTTL               = 7 * 24 * time.Hour
	signingKeyBytes          = 32
)

var (
	ErrAlreadySetup   = errors.New("owner already initialized")
	ErrNotSetup       = errors.New("owner not initialized")
	ErrInvalidCreds   = errors.New("invalid password")
	ErrEmptyPassword  = errors.New("password must not be empty")
	publicExactRoutes = map[string]struct{}{
		"/api/health":       {},
		"/api/setup/status": {},
		"/api/setup/init":   {},
		"/api/auth/login":   {},
		"/api/mcp/call":     {},
	}
)

// Service manages single-owner local authentication and stateless HMAC session tokens.
type Service struct {
	store      *db.Store
	mu         sync.RWMutex
	signingKey []byte
}

// New creates a new auth Service backed by store.
func New(store *db.Store) *Service {
	return &Service{store: store}
}

// IsSetupComplete reports whether the owner password has been configured.
func (s *Service) IsSetupComplete() (bool, error) {
	st, err := s.store.GetSetting(context.Background(), settingOwnerPasswordHash)
	if errors.Is(err, db.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return st.Value != "", nil
}

// InitOwner sets the owner password (only allowed once), generates a signing key,
// and returns a fresh 7-day session token.
func (s *Service) InitOwner(password string) (string, error) {
	if strings.TrimSpace(password) == "" {
		return "", ErrEmptyPassword
	}
	done, err := s.IsSetupComplete()
	if err != nil {
		return "", err
	}
	if done {
		return "", ErrAlreadySetup
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}

	key := make([]byte, signingKeyBytes)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return "", fmt.Errorf("generate signing key: %w", err)
	}
	keyEnc := base64.RawURLEncoding.EncodeToString(key)

	ctx := context.Background()
	if err := s.store.SetSetting(ctx, settingSessionSigningKey, keyEnc, true); err != nil {
		return "", fmt.Errorf("store signing key: %w", err)
	}
	if err := s.store.SetSetting(ctx, settingOwnerPasswordHash, string(hash), false); err != nil {
		return "", fmt.Errorf("store password hash: %w", err)
	}

	s.mu.Lock()
	s.signingKey = key
	s.mu.Unlock()

	return s.issueToken(key, time.Now().UTC().Add(SessionTTL)), nil
}

// Login verifies the owner password and returns a fresh 7-day session token.
func (s *Service) Login(password string) (string, error) {
	ctx := context.Background()
	st, err := s.store.GetSetting(ctx, settingOwnerPasswordHash)
	if errors.Is(err, db.ErrNotFound) {
		return "", ErrNotSetup
	}
	if err != nil {
		return "", err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(st.Value), []byte(password)); err != nil {
		return "", ErrInvalidCreds
	}

	key, err := s.getSigningKey()
	if err != nil {
		return "", err
	}
	return s.issueToken(key, time.Now().UTC().Add(SessionTTL)), nil
}

// ValidateToken verifies the HMAC-SHA256 signature and expiration of a session token.
func (s *Service) ValidateToken(token string) bool {
	if token == "" {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return false
	}
	expBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	expUnix, err := strconv.ParseInt(string(expBytes), 10, 64)
	if err != nil {
		return false
	}
	if time.Now().UTC().Unix() >= expUnix {
		return false
	}

	key, err := s.getSigningKey()
	if err != nil || len(key) == 0 {
		return false
	}
	expectedSig := signPayload(key, parts[0])
	return hmac.Equal(sigBytes, expectedSig)
}

// Middleware returns an HTTP middleware that enforces authentication unless noAuth is true
// or the request path is one of the public routes.
func (s *Service) Middleware(noAuth bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if noAuth {
				next.ServeHTTP(w, r)
				return
			}
			if _, ok := publicExactRoutes[r.URL.Path]; ok {
				next.ServeHTTP(w, r)
				return
			}

			token := extractToken(r)
			if !s.ValidateToken(token) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (s *Service) getSigningKey() ([]byte, error) {
	s.mu.RLock()
	if len(s.signingKey) > 0 {
		k := make([]byte, len(s.signingKey))
		copy(k, s.signingKey)
		s.mu.RUnlock()
		return k, nil
	}
	s.mu.RUnlock()

	st, err := s.store.GetSetting(context.Background(), settingSessionSigningKey)
	if err != nil {
		return nil, err
	}
	key, err := base64.RawURLEncoding.DecodeString(st.Value)
	if err != nil {
		return nil, fmt.Errorf("decode signing key: %w", err)
	}

	s.mu.Lock()
	s.signingKey = key
	s.mu.Unlock()
	return key, nil
}

func (s *Service) issueToken(key []byte, expiresAt time.Time) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(expiresAt.Unix(), 10)))
	sig := base64.RawURLEncoding.EncodeToString(signPayload(key, payload))
	return payload + "." + sig
}

func signPayload(key []byte, payload string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(payload))
	return mac.Sum(nil)
}

func extractToken(r *http.Request) string {
	if authHeader := r.Header.Get("Authorization"); authHeader != "" {
		if strings.HasPrefix(authHeader, "Bearer ") {
			return strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		}
	}
	if c, err := r.Cookie(SessionCookieName); err == nil {
		return strings.TrimSpace(c.Value)
	}
	return ""
}
