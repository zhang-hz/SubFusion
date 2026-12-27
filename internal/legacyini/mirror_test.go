package legacyini

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// mirroredEntryINI is a minimal importable INI document that imports one
// relative fragment, so a mirror test covers the entry and a relative reference.
const mirroredEntryINI = `[custom]
import=./frag.ini
custom_proxy_group=Proxy` + "`select`" + `.*
ruleset=Proxy,[]FINAL
`

// mirrorFragmentINI is the relative fragment imported by mirroredEntryINI.
const mirrorFragmentINI = "[custom]\ncustom_proxy_group=Frag`select`[]DIRECT\n"

// TestImportAppliesGitHubMirror verifies the actual paths requested from the
// mirror: the entry URL and a relative reference both become
// prefix + original absolute URL, while the import tree keeps the original URL.
func TestImportAppliesGitHubMirror(t *testing.T) {
	var paths []string
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/https://raw.githubusercontent.com/o/r/main/main.ini":
			_, _ = w.Write([]byte(mirroredEntryINI))
		case "/https://raw.githubusercontent.com/o/r/main/frag.ini":
			_, _ = w.Write([]byte(mirrorFragmentINI))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mirror.Close()

	preview, err := Importer{Fetcher: NewHTTPFetcher()}.Preview(context.Background(), ImportRequest{
		URLs:               []string{"https://raw.githubusercontent.com/o/r/main/main.ini"},
		AllowPrivate:       true,
		GitHubMirrorPrefix: mirror.URL + "/",
	})
	if err != nil {
		t.Fatalf("mirrored Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	wantPaths := []string{
		"/https://raw.githubusercontent.com/o/r/main/main.ini",
		"/https://raw.githubusercontent.com/o/r/main/frag.ini",
	}
	if len(paths) != len(wantPaths) {
		t.Fatalf("mirror paths = %v, want %v", paths, wantPaths)
	}
	for index, want := range wantPaths {
		if paths[index] != want {
			t.Fatalf("mirror path[%d] = %q, want %q", index, paths[index], want)
		}
	}
	if len(preview.Routing.Groups) != 2 {
		t.Fatalf("groups = %+v, want the entry and fragment groups", preview.Routing.Groups)
	}
	// The import reference identity is the original GitHub URL, never the
	// mirror request URL.
	const original = "https://raw.githubusercontent.com/o/r/main/main.ini"
	if preview.Tree.Ref != original || preview.Tree.Source != sourceURL {
		t.Fatalf("tree = %+v, want ref %q", preview.Tree, original)
	}
}

// TestImportSendsNoCacheHeadersThroughMirror verifies that mirror requests (the
// entry and a relative import) carry the no-cache headers, so a caching mirror
// or CDN is asked to revalidate the upstream body on every sync.
func TestImportSendsNoCacheHeadersThroughMirror(t *testing.T) {
	var (
		mu      sync.Mutex
		headers []http.Header
	)
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		headers = append(headers, r.Header.Clone())
		mu.Unlock()
		switch r.URL.Path {
		case "/https://raw.githubusercontent.com/o/r/main/main.ini":
			_, _ = w.Write([]byte(mirroredEntryINI))
		case "/https://raw.githubusercontent.com/o/r/main/frag.ini":
			_, _ = w.Write([]byte(mirrorFragmentINI))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mirror.Close()

	preview, err := Importer{}.Preview(context.Background(), ImportRequest{
		URLs:               []string{"https://raw.githubusercontent.com/o/r/main/main.ini"},
		AllowPrivate:       true,
		GitHubMirrorPrefix: mirror.URL + "/",
	})
	if err != nil {
		t.Fatalf("mirrored Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	mu.Lock()
	got := append([]http.Header(nil), headers...)
	mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("mirror requests = %d, want entry and relative import", len(got))
	}
	for index, header := range got {
		if cacheControl := header.Get("Cache-Control"); cacheControl != "no-cache" {
			t.Fatalf("mirror request %d Cache-Control = %q, want no-cache", index, cacheControl)
		}
		if pragma := header.Get("Pragma"); pragma != "no-cache" {
			t.Fatalf("mirror request %d Pragma = %q, want no-cache", index, pragma)
		}
	}
}

// TestImportMirrorFailureReturnsRealError verifies that a failing mirror is a
// blocking import error and never silently falls back to a direct fetch.
func TestImportMirrorFailureReturnsRealError(t *testing.T) {
	requests := 0
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		http.Error(w, "mirror down", http.StatusBadGateway)
	}))
	defer mirror.Close()

	preview, err := Importer{Fetcher: NewHTTPFetcher()}.Preview(context.Background(), ImportRequest{
		URLs:               []string{"https://raw.githubusercontent.com/o/r/main/main.ini"},
		AllowPrivate:       true,
		GitHubMirrorPrefix: mirror.URL + "/",
	})
	if err == nil {
		t.Fatalf("mirror failure = nil error")
	}
	requireCode(t, preview.Diagnostics, CodeFetch)
	if requests != 1 {
		t.Fatalf("mirror requests = %d, want exactly one (no fallback)", requests)
	}
}

