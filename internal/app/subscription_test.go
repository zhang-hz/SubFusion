package app

import (
	"context"
	"errors"
	"testing"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// subscriptionEnv seeds settings token, source, routing and profile.
func subscriptionEnv(t *testing.T, mode domain.OutputMode) (*testEnv, string) {
	t.Helper()
	env := newTestEnv(t)
	const token = "test-subscription-token"
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.SubscriptionToken = domain.SubscriptionToken(token)
		settings.SubscriptionToken = domain.SubscriptionToken(token)
		if mode == domain.OutputModeProviders {
			settings.PublicBaseURL = "https://sub.example.test"
		}
	})
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", testRoutingYAML)
	env.seedProfile(t, "router", []string{"vpn1"}, "rt", mode)
	return env, token
}

func TestSubscriptionFresh(t *testing.T) {
	env, token := subscriptionEnv(t, domain.OutputModeInline)
	subscription, err := env.service.Subscription(context.Background(), "router", token)
	if err != nil {
		t.Fatalf("Subscription: %v", err)
	}
	if subscription.Status != "fresh" || subscription.Stale {
		t.Fatalf("subscription = %+v", subscription)
	}
	if string(subscription.Config) != "mixed-port: 7890\n" || subscription.Generation == "" {
		t.Fatalf("subscription content = %+v", subscription)
	}
	// The request-driven generation publishes the current configuration.
	current, err := env.store.GetCurrentConfig(context.Background(), "router")
	if err != nil {
		t.Fatalf("GetCurrentConfig: %v", err)
	}
	if current.Generation != subscription.Generation {
		t.Fatalf("published generation = %q, want %q", current.Generation, subscription.Generation)
	}
}

func TestSubscriptionRejectsInvalidTokenBeforeProfileLookup(t *testing.T) {
	env, _ := subscriptionEnv(t, domain.OutputModeInline)
	_, err := env.service.Subscription(context.Background(), "router", "wrong-token")
	failure := assertKind(t, err, KindForbidden)
	if failure.Code != "SUB_TOKEN" {
		t.Fatalf("code = %q", failure.Code)
	}
	// A wrong token must not disclose whether the profile exists.
	_, err = env.service.Subscription(context.Background(), "absent", "wrong-token")
	failure = assertKind(t, err, KindForbidden)
	if failure.Code != "SUB_TOKEN" {
		t.Fatalf("code for absent profile = %q", failure.Code)
	}
	if env.generator.callCount() != 0 {
		t.Fatalf("generation ran for an invalid token")
	}
}

func TestSubscriptionUnknownProfile(t *testing.T) {
	env, token := subscriptionEnv(t, domain.OutputModeInline)
	_, err := env.service.Subscription(context.Background(), "absent", token)
	assertKind(t, err, KindNotFound)
}

func TestSubscriptionNoCurrentConfigAndGenerationFailure(t *testing.T) {
	env, token := subscriptionEnv(t, domain.OutputModeInline)
	env.generator.err = errorFromDiagnostics(domain.Diagnostics{
		errDiagnostic("SRC_FETCH", domain.ScopeSource, "upstream down"),
	})
	_, err := env.service.Subscription(context.Background(), "router", token)
	failure := assertKind(t, err, KindUnavailable)
	if failure.Code != "SUB_NO_CURRENT" {
		t.Fatalf("code = %q", failure.Code)
	}
	if len(failure.Diagnostics) == 0 {
		t.Fatalf("missing diagnostics")
	}
	if _, err := env.store.GetCurrentConfig(context.Background(), "router"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("failed generation published a config: %v", err)
	}
}

func TestSubscriptionServesStaleOnGenerationFailure(t *testing.T) {
	env, token := subscriptionEnv(t, domain.OutputModeInline)
	first, err := env.service.RefreshProfile(context.Background(), "router")
	if err != nil {
		t.Fatalf("RefreshProfile: %v", err)
	}
	env.validator.ok = false
	env.validator.diags = domain.Diagnostics{errDiagnostic("CFG_TYPE", domain.ScopeRender, "bad type")}

	subscription, err := env.service.Subscription(context.Background(), "router", token)
	if err != nil {
		t.Fatalf("Subscription: %v", err)
	}
	if subscription.Status != "stale" || !subscription.Stale {
		t.Fatalf("subscription = %+v", subscription)
	}
	if subscription.Generation != first.Generation {
		t.Fatalf("stale generation = %q, want %q", subscription.Generation, first.Generation)
	}
	if string(subscription.Config) != "mixed-port: 7890\n" {
		t.Fatalf("stale config = %q", subscription.Config)
	}
}

func TestSubscriptionWithoutGenerationWiring(t *testing.T) {
	env, token := subscriptionEnv(t, domain.OutputModeInline)
	env.service.Generator = nil
	_, err := env.service.Subscription(context.Background(), "router", token)
	failure := assertKind(t, err, KindUnavailable)
	if failure.Code != "SUB_NO_CURRENT" {
		t.Fatalf("code = %q", failure.Code)
	}

	// With a stored current configuration, the service keeps serving it marked
	// stale instead of pretending a fresh generation ran.
	env.service.Generator = env.generator
	if _, err := env.service.RefreshProfile(context.Background(), "router"); err != nil {
		t.Fatalf("RefreshProfile: %v", err)
	}
	env.service.Generator = nil
	subscription, err := env.service.Subscription(context.Background(), "router", token)
	if err != nil {
		t.Fatalf("Subscription with stored config: %v", err)
	}
	if subscription.Status != "stale" || !subscription.Stale {
		t.Fatalf("subscription = %+v", subscription)
	}
}

func TestProviderReadsCurrentGenerationOnly(t *testing.T) {
	env, token := subscriptionEnv(t, domain.OutputModeProviders)
	result, err := env.service.RefreshProfile(context.Background(), "router")
	if err != nil {
		t.Fatalf("RefreshProfile: %v", err)
	}
	provider, err := env.service.Provider(context.Background(), "router", result.Generation, "vpn1", token)
	if err != nil {
		t.Fatalf("Provider: %v", err)
	}
	if len(provider.YAML) == 0 || provider.SourceID != "vpn1" {
		t.Fatalf("provider = %+v", provider)
	}
	if provider.UpdatedAt.IsZero() {
		t.Fatalf("provider UpdatedAt is zero")
	}

	// Old generations are deleted by the publish transaction and must 404.
	if _, err := env.service.Provider(context.Background(), "router", "g0123456789abcdef", "vpn1", token); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old generation = %v", err)
	}
	if _, err := env.service.Provider(context.Background(), "router", result.Generation, "absent", token); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("absent source = %v", err)
	}
	if _, err := env.service.Provider(context.Background(), "router", result.Generation, "vpn1", "bad-token"); err == nil {
		t.Fatalf("invalid provider token accepted")
	} else {
		assertKind(t, err, KindForbidden)
	}
}

func TestProviderURLsCarryGenerationAndToken(t *testing.T) {
	env, token := subscriptionEnv(t, domain.OutputModeProviders)
	result, err := env.service.RefreshProfile(context.Background(), "router")
	if err != nil {
		t.Fatalf("RefreshProfile: %v", err)
	}
	request := env.generator.lastRequest()
	url := request.ProviderURL("vpn1")
	wantPrefix := "https://sub.example.test/p/router/" + string(result.Generation) + "/vpn1.yaml?token=" + token
	if url != wantPrefix {
		t.Fatalf("provider url = %q, want %q", url, wantPrefix)
	}
}
