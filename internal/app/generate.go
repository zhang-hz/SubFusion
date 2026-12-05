package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// generationOutcome is the result of one generation run. ok=false with
// diagnostics is a semantic failure (HTTP 200 for preview/refresh); a non-nil
// error is an infrastructure or wiring failure.
type generationOutcome struct {
	ok                 bool
	generation         domain.Generation
	config             []byte
	providers          []domain.ProviderFile
	diagnostics        domain.Diagnostics
	dnsMatrix          []DNSMatrixEntry
	references         []Reference
	providerSummaries  []ProviderSummary
	staleInputs        bool
	generationDuration time.Duration
	// validation is nil when generation failed before the validator ran.
	validation *Validation
}

// generate runs the full generation pipeline for one profile snapshot. It
// never publishes; callers decide whether the candidate is served, returned as
// a preview or written to current_configs.
func (s *Service) generate(ctx context.Context, profile domain.Profile) (generationOutcome, error) {
	started := time.Now()
	if err := disabledProfileFailure(profile); err != nil {
		return generationOutcome{}, err
	}
	diags := domain.Diagnostics{}
	settings, err := s.settingsSnapshot(ctx)
	if err != nil {
		return generationOutcome{}, err
	}
	routingRecord, err := s.Store.GetRouting(ctx, profile.RoutingID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			diags = append(diags, errDiagnostic("RTE_MISSING", domain.ScopeRouting, "profile references missing routing "+profile.RoutingID))
			return generationOutcome{diagnostics: diags}, nil
		}
		return generationOutcome{}, err
	}
	routing, err := s.parseRouting(ctx, routingRecord.ModelYAML)
	if err != nil {
		diags = append(diags, errDiagnostic("RTE_INVALID", domain.ScopeRouting, "routing model is invalid: "+err.Error()))
		return generationOutcome{diagnostics: diags}, nil
	}
	sources, sourceDefinitions, staleSources, sourceDiags, err := s.loadProfileSources(ctx, profile)
	if err != nil {
		return generationOutcome{}, err
	}
	diags = append(diags, sourceDiags...)
	if len(sources) == 0 {
		diags = append(diags, errDiagnostic("SRC_NONE", domain.ScopeSource, "profile has no enabled sources with resolvable content"))
	}
	rulesets, rulesetDiags, err := s.loadRulesets(ctx, routing, settings)
	if err != nil {
		return generationOutcome{}, err
	}
	diags = append(diags, rulesetDiags...)
	if profile.OutputMode == domain.OutputModeProviders && strings.TrimSpace(settings.PublicBaseURL) == "" {
		diags = append(diags, errDiagnostic("PUB_PUBLIC_BASE_URL", domain.ScopeRender, "provider output mode requires public_base_url"))
	}
	if ctx.Err() != nil {
		return generationOutcome{}, Classify(ctx.Err())
	}
	if diags.HasErrors() {
		return generationOutcome{diagnostics: diags, staleInputs: staleSources}, nil
	}
	if s.Generator == nil {
		return generationOutcome{}, unavailable("GEN_UNAVAILABLE", "generation engine (fusion) is not wired")
	}
	generation, err := s.newGeneration()
	if err != nil {
		return generationOutcome{}, err
	}
	providerURL := func(sourceID string) string {
		return publicProviderURL(settings.PublicBaseURL, profile.ID, generation, sourceID, settings.SubscriptionToken)
	}
	result, genErr := s.Generator.Generate(ctx, GenerateRequest{
		Generation:        generation,
		Profile:           profile,
		Sources:           sources,
		SourceDefinitions: sourceDefinitions,
		Routing:           routing,
		BaseYAML:          profile.BaseYAML,
		OutputMode:        profile.OutputMode,
		ProviderOptions:   profile.ProviderOptions,
		Rulesets:          rulesets,
		PublicBaseURL:     settings.PublicBaseURL,
		ProviderURL:       providerURL,
		SubscriptionToken: settings.SubscriptionToken,
	})
	if genErr != nil {
		if ctx.Err() != nil {
			return generationOutcome{}, Classify(ctx.Err())
		}
		genDiags := diagnosticsFromError(genErr)
		if len(genDiags) > 0 {
			diags = append(diags, genDiags...)
			return generationOutcome{generation: generation, diagnostics: diags, staleInputs: staleSources}, nil
		}
		return generationOutcome{}, Classify(genErr)
	}
	diags = append(diags, result.Diagnostics...)
	if s.Validator == nil {
		return generationOutcome{}, unavailable("VALIDATOR_UNAVAILABLE", "configuration validator is not wired")
	}
	// 生成候选 elapsed covers settings, source/ruleset pulls and the generator;
	// it excludes the validator stages, which report their own durations.
	generationDuration := time.Since(started)
	validation, validateErr := s.validateCandidate(ctx, Candidate{
		Config:     result.Config,
		Providers:  result.Providers,
		OutputMode: profile.OutputMode,
	})
	if validateErr != nil {
		if ctx.Err() != nil {
			return generationOutcome{}, Classify(ctx.Err())
		}
		validateDiags := diagnosticsFromError(validateErr)
		if len(validateDiags) > 0 {
			diags = append(diags, validateDiags...)
			return generationOutcome{
				generation:         generation,
				generationDuration: generationDuration,
				diagnostics:        diags,
				staleInputs:        staleSources,
			}, nil
		}
		return generationOutcome{}, Classify(validateErr)
	}
	diags = append(diags, validation.Diags...)
	outcome := generationOutcome{
		ok:                 validation.OK && !diags.HasErrors(),
		generation:         generation,
		generationDuration: generationDuration,
		config:             result.Config,
		providers:          result.Providers,
		diagnostics:        diags,
		dnsMatrix:          result.DNSMatrix,
		references:         result.References,
		staleInputs:        staleSources,
		validation:         validationReport(validation, profile.OutputMode, generationDuration),
	}
	for _, provider := range result.Providers {
		outcome.providerSummaries = append(outcome.providerSummaries, ProviderSummary{
			SourceID: provider.SourceID,
			URL:      providerURL(provider.SourceID),
			Bytes:    len(provider.YAML),
			Hash:     domain.HashContent(provider.YAML),
			Valid:    outcome.ok,
		})
	}
	return outcome, nil
}

