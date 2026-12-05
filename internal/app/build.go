package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"subfusion/internal/domain"
)

// BuildDeps wires the CLI build path. It is independent of the service
// database: build never reads or writes SQLite.
type BuildDeps struct {
	Fetcher       Fetcher
	Parser        Parser
	Generator     Generator
	Validator     Validator
	RoutingParser RoutingParser
	Now           func() time.Time
	Timeout       time.Duration
}

// Builder runs the same generation core as the HTTP refresh path, but from
// bundle inputs instead of stored entities.
type Builder struct {
	deps    BuildDeps
	timeout time.Duration
	now     func() time.Time
}

// NewBuilder returns a bundle builder.
func NewBuilder(deps BuildDeps) *Builder {
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	timeout := deps.Timeout
	if timeout <= 0 {
		timeout = DefaultOperationTimeout
	}
	return &Builder{deps: deps, timeout: timeout, now: now}
}

// parseRoutingModel uses the wired parser or the built-in strict decoder.
func (b *Builder) parseRoutingModel(ctx context.Context, modelYAML string) (domain.Routing, error) {
	if b.deps.RoutingParser != nil {
		routing, err := b.deps.RoutingParser.Parse(ctx, []byte(modelYAML))
		if err != nil {
			return domain.Routing{}, err
		}
		if err := routing.Validate(); err != nil {
			return domain.Routing{}, err
		}
		return routing, nil
	}
	return defaultRoutingParser(ctx, []byte(modelYAML))
}

// Build fetches bundle sources and rulesets, generates the candidate and (when
// requested) validates it. It writes no service state.
func (b *Builder) Build(ctx context.Context, req BuildRequest) (BuildResult, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	diags := domain.Diagnostics{}
	if strings.TrimSpace(req.RoutingYAML) == "" {
		return BuildResult{}, badRequest("MODEL_REQUIRED", "bundle routing model is required")
	}
	routing, err := b.parseRoutingModel(ctx, req.RoutingYAML)
	if err != nil {
		diag := errDiagnostic("RTE_INVALID", domain.ScopeRouting, err.Error())
		return BuildResult{}, invalid("ROUTING_INVALID", "routing model is invalid", diag)
	}
	if len(req.Sources) == 0 {
		return BuildResult{}, invalid("SRC_NONE", "bundle must define at least one source")
	}
	if b.deps.Parser == nil {
		return BuildResult{}, unavailable("PARSER_UNAVAILABLE", "source parser is not wired")
	}
	sources := make([]domain.SourceSnapshot, 0, len(req.Sources))
	definitions := make(map[string]domain.Source, len(req.Sources))
	for _, src := range req.Sources {
		snapshot, sourceDiags, err := b.loadSource(ctx, src)
		if err != nil {
			return BuildResult{}, err
		}
		diags = append(diags, sourceDiags...)
		if snapshot != nil {
			sources = append(sources, *snapshot)
			definitions[src.ID] = src
		}
	}
	rulesets, rulesetDiags, err := b.loadRulesets(ctx, routing)
	if err != nil {
		return BuildResult{}, err
	}
	diags = append(diags, rulesetDiags...)
	if req.Profile.OutputMode == domain.OutputModeProviders && strings.TrimSpace(req.PublicBaseURL) == "" {
		diags = append(diags, errDiagnostic("PUB_PUBLIC_BASE_URL", domain.ScopeRender, "provider output mode requires --public-base-url"))
	}
	if diags.HasErrors() {
		return BuildResult{Diagnostics: diags}, &DiagnosticError{Diagnostics: diags, Err: errors.New("build inputs failed")}
	}
	if b.deps.Generator == nil {
		return BuildResult{}, unavailable("GEN_UNAVAILABLE", "generation engine (fusion) is not wired")
	}
	generation, err := newBuildGeneration(b.now)
	if err != nil {
		return BuildResult{}, err
	}
	providerURL := func(sourceID string) string {
		return publicProviderURL(req.PublicBaseURL, req.Profile.ID, generation, sourceID, domain.SubscriptionToken(req.Token))
	}
	result, genErr := b.deps.Generator.Generate(ctx, GenerateRequest{
		Generation:        generation,
		Profile:           req.Profile,
		Sources:           sources,
		SourceDefinitions: definitions,
		Routing:           routing,
		BaseYAML:          req.Profile.BaseYAML,
		OutputMode:        req.Profile.OutputMode,
		ProviderOptions:   req.Profile.ProviderOptions,
		Rulesets:          rulesets,
		PublicBaseURL:     req.PublicBaseURL,
		ProviderURL:       providerURL,
		SubscriptionToken: domain.SubscriptionToken(req.Token),
	})
	if genErr != nil {
		if ctx.Err() != nil {
			return BuildResult{}, Classify(ctx.Err())
		}
		genDiags := diagnosticsFromError(genErr)
		if len(genDiags) > 0 {
			diags = append(diags, genDiags...)
			return BuildResult{Diagnostics: diags}, &DiagnosticError{Diagnostics: diags, Err: genErr}
		}
		return BuildResult{}, Classify(genErr)
	}
	diags = append(diags, result.Diagnostics...)
	buildResult := BuildResult{Config: result.Config, Providers: result.Providers, Diagnostics: diags}
	if !req.Validate {
		if diags.HasErrors() {
			return buildResult, &DiagnosticError{Diagnostics: diags, Err: errors.New("generation failed")}
		}
		return buildResult, nil
	}
	validation, err := b.Validate(ctx, Candidate{Config: result.Config, Providers: result.Providers, OutputMode: req.Profile.OutputMode})
	if err != nil {
		return BuildResult{}, err
	}
	buildResult.Diagnostics = append(diags, validation.Diags...)
	if !validation.OK {
		return buildResult, &DiagnosticError{Diagnostics: buildResult.Diagnostics, Err: errors.New("validation failed")}
	}
	return buildResult, nil
}

