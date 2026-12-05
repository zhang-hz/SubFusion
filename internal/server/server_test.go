package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const indexHTML = "<!doctype html><title>SubFusion</title><div id=root></div>"

func newWebDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "index.html"), indexHTML)
	writeFile(t, filepath.Join(dir, "app.js"), "console.log('app');")
	writeFile(t, filepath.Join(dir, "assets", "style.css"), "body{color:#000}")
	writeFile(t, filepath.Join(dir, "docs", "index.html"), "<title>docs</title>")
	return dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func doRequest(t *testing.T, handler http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
	return recorder
}

func decodeEnvelope(t *testing.T, recorder *httptest.ResponseRecorder) errorDetail {
	t.Helper()
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	var envelope errorEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error envelope %q: %v", recorder.Body.String(), err)
	}
	return envelope.Error
}

func TestHealthz(t *testing.T) {
	srv := &Server{WebDir: t.TempDir()}
	handler := srv.Handler()

	recorder := doRequest(t, handler, http.MethodGet, "/healthz")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	var payload map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode healthz: %v", err)
	}
	if len(payload) != 1 || payload["status"] != "ok" {
		t.Fatalf("healthz payload = %v, want minimal {status: ok}", payload)
	}
	if strings.Contains(recorder.Body.String(), "token") || strings.Contains(recorder.Body.String(), "dir") {
		t.Fatalf("healthz leaks internal state: %q", recorder.Body.String())
	}

	if recorder := doRequest(t, handler, http.MethodPost, "/healthz"); recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /healthz = %d, want 405", recorder.Code)
	}
}

func TestRoutePriorityOverStaticFiles(t *testing.T) {
	webDir := newWebDir(t)
	hit := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Seam", name)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(name))
		})
	}
	tests := []struct {
		target string
		seam   string
	}{
		{"/api", "api"},
		{"/api/sources", "api"},
		{"/sub/router.yaml?token=x", "subscription"},
		{"/p/router/gen/vpn1.yaml?token=x", "provider"},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			srv := &Server{WebDir: webDir}
			switch tt.seam {
			case "api":
				srv.API = hit("api")
			case "subscription":
				srv.Subscriptions = hit("subscription")
			case "provider":
				srv.Providers = hit("provider")
			}
			recorder := doRequest(t, srv.Handler(), http.MethodGet, tt.target)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", recorder.Code)
			}
			if got := recorder.Header().Get("X-Seam"); got != tt.seam {
				t.Fatalf("X-Seam = %q, want %q (static file shadowed the route?)", got, tt.seam)
			}
			if strings.Contains(recorder.Body.String(), "SubFusion") {
				t.Fatalf("request was served by the SPA fallback")
			}
		})
	}
}

func TestUnimplementedSeamsReturnEnvelope(t *testing.T) {
	webDir := newWebDir(t)
	handler := (&Server{WebDir: webDir}).Handler()
	for _, target := range []string{"/api", "/api/auth/login", "/sub/router.yaml", "/p/router/gen/vpn1.yaml"} {
		t.Run(target, func(t *testing.T) {
			recorder := doRequest(t, handler, http.MethodGet, target)
			if recorder.Code != http.StatusNotImplemented {
				t.Fatalf("status = %d, want 501", recorder.Code)
			}
			detail := decodeEnvelope(t, recorder)
			if detail.Code != CodeNotImplemented || !strings.Contains(detail.Message, "not implemented") {
				t.Fatalf("envelope = %+v", detail)
			}
			if strings.Contains(recorder.Body.String(), "SubFusion") {
				t.Fatalf("unimplemented seam served the SPA fallback")
			}
		})
	}
}

func TestStaticFilesAndSPAFallback(t *testing.T) {
	webDir := newWebDir(t)
	handler := (&Server{WebDir: webDir}).Handler()

	recorder := doRequest(t, handler, http.MethodGet, "/")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "SubFusion") {
		t.Fatalf("GET / = %d %q", recorder.Code, recorder.Body.String())
	}
	recorder = doRequest(t, handler, http.MethodGet, "/app.js")
	if recorder.Code != http.StatusOK || recorder.Body.String() != "console.log('app');" {
		t.Fatalf("GET /app.js = %d %q", recorder.Code, recorder.Body.String())
	}
	recorder = doRequest(t, handler, http.MethodGet, "/assets/style.css")
	if recorder.Code != http.StatusOK || recorder.Body.String() != "body{color:#000}" {
		t.Fatalf("GET /assets/style.css = %d %q", recorder.Code, recorder.Body.String())
	}
	recorder = doRequest(t, handler, http.MethodGet, "/docs/")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "docs") {
		t.Fatalf("GET /docs/ = %d %q", recorder.Code, recorder.Body.String())
	}
	// Unknown SPA route falls back to the root index.html.
	recorder = doRequest(t, handler, http.MethodGet, "/profiles/router")
	if recorder.Code != http.StatusOK || recorder.Body.String() != indexHTML {
		t.Fatalf("GET /profiles/router = %d %q", recorder.Code, recorder.Body.String())
	}
	// HEAD is supported without a body.
	recorder = doRequest(t, handler, http.MethodHead, "/app.js")
	if recorder.Code != http.StatusOK || recorder.Body.Len() != 0 {
		t.Fatalf("HEAD /app.js = %d body=%q", recorder.Code, recorder.Body.String())
	}
}

