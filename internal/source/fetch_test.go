package source

import (
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"subfusion/internal/domain"
)

// fakeCache is an in-memory Cache for fetch tests.
type fakeCache struct {
	mu      sync.Mutex
	entries map[string]domain.FetchCache
	puts    int
	touches int
	getErr  error
	putErr  error
}

func newFakeCache() *fakeCache {
	return &fakeCache{entries: make(map[string]domain.FetchCache)}
}

func cacheID(kind domain.FetchKind, key string) string { return string(kind) + "/" + key }

func (c *fakeCache) Get(_ context.Context, kind domain.FetchKind, key string) (domain.FetchCache, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.getErr != nil {
		return domain.FetchCache{}, false, c.getErr
	}
	entry, ok := c.entries[cacheID(kind, key)]
	return entry, ok, nil
}

func (c *fakeCache) Put(_ context.Context, cache domain.FetchCache) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.putErr != nil {
		return c.putErr
	}
	c.puts++
	c.entries[cacheID(cache.Kind, cache.CacheKey)] = cache
	return nil
}

func (c *fakeCache) Touch(_ context.Context, kind domain.FetchKind, key string, at time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.touches++
	entry, ok := c.entries[cacheID(kind, key)]
	if !ok {
		return nil
	}
	entry.FetchedAt = at
	c.entries[cacheID(kind, key)] = entry
	return nil
}

func fixedNow() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

// fetchErrorCode extracts the diagnostic code of a fetch failure.
func fetchErrorCode(t *testing.T, err error) domain.DiagnosticCode {
	t.Helper()
	var fetchErr *FetchError
	if !errors.As(err, &fetchErr) {
		t.Fatalf("error = %T %v, want *FetchError", err, err)
	}
	return fetchErr.Code
}

func TestFetchDefaultsHeadersAndBasicAuth(t *testing.T) {
	var (
		gotUserAgent string
		gotAccept    string
		gotEncoding  string
		gotAuth      string
		gotURLUser   *url.Userinfo
		gotSourceHdr string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUserAgent = r.Header.Get("User-Agent")
		gotAccept = r.Header.Get("Accept")
		gotEncoding = r.Header.Get("Accept-Encoding")
		gotAuth = r.Header.Get("Authorization")
		gotURLUser = r.URL.User
		gotSourceHdr = r.Header.Get("X-Source")
		_, _ = w.Write([]byte("proxies: []\n"))
	}))
	defer server.Close()

	target := strings.Replace(server.URL, "http://", "http://user:pass@", 1) + "/sub?token=secret"
	fetcher := NewFetcher(FetcherOptions{Now: fixedNow})
	result, err := fetcher.Fetch(context.Background(), FetchRequest{
		URL:          target,
		AllowPrivate: true,
		Headers:      map[string]string{"user-agent": "custom-agent", "X-Source": "vpn1"},
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if result.Status != 200 || string(result.Content) != "proxies: []\n" {
		t.Fatalf("result = %+v", result)
	}
	if gotUserAgent != "custom-agent" {
		t.Errorf("User-Agent = %q, want per-source override", gotUserAgent)
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:pass"))
	if gotAuth != wantAuth {
		t.Errorf("Authorization = %q, want %q", gotAuth, wantAuth)
	}
	if gotAccept != "*/*" || gotEncoding != "gzip" {
		t.Errorf("default headers = Accept %q, Accept-Encoding %q", gotAccept, gotEncoding)
	}
	if gotURLUser != nil {
		t.Errorf("request URL still carries userinfo: %v", gotURLUser)
	}
	if gotSourceHdr != "vpn1" {
		t.Errorf("X-Source = %q", gotSourceHdr)
	}
}

func TestFetchInlineContent(t *testing.T) {
	fetcher := NewFetcher(FetcherOptions{})
	result, err := fetcher.Fetch(context.Background(), FetchRequest{Content: []byte("proxies: []\n")})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if string(result.Content) != "proxies: []\n" || result.Status != 200 {
		t.Fatalf("result = %+v", result)
	}
	_, err = fetcher.Fetch(context.Background(), FetchRequest{Content: []byte("0123456789"), MaxBody: 4})
	if code := fetchErrorCode(t, err); code != CodeBody {
		t.Errorf("code = %q, want %q", code, CodeBody)
	}
	_, err = fetcher.Fetch(context.Background(), FetchRequest{})
	if code := fetchErrorCode(t, err); code != CodeURL {
		t.Errorf("empty request code = %q, want %q", code, CodeURL)
	}
}

func TestFetchGzip(t *testing.T) {
	payload := "proxies:\n  - {name: n}\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "text/yaml")
		writer := gzip.NewWriter(w)
		_, _ = writer.Write([]byte(payload))
		_ = writer.Close()
	}))
	defer server.Close()

	fetcher := NewFetcher(FetcherOptions{})
	result, err := fetcher.Fetch(context.Background(), FetchRequest{URL: server.URL, AllowPrivate: true})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if string(result.Content) != payload {
		t.Errorf("content = %q, want %q", result.Content, payload)
	}
}

func TestFetchConditionalRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` && r.Header.Get("If-Modified-Since") == "Wed, 21 Oct 2015 07:28:00 GMT" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	fetcher := NewFetcher(FetcherOptions{})
	result, err := fetcher.Fetch(context.Background(), FetchRequest{
		URL:          server.URL,
		AllowPrivate: true,
		ETag:         `"v1"`,
		LastModified: "Wed, 21 Oct 2015 07:28:00 GMT",
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !result.NotModified || result.Status != http.StatusNotModified {
		t.Fatalf("result = %+v", result)
	}
	if result.ETag != `"v1"` {
		t.Errorf("ETag = %q, want request validator preserved", result.ETag)
	}
}

func TestFetchBodyLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", 1024)))
	}))
	defer server.Close()

	fetcher := NewFetcher(FetcherOptions{})
	_, err := fetcher.Fetch(context.Background(), FetchRequest{URL: server.URL, AllowPrivate: true, MaxBody: 10})
	if code := fetchErrorCode(t, err); code != CodeBody {
		t.Errorf("code = %q, want %q", code, CodeBody)
	}
}

func TestFetchHTTPStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()

	fetcher := NewFetcher(FetcherOptions{})
	_, err := fetcher.Fetch(context.Background(), FetchRequest{URL: server.URL, AllowPrivate: true})
	var fetchErr *FetchError
	if !errors.As(err, &fetchErr) {
		t.Fatalf("error = %T %v", err, err)
	}
	if fetchErr.Code != CodeFetch || fetchErr.Status != http.StatusBadGateway {
		t.Errorf("fetch error = %+v", fetchErr)
	}
}

func TestFetchRejectsBinaryContentType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("not really a png"))
	}))
	defer server.Close()

	fetcher := NewFetcher(FetcherOptions{})
	_, err := fetcher.Fetch(context.Background(), FetchRequest{URL: server.URL, AllowPrivate: true})
	if code := fetchErrorCode(t, err); code != CodeContentType {
		t.Errorf("code = %q, want %q", code, CodeContentType)
	}
}

func TestFetchRejectsUnsupportedURL(t *testing.T) {
	fetcher := NewFetcher(FetcherOptions{})
	for _, target := range []string{"ftp://example.com/sub", "file:///etc/passwd", "", "://missing-scheme"} {
		_, err := fetcher.Fetch(context.Background(), FetchRequest{URL: target, AllowPrivate: true})
		if err == nil {
			t.Fatalf("Fetch(%q) succeeded, want error", target)
		}
		var fetchErr *FetchError
		if !errors.As(err, &fetchErr) || fetchErr.Code != CodeURL {
			t.Errorf("Fetch(%q) error = %v, want SRC_URL", target, err)
		}
	}
}

func TestFetchRedirectLimit(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, server.URL+"/again", http.StatusFound)
	}))
	defer server.Close()

	fetcher := NewFetcher(FetcherOptions{})
	_, err := fetcher.Fetch(context.Background(), FetchRequest{URL: server.URL, AllowPrivate: true})
	var fetchErr *FetchError
	if !errors.As(err, &fetchErr) {
		t.Fatalf("error = %T %v", err, err)
	}
	if fetchErr.Code != CodeFetch || !strings.Contains(fetchErr.Message, "redirect") {
		t.Errorf("fetch error = %+v", fetchErr)
	}
}

func TestFetchRedirectScheme(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "ftp://example.com/file")
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()

	fetcher := NewFetcher(FetcherOptions{})
	_, err := fetcher.Fetch(context.Background(), FetchRequest{URL: server.URL, AllowPrivate: true})
	if code := fetchErrorCode(t, err); code != CodeURL {
		t.Errorf("code = %q, want %q", code, CodeURL)
	}
}

func TestFetchTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer server.Close()

	fetcher := NewFetcher(FetcherOptions{})
	_, err := fetcher.Fetch(context.Background(), FetchRequest{URL: server.URL, AllowPrivate: true, Timeout: 50 * time.Millisecond})
	var fetchErr *FetchError
	if !errors.As(err, &fetchErr) {
		t.Fatalf("error = %T %v", err, err)
	}
	if fetchErr.Code != CodeFetch || !strings.Contains(fetchErr.Message, "timed out") {
		t.Errorf("fetch error = %+v", fetchErr)
	}
}

func TestFetchErrorMessageDoesNotLeakQuery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	fetcher := NewFetcher(FetcherOptions{})
	_, err := fetcher.Fetch(context.Background(), FetchRequest{URL: server.URL + "/sub?token=super-secret", AllowPrivate: true})
	if err == nil {
		t.Fatal("Fetch succeeded, want error")
	}
	text := fmt.Sprintf("%v", err)
	if strings.Contains(text, "super-secret") {
		t.Errorf("error leaks query token: %v", err)
	}
	if strings.Contains(text, "token=") {
		t.Errorf("error leaks query string: %v", err)
	}
	diagnostics := AsDiagnostics(err)
	if len(diagnostics) != 1 || strings.Contains(diagnostics[0].Message, "super-secret") {
		t.Errorf("diagnostics leak token: %+v", diagnostics)
	}
}

func TestFetchThroughCache(t *testing.T) {
	var (
		mu         sync.Mutex
		etag       = `"v1"`
		body       = "proxies: []\n"
		failNext   bool
		seenHeader string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if failNext {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		seenHeader = r.Header.Get("If-None-Match")
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Type", "text/yaml")
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	cache := newFakeCache()
	fetcher := NewFetcher(FetcherOptions{Cache: cache, Now: fixedNow})
	request := FetchRequest{URL: server.URL, AllowPrivate: true}
	kind := domain.FetchKindSource

	first, err := fetcher.FetchThroughCache(context.Background(), request, kind, "vpn1")
	if err != nil {
		t.Fatalf("first FetchThroughCache: %v", err)
	}
	if first.FromCache || first.Stale || string(first.Content) != body || first.ETag != etag {
		t.Fatalf("first result = %+v", first)
	}
	if cache.puts != 1 {
		t.Fatalf("puts = %d, want 1", cache.puts)
	}

	second, err := fetcher.FetchThroughCache(context.Background(), request, kind, "vpn1")
	if err != nil {
		t.Fatalf("second FetchThroughCache: %v", err)
	}
	if seenHeader != etag {
		t.Errorf("conditional header = %q, want %q", seenHeader, etag)
	}
	if !second.NotModified || !second.FromCache || string(second.Content) != body {
		t.Fatalf("second result = %+v", second)
	}
	if cache.touches != 1 {
		t.Errorf("touches = %d, want 1", cache.touches)
	}

	mu.Lock()
	failNext = true
	mu.Unlock()
	third, err := fetcher.FetchThroughCache(context.Background(), request, kind, "vpn1")
	if err != nil {
		t.Fatalf("stale FetchThroughCache: %v", err)
	}
	if !third.Stale || !third.FromCache || string(third.Content) != body {
		t.Fatalf("stale result = %+v", third)
	}
	if len(third.Warnings) != 1 || third.Warnings[0].Code != CodeFetch || third.Warnings[0].Severity != domain.SeverityWarning {
		t.Errorf("stale warnings = %+v", third.Warnings)
	}
	if cache.puts != 1 {
		t.Errorf("puts = %d after failed fetch, want cache not overwritten", cache.puts)
	}
}

func TestFetchThroughCacheMissFails(t *testing.T) {
	cache := newFakeCache()
	fetcher := NewFetcher(FetcherOptions{Cache: cache})
	_, err := fetcher.FetchThroughCache(context.Background(), FetchRequest{URL: "http://127.0.0.1:1/", AllowPrivate: false}, domain.FetchKindSource, "missing")
	if err == nil {
		t.Fatal("FetchThroughCache with empty cache succeeded, want error")
	}
	if cache.puts != 0 {
		t.Errorf("puts = %d, want 0", cache.puts)
	}
}

func TestFetchThroughCacheRequiresCache(t *testing.T) {
	fetcher := NewFetcher(FetcherOptions{})
	_, err := fetcher.FetchThroughCache(context.Background(), FetchRequest{Content: []byte("x")}, domain.FetchKindSource, "key")
	if code := fetchErrorCode(t, err); code != CodeCache {
		t.Errorf("code = %q, want %q", code, CodeCache)
	}
}

func TestFetchThroughCachePutFailureIsWarning(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/yaml")
		_, _ = w.Write([]byte("proxies: []\n"))
	}))
	defer server.Close()

	cache := newFakeCache()
	cache.putErr = errors.New("disk full")
	fetcher := NewFetcher(FetcherOptions{Cache: cache})
	result, err := fetcher.FetchThroughCache(context.Background(), FetchRequest{URL: server.URL, AllowPrivate: true}, domain.FetchKindSource, "vpn1")
	if err != nil {
		t.Fatalf("FetchThroughCache: %v", err)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].Code != CodeCache {
		t.Errorf("warnings = %+v", result.Warnings)
	}
	if string(result.Content) != "proxies: []\n" {
		t.Errorf("content = %q", result.Content)
	}
}

// mirrorRequest is one observed mirror request.
type mirrorRequest struct {
	path  string
	query string
}

// newMirrorServer serves a fixed source body and records every requested path.
func newMirrorServer(t *testing.T, requests *[]mirrorRequest, status int, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, mirrorRequest{path: r.URL.Path, query: r.URL.RawQuery})
		if status != http.StatusOK {
			http.Error(w, "mirror failed", status)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

// TestFetchRewritesGitHubFileURLsThroughMirror verifies the actual request path
// of a mirrored GitHub file pull: prefix + original absolute URL, with the
// original query preserved and the original URL kept as the reported target.
func TestFetchRewritesGitHubFileURLsThroughMirror(t *testing.T) {
	requests := []mirrorRequest{}
	mirror := newMirrorServer(t, &requests, http.StatusOK, "proxies: []\n")
	fetcher := NewFetcher(FetcherOptions{})
	const original = "https://raw.githubusercontent.com/o/r/main/sub.yaml?token=1"

	result, err := fetcher.Fetch(context.Background(), FetchRequest{
		URL:                original,
		AllowPrivate:       true,
		GitHubMirrorPrefix: mirror.URL + "/",
	})
	if err != nil {
		t.Fatalf("mirrored Fetch: %v", err)
	}
	if string(result.Content) != "proxies: []\n" || result.Status != http.StatusOK {
		t.Fatalf("mirrored result = %+v", result)
	}
	if len(requests) != 1 {
		t.Fatalf("mirror requests = %+v, want exactly one", requests)
	}
	if want := "/https://raw.githubusercontent.com/o/r/main/sub.yaml"; requests[0].path != want {
		t.Fatalf("mirror path = %q, want %q", requests[0].path, want)
	}
	if requests[0].query != "token=1" {
		t.Fatalf("mirror query = %q, want the original query", requests[0].query)
	}
}

// TestFetchMirrorLeavesOrdinaryURLsUntouched verifies that only GitHub file
// hosts are rewritten: an ordinary URL is requested exactly as configured.
func TestFetchMirrorLeavesOrdinaryURLsUntouched(t *testing.T) {
	requests := []mirrorRequest{}
	mirror := newMirrorServer(t, &requests, http.StatusOK, "proxies: []\n")
	fetcher := NewFetcher(FetcherOptions{})

	ordinary := mirror.URL + "/sub?token=abc"
	if _, err := fetcher.Fetch(context.Background(), FetchRequest{
		URL:                ordinary,
		AllowPrivate:       true,
		GitHubMirrorPrefix: mirror.URL + "/",
	}); err != nil {
		t.Fatalf("ordinary Fetch: %v", err)
	}
	if len(requests) != 1 || requests[0].path != "/sub" || requests[0].query != "token=abc" {
		t.Fatalf("ordinary request = %+v, want the URL unchanged", requests)
	}
}

// TestFetchMirrorFailureReturnsRealError verifies that an unreachable or
// failing mirror fails the fetch with the mirror error; there is no silent
// direct fallback and the diagnostic target stays the original GitHub URL.
func TestFetchMirrorFailureReturnsRealError(t *testing.T) {
	requests := []mirrorRequest{}
	mirror := newMirrorServer(t, &requests, http.StatusBadGateway, "")
	fetcher := NewFetcher(FetcherOptions{})
	const original = "https://raw.githubusercontent.com/o/r/main/sub.yaml"

	_, err := fetcher.Fetch(context.Background(), FetchRequest{
		URL:                original,
		AllowPrivate:       true,
		GitHubMirrorPrefix: mirror.URL + "/",
	})
	if err == nil {
		t.Fatalf("mirror failure = nil error")
	}
	if code := fetchErrorCode(t, err); code != CodeFetch {
		t.Fatalf("mirror failure code = %q, want %q", code, CodeFetch)
	}
	var fetchErr *FetchError
	if !errors.As(err, &fetchErr) {
		t.Fatalf("error = %T", err)
	}
	if fetchErr.Status != http.StatusBadGateway {
		t.Fatalf("mirror failure status = %d, want 502 (the mirror error, not a fallback)", fetchErr.Status)
	}
	if fetchErr.Target != original {
		t.Fatalf("mirror failure target = %q, want the original URL %q", fetchErr.Target, original)
	}
	if len(requests) != 1 {
		t.Fatalf("mirror requests = %d, want exactly one (no retry/fallback)", len(requests))
	}
}

// TestFetchRejectsInvalidMirrorPrefix verifies that a corrupt configured prefix
// fails the fetch instead of being silently ignored.
func TestFetchRejectsInvalidMirrorPrefix(t *testing.T) {
	requests := []mirrorRequest{}
	mirror := newMirrorServer(t, &requests, http.StatusOK, "proxies: []\n")
	fetcher := NewFetcher(FetcherOptions{})
	_, err := fetcher.Fetch(context.Background(), FetchRequest{
		URL:                "https://raw.githubusercontent.com/o/r/main/sub.yaml",
		AllowPrivate:       true,
		GitHubMirrorPrefix: mirror.URL + "/?token=1",
	})
	if err == nil {
		t.Fatalf("invalid mirror prefix = nil error")
	}
	if code := fetchErrorCode(t, err); code != CodeURL {
		t.Fatalf("invalid mirror prefix code = %q, want %q", code, CodeURL)
	}
	if !strings.Contains(err.Error(), "github_mirror_prefix") {
		t.Fatalf("error = %q, want a github_mirror_prefix diagnostic", err)
	}
	if len(requests) != 0 {
		t.Fatalf("invalid prefix still made %d requests", len(requests))
	}
}

// TestFetchMirrorErrorDoesNotLeakPrefixCredentials verifies that mirror userinfo
// never reaches the error text or the diagnostic target.
func TestFetchMirrorErrorDoesNotLeakPrefixCredentials(t *testing.T) {
	fetcher := NewFetcher(FetcherOptions{})
	_, err := fetcher.Fetch(context.Background(), FetchRequest{
		URL:                "https://raw.githubusercontent.com/o/r/main/sub.yaml",
		AllowPrivate:       true,
		GitHubMirrorPrefix: "http://mirror-user:super-secret@127.0.0.1:1/",
	})
	if err == nil {
		t.Fatalf("unreachable mirror = nil error")
	}
	for _, secret := range []string{"mirror-user", "super-secret"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks mirror credentials %q: %q", secret, err.Error())
		}
	}
	var fetchErr *FetchError
	if errors.As(err, &fetchErr) && strings.Contains(fetchErr.Target, "mirror-user") {
		t.Fatalf("diagnostic target leaks mirror credentials: %q", fetchErr.Target)
	}
}

// TestFetchThroughCacheKeepsOriginalCacheKeyWithMirror pins the cache contract:
// mirroring is a transport hop, so entries stay keyed by the original
// source/ruleset identity, not by the mirror URL.
func TestFetchThroughCacheKeepsOriginalCacheKeyWithMirror(t *testing.T) {
	requests := []mirrorRequest{}
	mirror := newMirrorServer(t, &requests, http.StatusOK, "proxies: []\n")
	cache := newFakeCache()
	fetcher := NewFetcher(FetcherOptions{Cache: cache, Now: fixedNow})
	const original = "https://raw.githubusercontent.com/o/r/main/sub.yaml"

	result, err := fetcher.FetchThroughCache(context.Background(), FetchRequest{
		URL:                original,
		AllowPrivate:       true,
		GitHubMirrorPrefix: mirror.URL + "/",
	}, domain.FetchKindSource, "src-vpn1")
	if err != nil {
		t.Fatalf("FetchThroughCache: %v", err)
	}
	if string(result.Content) != "proxies: []\n" {
		t.Fatalf("content = %q", result.Content)
	}
	if _, ok := cache.entries[cacheID(domain.FetchKindSource, "src-vpn1")]; !ok {
		t.Fatalf("cache entry is not keyed by the original source id: %+v", cache.entries)
	}
	if len(requests) != 1 || requests[0].path != "/https://raw.githubusercontent.com/o/r/main/sub.yaml" {
		t.Fatalf("mirror requests = %+v", requests)
	}
}

// TestFetchMirrorAppliesSSRFPolicyToMirrorURL verifies the SSRF policy runs
// against the address actually dialed: with private sources disabled, a public
// GitHub file URL routed through a loopback mirror is blocked at the mirror
// host, not allowed because the original host is public.
func TestFetchMirrorAppliesSSRFPolicyToMirrorURL(t *testing.T) {
	requests := []mirrorRequest{}
	mirror := newMirrorServer(t, &requests, http.StatusOK, "proxies: []\n")
	fetcher := NewFetcher(FetcherOptions{})
	const original = "https://raw.githubusercontent.com/o/r/main/sub.yaml"

	_, err := fetcher.Fetch(context.Background(), FetchRequest{
		URL:                original,
		GitHubMirrorPrefix: mirror.URL + "/",
	})
	if err == nil {
		t.Fatalf("loopback mirror without allow_private = nil error")
	}
	if code := fetchErrorCode(t, err); code != CodeSSRF {
		t.Fatalf("blocked mirror code = %q, want %q", code, CodeSSRF)
	}
	var fetchErr *FetchError
	if errors.As(err, &fetchErr) && fetchErr.Target != original {
		t.Fatalf("blocked mirror target = %q, want the original URL", fetchErr.Target)
	}
	if len(requests) != 0 {
		t.Fatalf("blocked mirror received %d requests", len(requests))
	}
}

// TestFetchMirrorTargetsControl pins how the configured target scope changes the
// actual request: nil means the built-in defaults, an explicit empty list
// disables every rewrite even with a prefix set, and a custom host is matched
// exactly and exclusively.
func TestFetchMirrorTargetsControl(t *testing.T) {
	mirrorRequests := []mirrorRequest{}
	mirror := newMirrorServer(t, &mirrorRequests, http.StatusOK, "proxies: []\n")
	originRequests := []mirrorRequest{}
	origin := newMirrorServer(t, &originRequests, http.StatusOK, "proxies: []\n")
	fetcher := NewFetcher(FetcherOptions{})
	prefix := mirror.URL + "/"
	const githubURL = "https://raw.githubusercontent.com/o/r/main/sub.yaml"
	originURL := origin.URL + "/sub?token=1"

	cases := []struct {
		name          string
		url           string
		targets       []string
		wantMirrored  bool
		wantOriginHit bool
	}{
		{
			name:         "nil targets keep the built-in defaults",
			url:          githubURL,
			targets:      nil,
			wantMirrored: true,
		},
		{
			name:          "empty targets disable every rewrite",
			url:           originURL,
			targets:       []string{},
			wantOriginHit: true,
		},
		{
			name:         "custom host is rewritten",
			url:          originURL,
			targets:      []string{"127.0.0.1"},
			wantMirrored: true,
		},
		{
			name:          "host outside the scope is not rewritten",
			url:           originURL,
			targets:       []string{"gist.githubusercontent.com"},
			wantOriginHit: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mirrorRequests = nil
			originRequests = nil
			result, err := fetcher.Fetch(context.Background(), FetchRequest{
				URL:                 tc.url,
				AllowPrivate:        true,
				GitHubMirrorPrefix:  prefix,
				GitHubMirrorTargets: tc.targets,
			})
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if string(result.Content) != "proxies: []\n" {
				t.Fatalf("content = %q", result.Content)
			}
			if got := len(mirrorRequests) == 1; got != tc.wantMirrored {
				t.Fatalf("mirror requests = %+v, want mirrored=%v", mirrorRequests, tc.wantMirrored)
			}
			if tc.wantMirrored {
				wantPath, wantQuery, _ := strings.Cut(tc.url, "?")
				if mirrorRequests[0].path != "/"+wantPath {
					t.Fatalf("mirror path = %q, want %q", mirrorRequests[0].path, "/"+wantPath)
				}
				if mirrorRequests[0].query != wantQuery {
					t.Fatalf("mirror query = %q, want %q", mirrorRequests[0].query, wantQuery)
				}
			}
			if got := len(originRequests) == 1; got != tc.wantOriginHit {
				t.Fatalf("origin requests = %+v, want direct=%v", originRequests, tc.wantOriginHit)
			}
		})
	}
}

// TestFetchRejectsInvalidMirrorTargets verifies that a corrupt configured scope
// fails the fetch instead of being silently ignored or narrowed to defaults.
func TestFetchRejectsInvalidMirrorTargets(t *testing.T) {
	requests := []mirrorRequest{}
	mirror := newMirrorServer(t, &requests, http.StatusOK, "proxies: []\n")
	fetcher := NewFetcher(FetcherOptions{})
	_, err := fetcher.Fetch(context.Background(), FetchRequest{
		URL:                 "https://raw.githubusercontent.com/o/r/main/sub.yaml",
		AllowPrivate:        true,
		GitHubMirrorPrefix:  mirror.URL + "/",
		GitHubMirrorTargets: []string{"https://raw.githubusercontent.com"},
	})
	if err == nil {
		t.Fatalf("invalid mirror targets = nil error")
	}
	if code := fetchErrorCode(t, err); code != CodeURL {
		t.Fatalf("invalid mirror targets code = %q, want %q", code, CodeURL)
	}
	if !strings.Contains(err.Error(), "github_mirror_targets") {
		t.Fatalf("error = %q, want a github_mirror_targets diagnostic", err)
	}
	if len(requests) != 0 {
		t.Fatalf("invalid targets still made %d requests", len(requests))
	}
}
