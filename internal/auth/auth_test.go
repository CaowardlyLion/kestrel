package auth

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/ericcao/kestrel/internal/db"
)

func newTestAuthService(t *testing.T) *Service {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "kestrel.db")
	key := bytes.Repeat([]byte{0x3c}, 32)
	store, err := db.Open(dbPath, key)
	if err != nil {
		t.Fatalf("db.Open error: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return New(store)
}

func TestSetupLoginAndTokenValidation(t *testing.T) {
	svc := newTestAuthService(t)

	done, err := svc.IsSetupComplete()
	if err != nil || done {
		t.Fatalf("IsSetupComplete = (%v, %v), want (false, nil)", done, err)
	}

	if _, err := svc.Login("anything"); !errors.Is(err, ErrNotSetup) {
		t.Fatalf("Login before setup = %v, want ErrNotSetup", err)
	}

	tok, err := svc.InitOwner("hunter2-secret")
	if err != nil {
		t.Fatalf("InitOwner error: %v", err)
	}
	if !svc.ValidateToken(tok) {
		t.Fatal("InitOwner token failed ValidateToken")
	}

	done, err = svc.IsSetupComplete()
	if err != nil || !done {
		t.Fatalf("IsSetupComplete = (%v, %v), want (true, nil)", done, err)
	}

	// Second InitOwner must fail
	if _, err := svc.InitOwner("other"); !errors.Is(err, ErrAlreadySetup) {
		t.Fatalf("second InitOwner = %v, want ErrAlreadySetup", err)
	}

	// Wrong password
	if _, err := svc.Login("wrong"); !errors.Is(err, ErrInvalidCreds) {
		t.Fatalf("Login wrong password = %v, want ErrInvalidCreds", err)
	}

	// Correct password
	tok2, err := svc.Login("hunter2-secret")
	if err != nil {
		t.Fatalf("Login error: %v", err)
	}
	if !svc.ValidateToken(tok2) {
		t.Fatal("Login token failed ValidateToken")
	}

	// Tampered or expired tokens
	if svc.ValidateToken(tok2 + "x") {
		t.Fatal("tampered token validated")
	}
	key, err := svc.getSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	expired := svc.issueToken(key, time.Now().UTC().Add(-time.Minute))
	if svc.ValidateToken(expired) {
		t.Fatal("expired token validated")
	}
}

func TestMiddleware(t *testing.T) {
	svc := newTestAuthService(t)
	tok, err := svc.InitOwner("password123")
	if err != nil {
		t.Fatal(err)
	}

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// Public routes allowed without auth
	protected := svc.Middleware(false)(okHandler)
	for _, path := range []string{"/api/health", "/api/setup/status", "/api/setup/init", "/api/auth/login", "/api/mcp/call"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("public route %s status = %d, want 200", path, rec.Code)
		}
	}

	// Protected route without token -> 401
	req := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unauth /api/tasks status = %d, want 401", rec.Code)
	}

	// Protected route with Bearer token -> 200
	req = httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("bearer /api/tasks status = %d, want 200", rec.Code)
	}

	// Protected route with cookie -> 200
	req = httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: tok})
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("cookie /api/tasks status = %d, want 200", rec.Code)
	}

	// noAuth=true bypasses auth
	bypassed := svc.Middleware(true)(okHandler)
	req = httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	rec = httptest.NewRecorder()
	bypassed.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("noAuth /api/tasks status = %d, want 200", rec.Code)
	}
}