func TestStaticRejectsTraversal(t *testing.T) {
	webDir := newWebDir(t)
	handler := (&Server{WebDir: webDir}).Handler()
	for _, target := range []string{
		"/../etc/passwd",
		"/%2e%2e/%2e%2e/etc/passwd",
		"/..%2f..%2fetc/passwd",
		"/assets/../../etc/passwd",
	} {
		t.Run(target, func(t *testing.T) {
			recorder := doRequest(t, handler, http.MethodGet, target)
			body := recorder.Body.String()
			if strings.Contains(body, "root:") {
				t.Fatalf("traversal leaked host files: %q", body)
			}
			if recorder.Code == http.StatusOK && body != indexHTML {
				t.Fatalf("traversal served unexpected content %q", body)
			}
		})
	}
}

func TestStaticMissingWebDir(t *testing.T) {
	srv := &Server{WebDir: filepath.Join(t.TempDir(), "missing")}
	handler := srv.Handler()
	if recorder := doRequest(t, handler, http.MethodGet, "/"); recorder.Code != http.StatusNotFound {
		t.Fatalf("GET / without web dir = %d, want 404", recorder.Code)
	}
	if recorder := doRequest(t, handler, http.MethodGet, "/app.js"); recorder.Code != http.StatusNotFound {
		t.Fatalf("GET /app.js without web dir = %d, want 404", recorder.Code)
	}
	if recorder := doRequest(t, handler, http.MethodGet, "/healthz"); recorder.Code != http.StatusOK {
		t.Fatalf("healthz unavailable without web dir: %d", recorder.Code)
	}
	if recorder := doRequest(t, handler, http.MethodGet, "/api/sources"); recorder.Code != http.StatusNotImplemented {
		t.Fatalf("api unavailable without web dir: %d", recorder.Code)
	}
}

func TestStaticMethodNotAllowed(t *testing.T) {
	handler := (&Server{WebDir: newWebDir(t)}).Handler()
	recorder := doRequest(t, handler, http.MethodPost, "/app.js")
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /app.js = %d, want 405", recorder.Code)
	}
	if got := recorder.Header().Get("Allow"); got != "GET, HEAD" {
		t.Fatalf("Allow = %q", got)
	}
	if detail := decodeEnvelope(t, recorder); detail.Code != CodeMethodNotAllowed {
		t.Fatalf("envelope = %+v", detail)
	}
}

func TestPanicRecovery(t *testing.T) {
	var logBuffer bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuffer, nil))
	srv := &Server{
		WebDir: newWebDir(t),
		Logger: logger,
		API: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic("boom")
		}),
	}
	recorder := doRequest(t, srv.Handler(), http.MethodGet, "/api/secret?token=do-not-log")
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("panicking handler status = %d, want 500", recorder.Code)
	}
	detail := decodeEnvelope(t, recorder)
	if detail.Code != CodeInternal || strings.Contains(detail.Message, "boom") {
		t.Fatalf("panic details leaked: %+v", detail)
	}
	logged := logBuffer.String()
	if !strings.Contains(logged, "panic serving request") || !strings.Contains(logged, "boom") {
		t.Fatalf("panic was not logged: %q", logged)
	}
	if strings.Contains(logged, "token=do-not-log") {
		t.Fatalf("log contains request query: %q", logged)
	}
}

func TestCleanURLPath(t *testing.T) {
	cases := map[string]string{
		"/":                 "/",
		"/app.js":           "/app.js",
		"/a/../b":           "/b",
		"//double//slash":   "/double/slash",
		"/../../etc/passwd": "/etc/passwd",
	}
	for input, want := range cases {
		got, ok := cleanURLPath(input)
		if !ok || got != want {
			t.Errorf("cleanURLPath(%q) = %q, %v; want %q", input, got, ok, want)
		}
	}
	if _, ok := cleanURLPath("/valid\x00nul"); ok {
		t.Fatalf("NUL path accepted")
	}
}
