package legacyini

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// requireNoSecrets fails when any secret fragment reached the rendered preview
// diagnostics or error text.
func requireNoSecrets(t *testing.T, rendered string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(rendered, secret) {
			t.Fatalf("rendered diagnostics leak %q: %s", secret, rendered)
		}
	}
}

// closedLoopbackAddress reserves and immediately closes one loopback listener
// so a fetch to it fails at dial time with a transport error that renders the
// full request URL.
func closedLoopbackAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return address
}

// TestImportURLDisplayDropsQueryTokens pins that a saved import URL's query
// token still reaches the fetch target while the import tree and diagnostics
// only show the safe scheme/host/path form.
func TestImportURLDisplayDropsQueryTokens(t *testing.T) {
	var requestedQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		requestedQuery = request.URL.RawQuery
		_, _ = w.Write(urlImportResponse(
			"custom_proxy_group=Proxy`select`.*",
			"ruleset=Proxy,[]FINAL"))
	}))
	defer server.Close()

	entry := server.URL + "/imports/main.ini?token=supersecret"
	preview, err := Importer{}.Preview(context.Background(), ImportRequest{
		URLs:         []string{entry},
		AllowPrivate: true,
	})
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	if requestedQuery != "token=supersecret" {
		t.Fatalf("fetch query = %q, want the saved token to reach the upstream", requestedQuery)
	}
	safeEntry := server.URL + "/imports/main.ini"
	if preview.Tree.Ref != safeEntry || preview.Tree.Source != sourceURL {
		t.Fatalf("tree = %+v, want the safe URL label %q", preview.Tree, safeEntry)
	}
	requireNoSecrets(t, formatDiagnostics(preview.Diagnostics), "supersecret")
}

// TestImportFetchErrorRedactsCredentialsAndTokens pins that a dial error (which
// Go renders with the full request URL) cannot leak URL userinfo or a query
// token into diagnostics, while the safe URL and real transport failure stay
// visible.
func TestImportFetchErrorRedactsCredentialsAndTokens(t *testing.T) {
	address := closedLoopbackAddress(t)
	entry := "http://alice:supersecret@" + address + "/imports/main.ini?token=query-secret"
	preview, err := Importer{}.Preview(context.Background(), ImportRequest{
		URLs:         []string{entry},
		AllowPrivate: true,
	})
	if err == nil {
		t.Fatalf("unreachable upstream import succeeded; tree=%+v", preview.Tree)
	}
	requireCode(t, preview.Diagnostics, CodeFetch)
	rendered := formatDiagnostics(preview.Diagnostics) + " " + err.Error()
	requireNoSecrets(t, rendered, "alice", "supersecret", "query-secret")
	for _, fragment := range []string{"http://" + address + "/imports/main.ini", "fetch"} {
		if !strings.Contains(rendered, fragment) {
			t.Fatalf("diagnostics = %s, want real error detail %q", rendered, fragment)
		}
	}
}

// TestImportStatusErrorRedactsCredentialsAndTokens pins the HTTP status path:
// a 500 response still reports the real status and safe URL without leaking
// URL credentials or query tokens.
func TestImportStatusErrorRedactsCredentialsAndTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "upstream failed", http.StatusInternalServerError)
	}))
	defer server.Close()

	entry := strings.Replace(server.URL, "http://", "http://alice:supersecret@", 1) + "/imports/main.ini?token=query-secret"
	preview, err := Importer{}.Preview(context.Background(), ImportRequest{
		URLs:         []string{entry},
		AllowPrivate: true,
	})
	if err == nil {
		t.Fatalf("upstream 500 import succeeded; tree=%+v", preview.Tree)
	}
	requireCode(t, preview.Diagnostics, CodeFetch)
	rendered := formatDiagnostics(preview.Diagnostics) + " " + err.Error()
	requireNoSecrets(t, rendered, "alice", "supersecret", "query-secret")
	for _, fragment := range []string{server.URL + "/imports/main.ini", "500"} {
		if !strings.Contains(rendered, fragment) {
			t.Fatalf("diagnostics = %s, want real error detail %q", rendered, fragment)
		}
	}
}

// TestImportMirrorErrorRedactsSourceTokens pins that a failed mirror fetch
// (whose error renders prefix + original URL) cannot leak either mirror
// credentials or the original URL's query token.
func TestImportMirrorErrorRedactsSourceTokens(t *testing.T) {
	address := closedLoopbackAddress(t)
	prefix := "http://mirror-user:mirror-secret@" + address + "/"
	preview, err := Importer{}.Preview(context.Background(), ImportRequest{
		URLs:               []string{"https://raw.githubusercontent.com/o/r/main/main.ini?token=raw-secret"},
		AllowPrivate:       true,
		GitHubMirrorPrefix: prefix,
	})
	if err == nil {
		t.Fatalf("unreachable mirror import succeeded")
	}
	requireCode(t, preview.Diagnostics, CodeFetch)
	rendered := formatDiagnostics(preview.Diagnostics) + " " + err.Error()
	requireNoSecrets(t, rendered, "mirror-user", "mirror-secret", "raw-secret")
	if !strings.Contains(rendered, "https://raw.githubusercontent.com/o/r/main/main.ini") {
		t.Fatalf("diagnostics = %s, want the safe original URL display", rendered)
	}
}