// Validate runs the wired validator on one candidate. It is the CLI validate
// entry and shares the v.Validate seam with the HTTP refresh path.
func (b *Builder) Validate(ctx context.Context, candidate Candidate) (ValidationResult, error) {
	if b.deps.Validator == nil {
		return ValidationResult{}, unavailable("VALIDATOR_UNAVAILABLE", "configuration validator is not wired")
	}
	return b.deps.Validator.Validate(ctx, candidate)
}

// loadSource fetches (or reads inline) and parses one bundle source.
func (b *Builder) loadSource(ctx context.Context, src domain.Source) (*domain.SourceSnapshot, domain.Diagnostics, error) {
	diags := domain.Diagnostics{}
	content := []byte(src.Content)
	if strings.TrimSpace(src.Content) == "" {
		if b.deps.Fetcher == nil {
			diags = append(diags, errDiagnostic("SRC_FETCH", domain.ScopeSource, "fetcher is not wired for source "+src.ID))
			return nil, diags, nil
		}
		result, err := b.deps.Fetcher.Fetch(ctx, FetchRequest{
			URL:     src.URL,
			Headers: src.Headers,
			Timeout: time.Duration(src.TimeoutMS) * time.Millisecond,
		})
		diags = append(diags, result.Warnings...)
		if err != nil {
			diags = append(diags, fetchFailureDiagnostics(src.ID, err)...)
			return nil, diags, nil
		}
		if len(result.Content) == 0 {
			diags = append(diags, errDiagnostic("SRC_EMPTY", domain.ScopeSource, "source "+src.ID+" returned an empty body"))
			return nil, diags, nil
		}
		content = result.Content
	}
	parsed, err := b.deps.Parser.Parse(ctx, src, content)
	if err != nil {
		diags = append(diags, parseFailureDiagnostics(src.ID, err)...)
		return nil, diags, nil
	}
	snapshot := parsed.Snapshot
	if snapshot.SourceID == "" {
		snapshot.SourceID = src.ID
	}
	diags = append(diags, snapshot.Diagnostics...)
	return &snapshot, diags, nil
}

// loadRulesets fetches every URL ruleset directly; a local build has no approved
// content, so the first fetched body is used as the accepted content.
func (b *Builder) loadRulesets(ctx context.Context, routing domain.Routing) (map[string][]byte, domain.Diagnostics, error) {
	contents := make(map[string][]byte)
	diags := domain.Diagnostics{}
	for _, ruleset := range routing.Rulesets {
		rawURL := strings.TrimSpace(ruleset.URL)
		if rawURL == "" {
			continue
		}
		rulesetID := domain.RulesetID(rawURL)
		if b.deps.Fetcher == nil {
			diags = append(diags, errDiagnostic("RULESET_FETCH", domain.ScopeRuleset, "fetcher is not wired for ruleset "+rulesetID))
			continue
		}
		result, err := b.deps.Fetcher.Fetch(ctx, FetchRequest{URL: rawURL})
		diags = append(diags, result.Warnings...)
		if err != nil {
			diags = append(diags, fetchFailureDiagnostics(rulesetID, err)...)
			continue
		}
		if len(result.Content) == 0 {
			diags = append(diags, errDiagnostic("RULESET_EMPTY", domain.ScopeRuleset, "ruleset "+rulesetID+" returned an empty body"))
			continue
		}
		contents[rulesetID] = result.Content
	}
	return contents, diags, nil
}

// newBuildGeneration returns a generation identifier for bundle provider URLs.
func newBuildGeneration(_ func() time.Time) (domain.Generation, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("app: generate build generation: %w", err)
	}
	return domain.Generation("g" + hex.EncodeToString(buf)), nil
}
