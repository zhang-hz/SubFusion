package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// seedBasicProfile seeds one source, one routing and one inline profile.
func seedBasicProfile(t *testing.T, env *testEnv, mode domain.OutputMode) domain.Profile {
	t.Helper()
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", testRoutingYAML)
	if mode == domain.OutputModeProviders {
		env.seedSettings(t, func(settings *domain.Settings) {
			settings.PublicBaseURL = "https://sub.example.test"
			settings.SubscriptionToken = "test-token"
		})
	}
	return env.seedProfile(t, "router", []string{"vpn1"}, "rt", mode)
}

func TestProfileCRUD(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", testRoutingYAML)

	created, err := env.service.CreateProfile(ctx, ProfileInput{
		Name:      ptr("Router"),
		SourceIDs: ptr([]string{"vpn1"}),
		RoutingID: ptr("rt"),
		Output:    &ProfileOutputInput{Mode: ptr("inline")},
	})
	if err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	if created.ID == "" || created.SourceCount != 1 || created.RoutingID != "rt" {
		t.Fatalf("created = %+v", created)
	}
	if created.Output.Mode != domain.OutputModeInline || created.Output.Provider.Interval != 3600 {
		t.Fatalf("output = %+v", created.Output)
	}
	if created.SubscriptionURL != "" {
		t.Fatalf("subscription url without base = %q", created.SubscriptionURL)
	}

	env.seedSettings(t, func(settings *domain.Settings) {
		settings.PublicBaseURL = "https://sub.example.test"
		settings.SubscriptionToken = "test-token"
	})
	detail, err := env.service.Profile(ctx, created.ID)
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if want := "https://sub.example.test/sub/" + created.ID + ".yaml?token=test-token"; detail.SubscriptionURL != want {
		t.Fatalf("subscription_url = %q, want %q", detail.SubscriptionURL, want)
	}

	updated, err := env.service.UpdateProfile(ctx, created.ID, ProfileInput{Name: ptr("Router 2"), Enabled: ptr(false)})
	if err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	if updated.Name != "Router 2" || updated.Enabled {
		t.Fatalf("updated = %+v", updated)
	}
	if len(updated.SourceIDs) != 1 {
		t.Fatalf("partial update lost source_ids: %+v", updated)
	}

	if err := env.service.DeleteProfile(ctx, created.ID); err != nil {
		t.Fatalf("DeleteProfile: %v", err)
	}
	if _, err := env.service.Profile(ctx, created.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted profile read = %v", err)
	}
}

func TestProfileValidation(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", testRoutingYAML)

	_, err := env.service.CreateProfile(ctx, ProfileInput{Name: ptr("x"), SourceIDs: ptr([]string{"vpn1"})})
	assertKind(t, err, KindBadRequest)

	_, err = env.service.CreateProfile(ctx, ProfileInput{
		Name:      ptr("x"),
		SourceIDs: ptr([]string{"missing"}),
		RoutingID: ptr("rt"),
		Output:    &ProfileOutputInput{Mode: ptr("inline")},
	})
	failure := assertKind(t, err, KindInvalid)
	if failure.Code != "PROFILE_SOURCE" {
		t.Fatalf("code = %q", failure.Code)
	}

	_, err = env.service.CreateProfile(ctx, ProfileInput{
		Name:      ptr("x"),
		SourceIDs: ptr([]string{"vpn1"}),
		RoutingID: ptr("missing"),
		Output:    &ProfileOutputInput{Mode: ptr("inline")},
	})
	failure = assertKind(t, err, KindInvalid)
	if failure.Code != "PROFILE_ROUTING" {
		t.Fatalf("code = %q", failure.Code)
	}

	_, err = env.service.CreateProfile(ctx, ProfileInput{
		Name:      ptr("x"),
		SourceIDs: ptr([]string{"vpn1"}),
		RoutingID: ptr("rt"),
		Output:    &ProfileOutputInput{Mode: ptr("providers")},
	})
	failure = assertKind(t, err, KindInvalid)
	if failure.Code != "PUBLIC_BASE_URL" {
		t.Fatalf("providers without public base code = %q", failure.Code)
	}

	env.seedSettings(t, func(settings *domain.Settings) { settings.PublicBaseURL = "https://sub.example.test" })
	if _, err := env.service.CreateProfile(ctx, ProfileInput{
		Name:      ptr("x"),
		SourceIDs: ptr([]string{"vpn1"}),
		RoutingID: ptr("rt"),
		Output:    &ProfileOutputInput{Mode: ptr("providers")},
	}); err != nil {
		t.Fatalf("providers profile: %v", err)
	}

	_, err = env.service.CreateProfile(ctx, ProfileInput{
		Name:      ptr(""),
		SourceIDs: ptr([]string{"vpn1"}),
		RoutingID: ptr("rt"),
		Output:    &ProfileOutputInput{Mode: ptr("inline")},
		Base:      ptr("dns: [unclosed"),
	})
	assertKind(t, err, KindInvalid)
}

