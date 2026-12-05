package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// runHealthcheckCLI runs one healthcheck invocation with an explicit environment.
func runHealthcheckCLI(t *testing.T, env []string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(append([]string{"healthcheck"}, args...), &out, &errOut, env)
	return code, out.String(), errOut.String()
}

func TestHealthcheckSucceedsOn2xx(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer server.Close()

	code, stdout, stderr := runHealthcheckCLI(t, []string{"SUBFUSION_HEALTH_URL=" + server.URL + "/healthz"})
	if code != 0 {
		t.Fatalf("healthcheck = %d stderr=%q", code, stderr)
	}
	if stdout != "" || stderr != "" {
		t.Fatalf("healthcheck output = %q %q, want silent success", stdout, stderr)
	}

	code, stdout, stderr = runHealthcheckCLI(t, []string{"SUBFUSION_HEALTH_URL=" + server.URL + "/healthz"}, "--json")
	if code != 0 || !strings.Contains(stdout, `"ok"`) || stderr != "" {
		t.Fatalf("json healthcheck = %d %q %q", code, stdout, stderr)
	}
}

func TestHealthcheckFailsOnNon2xx(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	code, _, stderr := runHealthcheckCLI(t, []string{"SUBFUSION_HEALTH_URL=" + server.URL + "/healthz"})
	if code != 1 {
		t.Fatalf("healthcheck 500 = %d, want 1", code)
	}
	if !strings.Contains(stderr, "HTTP 500") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestHealthcheckFailsOnUnreachableEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	endpoint := server.URL
	server.Close()

	code, stdout, stderr := runHealthcheckCLI(t, []string{"SUBFUSION_HEALTH_URL=" + endpoint + "/healthz"})
	if code != 1 {
		t.Fatalf("unreachable healthcheck = %d, want 1", code)
	}
	if stdout != "" || stderr == "" {
		t.Fatalf("unreachable output = %q %q", stdout, stderr)
	}
}

// TestHealthcheckDoesNotLeakURLOrCredentials pins the no-sensitive-output rule:
// the probe URL may carry deployment credentials and must never reach stdout,
// stderr or the returned message.
func TestHealthcheckDoesNotLeakURLOrCredentials(t *testing.T) {
	const secret = "secret-health-token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	probe := server.URL + "/healthz?token=" + secret

	code, stdout, stderr := runHealthcheckCLI(t, []string{"SUBFUSION_HEALTH_URL=" + probe})
	if code != 1 {
		t.Fatalf("healthcheck = %d, want 1", code)
	}
	combined := stdout + stderr
	if strings.Contains(combined, secret) || strings.Contains(combined, server.URL) {
		t.Fatalf("healthcheck leaked the probe URL: %q", combined)
	}
}

func TestHealthcheckRejectsNonHTTPURL(t *testing.T) {
	code, _, stderr := runHealthcheckCLI(t, []string{"SUBFUSION_HEALTH_URL=file:///etc/passwd"})
	if code != 1 {
		t.Fatalf("file scheme healthcheck = %d, want 1", code)
	}
	if !strings.Contains(stderr, "SUBFUSION_HEALTH_URL") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestHealthcheckRejectsUnexpectedArguments(t *testing.T) {
	code, _, stderr := runHealthcheckCLI(t, nil, "unexpected")
	if code != 2 || stderr == "" {
		t.Fatalf("unexpected argument = %d %q", code, stderr)
	}
}
