package legacyini

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestHTTPFetcherBlocksPrivateTargetsByDefault(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[custom]\n"))
	}))
	defer server.Close()

	_, err := NewHTTPFetcher().Fetch(context.Background(), server.URL+"/main.ini", false)
	if err == nil {
		t.Fatalf("private target fetch succeeded")
	}
	if !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("error = %q, want a blocked-address error", err)
	}
}

func TestHTTPFetcherAllowsPrivateTargetWhenOptedIn(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Header.Get("User-Agent") == "" {
			t.Errorf("missing User-Agent header")
		}
		_, _ = w.Write([]byte("[custom]\n"))
	}))
	defer server.Close()

	content, err := NewHTTPFetcher().Fetch(context.Background(), server.URL+"/main.ini", true)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if string(content) != "[custom]\n" {
		t.Fatalf("content = %q", content)
	}
}

func TestHTTPFetcherRejectsUnsupportedScheme(t *testing.T) {
	_, err := NewHTTPFetcher().Fetch(context.Background(), "file:///etc/passwd", true)
	if err == nil || !strings.Contains(err.Error(), "scheme") {
		t.Fatalf("error = %v", err)
	}
}

func TestHTTPFetcherStatusFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	defer server.Close()

	_, err := NewHTTPFetcher().Fetch(context.Background(), server.URL+"/missing.ini", true)
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("error = %v", err)
	}
}

func TestHTTPFetcherRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/main.ini" {
			http.Redirect(w, request, "/real.ini", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("[custom]\n"))
	}))
	defer server.Close()

	content, err := NewHTTPFetcher().Fetch(context.Background(), server.URL+"/main.ini", true)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if string(content) != "[custom]\n" {
		t.Fatalf("content = %q", content)
	}
}

// TestImportRequestsSendNoCacheHeaders verifies that every import fetch,
// including the entry, a redirect hop and a recursive relative import, asks
// caches to revalidate instead of serving a possibly stale copy.
func TestImportRequestsSendNoCacheHeaders(t *testing.T) {
	var (
		mu      sync.Mutex
		headers []http.Header
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		headers = append(headers, r.Header.Clone())
		mu.Unlock()
		switch r.URL.Path {
		case "/entry.ini":
			http.Redirect(w, r, "/main.ini", http.StatusFound)
		case "/main.ini":
			_, _ = w.Write([]byte("[custom]\nimport=./child.ini\ncustom_proxy_group=A`select`[]DIRECT\nruleset=A,[]FINAL\n"))
		case "/child.ini":
			_, _ = w.Write([]byte("[custom]\ncustom_proxy_group=B`select`[]DIRECT\nruleset=B,[]FINAL\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	preview, err := Importer{}.Preview(context.Background(), ImportRequest{
		Entry:        server.URL + "/entry.ini",
		AllowPrivate: true,
	})
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	mu.Lock()
	got := append([]http.Header(nil), headers...)
	mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("requests = %d, want entry, redirect target and relative import", len(got))
	}
	for index, header := range got {
		if cacheControl := header.Get("Cache-Control"); cacheControl != "no-cache" {
			t.Fatalf("request %d Cache-Control = %q, want no-cache", index, cacheControl)
		}
		if pragma := header.Get("Pragma"); pragma != "no-cache" {
			t.Fatalf("request %d Pragma = %q, want no-cache", index, pragma)
		}
	}
}

func TestHTTPFetcherBodyLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte(";"), 128))
	}))
	defer server.Close()

	fetcher := &HTTPFetcher{MaxBody: 64}
	_, err := fetcher.Fetch(context.Background(), server.URL+"/main.ini", true)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("error = %v", err)
	}
}

func TestImportURLBlockedByDefault(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[custom]\n"))
	}))
	defer server.Close()

	preview, err := Importer{}.Preview(context.Background(), ImportRequest{
		Entry: server.URL + "/main.ini",
	})
	if err == nil {
		t.Fatalf("import from a loopback URL succeeded")
	}
	requireCode(t, preview.Diagnostics, CodeFetch)
}

func TestImportURLAllowedWhenOptedIn(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/main.ini":
			_, _ = w.Write([]byte("[custom]\nimport=./frag.ini\ncustom_proxy_group=A`select`.*\nruleset=A,[]FINAL\n"))
		case "/frag.ini":
			_, _ = w.Write([]byte("[custom]\ncustom_proxy_group=B`select`[]DIRECT\n"))
		default:
			http.NotFound(w, request)
		}
	}))
	defer server.Close()

	preview, err := Importer{}.Preview(context.Background(), ImportRequest{
		Entry:        server.URL + "/main.ini",
		AllowPrivate: true,
	})
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	// The imported URL document is an earlier layer: B is appended first.
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "B|A" {
		t.Fatalf("groups = %v", got)
	}
}

func TestBlockedIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.1.1",
		"169.254.169.254", "100.64.0.1", "100.100.100.200", "0.0.0.0", "224.0.0.1",
		"::1", "fc00::1", "fe80::1", "ff02::1", "fd00:ec2::254", "192.0.0.192",
	}
	for _, raw := range blocked {
		ip := net.ParseIP(raw)
		if ip == nil || !blockedIP(ip) {
			t.Fatalf("blockedIP(%s) = false", raw)
		}
	}
	allowed := []string{"1.1.1.1", "8.8.8.8", "104.16.0.1", "2606:4700:4700::1111"}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if ip == nil || blockedIP(ip) {
			t.Fatalf("blockedIP(%s) = true", raw)
		}
	}
}

func TestImportEmptyDocument(t *testing.T) {
	preview := importPreview(t, ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("; only comments\n\n"),
		},
	})
	if len(preview.Routing.Groups) != 0 || len(preview.Routing.Rules) != 0 {
		t.Fatalf("empty document produced content: %+v", preview.Routing)
	}
	if preview.Routing.Version != 1 {
		t.Fatalf("version = %d", preview.Routing.Version)
	}
}

func TestImportFirstLayerAsEntry(t *testing.T) {
	preview := importPreview(t, ImportRequest{
		Layers: []Layer{{Name: "main.ini", Content: []byte("[custom]\n" +
			"custom_proxy_group=A`select`.*\n" +
			"ruleset=A,[]FINAL\n")}},
	})
	if got := preview.Tree.Kind; got != nodeKindEntry {
		t.Fatalf("tree kind = %q", got)
	}
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "A" {
		t.Fatalf("groups = %v", got)
	}
}

func TestImportEmptyLayerError(t *testing.T) {
	preview := importFailure(t, ImportRequest{
		Layers: []Layer{{}},
		Entry:  "",
	})
	requireCode(t, preview.Diagnostics, CodeMissingRef)
}
