package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	webSearchTimeout = 12 * time.Second
	webFetchTimeout  = 15 * time.Second
	webFetchMaxBytes = 32 * 1024 // 32 KiB
	webFetchReadCap  = 2 << 20   // 2 MiB raw HTML cap
	webUserAgent     = "Mozilla/5.0 (compatible; Kestrel/1.0)"
)

// duckDuckGoSearchURL is overridable in tests.
var duckDuckGoSearchURL = "https://html.duckduckgo.com/html/"

// skipSSRFCheckForTest is only set to true in unit tests that target httptest.NewServer on loopback.
var skipSSRFCheckForTest = false

type webSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

func (r *Registry) newWebSearchTool() Tool {
	return &funcTool{
		name:        "web_search",
		description: "Search the web via DuckDuckGo and return top results (title, url, snippet).",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "Search query string",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "Maximum number of results to return (default 5, max 10)",
				},
			},
			"required": []string{"query"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, rawArgs json.RawMessage) (string, error) {
			args, err := decodeArgs[struct {
				Query string `json:"query"`
				Limit int    `json:"limit"`
			}](rawArgs)
			if err != nil {
				return "", err
			}
			query := strings.TrimSpace(args.Query)
			if query == "" {
				return "", errors.New("web_search: query is required")
			}
			limit := args.Limit
			if limit <= 0 {
				limit = 5
			}
			if limit > 10 {
				limit = 10
			}

			results, err := performWebSearch(ctx, query, limit)
			if err != nil {
				return "", err
			}
			return marshalResult(map[string]any{
				"query":   query,
				"count":   len(results),
				"results": results,
			})
		},
	}
}

func performWebSearch(ctx context.Context, query string, limit int) ([]webSearchResult, error) {
	reqCtx, cancel := context.WithTimeout(ctx, webSearchTimeout)
	defer cancel()

	u, err := url.Parse(duckDuckGoSearchURL)
	if err != nil {
		return nil, fmt.Errorf("web_search: invalid search endpoint: %w", err)
	}
	q := u.Query()
	q.Set("q", query)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("web_search: build request: %w", err)
	}
	req.Header.Set("User-Agent", webUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	client := &http.Client{Timeout: webSearchTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("web_search: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("web_search: unexpected HTTP status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, webFetchReadCap))
	if err != nil {
		return nil, fmt.Errorf("web_search: read response: %w", err)
	}

	return parseDuckDuckGoHTML(string(body), limit), nil
}

var (
	ddgLinkRe    = regexp.MustCompile(`(?is)<a[^>]*class="[^"]*result__a[^"]*"[^>]*href="([^"]*)"[^>]*>(.*?)</a>`)
	ddgSnippetRe = regexp.MustCompile(`(?is)<(?:a|div|span)[^>]*class="[^"]*result__snippet[^"]*"[^>]*>(.*?)</(?:a|div|span)>`)
)

func parseDuckDuckGoHTML(rawHTML string, limit int) []webSearchResult {
	linkMatches := ddgLinkRe.FindAllStringSubmatchIndex(rawHTML, -1)
	if len(linkMatches) == 0 {
		return []webSearchResult{}
	}

	results := make([]webSearchResult, 0, minInt(limit, len(linkMatches)))
	for i, idx := range linkMatches {
		if len(results) >= limit {
			break
		}
		rawHref := rawHTML[idx[2]:idx[3]]
		rawTitle := rawHTML[idx[4]:idx[5]]

		// Search for snippet between this result link and the next result link.
		sectionEnd := len(rawHTML)
		if i+1 < len(linkMatches) {
			sectionEnd = linkMatches[i+1][0]
		}
		section := rawHTML[idx[1]:sectionEnd]
		var snippet string
		if sm := ddgSnippetRe.FindStringSubmatch(section); len(sm) >= 2 {
			snippet = cleanHTMLText(sm[1])
		}

		title := cleanHTMLText(rawTitle)
		resolvedURL := resolveDDGURL(html.UnescapeString(rawHref))
		if title == "" || resolvedURL == "" {
			continue
		}

		results = append(results, webSearchResult{
			Title:   title,
			URL:     resolvedURL,
			Snippet: snippet,
		})
	}
	return results
}

func resolveDDGURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if uddg := u.Query().Get("uddg"); uddg != "" {
		return uddg
	}
	return raw
}

func (r *Registry) newWebFetchTool() Tool {
	return &funcTool{
		name:        "web_fetch",
		description: "Fetch an HTTP/HTTPS web page and return readable text (capped at 32 KiB).",
		defaultMode: ModeAllow,
		parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "The http:// or https:// URL to fetch",
				},
			},
			"required": []string{"url"},
		},
		execute: func(ctx context.Context, execCtx ExecContext, rawArgs json.RawMessage) (string, error) {
			args, err := decodeArgs[struct {
				URL string `json:"url"`
			}](rawArgs)
			if err != nil {
				return "", err
			}
			rawURL := strings.TrimSpace(args.URL)
			if rawURL == "" {
				return "", errors.New("web_fetch: url is required")
			}

			text, finalURL, statusCode, err := performWebFetch(ctx, rawURL)
			if err != nil {
				return "", err
			}
			return marshalResult(map[string]any{
				"url":         finalURL,
				"status_code": statusCode,
				"content":     text,
			})
		},
	}
}

