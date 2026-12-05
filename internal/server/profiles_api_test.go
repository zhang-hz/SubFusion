package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

func TestProfilesCRUDAPI(t *testing.T) {
	env := newTestServer(t)
	env.seedSource(t, "vpn1")
	env.seedRouting(t, "rt")

	// Missing required fields.
	body, _ := json.Marshal(map[string]any{"name": "x"})
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles", body)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing fields = %d body=%s", recorder.Code, recorder.Body.String())
	}

	// Unknown source => 422.
	body, _ = json.Marshal(map[string]any{
		"name":       "router",
		"source_ids": []string{"absent"},
		"routing_id": "rt",
		"output":     map[string]any{"mode": "inline"},
	})
	recorder = env.authRequest(t, http.MethodPost, "/api/profiles", body)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing source = %d body=%s", recorder.Code, recorder.Body.String())
	}

	body, _ = json.Marshal(map[string]any{
		"id":         "router",
		"name":       "Router",
		"source_ids": []string{"vpn1"},
		"routing_id": "rt",
		"output":     map[string]any{"mode": "inline"},
	})
	recorder = env.authRequest(t, http.MethodPost, "/api/profiles", body)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var created struct {
		ID          string   `json:"id"`
		SourceIDs   []string `json:"source_ids"`
		SourceCount int      `json:"source_count"`
		Output      struct {
			Mode     string `json:"mode"`
			Provider struct {
				Interval int `json:"interval"`
			} `json:"provider"`
		} `json:"output"`
	}
	decodeJSON(t, recorder, &created)
	if created.ID != "router" || created.SourceCount != 1 || created.Output.Mode != "inline" || created.Output.Provider.Interval != 3600 {
		t.Fatalf("created = %+v", created)
	}

	recorder = env.authRequest(t, http.MethodGet, "/api/profiles", nil)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"router"`) {
		t.Fatalf("list = %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/router", nil)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"source_ids"`) {
		t.Fatalf("detail = %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/absent", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("missing profile = %d", recorder.Code)
	}

	body, _ = json.Marshal(map[string]any{"name": "Router 2", "enabled": false})
	recorder = env.authRequest(t, http.MethodPatch, "/api/profiles/router", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("patch = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var patched struct {
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
	}
	decodeJSON(t, recorder, &patched)
	if patched.Name != "Router 2" || patched.Enabled {
		t.Fatalf("patched = %+v", patched)
	}

	recorder = env.authRequest(t, http.MethodDelete, "/api/profiles/router", nil)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("delete = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestProfilePreviewAndRefreshAPI(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)

	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/router/preview", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var preview struct {
		OK          bool   `json:"ok"`
		Config      string `json:"config"`
		Diagnostics []any  `json:"diagnostics"`
		DNSMatrix   []struct {
			Source string `json:"source"`
			Domain string `json:"domain"`
		} `json:"dns_matrix"`
		References []any `json:"references"`
		Providers  []any `json:"providers"`
		Stale      bool  `json:"stale"`
	}
	decodeJSON(t, recorder, &preview)
	if !preview.OK || preview.Config == "" || preview.Diagnostics == nil || preview.DNSMatrix == nil || preview.References == nil || preview.Providers == nil {
		t.Fatalf("preview = %+v", preview)
	}

	// Draft preview overrides the stored profile.
	body, _ := json.Marshal(map[string]any{"profile": map[string]any{"name": "Draft"}})
	recorder = env.authRequest(t, http.MethodPost, "/api/profiles/router/preview", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("draft preview = %d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("refresh = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var refresh struct {
		Status            string `json:"status"`
		Generation        string `json:"generation"`
		CurrentGeneration string `json:"current_generation"`
		Stale             bool   `json:"stale"`
		Diagnostics       []any  `json:"diagnostics"`
	}
	decodeJSON(t, recorder, &refresh)
	if refresh.Status != "published" || refresh.Generation == "" || refresh.CurrentGeneration != refresh.Generation || refresh.Stale {
		t.Fatalf("refresh = %+v", refresh)
	}

	// The profile detail now reports the current generation.
	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/router", nil)
	if !strings.Contains(recorder.Body.String(), refresh.Generation) {
		t.Fatalf("profile detail misses current generation: %s", recorder.Body.String())
	}
}

func TestRefreshValidationFailureReportsFailedStatus(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	env.validator.ok = false
	env.validator.diags = domain.Diagnostics{{Severity: domain.SeverityError, Code: "CFG_TYPE", Message: "bad type"}}
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("failed refresh status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var refresh struct {
		Status      string `json:"status"`
		Diagnostics []struct {
			Code string `json:"code"`
		} `json:"diagnostics"`
	}
	decodeJSON(t, recorder, &refresh)
	if refresh.Status != "failed" || len(refresh.Diagnostics) != 1 || refresh.Diagnostics[0].Code != "CFG_TYPE" {
		t.Fatalf("refresh = %+v", refresh)
	}
}

func TestPreviewUnavailableGeneration(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	env.service.Generator = nil
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/router/preview", nil)
	if recorder.Code != http.StatusNotImplemented {
		t.Fatalf("preview without generator = %d body=%s", recorder.Code, recorder.Body.String())
	}
	detail := decodeFailure(t, recorder)
	if detail.Code != "GEN_UNAVAILABLE" {
		t.Fatalf("envelope = %+v", detail)
	}
}

func TestProviderModeProfileAPI(t *testing.T) {
	env := newTestServer(t)
	env.seedSource(t, "vpn1")
	env.seedRouting(t, "rt")
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.PublicBaseURL = "https://sub.example.test"
	})

	// provider mode without public_base_url is rejected at create time.
	env.seedSettings(t, func(settings *domain.Settings) { settings.PublicBaseURL = "" })
	body, _ := json.Marshal(map[string]any{
		"id":         "router",
		"name":       "router",
		"source_ids": []string{"vpn1"},
		"routing_id": "rt",
		"output":     map[string]any{"mode": "providers"},
	})
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles", body)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("providers without base url = %d body=%s", recorder.Code, recorder.Body.String())
	}

	env.seedSettings(t, func(settings *domain.Settings) {
		settings.PublicBaseURL = "https://sub.example.test"
	})
	recorder = env.authRequest(t, http.MethodPost, "/api/profiles", body)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("providers profile = %d body=%s", recorder.Code, recorder.Body.String())
	}
	recorder = env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("refresh = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var refresh struct {
		Generation string `json:"generation"`
	}
	decodeJSON(t, recorder, &refresh)

	provider := env.request(http.MethodGet, "/p/router/"+refresh.Generation+"/vpn1.yaml", nil, nil)
	if provider.Code != http.StatusForbidden {
		t.Fatalf("provider without token = %d", provider.Code)
	}
}

func TestRefreshMissingProfile(t *testing.T) {
	env := newTestServer(t)
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/absent/refresh", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("refresh missing = %d", recorder.Code)
	}
}

var _ = context.Background
