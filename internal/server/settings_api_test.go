package server

import (
	"encoding/json"
	"net/http"
	"reflect"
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

// TestSettingsGitHubMirrorTargetsAPI pins the settings API contract for the
// mirror target scope: GET exposes the built-in defaults, PUT canonicalizes and
// stores a custom list, invalid hosts are 422 without changing the stored value,
// and an explicit empty array is returned as [] (mirror nothing).
func TestSettingsGitHubMirrorTargetsAPI(t *testing.T) {
	env := newTestServer(t)

	recorder := env.authRequest(t, http.MethodGet, "/api/settings", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET settings = %d", recorder.Code)
	}
	var settings map[string]any
	decodeJSON(t, recorder, &settings)
	defaults := map[string]any{
		"raw.githubusercontent.com":     true,
		"gist.githubusercontent.com":    true,
		"objects.githubusercontent.com": true,
		"codeload.github.com":           true,
		"media.githubusercontent.com":   true,
		"github.com":                    true,
	}
	defaultTargets, ok := settings["github_mirror_targets"].([]any)
	if !ok {
		t.Fatalf("GET github_mirror_targets = %v, want a list", settings["github_mirror_targets"])
	}
	if len(defaultTargets) != len(defaults) {
		t.Fatalf("GET github_mirror_targets = %v, want the built-in defaults", defaultTargets)
	}
	for _, target := range defaultTargets {
		if _, ok := defaults[target.(string)]; !ok {
			t.Fatalf("unexpected default target %v", target)
		}
	}

	recorder = env.authRequest(t, http.MethodPut, "/api/settings",
		mustJSON(t, map[string]any{"github_mirror_targets": []string{" Files.GH.Example ", "raw.githubusercontent.com", "files.gh.example"}}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT settings targets = %d body=%s", recorder.Code, recorder.Body.String())
	}
	decodeJSON(t, recorder, &settings)
	wantTargets := []any{"files.gh.example", "raw.githubusercontent.com"}
	if got, ok := settings["github_mirror_targets"].([]any); !ok || !reflect.DeepEqual(got, wantTargets) {
		t.Fatalf("PUT github_mirror_targets = %v, want %v", settings["github_mirror_targets"], wantTargets)
	}

	recorder = env.authRequest(t, http.MethodGet, "/api/settings", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET settings = %d", recorder.Code)
	}
	decodeJSON(t, recorder, &settings)
	if got, ok := settings["github_mirror_targets"].([]any); !ok || !reflect.DeepEqual(got, wantTargets) {
		t.Fatalf("GET github_mirror_targets = %v, want the stored value %v", settings["github_mirror_targets"], wantTargets)
	}

	for _, invalid := range [][]string{{"https://github.com"}, {"github.com:443"}, {"github.com/o/r"}, {"*.github.com"}, {""}} {
		recorder = env.authRequest(t, http.MethodPut, "/api/settings",
			mustJSON(t, map[string]any{"github_mirror_targets": invalid}))
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid targets %v status = %d, want 422 (body=%s)", invalid, recorder.Code, recorder.Body.String())
		}
		if failure := decodeFailure(t, recorder); failure.Code != "SETTINGS_INVALID" {
			t.Fatalf("invalid targets %v error code = %q, want SETTINGS_INVALID", invalid, failure.Code)
		}
	}
	// The rejected updates must not replace the configured scope.
	recorder = env.authRequest(t, http.MethodGet, "/api/settings", nil)
	decodeJSON(t, recorder, &settings)
	if got, ok := settings["github_mirror_targets"].([]any); !ok || !reflect.DeepEqual(got, wantTargets) {
		t.Fatalf("targets after rejected update = %v, want %v", settings["github_mirror_targets"], wantTargets)
	}

	// An explicit empty array disables mirroring and must be returned as [].
	recorder = env.authRequest(t, http.MethodPut, "/api/settings",
		mustJSON(t, map[string]any{"github_mirror_targets": []string{}}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("clear targets = %d body=%s", recorder.Code, recorder.Body.String())
	}
	decodeJSON(t, recorder, &settings)
	cleared, ok := settings["github_mirror_targets"].([]any)
	if !ok || cleared == nil || len(cleared) != 0 {
		t.Fatalf("cleared github_mirror_targets = %v, want []", settings["github_mirror_targets"])
	}
	recorder = env.authRequest(t, http.MethodGet, "/api/settings", nil)
	decodeJSON(t, recorder, &settings)
	reloaded, ok := settings["github_mirror_targets"].([]any)
	if !ok || reloaded == nil || len(reloaded) != 0 {
		t.Fatalf("reloaded github_mirror_targets = %v, want []", settings["github_mirror_targets"])
	}

	// The mirror prefix and its scope are independent settings.
	recorder = env.authRequest(t, http.MethodPut, "/api/settings",
		mustJSON(t, map[string]any{"github_mirror_prefix": "https://ghproxy.example"}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("set prefix = %d body=%s", recorder.Code, recorder.Body.String())
	}
	decodeJSON(t, recorder, &settings)
	if settings["github_mirror_prefix"] != "https://ghproxy.example/" {
		t.Fatalf("prefix = %v", settings["github_mirror_prefix"])
	}
	if got, ok := settings["github_mirror_targets"].([]any); !ok || got == nil || len(got) != 0 {
		t.Fatalf("prefix update changed the scope: %v", settings["github_mirror_targets"])
	}
}
