package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// setProfileEnabled flips the enabled flag of one stored profile.
func (e *testServer) setProfileEnabled(t *testing.T, id string, enabled bool) {
	t.Helper()
	profile, err := e.store.GetProfile(context.Background(), id)
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	profile.Enabled = enabled
	if err := e.store.UpdateProfile(context.Background(), profile); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
}

// TestDisabledProfileBlocksGenerationAPI pins the disabled-profile HTTP contract:
// admin generation endpoints, the subscription and provider endpoints all answer
// 409 with the stable PROFILE_DISABLED code and a readable diagnostic, and no
// generation runs or is published.
func TestDisabledProfileBlocksGenerationAPI(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	env.setProfileEnabled(t, "router", false)

	// The profile stays readable so the admin can re-enable it.
	recorder := env.authRequest(t, http.MethodGet, "/api/profiles/router", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("disabled profile detail = %d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = env.authRequest(t, http.MethodPost, "/api/profiles/router/preview", nil)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("disabled preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	detail := decodeFailure(t, recorder)
	if detail.Code != "PROFILE_DISABLED" || len(detail.Details) == 0 {
		t.Fatalf("disabled preview envelope = %+v", detail)
	}

	recorder = env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("disabled refresh = %d body=%s", recorder.Code, recorder.Body.String())
	}
	detail = decodeFailure(t, recorder)
	if detail.Code != "PROFILE_DISABLED" || len(detail.Details) == 0 {
		t.Fatalf("disabled refresh envelope = %+v", detail)
	}

	recorder = env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, nil)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("disabled subscription = %d body=%s", recorder.Code, recorder.Body.String())
	}
	detail = decodeFailure(t, recorder)
	if detail.Code != "PROFILE_DISABLED" {
		t.Fatalf("disabled subscription envelope = %+v", detail)
	}

	if env.generator.callCount() != 0 {
		t.Fatalf("generator calls = %d, want 0", env.generator.callCount())
	}
	if _, err := env.store.GetCurrentConfig(context.Background(), "router"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("disabled profile published a current config: %v", err)
	}

	// Re-enabling through the admin API restores preview and refresh.
	body := []byte(`{"enabled": true}`)
	recorder = env.authRequest(t, http.MethodPatch, "/api/profiles/router", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("re-enable = %d body=%s", recorder.Code, recorder.Body.String())
	}
	recorder = env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("refresh after re-enable = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

// TestDisabledProfileBlocksProviderEndpoint verifies the provider rows of an
// already-published generation are not served once the profile is disabled.
func TestDisabledProfileBlocksProviderEndpoint(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeProviders)
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("refresh = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var refresh struct {
		Generation string `json:"generation"`
	}
	decodeJSON(t, recorder, &refresh)
	target := "/p/router/" + refresh.Generation + "/vpn1.yaml?token=" + testSubToken
	if recorder = env.request(http.MethodGet, target, nil, nil); recorder.Code != http.StatusOK {
		t.Fatalf("provider before disable = %d", recorder.Code)
	}

	env.setProfileEnabled(t, "router", false)
	recorder = env.request(http.MethodGet, target, nil, nil)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("disabled provider = %d body=%s", recorder.Code, recorder.Body.String())
	}
	detail := decodeFailure(t, recorder)
	if detail.Code != "PROFILE_DISABLED" {
		t.Fatalf("disabled provider envelope = %+v", detail)
	}
}

// TestPreviewProviderURLsAreMetadataOnlyAPI pins that preview providers never
// advertise a URL for the unpublished preview generation.
func TestPreviewProviderURLsAreMetadataOnlyAPI(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeProviders)
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/router/preview", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var preview struct {
		OK        bool `json:"ok"`
		Providers []struct {
			SourceID string `json:"source_id"`
			URL      string `json:"url"`
			Bytes    int    `json:"bytes"`
		} `json:"providers"`
	}
	decodeJSON(t, recorder, &preview)
	if !preview.OK || len(preview.Providers) == 0 {
		t.Fatalf("preview = %+v", preview)
	}
	for _, provider := range preview.Providers {
		if provider.SourceID == "" || provider.Bytes == 0 {
			t.Fatalf("preview provider metadata incomplete: %+v", provider)
		}
		if provider.URL != "" {
			t.Fatalf("preview provider %q exposes unpublished URL %q", provider.SourceID, provider.URL)
		}
	}
	// The raw JSON must not carry a provider URL either.
	if strings.Contains(recorder.Body.String(), "/p/router/") {
		t.Fatalf("preview body advertises a provider path: %s", recorder.Body.String())
	}
}
