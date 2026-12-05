package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// disableProfile flips the stored profile to disabled.
func disableProfile(t *testing.T, env *testEnv, id string) {
	t.Helper()
	profile, err := env.store.GetProfile(context.Background(), id)
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	profile.Enabled = false
	if err := env.store.UpdateProfile(context.Background(), profile); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
}

// assertProfileDisabled pins the stable disabled-profile failure contract: a
// conflict-classified failure with the PROFILE_DISABLED code, a readable
// message and the matching diagnostic.
func assertProfileDisabled(t *testing.T, err error) *Failure {
	t.Helper()
	failure := assertKind(t, err, KindConflict)
	if failure.Code != "PROFILE_DISABLED" {
		t.Fatalf("disabled profile code = %q, want PROFILE_DISABLED", failure.Code)
	}
	if !strings.Contains(failure.Message, "disabled") {
		t.Fatalf("disabled profile message = %q", failure.Message)
	}
	found := false
	for _, diag := range failure.Diagnostics {
		if diag.Code == "PROFILE_DISABLED" && diag.Severity == domain.SeverityError {
			found = true
		}
	}
	if !found {
		t.Fatalf("disabled profile diagnostics = %+v", failure.Diagnostics)
	}
	return failure
}

func TestDisabledProfileBlocksPreviewRefreshAndSubscription(t *testing.T) {
	env, token := subscriptionEnv(t, domain.OutputModeInline)
	disableProfile(t, env, "router")

	if _, err := env.service.PreviewProfile(context.Background(), "router", nil); err == nil {
		t.Fatalf("preview of a disabled profile succeeded")
	} else {
		assertProfileDisabled(t, err)
	}
	if _, err := env.service.RefreshProfile(context.Background(), "router"); err == nil {
		t.Fatalf("refresh of a disabled profile succeeded")
	} else {
		assertProfileDisabled(t, err)
	}
	if _, err := env.service.Subscription(context.Background(), "router", token); err == nil {
		t.Fatalf("subscription of a disabled profile succeeded")
	} else {
		assertProfileDisabled(t, err)
	}

	// Nothing was fetched, generated or published for a disabled profile.
	if env.generator.callCount() != 0 {
		t.Fatalf("generator calls = %d, want 0", env.generator.callCount())
	}
	if _, err := env.store.GetCurrentConfig(context.Background(), "router"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("disabled profile published a current config: %v", err)
	}

	// Admin reads and edits still work: the profile must be re-enableable.
	detail, err := env.service.Profile(context.Background(), "router")
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if detail.Enabled {
		t.Fatalf("disabled profile reported enabled")
	}
	updated, err := env.service.UpdateProfile(context.Background(), "router", ProfileInput{Enabled: ptr(true)})
	if err != nil {
		t.Fatalf("re-enable profile: %v", err)
	}
	if !updated.Enabled {
		t.Fatalf("re-enabled profile reported disabled")
	}
	if _, err := env.service.PreviewProfile(context.Background(), "router", nil); err != nil {
		t.Fatalf("preview after re-enable: %v", err)
	}
}

func TestDisabledProfileDraftPreview(t *testing.T) {
	env := newTestEnv(t)
	seedBasicProfile(t, env, domain.OutputModeInline)
	disableProfile(t, env, "router")

	// A draft that does not re-enable the profile stays blocked.
	if _, err := env.service.PreviewProfile(context.Background(), "router", &ProfileInput{Name: ptr("draft")}); err == nil {
		t.Fatalf("draft preview of a disabled profile succeeded")
	} else {
		assertProfileDisabled(t, err)
	}
	if env.generator.callCount() != 0 {
		t.Fatalf("generator calls = %d, want 0", env.generator.callCount())
	}

	// A draft that enables the profile in the same edit can be validated.
	preview, err := env.service.PreviewProfile(context.Background(), "router", &ProfileInput{Enabled: ptr(true)})
	if err != nil {
		t.Fatalf("enable draft preview: %v", err)
	}
	if !preview.OK {
		t.Fatalf("enable draft preview = %+v", preview)
	}

	// A draft may also disable an enabled profile; generation must stop.
	if _, err := env.service.PreviewProfile(context.Background(), "router", &ProfileInput{Enabled: ptr(false)}); err == nil {
		t.Fatalf("disabling draft preview succeeded")
	} else {
		assertProfileDisabled(t, err)
	}
}

func TestDisabledProfileBlocksProviderReads(t *testing.T) {
	env := newTestEnv(t)
	seedBasicProfile(t, env, domain.OutputModeProviders)
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.SubscriptionToken = "test-subscription-token"
	})
	result, err := env.service.RefreshProfile(context.Background(), "router")
	if err != nil {
		t.Fatalf("RefreshProfile: %v", err)
	}
	generation := result.Generation
	disableProfile(t, env, "router")

	if _, err := env.service.Provider(context.Background(), "router", generation, "vpn1", "test-subscription-token"); err == nil {
		t.Fatalf("provider read of a disabled profile succeeded")
	} else {
		assertProfileDisabled(t, err)
	}

	// Re-enabling restores the already-published provider document.
	if err := env.store.UpdateProfile(context.Background(), mustProfile(t, env, "router", true)); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	provider, err := env.service.Provider(context.Background(), "router", generation, "vpn1", "test-subscription-token")
	if err != nil {
		t.Fatalf("provider after re-enable: %v", err)
	}
	if len(provider.YAML) == 0 {
		t.Fatalf("provider content is empty after re-enable")
	}
}

// mustProfile loads one stored profile and forces its enabled state.
func mustProfile(t *testing.T, env *testEnv, id string, enabled bool) domain.Profile {
	t.Helper()
	profile, err := env.store.GetProfile(context.Background(), id)
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	profile.Enabled = enabled
	return profile
}

func TestPreviewProviderURLsAreMetadataOnly(t *testing.T) {
	env := newTestEnv(t)
	seedBasicProfile(t, env, domain.OutputModeProviders)

	preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if !preview.OK || len(preview.Providers) == 0 {
		t.Fatalf("preview = %+v", preview)
	}
	for _, provider := range preview.Providers {
		if provider.URL != "" {
			t.Fatalf("preview provider %q exposes unpublished URL %q", provider.SourceID, provider.URL)
		}
		if provider.Bytes == 0 || provider.Hash == "" {
			t.Fatalf("preview provider metadata incomplete: %+v", provider)
		}
	}
	// Published configurations keep the generation-scoped URL: the builder
	// closure still produces the URL refresh/subscription embed.
	request := env.generator.lastRequest()
	published := request.ProviderURL("vpn1")
	if !strings.Contains(published, "/p/router/") || !strings.Contains(published, string(request.Generation)) {
		t.Fatalf("generator provider URL = %q generation = %q", published, request.Generation)
	}
	if !strings.Contains(published, "token=test-token") {
		t.Fatalf("generator provider URL misses the subscription token: %q", published)
	}
}
