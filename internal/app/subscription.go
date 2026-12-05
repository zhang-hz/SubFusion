package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"time"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// ErrSubscriptionTokenInvalid is the sentinel wrapped by token failures.
var ErrSubscriptionTokenInvalid = errors.New("app: subscription token is invalid")

// verifySubscriptionToken compares the query token with the instance-wide token
// in constant time. An empty configured token never matches any request token.
func (s *Service) verifySubscriptionToken(ctx context.Context, token string) error {
	settings, err := s.settingsSnapshot(ctx)
	if err != nil {
		return err
	}
	configured := string(settings.SubscriptionToken)
	if configured == "" || subtle.ConstantTimeCompare([]byte(configured), []byte(token)) != 1 {
		return &Failure{Kind: KindForbidden, Code: "SUB_TOKEN", Message: "subscription token is invalid", Err: ErrSubscriptionTokenInvalid}
	}
	return nil
}

// Subscription returns the current subscription document of one profile. It
// validates the instance-wide token first, then runs one request-driven
// generation: success publishes a fresh generation, failure serves the stored
// current configuration as stale, and a profile without any current
// configuration yields an explicit unavailable error (HTTP 503).
func (s *Service) Subscription(ctx context.Context, profileID, token string) (Subscription, error) {
	if err := s.verifySubscriptionToken(ctx, token); err != nil {
		return Subscription{}, err
	}
	profile, err := s.Store.GetProfile(ctx, profileID)
	if err != nil {
		return Subscription{}, err
	}
	if err := disabledProfileFailure(profile); err != nil {
		return Subscription{}, err
	}
	ctx, cancel := s.operationContext(ctx)
	defer cancel()
	outcome, generateErr := s.generateSaved(ctx, profile)
	if generateErr == nil && outcome.ok {
		stale, err := s.publishOutcome(ctx, profile.ID, outcome)
		if err != nil {
			return Subscription{}, err
		}
		status := "fresh"
		if stale {
			status = "stale"
		}
		return Subscription{
			Config:      outcome.config,
			Generation:  outcome.generation,
			Status:      status,
			GeneratedAt: s.now().UTC(),
			Stale:       stale,
		}, nil
	}
	current, currentErr := s.Store.GetCurrentConfig(ctx, profileID)
	if currentErr == nil {
		if !current.Stale {
			if err := s.Store.SetCurrentConfigStale(ctx, profileID, true); err != nil {
				return Subscription{}, err
			}
		}
		return Subscription{
			Config:      current.ConfigYAML,
			Generation:  current.Generation,
			Status:      "stale",
			GeneratedAt: current.UpdatedAt,
			Stale:       true,
		}, nil
	}
	if !errors.Is(currentErr, store.ErrNotFound) {
		return Subscription{}, currentErr
	}
	var diags domain.Diagnostics
	if generateErr == nil {
		diags = ensureDiagnostics(outcome.diagnostics)
	} else {
		diags = append(diags, diagnosticsFromError(generateErr)...)
	}
	if len(diags) == 0 {
		diags = domain.Diagnostics{errDiagnostic("SUB_NO_CURRENT", domain.ScopeRender, "no current configuration is published")}
	}
	return Subscription{}, &Failure{
		Kind:        KindUnavailable,
		Code:        "SUB_NO_CURRENT",
		Message:     "subscription is unavailable: no current configuration and generation failed",
		Diagnostics: diags,
		Err:         generateErr,
	}
}

// Provider returns one provider document of the current generation. It never
// triggers a generation: rows of an older generation are gone and are reported
// as not found, which keeps provider URLs generation-scoped. A disabled profile
// is a conflict: its subscription output is stopped as a whole, provider
// documents included.
func (s *Service) Provider(ctx context.Context, profileID string, generation domain.Generation, sourceID, token string) (ProviderContent, error) {
	if err := s.verifySubscriptionToken(ctx, token); err != nil {
		return ProviderContent{}, err
	}
	profile, err := s.Store.GetProfile(ctx, profileID)
	if err != nil {
		return ProviderContent{}, err
	}
	if err := disabledProfileFailure(profile); err != nil {
		return ProviderContent{}, err
	}
	provider, err := s.Store.GetProviderCurrent(ctx, profileID, generation, sourceID)
	if err != nil {
		return ProviderContent{}, err
	}
	updatedAt := time.Time{}
	if current, err := s.Store.GetCurrentConfig(ctx, profileID); err == nil {
		updatedAt = current.UpdatedAt
	}
	return ProviderContent{
		YAML:       provider.ProviderYAML,
		Generation: provider.Generation,
		SourceID:   provider.SourceID,
		UpdatedAt:  updatedAt,
	}, nil
}