// TestImportLeavesNonGitHubURLsUntouched verifies the rewrite boundary with a
// canned fetcher: only GitHub file URLs reach the target prefix, everything
// else is requested as-is.
func TestImportLeavesNonGitHubURLsUntouched(t *testing.T) {
	const prefix = "https://mirror.example/gh/"
	fetcher := &fakeFetcher{responses: map[string][]byte{
		"https://cfg.example.test/main.ini": urlImportResponse(
			"custom_proxy_group=Proxy`select`.*",
			"ruleset=Proxy,[]FINAL"),
		prefix + "https://raw.githubusercontent.com/o/r/main/other.ini": urlImportResponse(
			"custom_proxy_group=Other`select`[]DIRECT"),
	}}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
		URLs:               []string{"https://cfg.example.test/main.ini", "https://raw.githubusercontent.com/o/r/main/other.ini"},
		GitHubMirrorPrefix: prefix,
	})
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	// The first URL is the entry; the remaining URLs are layers pulled before
	// it. Only the GitHub file reference is rewritten.
	got := map[string]int{}
	for _, reference := range fetcher.requested {
		got[reference]++
	}
	want := []string{
		"https://cfg.example.test/main.ini",
		prefix + "https://raw.githubusercontent.com/o/r/main/other.ini",
	}
	if len(fetcher.requested) != len(want) {
		t.Fatalf("fetched references = %v, want %v", fetcher.requested, want)
	}
	for _, reference := range want {
		if got[reference] != 1 {
			t.Fatalf("fetched references = %v, want %v", fetcher.requested, want)
		}
	}
	if len(preview.Routing.Groups) != 2 {
		t.Fatalf("groups = %+v", preview.Routing.Groups)
	}
}

// TestImportRejectsInvalidMirrorPrefix verifies an invalid configured prefix
// fails the import with a blocking diagnostic instead of being ignored.
func TestImportRejectsInvalidMirrorPrefix(t *testing.T) {
	fetcher := &fakeFetcher{responses: map[string][]byte{}}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
		URLs:               []string{"https://raw.githubusercontent.com/o/r/main/main.ini"},
		GitHubMirrorPrefix: "https://mirror.example/?token=1",
	})
	if err == nil {
		t.Fatalf("invalid mirror prefix = nil error")
	}
	diag := requireCode(t, preview.Diagnostics, CodeFetch)
	if !strings.Contains(diag.Message, "github_mirror_prefix") {
		t.Fatalf("diagnostic = %+v, want the github_mirror_prefix constraint", diag)
	}
	if len(fetcher.requested) != 0 {
		t.Fatalf("invalid prefix still fetched %v", fetcher.requested)
	}
}