func TestPreviewProfile(t *testing.T) {
	env := newTestEnv(t)
	seedBasicProfile(t, env, domain.OutputModeInline)

	preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if !preview.OK || preview.Config != "mixed-port: 7890\n" || preview.Stale {
		t.Fatalf("preview = %+v", preview)
	}
	if len(preview.DNSMatrix) != 1 || preview.DNSMatrix[0].Domain != "node.a.test" {
		t.Fatalf("dns matrix = %+v", preview.DNSMatrix)
	}
	if len(preview.References) != 1 || preview.References[0].Status != "rewritten" {
		t.Fatalf("references = %+v", preview.References)
	}
	if preview.Diagnostics == nil {
		t.Fatalf("diagnostics should serialize as an array")
	}
	request := env.generator.lastRequest()
	if request.SourceDefinitions["vpn1"].ID != "vpn1" || request.SourceDefinitions["vpn1"].Prefix != "[vpn1] " {
		t.Fatalf("source definitions not passed to the generator: %+v", request.SourceDefinitions)
	}
	// Preview must not publish.
	if _, err := env.store.GetCurrentConfig(context.Background(), "router"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("preview published a current config: %v", err)
	}

	draftPreview, err := env.service.PreviewProfile(context.Background(), "router", &ProfileInput{Name: ptr("draft")})
	if err != nil {
		t.Fatalf("draft PreviewProfile: %v", err)
	}
	if !draftPreview.OK {
		t.Fatalf("draft preview = %+v", draftPreview)
	}
	if env.generator.lastRequest().Profile.Name != "draft" {
		t.Fatalf("draft profile was not applied: %+v", env.generator.lastRequest().Profile)
	}
}

func TestPreviewGenerationFailureReturnsDiagnostics(t *testing.T) {
	env := newTestEnv(t)
	seedBasicProfile(t, env, domain.OutputModeInline)
	env.validator.ok = false
	env.validator.diags = domain.Diagnostics{errDiagnostic("REF_RULE_TARGET", domain.ScopeRender, "rule target missing")}

	preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if preview.OK {
		t.Fatalf("preview reported ok despite validation failure")
	}
	if len(preview.Diagnostics) != 1 || preview.Diagnostics[0].Code != "REF_RULE_TARGET" {
		t.Fatalf("diagnostics = %+v", preview.Diagnostics)
	}
}

func TestRefreshProfilePublishesAndServesCurrent(t *testing.T) {
	env := newTestEnv(t)
	seedBasicProfile(t, env, domain.OutputModeInline)

	result, err := env.service.RefreshProfile(context.Background(), "router")
	if err != nil {
		t.Fatalf("RefreshProfile: %v", err)
	}
	if result.Status != "published" || result.Generation == "" || result.CurrentGeneration != result.Generation {
		t.Fatalf("refresh result = %+v", result)
	}
	current, err := env.store.GetCurrentConfig(context.Background(), "router")
	if err != nil {
		t.Fatalf("GetCurrentConfig: %v", err)
	}
	if string(current.ConfigYAML) != "mixed-port: 7890\n" || current.Generation != result.Generation {
		t.Fatalf("current = %+v", current)
	}
	if current.Stale {
		t.Fatalf("fresh generation stored as stale")
	}

	detail, err := env.service.Profile(context.Background(), "router")
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if detail.Current == nil || detail.Current.Generation != result.Generation || detail.Current.Status != "published" {
		t.Fatalf("profile current = %+v", detail.Current)
	}
}

func TestRefreshFailurePreservesCurrentAndMarksStale(t *testing.T) {
	env := newTestEnv(t)
	seedBasicProfile(t, env, domain.OutputModeInline)
	first, err := env.service.RefreshProfile(context.Background(), "router")
	if err != nil {
		t.Fatalf("first RefreshProfile: %v", err)
	}
	env.validator.ok = false
	env.validator.diags = domain.Diagnostics{errDiagnostic("CFG_TYPE", domain.ScopeRender, "bad type")}

	result, err := env.service.RefreshProfile(context.Background(), "router")
	if err != nil {
		t.Fatalf("failed refresh: %v", err)
	}
	if result.Status != "failed" || result.CurrentGeneration != first.Generation || !result.Stale {
		t.Fatalf("failed refresh result = %+v", result)
	}
	current, err := env.store.GetCurrentConfig(context.Background(), "router")
	if err != nil {
		t.Fatalf("GetCurrentConfig: %v", err)
	}
	if current.Generation != first.Generation || !current.Stale {
		t.Fatalf("current config was not preserved/staled: %+v", current)
	}
}

