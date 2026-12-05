package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"subfusion/internal/app"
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
		Validation        *struct {
			OutputMode string `json:"output_mode"`
			InternalOK bool   `json:"internal_ok"`
			MihomoOK   bool   `json:"mihomo_ok"`
			Mihomo     struct {
				Version  string `json:"version"`
				ExitCode int    `json:"exit_code"`
			} `json:"mihomo"`
		} `json:"validation"`
	}
	decodeJSON(t, recorder, &refresh)
	if refresh.Status != "published" || refresh.Generation == "" || refresh.CurrentGeneration != refresh.Generation || refresh.Stale {
		t.Fatalf("refresh = %+v", refresh)
	}
	if refresh.Validation == nil || refresh.Validation.OutputMode != "inline" || !refresh.Validation.InternalOK || !refresh.Validation.MihomoOK {
		t.Fatalf("refresh validation = %+v", refresh.Validation)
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

// previewValidation decodes the documented validation block of a preview.
type previewValidation struct {
	OK           bool   `json:"ok"`
	Generation   string `json:"generation"`
	GenerationMS int64  `json:"generation_ms"`
	Validation   *struct {
		OutputMode string `json:"output_mode"`
		InternalOK bool   `json:"internal_ok"`
		MihomoOK   bool   `json:"mihomo_ok"`
		Mihomo     struct {
			Version    string `json:"version"`
			ExitCode   int    `json:"exit_code"`
			TimedOut   bool   `json:"timed_out"`
			Output     string `json:"output"`
			DurationMS int64  `json:"duration_ms"`
		} `json:"mihomo"`
		ProviderMihomo *struct {
			Version  string `json:"version"`
			ExitCode int    `json:"exit_code"`
			Output   string `json:"output"`
		} `json:"provider_mihomo"`
		CheckedAt   string `json:"checked_at"`
		InternalMS  int64  `json:"internal_ms"`
		Diagnostics []struct {
			Code string `json:"code"`
		} `json:"diagnostics"`
	} `json:"validation"`
}

// previewValidationReport runs one preview and decodes the validation block.
func previewValidationReport(t *testing.T, env *testServer) previewValidation {
	t.Helper()
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/router/preview", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var preview previewValidation
	decodeJSON(t, recorder, &preview)
	return preview
}

// TestPreviewValidationInlinePass verifies the full inline success report.
func TestPreviewValidationInlinePass(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)

	preview := previewValidationReport(t, env)
	if !preview.OK || preview.Generation == "" {
		t.Fatalf("preview ok=%v generation=%q", preview.OK, preview.Generation)
	}
	validation := preview.Validation
	if validation == nil {
		t.Fatal("preview omitted the validation report")
	}
	if validation.OutputMode != "inline" || !validation.InternalOK || !validation.MihomoOK {
		t.Fatalf("validation = %+v", validation)
	}
	if validation.Mihomo.Version != "1.19.34" || validation.Mihomo.ExitCode != 0 || validation.Mihomo.TimedOut {
		t.Fatalf("mihomo = %+v", validation.Mihomo)
	}
	if validation.Mihomo.Output == "" || validation.CheckedAt == "" {
		t.Fatalf("mihomo output or checked_at missing: %+v", validation)
	}
	if validation.ProviderMihomo != nil {
		t.Fatalf("inline preview reported provider_mihomo: %+v", validation.ProviderMihomo)
	}
}