// generateSaved runs the shared (singleflight) generation of the saved profile.
// Concurrent preview/refresh requests for one profile share one run.
func (s *Service) generateSaved(ctx context.Context, profile domain.Profile) (generationOutcome, error) {
	value, err := s.flights.do("generate:"+profile.ID, func() (any, error) {
		return s.generate(ctx, profile)
	})
	if err != nil {
		return generationOutcome{}, err
	}
	outcome, ok := value.(generationOutcome)
	if !ok {
		return generationOutcome{}, errors.New("app: unexpected singleflight result")
	}
	return outcome, nil
}

// PreviewProfile generates a candidate without publishing. A draft profile
// subset merges over the stored profile; draft previews are not shared.
func (s *Service) PreviewProfile(ctx context.Context, id string, draft *ProfileInput) (Preview, error) {
	profile, err := s.Store.GetProfile(ctx, id)
	if err != nil {
		return Preview{}, err
	}
	ctx, cancel := s.operationContext(ctx)
	defer cancel()
	var outcome generationOutcome
	if draft != nil {
		merged := applyProfilePatch(profile, *draft)
		if err := s.validateProfileDefinition(ctx, merged); err != nil {
			return Preview{}, err
		}
		outcome, err = s.generate(ctx, merged)
	} else {
		outcome, err = s.generateSaved(ctx, profile)
	}
	if err != nil {
		return Preview{}, err
	}
	return previewFromOutcome(outcome), nil
}

// previewFromOutcome renders the documented preview response.
func previewFromOutcome(outcome generationOutcome) Preview {
	preview := Preview{
		OK:          outcome.ok,
		Generation:  outcome.generation,
		Diagnostics: outcome.diagnostics,
		DNSMatrix:   outcome.dnsMatrix,
		References:  outcome.references,
		Providers:   outcome.providerSummaries,
		Stale:       outcome.staleInputs,
		Validation:  outcome.validation,
	}
	if preview.Diagnostics == nil {
		preview.Diagnostics = domain.Diagnostics{}
	}
	if preview.DNSMatrix == nil {
		preview.DNSMatrix = []DNSMatrixEntry{}
	}
	if preview.References == nil {
		preview.References = []Reference{}
	}
	if preview.Providers == nil {
		preview.Providers = []ProviderSummary{}
	}
	// Provider URLs address one immutable generation. A preview candidate is
	// never published, so its URL would 404 by construction; preview providers
	// stay metadata-only (source, size, hash, validity) and no clickable URL is
	// fabricated.
	for index := range preview.Providers {
		preview.Providers[index].URL = ""
	}
	if outcome.ok {
		preview.Config = string(outcome.config)
	}
	return preview
}

