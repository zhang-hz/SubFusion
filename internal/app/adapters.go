package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"subfusion/internal/dnsfusion"
	"subfusion/internal/domain"
	"subfusion/internal/fusion"
	"subfusion/internal/legacyini"
	"subfusion/internal/routing"
	"subfusion/internal/source"
	"subfusion/internal/store"
	"subfusion/internal/validate"
)

// This file adapts the real source/validate/legacyini/routing packages to the
// app seams. The adapters own the type conversion and the diagnostic mapping;
// the orchestration (singleflight, publish transaction, cache state machine)
// stays in app. cmd/subfusion wires these constructors, tests may substitute
// the seams.

// NewSourceParser returns the production parser: the strict source parser plus
// the source-test statistics and resolver derivation.
func NewSourceParser() Parser { return sourceParser{parser: source.NewParser()} }

// sourceParser adapts *source.Parser to the Parser seam.
type sourceParser struct {
	parser *source.Parser
}

// Parse parses one source body with its stored definition, so the format
// selector and the source id survive into the snapshot, and derives the
// source-test summary from the same parse result.
func (p sourceParser) Parse(ctx context.Context, definition domain.Source, content []byte) (ParsedSource, error) {
	snapshot, err := p.parser.ParseFor(ctx, definition, content)
	if err != nil {
		return ParsedSource{}, &DiagnosticError{Diagnostics: source.AsDiagnostics(err), Err: err}
	}
	stats := source.SnapshotStats(snapshot)
	return ParsedSource{
		Snapshot: snapshot,
		Nodes:    NodeSummary{Total: stats.NodeCount, Types: stats.NodeTypes},
		Domains:  stats.Domains,
		Resolver: resolverSummary(ctx, definition, snapshot),
		Hosts:    hostsEntries(snapshot.Hosts),
	}, nil
}

// resolverSummary derives the effective node resolver of one source using the
// same DNS planner generation uses. The built-in template is the base context:
// the source test reports the resolver chain that would enter the generated
// configuration, without reading a profile.
func resolverSummary(ctx context.Context, definition domain.Source, snapshot domain.SourceSnapshot) ResolverSummary {
	summary := ResolverSummary{Servers: []string{}, Warnings: []string{}}
	plan, diags, err := (dnsfusion.Planner{}).Plan(ctx, dnsfusion.DNSInput{
		Sources:       []domain.SourceSnapshot{snapshot},
		Base:          fusion.BuiltinTemplate(),
		HostsPolicies: map[string]domain.HostsPolicy{definition.ID: definition.HostsPolicy},
	})
	if len(plan.Scopes) > 0 {
		scope := plan.Scopes[0]
		summary.Servers = append(summary.Servers, scope.Servers...)
		summary.Origin = string(scope.Origin)
	}
	seen := make(map[string]struct{})
	addWarning := func(message string) {
		message = strings.TrimSpace(message)
		if message == "" {
			return
		}
		if _, duplicate := seen[message]; duplicate {
			return
		}
		seen[message] = struct{}{}
		summary.Warnings = append(summary.Warnings, message)
	}
	for _, scope := range plan.Scopes {
		for _, warning := range scope.Warnings {
			addWarning(warning)
		}
	}
	for _, diag := range diags {
		if diag.Severity == domain.SeverityWarning {
			addWarning(diag.Message)
		}
	}
	if err != nil {
		addWarning(err.Error())
	}
	return summary
}

// hostsEntries renders the source hosts mapping as the stable list the source
// test response documents.
func hostsEntries(hosts domain.Hosts) []map[string]any {
	entries := make([]map[string]any, 0, len(hosts))
	keys := make([]string, 0, len(hosts))
	for key := range hosts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		entries = append(entries, map[string]any{key: hosts[key]})
	}
	return entries
}

// NewSourceFetcher returns the production fetch boundary without a persistent
// cache; it is used by the CLI build path, which has no service database.
func NewSourceFetcher() Fetcher {
	return newSourceFetcher(nil)
}

// NewStoreFetcher returns the production fetch boundary backed by the service
// fetch cache. app still owns the conditional-request state machine; the cache
// adapter makes the same rows available to source.FetchThroughCache.
func NewStoreFetcher(database *store.DB) Fetcher {
	if database == nil {
		return NewSourceFetcher()
	}
	return newSourceFetcher(fetchCacheStore{database: database})
}

// newSourceFetcher builds the HTTP fetcher with the documented defaults.
func newSourceFetcher(cache source.Cache) Fetcher {
	return sourceFetcher{fetcher: source.NewFetcher(source.FetcherOptions{
		Cache:     cache,
		UserAgent: source.DefaultUserAgent,
		Timeout:   source.DefaultTimeout,
		MaxBody:   source.DefaultMaxBody,
	})}
}

