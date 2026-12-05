package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestSettingsGitHubMirrorPrefixAPI pins the settings API contract for the
// GitHub mirror prefix: a valid value is stored in canonical form and returned
// by GET, an invalid value is a 422 failure, and a rejected update leaves the
// previous value intact.
func TestSettingsGitHubMirrorPrefixAPI(t *testing.T) {
	env := newTestServer(t)

	recorder := env.authRequest(t, http.MethodPut, "/api/settings",
		mustJSON(t, map[string]any{"github_mirror_prefix": "https://ghproxy.example"}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT settings = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var settings map[string]any
	decodeJSON(t, recorder, &settings)
	if got := settings["github_mirror_prefix"]; got != "https://ghproxy.example/" {
		t.Fatalf("PUT response github_mirror_prefix = %v, want the normalized prefix", got)
	}

	recorder = env.authRequest(t, http.MethodGet, "/api/settings", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET settings = %d", recorder.Code)
	}
	decodeJSON(t, recorder, &settings)
	if got := settings["github_mirror_prefix"]; got != "https://ghproxy.example/" {
		t.Fatalf("GET github_mirror_prefix = %v, want the stored normalized prefix", got)
	}

	recorder = env.authRequest(t, http.MethodPut, "/api/settings",
		mustJSON(t, map[string]any{"github_mirror_prefix": "https://ghproxy.example/?token=1"}))
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid prefix status = %d, want 422 (body=%s)", recorder.Code, recorder.Body.String())
	}
	failure := decodeFailure(t, recorder)
	if failure.Code != "SETTINGS_INVALID" {
		t.Fatalf("invalid prefix error code = %q, want SETTINGS_INVALID", failure.Code)
	}

	// The rejected update must not replace the configured value.
	recorder = env.authRequest(t, http.MethodGet, "/api/settings", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET settings after rejected update = %d", recorder.Code)
	}
	var stored struct {
		GitHubMirrorPrefix string `json:"github_mirror_prefix"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &stored); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if stored.GitHubMirrorPrefix != "https://ghproxy.example/" {
		t.Fatalf("prefix after rejected update = %q", stored.GitHubMirrorPrefix)
	}

	// Clearing the prefix disables mirroring.
	recorder = env.authRequest(t, http.MethodPut, "/api/settings",
		mustJSON(t, map[string]any{"github_mirror_prefix": ""}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("clear prefix = %d body=%s", recorder.Code, recorder.Body.String())
	}
	decodeJSON(t, recorder, &settings)
	if got := settings["github_mirror_prefix"]; got != "" {
		t.Fatalf("cleared prefix = %v, want empty", got)
	}
}