func performWebFetch(ctx context.Context, rawURL string) (string, string, int, error) {
	parsed, err := validateFetchURL(ctx, rawURL)
	if err != nil {
		return "", "", 0, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, webFetchTimeout)
	defer cancel()

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		DialContext: func(dCtx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("web_fetch: invalid address %q: %w", addr, err)
			}
			ips, err := resolveAndCheckHost(dCtx, host)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(dCtx, network, net.JoinHostPort(ips[0].String(), port))
		},
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Timeout:   webFetchTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("web_fetch: too many redirects")
			}
			if _, err := validateFetchURL(req.Context(), req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", "", 0, fmt.Errorf("web_fetch: build request: %w", err)
	}
	req.Header.Set("User-Agent", webUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", 0, fmt.Errorf("web_fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return "", resp.Request.URL.String(), resp.StatusCode, fmt.Errorf("web_fetch: HTTP status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, webFetchReadCap))
	if err != nil {
		return "", resp.Request.URL.String(), resp.StatusCode, fmt.Errorf("web_fetch: read body: %w", err)
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	var text string
	if strings.Contains(ct, "text/plain") || strings.Contains(ct, "application/json") {
		text = strings.TrimSpace(string(body))
	} else {
		text = htmlToReadableText(string(body))
	}

	if len(text) > webFetchMaxBytes {
		text = truncateUTF8Bytes(text, webFetchMaxBytes) + "\n... [truncated at 32 KiB]"
	}
	return text, resp.Request.URL.String(), resp.StatusCode, nil
}

func validateFetchURL(ctx context.Context, rawURL string) (*url.URL, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("web_fetch: invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("web_fetch: unsupported scheme %q (only http and https are allowed)", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("web_fetch: url host is required")
	}
	if _, err := resolveAndCheckHost(ctx, host); err != nil {
		return nil, err
	}
	return u, nil
}

func resolveAndCheckHost(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		if !skipSSRFCheckForTest && isBlockedIP(ip) {
			return nil, fmt.Errorf("web_fetch: blocked non-public IP %s", ip.String())
		}
		return []net.IP{ip}, nil
	}

	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("web_fetch: resolve host %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("web_fetch: no IP addresses found for host %q", host)
	}

	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		if !skipSSRFCheckForTest && isBlockedIP(a.IP) {
			return nil, fmt.Errorf("web_fetch: blocked non-public IP %s for host %q", a.IP.String(), host)
		}
		ips = append(ips, a.IP)
	}
	return ips, nil
}

var blockedCIDRs = func() []*net.IPNet {
	cidrs := []string{
		"127.0.0.0/8",    // IPv4 loopback
		"10.0.0.0/8",     // RFC1918
		"172.16.0.0/12",  // RFC1918
		"192.168.0.0/16", // RFC1918
		"169.254.0.0/16", // Link-local / cloud metadata
		"0.0.0.0/8",      // Unspecified
		"::1/128",        // IPv6 loopback
		"::/128",         // IPv6 unspecified
		"fe80::/10",      // IPv6 link-local
		"fc00::/7",       // IPv6 unique local
	}
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err == nil {
			out = append(out, n)
		}
	}
	return out
}()

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	for _, n := range blockedCIDRs {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

var (
	scriptRe     = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	styleRe      = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	noscriptRe   = regexp.MustCompile(`(?is)<noscript[^>]*>.*?</noscript>`)
	blockTagRe   = regexp.MustCompile(`(?i)</?(p|div|br|li|tr|h[1-6]|section|article|header|footer|blockquote|pre)[^>]*>`)
	htmlTagRe    = regexp.MustCompile(`(?s)<[^>]*>`)
	multiSpaceRe = regexp.MustCompile(`[ \t\r\f\v]+`)
	multiNewline = regexp.MustCompile(`\n{3,}`)
)

func htmlToReadableText(raw string) string {
	s := scriptRe.ReplaceAllString(raw, " ")
	s = styleRe.ReplaceAllString(s, " ")
	s = noscriptRe.ReplaceAllString(s, " ")
	s = blockTagRe.ReplaceAllString(s, "\n")
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)

	lines := strings.Split(s, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		line = multiSpaceRe.ReplaceAllString(line, " ")
		line = strings.TrimSpace(line)
		if line != "" {
			cleaned = append(cleaned, line)
		}
	}
	out := strings.Join(cleaned, "\n")
	out = multiNewline.ReplaceAllString(out, "\n\n")
	return strings.TrimSpace(out)
}

func cleanHTMLText(raw string) string {
	s := htmlTagRe.ReplaceAllString(raw, " ")
	s = html.UnescapeString(s)
	s = multiSpaceRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && (s[maxBytes]&0xc0) == 0x80 {
		maxBytes--
	}
	return s[:maxBytes]
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