// TestPreviewValidationMihomoFailure verifies a rejected candidate exposes the
// failed external stage instead of a fabricated pass.
func TestPreviewValidationMihomoFailure(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	env.validator.validation = &app.ValidationResult{
		OK:               false,
		InternalOK:       true,
		MihomoOK:         false,
		MihomoRan:        true,
		Mihomo:           app.MihomoRun{Version: "1.19.34", ExitCode: 1, Output: "error: invalid rule", Duration: 30 * time.Millisecond},
		Diags:            domain.Diagnostics{{Severity: domain.SeverityError, Code: "MIMO_EXIT", Message: "mihomo -t rejected"}},
		CheckedAt:        cannedValidatedAt,
		InternalDuration: 4 * time.Millisecond,
	}

	preview := previewValidationReport(t, env)
	if preview.OK {
		t.Fatal("preview reported ok despite a mihomo rejection")
	}
	validation := preview.Validation
	if validation == nil {
		t.Fatal("preview omitted the validation report")
	}
	if !validation.InternalOK || validation.MihomoOK {
		t.Fatalf("validation = %+v", validation)
	}
	if validation.Mihomo.ExitCode != 1 || !strings.Contains(validation.Mihomo.Output, "invalid rule") {
		t.Fatalf("mihomo = %+v", validation.Mihomo)
	}
	if len(validation.Diagnostics) != 1 || validation.Diagnostics[0].Code != "MIMO_EXIT" {
		t.Fatalf("validation diagnostics = %+v", validation.Diagnostics)
	}
}

// TestPreviewValidationProviderSynthesisFailure verifies provider mode reports
// the fourth stage with its real exit code.
func TestPreviewValidationProviderSynthesisFailure(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeProviders)
	env.validator.validation = &app.ValidationResult{
		OK:                false,
		InternalOK:        true,
		MihomoOK:          true,
		MihomoRan:         true,
		Mihomo:            app.MihomoRun{Version: "1.19.34", ExitCode: 0, Output: "configuration file test is successful"},
		ProviderMihomoRan: true,
		ProviderMihomo:    app.MihomoRun{Version: "1.19.34", ExitCode: 1, Output: "error: proxy 0: server not found", Duration: 25 * time.Millisecond},
		Diags:             domain.Diagnostics{{Severity: domain.SeverityError, Code: "MIMO_EXIT", Message: "provider synthesis rejected"}},
		CheckedAt:         cannedValidatedAt,
	}

	preview := previewValidationReport(t, env)
	validation := preview.Validation
	if validation == nil {
		t.Fatal("preview omitted the validation report")
	}
	if validation.OutputMode != "providers" || !validation.MihomoOK {
		t.Fatalf("validation = %+v", validation)
	}
	provider := validation.ProviderMihomo
	if provider == nil {
		t.Fatal("provider_mihomo missing")
	}
	if provider.ExitCode != 1 || !strings.Contains(provider.Output, "server not found") {
		t.Fatalf("provider_mihomo = %+v", provider)
	}
}

// TestPreviewValidationInternalFailure verifies an internal failure reports the
// external stages as not run.
func TestPreviewValidationInternalFailure(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	env.validator.validation = &app.ValidationResult{
		OK:               false,
		InternalOK:       false,
		Diags:            domain.Diagnostics{{Severity: domain.SeverityError, Code: "REF_RULE_TARGET", Message: "rule target missing"}},
		CheckedAt:        cannedValidatedAt,
		InternalDuration: 3 * time.Millisecond,
	}

	preview := previewValidationReport(t, env)
	validation := preview.Validation
	if validation == nil {
		t.Fatal("preview omitted the validation report")
	}
	if validation.InternalOK || validation.MihomoOK {
		t.Fatalf("validation = %+v", validation)
	}
	if validation.Mihomo.Version != "" || validation.Mihomo.Output != "" || validation.Mihomo.DurationMS != 0 {
		t.Fatalf("unrun mihomo stage carries a result: %+v", validation.Mihomo)
	}
}

// TestPreviewValidationNotRun verifies a generation failure before validation
// omits the validation object entirely.
func TestPreviewValidationNotRun(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	env.generator.err = &app.DiagnosticError{
		Diagnostics: domain.Diagnostics{{Severity: domain.SeverityError, Code: "GEN_FAIL", Message: "generation failed"}},
		Err:         errors.New("generation failed"),
	}

	preview := previewValidationReport(t, env)
	if preview.OK {
		t.Fatal("preview reported ok despite a generation failure")
	}
	if preview.Validation != nil {
		t.Fatalf("generation failure fabricated a validation report: %+v", preview.Validation)
	}
}