// sourceFetcher adapts source.Fetcher to the Fetcher seam.
type sourceFetcher struct {
	fetcher source.Fetcher
}

// Fetch maps one app fetch request onto the source boundary and returns the
// structured fetch diagnostics when the pull fails.
func (f sourceFetcher) Fetch(ctx context.Context, req FetchRequest) (FetchResult, error) {
	result, err := f.fetcher.Fetch(ctx, source.FetchRequest{
		URL:                 req.URL,
		Content:             req.Content,
		Headers:             req.Headers,
		Timeout:             req.Timeout,
		AllowPrivate:        req.AllowPrivate,
		MaxBody:             req.MaxBody,
		ETag:                req.ETag,
		LastModified:        req.LastModified,
		GitHubMirrorPrefix:  req.GitHubMirrorPrefix,
		GitHubMirrorTargets: req.GitHubMirrorTargets,
	})
	if err != nil {
		return FetchResult{}, &DiagnosticError{Diagnostics: source.AsDiagnostics(err), Err: err}
	}
	return FetchResult{
		Content:      result.Content,
		ETag:         result.ETag,
		LastModified: result.LastModified,
		NotModified:  result.NotModified,
		Status:       result.Status,
		Warnings:     result.Warnings,
	}, nil
}

// fetchCacheStore adapts store.DB to source.Cache. A missing row is a cache
// miss, never a storage failure.
type fetchCacheStore struct {
	database *store.DB
}

// Get implements source.Cache.
func (c fetchCacheStore) Get(ctx context.Context, kind domain.FetchKind, cacheKey string) (domain.FetchCache, bool, error) {
	entry, err := c.database.GetFetchCache(ctx, kind, cacheKey)
	if errors.Is(err, store.ErrNotFound) {
		return domain.FetchCache{}, false, nil
	}
	if err != nil {
		return domain.FetchCache{}, false, err
	}
	return entry, true, nil
}

// Put implements source.Cache.
func (c fetchCacheStore) Put(ctx context.Context, cache domain.FetchCache) error {
	return c.database.PutFetchCache(ctx, cache)
}

// Touch implements source.Cache.
func (c fetchCacheStore) Touch(ctx context.Context, kind domain.FetchKind, cacheKey string, fetchedAt time.Time) error {
	return c.database.TouchFetchCache(ctx, kind, cacheKey, fetchedAt)
}

// NewValidator returns the production validator for one explicit
// mihomo/geodata configuration. The CLI build and validate paths use it.
func NewValidator(binaryPath, geodataDir, tempDir string, timeout time.Duration) Validator {
	return fixedValidator{validator: validate.New(validate.Config{
		BinaryPath: binaryPath,
		GeodataDir: geodataDir,
		TempDir:    tempDir,
		Timeout:    timeout,
	})}
}

// fixedValidator adapts validate.Validator to the Validator seam.
type fixedValidator struct {
	validator *validate.Validator
}

// Validate converts the candidate and maps the validation result.
func (v fixedValidator) Validate(ctx context.Context, candidate Candidate) (ValidationResult, error) {
	result, err := v.validator.Validate(ctx, validate.Candidate{
		Config:     candidate.Config,
		Providers:  candidate.Providers,
		OutputMode: candidate.OutputMode,
	})
	if err != nil {
		return ValidationResult{}, err
	}
	return validationResultFrom(result), nil
}

// validationResultFrom maps one validate.Result onto the app seam, preserving
// every per-layer outcome so the HTTP layer can report the real stages.
func validationResultFrom(result validate.Result) ValidationResult {
	return ValidationResult{
		OK:                result.OK,
		InternalOK:        result.InternalOK,
		MihomoOK:          result.MihomoOK,
		ProviderMihomoOK:  result.ProviderMihomoOK,
		Diags:             result.Diags,
		Mihomo:            mihomoCheckFrom(result.Mihomo),
		MihomoRan:         result.MihomoRan,
		ProviderMihomo:    mihomoCheckFrom(result.ProviderMihomo),
		ProviderMihomoRan: result.ProviderMihomoRan,
		CheckedAt:         result.CheckedAt,
		InternalDuration:  result.InternalDuration,
	}
}

// mihomoCheckFrom converts one external check result to the app seam.
func mihomoCheckFrom(result validate.MihomoResult) MihomoRun {
	return MihomoRun{
		Version:  result.Version,
		ExitCode: result.ExitCode,
		TimedOut: result.TimedOut,
		Output:   result.Stderr,
		Duration: result.Duration,
	}
}

// maxCachedValidators bounds the settings-driven validator cache. Settings
// change rarely; the bound only guarantees a pathological update loop cannot
// grow the cache without limit.
const maxCachedValidators = 4

