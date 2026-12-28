package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ericcao/kestrel/internal/db"
)

func TestWebSearchTool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query().Get("q"); q != "golang concurrency" {
			t.Errorf("unexpected query: %q", q)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `
		<html><body>
			<div class="result">
				<a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fgo.dev%2Fdoc%2Feffective_go">Effective <b>Go</b></a>
				<a class="result__snippet">Concurrency in Go using goroutines &amp; channels.</a>
			</div>
			<div class="result">
				<a class="result__a" href="https://pkg.go.dev/sync">sync package</a>
				<div class="result__snippet">Basic synchronization primitives.</div>
			</div>
			<div class="result">
				<a class="result__a" href="https://example.com/3">Third Result</a>
				<span class="result__snippet">Third snippet.</span>
			</div>
		</body></html>`)
	}))
	defer srv.Close()

	origURL := duckDuckGoSearchURL
	duckDuckGoSearchURL = srv.URL
	defer func() { duckDuckGoSearchURL = origURL }()

	store, err := db.Open(":memory:", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	reg := NewRegistry(store, nil, nil)
	out, err := reg.Invoke(context.Background(), ExecContext{AgentID: "default"}, "web_search", json.RawMessage(`{"query":"golang concurrency","limit":2}`))
	if err != nil {
		t.Fatalf("web_search Invoke: %v", err)
	}

	var parsed struct {
		Query   string            `json:"query"`
		Count   int               `json:"count"`
		Results []webSearchResult `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("unmarshal web_search output: %v", err)
	}
	if parsed.Count != 2 || len(parsed.Results) != 2 {
		t.Fatalf("expected 2 results, got %d (%+v)", parsed.Count, parsed.Results)
	}
	if parsed.Results[0].Title != "Effective Go" {
		t.Errorf("unexpected title[0]: %q", parsed.Results[0].Title)
	}
	if parsed.Results[0].URL != "https://go.dev/doc/effective_go" {
		t.Errorf("unexpected url[0]: %q", parsed.Results[0].URL)
	}
	if parsed.Results[0].Snippet != "Concurrency in Go using goroutines & channels." {
		t.Errorf("unexpected snippet[0]: %q", parsed.Results[0].Snippet)
	}
	if parsed.Results[1].URL != "https://pkg.go.dev/sync" {
		t.Errorf("unexpected url[1]: %q", parsed.Results[1].URL)
	}
}

func TestWebFetchTool_SSRFBlocked(t *testing.T) {
	store, err := db.Open(":memory:", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	reg := NewRegistry(store, nil, nil)
	blockedURLs := []string{
		"http://127.0.0.1:8080/secret",
		"http://localhost:8080/secret",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/admin",
		"http://172.16.0.1/internal",
		"http://192.168.1.1/router",
		"http://[::1]:8080/",
		"file:///etc/passwd",
	}
	for _, u := range blockedURLs {
		args, _ := json.Marshal(map[string]string{"url": u})
		_, err := reg.Invoke(context.Background(), ExecContext{AgentID: "default"}, "web_fetch", args)
		if err == nil {
			t.Errorf("expected SSRF/scheme block for %q, got nil error", u)
		}
	}
}

func TestWebFetchTool_StripsHTMLAndCapsAt32KiB(t *testing.T) {
	bigBody := strings.Repeat("A", 40*1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<html><head><style>body{color:red}</style><script>alert(1)</script></head><body><h1>Hello</h1><p>World &amp; Friends</p><p>%s</p></body></html>`, bigBody)
	}))
	defer srv.Close()

	origSkip := skipSSRFCheckForTest
	skipSSRFCheckForTest = true
	defer func() { skipSSRFCheckForTest = origSkip }()

	store, err := db.Open(":memory:", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	reg := NewRegistry(store, nil, nil)
	args, _ := json.Marshal(map[string]string{"url": srv.URL})
	out, err := reg.Invoke(context.Background(), ExecContext{AgentID: "default"}, "web_fetch", args)
	if err != nil {
		t.Fatalf("web_fetch Invoke: %v", err)
	}

	var parsed struct {
		URL        string `json:"url"`
		StatusCode int    `json:"status_code"`
		Content    string `json:"content"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("unmarshal web_fetch output: %v", err)
	}
	if parsed.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", parsed.StatusCode)
	}
	if strings.Contains(parsed.Content, "alert(1)") || strings.Contains(parsed.Content, "color:red") {
		t.Errorf("expected script/style to be stripped, got %q", parsed.Content[:200])
	}
	if !strings.Contains(parsed.Content, "Hello") || !strings.Contains(parsed.Content, "World & Friends") {
		t.Errorf("expected readable text in content, got %q", parsed.Content[:200])
	}
	if !strings.Contains(parsed.Content, "[truncated at 32 KiB]") {
		t.Errorf("expected truncation notice in 40 KiB content")
	}
}