// TestImportMirrorErrorDoesNotLeakPrefixCredentials verifies that userinfo in a
// mirror prefix never reaches import diagnostics.
func TestImportMirrorErrorDoesNotLeakPrefixCredentials(t *testing.T) {
	preview, err := Importer{Fetcher: NewHTTPFetcher()}.Preview(context.Background(), ImportRequest{
		URLs:               []string{"https://raw.githubusercontent.com/o/r/main/main.ini"},
		AllowPrivate:       true,
		GitHubMirrorPrefix: "http://mirror-user:super-secret@127.0.0.1:1/",
	})
	if err == nil {
		t.Fatalf("unreachable mirror = nil error")
	}
	rendered := formatDiagnostics(preview.Diagnostics) + err.Error()
	for _, secret := range []string{"mirror-user", "super-secret"} {
		if strings.Contains(rendered, secret) {
			t.Fatalf("diagnostics leak mirror credentials %q: %s", secret, rendered)
		}
	}
	requireCode(t, preview.Diagnostics, CodeFetch)
}

// TestImportMirrorTargetsControl pins the import-side scope: a custom host is
// rewritten only when listed, and an explicit empty list disables every rewrite
// even with a prefix configured.
func TestImportMirrorTargetsControl(t *testing.T) {
	const prefix = "https://mirror.example/gh/"
	entryContent := urlImportResponse(
		"custom_proxy_group=Proxy`select`.*",
		"ruleset=Proxy,[]FINAL")
	cases := []struct {
		name        string
		url         string
		targets     []string
		wantFetched string
	}{
		{
			name:        "custom host in scope is rewritten",
			url:         "https://cfg.example.test/main.ini",
			targets:     []string{"cfg.example.test"},
			wantFetched: prefix + "https://cfg.example.test/main.ini",
		},
		{
			name:        "empty scope disables every rewrite",
			url:         "https://cfg.example.test/main.ini",
			targets:     []string{},
			wantFetched: "https://cfg.example.test/main.ini",
		},
		{
			name:        "github default host is rewritten with nil scope",
			url:         "https://raw.githubusercontent.com/o/r/main/main.ini",
			targets:     nil,
			wantFetched: prefix + "https://raw.githubusercontent.com/o/r/main/main.ini",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fetcher := &fakeFetcher{responses: map[string][]byte{
				"https://cfg.example.test/main.ini":                            entryContent,
				prefix + "https://cfg.example.test/main.ini":                   entryContent,
				prefix + "https://raw.githubusercontent.com/o/r/main/main.ini": entryContent,
			}}
			preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
				URLs:                []string{tc.url},
				GitHubMirrorPrefix:  prefix,
				GitHubMirrorTargets: tc.targets,
			})
			if err != nil {
				t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
			}
			if len(fetcher.requested) != 1 || fetcher.requested[0] != tc.wantFetched {
				t.Fatalf("fetched references = %v, want [%s]", fetcher.requested, tc.wantFetched)
			}
		})
	}
}

// TestImportRejectsInvalidMirrorTargets verifies an invalid configured scope
// fails the import with a blocking diagnostic instead of being ignored.
func TestImportRejectsInvalidMirrorTargets(t *testing.T) {
	fetcher := &fakeFetcher{responses: map[string][]byte{}}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
		URLs:                []string{"https://raw.githubusercontent.com/o/r/main/main.ini"},
		GitHubMirrorPrefix:  "https://mirror.example/gh/",
		GitHubMirrorTargets: []string{"*.github.com"},
	})
	if err == nil {
		t.Fatalf("invalid mirror targets = nil error")
	}
	diag := requireCode(t, preview.Diagnostics, CodeFetch)
	if !strings.Contains(diag.Message, "github_mirror_targets") {
		t.Fatalf("diagnostic = %+v, want the github_mirror_targets constraint", diag)
	}
	if len(fetcher.requested) != 0 {
		t.Fatalf("invalid targets still fetched %v", fetcher.requested)
	}
}