// validationReport renders the stage-by-stage validation report the UI shows.
// It preserves the validator's per-layer outcomes: a layer that did not run is
// reported through its Ran flag instead of a fabricated pass/failure.
func validationReport(result ValidationResult, mode domain.OutputMode, generationDuration time.Duration) *Validation {
	report := &Validation{
		OutputMode:   mode,
		InternalOK:   result.InternalOK,
		MihomoOK:     result.MihomoOK,
		Mihomo:       mihomoCheck(result.Mihomo),
		CheckedAt:    result.CheckedAt,
		GenerationMS: generationDuration.Milliseconds(),
		InternalMS:   result.InternalDuration.Milliseconds(),
		Diagnostics:  ensureDiagnostics(result.Diags),
	}
	if result.ProviderMihomoRan {
		check := mihomoCheck(result.ProviderMihomo)
		report.ProviderMihomo = &check
	}
	return report
}

// mihomoCheck renders one external check outcome as the API value.
func mihomoCheck(result MihomoRun) MihomoCheck {
	return MihomoCheck{
		Version:    result.Version,
		ExitCode:   result.ExitCode,
		TimedOut:   result.TimedOut,
		Output:     result.Output,
		DurationMS: result.Duration.Milliseconds(),
	}
}

// RefreshProfile generates, validates and publishes a candidate. Semantic
// failures are reported as status=failed with diagnostics; the previous current
// configuration is preserved and marked stale.
func (s *Service) RefreshProfile(ctx context.Context, id string) (RefreshResult, error) {
	profile, err := s.Store.GetProfile(ctx, id)
	if err != nil {
		return RefreshResult{}, err
	}
	ctx, cancel := s.operationContext(ctx)
	defer cancel()
	outcome, err := s.generateSaved(ctx, profile)
	if err != nil {
		return RefreshResult{}, err
	}
	current, currentErr := s.Store.GetCurrentConfig(ctx, id)
	hasCurrent := currentErr == nil
	if currentErr != nil && !errors.Is(currentErr, store.ErrNotFound) {
		return RefreshResult{}, currentErr
	}
	if !outcome.ok {
		if hasCurrent {
			if err := s.Store.SetCurrentConfigStale(ctx, id, true); err != nil {
				return RefreshResult{}, err
			}
		}
		return RefreshResult{
			Status:            "failed",
			Generation:        outcome.generation,
			CurrentGeneration: current.Generation,
			Stale:             hasCurrent,
			Diagnostics:       ensureDiagnostics(outcome.diagnostics),
			Validation:        outcome.validation,
		}, nil
	}
	stale, err := s.publishOutcome(ctx, profile.ID, outcome)
	if err != nil {
		return RefreshResult{}, err
	}
	status := "published"
	if stale {
		status = "stale"
	}
	return RefreshResult{
		Status:            status,
		Generation:        outcome.generation,
		CurrentGeneration: outcome.generation,
		Stale:             stale,
		Diagnostics:       ensureDiagnostics(outcome.diagnostics),
		Validation:        outcome.validation,
	}, nil
}

// publishOutcome atomically replaces the profile's current configuration and
// provider documents in one store transaction. It returns whether cached
// upstream content made the published generation stale.
func (s *Service) publishOutcome(ctx context.Context, profileID string, outcome generationOutcome) (bool, error) {
	providers := make([]domain.ProviderCurrent, 0, len(outcome.providers))
	for _, provider := range outcome.providers {
		providers = append(providers, domain.ProviderCurrent{
			ProfileID:    profileID,
			SourceID:     provider.SourceID,
			Generation:   outcome.generation,
			ProviderYAML: provider.YAML,
			ContentHash:  domain.HashContent(provider.YAML),
		})
	}
	if err := retrySQLiteBusy(ctx, func() error {
		return s.Store.ReplaceCurrentConfig(ctx, domain.CurrentConfig{
			ProfileID:   profileID,
			Generation:  outcome.generation,
			ConfigYAML:  outcome.config,
			Status:      domain.ConfigStatusPublished,
			Diagnostics: ensureDiagnostics(outcome.diagnostics),
			Stale:       outcome.staleInputs,
		}, providers)
	}); err != nil {
		return false, err
	}
	return outcome.staleInputs, nil
}

// ensureDiagnostics makes a nil diagnostics slice serialize as an empty array.
func ensureDiagnostics(diags domain.Diagnostics) domain.Diagnostics {
	if diags == nil {
		return domain.Diagnostics{}
	}
	return diags
}