// NewSettingsValidator returns the production validator of the serve path. It
// reads the runtime settings on every call so mihomo_binary, geodata_dir and
// mihomo_timeout_ms changes take effect immediately.
func NewSettingsValidator(database *store.DB, tempDir string) Validator {
	return &settingsValidator{
		database: database,
		tempDir:  tempDir,
		cached:   make(map[string]*validate.Validator),
	}
}

// settingsValidator selects the validate.Validator matching the current
// settings snapshot and caches the binary version probe per configuration.
type settingsValidator struct {
	database *store.DB
	tempDir  string

	mu     sync.Mutex
	cached map[string]*validate.Validator
}

// Validate reads the settings snapshot, selects the matching validator and
// runs the two-layer validation.
func (v *settingsValidator) Validate(ctx context.Context, candidate Candidate) (ValidationResult, error) {
	if v.database == nil {
		return ValidationResult{}, fmt.Errorf("app: settings-backed validator requires the service database")
	}
	settings, err := v.database.GetSettings(ctx)
	if err != nil {
		return ValidationResult{}, fmt.Errorf("app: read settings: %w", err)
	}
	validator := v.validatorFor(settings)
	result, err := validator.Validate(ctx, validate.Candidate{
		Config:     candidate.Config,
		Providers:  candidate.Providers,
		OutputMode: candidate.OutputMode,
	})
	if err != nil {
		return ValidationResult{}, err
	}
	return validationResultFrom(result), nil
}

// validatorFor returns the cached validator of one settings snapshot.
func (v *settingsValidator) validatorFor(settings domain.Settings) *validate.Validator {
	key := fmt.Sprintf("%s|%s|%d", settings.MihomoBinary, settings.GeodataDir, settings.MihomoTimeoutMS)
	v.mu.Lock()
	defer v.mu.Unlock()
	if validator, ok := v.cached[key]; ok {
		return validator
	}
	if len(v.cached) >= maxCachedValidators {
		v.cached = make(map[string]*validate.Validator)
	}
	validator := validate.New(validate.Config{
		BinaryPath: settings.MihomoBinary,
		GeodataDir: settings.GeodataDir,
		TempDir:    v.tempDir,
		Timeout:    time.Duration(settings.MihomoTimeoutMS) * time.Millisecond,
	})
	v.cached[key] = validator
	return validator
}

// NewLegacyINIImporter returns the production INI importer: the resolved
// importer with the SSRF-checked remote fetcher.
func NewLegacyINIImporter() Importer {
	return legacyImporter{importer: legacyini.Importer{Fetcher: legacyini.NewHTTPFetcher()}}
}

// legacyImporter adapts legacyini.Importer to the Importer seam.
type legacyImporter struct {
	importer legacyini.Importer
}

// Preview converts one import request and maps the result; blocking diagnostics
// travel through the DiagnosticError carrier.
func (i legacyImporter) Preview(ctx context.Context, req ImportRequest) (ImportResult, error) {
	layers := make([]legacyini.Layer, 0, len(req.Layers))
	for _, layer := range req.Layers {
		layers = append(layers, legacyini.Layer{Name: layer.Name, Content: layer.Content})
	}
	preview, err := i.importer.Preview(ctx, legacyini.ImportRequest{
		Entry:               req.Entry,
		Layers:              layers,
		Files:               req.Files,
		Zip:                 req.Zip,
		URLs:                req.URLs,
		ImportRoot:          req.ImportRoot,
		AllowPrivate:        req.AllowPrivate,
		GitHubMirrorPrefix:  req.GitHubMirrorPrefix,
		GitHubMirrorTargets: req.GitHubMirrorTargets,
	})
	if err != nil {
		return ImportResult{}, &DiagnosticError{Diagnostics: diagnosticsFromError(err), Err: err}
	}
	return ImportResult{
		Routing:     preview.Routing,
		Tree:        preview.Tree,
		Report:      preview.Report,
		Diagnostics: preview.Diagnostics,
	}, nil
}

// NewRoutingParser returns the production native routing parser.
func NewRoutingParser() RoutingParser { return routingParser{} }

// routingParser adapts routing.Parse to the RoutingParser seam.
type routingParser struct{}

// Parse decodes and validates one strict native routing document. The routing
// package exposes its diagnostics on the error value; they are re-wrapped in the
// app diagnostic carrier so the use cases can render them.
func (routingParser) Parse(ctx context.Context, modelYAML []byte) (domain.Routing, error) {
	if err := ctx.Err(); err != nil {
		return domain.Routing{}, err
	}
	model, err := routing.Parse(modelYAML)
	if err != nil {
		var validationErr *routing.ValidationError
		if errors.As(err, &validationErr) && len(validationErr.Diagnostics) > 0 {
			return domain.Routing{}, &DiagnosticError{Diagnostics: validationErr.Diagnostics, Err: err}
		}
		return domain.Routing{}, err
	}
	return model, nil
}