func TestRefreshProfileProviderOutput(t *testing.T) {
	env := newTestEnv(t)
	seedBasicProfile(t, env, domain.OutputModeProviders)

	result, err := env.service.RefreshProfile(context.Background(), "router")
	if err != nil {
		t.Fatalf("RefreshProfile: %v", err)
	}
	if result.Status != "published" {
		t.Fatalf("result = %+v", result)
	}
	provider, err := env.store.GetProviderCurrent(context.Background(), "router", result.Generation, "vpn1")
	if err != nil {
		t.Fatalf("GetProviderCurrent: %v", err)
	}
	if len(provider.ProviderYAML) == 0 {
		t.Fatalf("provider content is empty")
	}
	request := env.generator.lastRequest()
	if request.ProviderURL == nil {
		t.Fatalf("provider URL builder not passed to generator")
	}
	if request.SubscriptionToken != "test-token" {
		t.Fatalf("subscription token not passed to the generator: %q", request.SubscriptionToken)
	}
	if request.SourceDefinitions["vpn1"].ID != "vpn1" {
		t.Fatalf("source definitions not passed to the generator: %+v", request.SourceDefinitions)
	}
	url := request.ProviderURL("vpn1")
	if want := "https://sub.example.test/p/router/" + string(result.Generation) + "/vpn1.yaml?token=test-token"; url != want {
		t.Fatalf("provider url = %q, want %q", url, want)
	}
}

func TestRefreshTimeoutIsClassified(t *testing.T) {
	env := newTestEnv(t)
	seedBasicProfile(t, env, domain.OutputModeInline)
	env.generator.err = context.DeadlineExceeded
	_, err := env.service.RefreshProfile(context.Background(), "router")
	assertKind(t, err, KindTimeout)
}

func TestPreviewRefreshSingleflight(t *testing.T) {
	env := newTestEnv(t)
	seedBasicProfile(t, env, domain.OutputModeInline)

	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	env.generator.before = func() {
		once.Do(func() { close(started) })
		<-release
	}

	const callers = 2
	results := make([]Preview, callers)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
		if err != nil {
			t.Errorf("first PreviewProfile: %v", err)
			return
		}
		results[0] = preview
	}()
	<-started
	// The first caller is blocked inside the shared generation run; the second
	// caller joins it instead of starting another one.
	wg.Add(1)
	go func() {
		defer wg.Done()
		preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
		if err != nil {
			t.Errorf("second PreviewProfile: %v", err)
			return
		}
		results[1] = preview
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	if env.generator.callCount() != 1 {
		t.Fatalf("generator calls = %d, want 1 (singleflight)", env.generator.callCount())
	}
	for i, preview := range results {
		if !preview.OK || preview.Config == "" {
			t.Fatalf("caller %d preview = %+v", i, preview)
		}
	}
}

func TestProviderModeRequiresPublicBaseURLAtGeneration(t *testing.T) {
	env := newTestEnv(t)
	seedBasicProfile(t, env, domain.OutputModeInline)
	// Switch the profile to providers without a public base URL: create-time
	// validation blocks that, so write the row directly to model a stale DB row.
	profile, err := env.store.GetProfile(context.Background(), "router")
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	profile.OutputMode = domain.OutputModeProviders
	if err := env.store.UpdateProfile(context.Background(), profile); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if preview.OK {
		t.Fatalf("provider preview without public base url reported ok")
	}
	found := false
	for _, diag := range preview.Diagnostics {
		if diag.Code == "PUB_PUBLIC_BASE_URL" {
			found = true
		}
	}
	if !found {
		t.Fatalf("diagnostics = %+v", preview.Diagnostics)
	}
}

func TestPreviewMissingProfile(t *testing.T) {
	env := newTestEnv(t)
	_, err := env.service.PreviewProfile(context.Background(), "absent", nil)
	assertKind(t, err, KindNotFound)
}

func TestServiceRequiresStore(t *testing.T) {
	if _, err := New(Deps{}); err == nil {
		t.Fatalf("New without store = nil error")
	}
}
