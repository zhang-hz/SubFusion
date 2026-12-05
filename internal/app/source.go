package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// validSourceURL reports whether rawURL is an absolute http(s) URL.
func validSourceURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	return parsed.Host != ""
}

// sourceDefaults fills the documented defaults for a new source definition.
func sourceDefaults(in SourceInput, settings domain.Settings) domain.Source {
	name := ""
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
	}
	src := domain.Source{
		Name:         name,
		Format:       domain.SourceFormatAuto,
		Headers:      map[string]string{},
		HostsPolicy:  domain.HostsPolicyMerge,
		Enabled:      true,
		TimeoutMS:    settings.FetchTimeoutMS,
		PseudoFilter: []string{},
	}
	if in.ID != nil {
		src.ID = strings.TrimSpace(*in.ID)
	}
	if in.Format != nil {
		src.Format = domain.SourceFormat(*in.Format)
	}
	if in.URL != nil {
		src.URL = strings.TrimSpace(*in.URL)
	}
	if in.Content != nil {
		src.Content = *in.Content
	}
	if in.Headers != nil {
		src.Headers = in.Headers
	}
	if in.Prefix != nil {
		src.Prefix = *in.Prefix
	} else {
		src.Prefix = "[" + name + "] "
	}
	if in.Include != nil {
		src.Include = *in.Include
	}
	if in.Exclude != nil {
		src.Exclude = *in.Exclude
	}
	if in.PseudoFilter != nil {
		src.PseudoFilter = *in.PseudoFilter
	}
	if in.DisablePseudoFilter != nil {
		src.DisablePseudoFilter = *in.DisablePseudoFilter
	}
	if in.Hosts != nil {
		src.HostsPolicy = domain.HostsPolicy(*in.Hosts)
	}
	if in.Enabled != nil {
		src.Enabled = *in.Enabled
	}
	if in.TimeoutMS != nil {
		src.TimeoutMS = *in.TimeoutMS
	}
	return src
}

// applySourcePatch merges the provided fields over an existing source.
func applySourcePatch(src domain.Source, in SourceInput) domain.Source {
	if in.Name != nil {
		src.Name = strings.TrimSpace(*in.Name)
	}
	if in.URL != nil {
		src.URL = strings.TrimSpace(*in.URL)
	}
	if in.Content != nil {
		src.Content = *in.Content
	}
	if in.Format != nil {
		src.Format = domain.SourceFormat(*in.Format)
	}
	if in.Headers != nil {
		src.Headers = in.Headers
	}
	if in.Prefix != nil {
		src.Prefix = *in.Prefix
	}
	if in.Include != nil {
		src.Include = *in.Include
	}
	if in.Exclude != nil {
		src.Exclude = *in.Exclude
	}
	if in.PseudoFilter != nil {
		src.PseudoFilter = *in.PseudoFilter
	}
	if in.DisablePseudoFilter != nil {
		src.DisablePseudoFilter = *in.DisablePseudoFilter
	}
	if in.Hosts != nil {
		src.HostsPolicy = domain.HostsPolicy(*in.Hosts)
	}
	if in.Enabled != nil {
		src.Enabled = *in.Enabled
	}
	if in.TimeoutMS != nil {
		src.TimeoutMS = *in.TimeoutMS
	}
	return src
}

// invalidSource builds a 422 failure with the matching source diagnostic.
func invalidSource(code, message string) *Failure {
	return invalid(code, message, errDiagnostic(domain.DiagnosticCode(code), domain.ScopeSource, message))
}

// validateSource checks the documented source-definition invariants that the
// store does not cover (content/url exclusivity and URL scheme).
func validateSource(src domain.Source) error {
	if !domain.ValidID(src.ID) {
		return invalidSource("SOURCE_ID_INVALID", "source id does not match the identifier format")
	}
	if strings.TrimSpace(src.Name) == "" {
		return invalidSource("SOURCE_NAME", "source name must not be empty")
	}
	if !src.Format.Valid() {
		return invalidSource("SOURCE_FORMAT", "source format is not supported")
	}
	if !src.HostsPolicy.Valid() {
		return invalidSource("SOURCE_HOSTS", "source hosts policy is not supported")
	}
	hasURL := strings.TrimSpace(src.URL) != ""
	hasContent := strings.TrimSpace(src.Content) != ""
	switch {
	case hasURL && hasContent:
		return invalidSource("SOURCE_LOCATION", "source must define either url or content, not both")
	case !hasURL && !hasContent:
		return invalidSource("SOURCE_LOCATION", "source must define url or content")
	}
	if hasURL && !validSourceURL(src.URL) {
		return invalidSource("SOURCE_URL", "source url must be an absolute http(s) URL")
	}
	if src.TimeoutMS <= 0 {
		return invalidSource("SOURCE_TIMEOUT", "source timeout_ms must be positive")
	}
	return nil
}

// validateSourceContentSize checks the inline body against the documented
// fetch_max_body_bytes limit. The limit applies to fetched responses and to
// stored fixed content alike (docs/design/storage.md "内容大小").
func validateSourceContentSize(src domain.Source, settings domain.Settings) error {
	if src.Kind() != domain.SourceKindContent {
		return nil
	}
	limit := settings.FetchMaxBodyBytes
	if limit <= 0 {
		return nil
	}
	if size := int64(len(src.Content)); size > limit {
		return invalidSource("SOURCE_CONTENT_SIZE", fmt.Sprintf("source content is %d bytes, above the %d byte fetch_max_body_bytes limit", size, limit))
	}
	return nil
}

// sourceSummary converts a stored source to its list representation. contentBytes
// is the stored inline body length; the body itself never enters a summary.
func sourceSummary(src domain.Source, contentBytes int) SourceSummary {
	summary := SourceSummary{
		ID:            src.ID,
		Name:          src.Name,
		Kind:          src.Kind(),
		Format:        src.Format,
		Prefix:        src.Prefix,
		Enabled:       src.Enabled,
		LastStatus:    src.LastStatus,
		LastError:     src.LastError,
		LastFetchedAt: src.LastFetchedAt,
	}
	if summary.Kind == domain.SourceKindURL {
		summary.URL = src.URL
	} else {
		summary.ContentBytes = contentBytes
	}
	return summary
}

// sourceDetail converts a stored source to its detail representation.
func sourceDetail(src domain.Source) SourceDetail {
	headers := make(map[string]string, len(src.Headers))
	for key, value := range src.Headers {
		headers[key] = value
	}
	pseudo := append([]string{}, src.PseudoFilter...)
	return SourceDetail{
		SourceSummary:       sourceSummary(src, len(src.Content)),
		Content:             src.Content,
		Headers:             headers,
		Include:             src.Include,
		Exclude:             src.Exclude,
		PseudoFilter:        pseudo,
		DisablePseudoFilter: src.DisablePseudoFilter,
		Hosts:               src.HostsPolicy,
		TimeoutMS:           src.TimeoutMS,
	}
}

// Sources returns every source as a summary: content and header values stay
// out of the list response, and the stored bodies are never read from storage.
func (s *Service) Sources(ctx context.Context) ([]SourceSummary, error) {
	metadatas, err := s.Store.ListSourceMetadata(ctx)
	if err != nil {
		return nil, err
	}
	summaries := make([]SourceSummary, 0, len(metadatas))
	for _, metadata := range metadatas {
		summaries = append(summaries, sourceSummary(metadata.Source, metadata.ContentBytes))
	}
	return summaries, nil
}

// Source returns one source with content and headers.
func (s *Service) Source(ctx context.Context, id string) (SourceDetail, error) {
	src, err := s.Store.GetSource(ctx, id)
	if err != nil {
		return SourceDetail{}, err
	}
	return sourceDetail(src), nil
}

// CreateSource stores a new source definition.
func (s *Service) CreateSource(ctx context.Context, in SourceInput) (SourceDetail, error) {
	if in.Name == nil {
		return SourceDetail{}, badRequest("NAME_REQUIRED", "source name is required")
	}
	settings, err := s.settingsSnapshot(ctx)
	if err != nil {
		return SourceDetail{}, err
	}
	src := sourceDefaults(in, settings)
	if src.ID == "" {
		generated, err := newID("src")
		if err != nil {
			return SourceDetail{}, err
		}
		src.ID = generated
	}
	src.LastStatus = domain.FetchStatusNever
	if err := validateSource(src); err != nil {
		return SourceDetail{}, err
	}
	if err := validateSourceContentSize(src, settings); err != nil {
		return SourceDetail{}, err
	}
	if _, err := s.Store.GetSource(ctx, src.ID); err == nil {
		return SourceDetail{}, invalid("SOURCE_EXISTS", "source "+src.ID+" already exists")
	} else if !errors.Is(err, store.ErrNotFound) {
		return SourceDetail{}, err
	}
	if err := s.Store.CreateSource(ctx, src); err != nil {
		return SourceDetail{}, err
	}
	return s.Source(ctx, src.ID)
}

// UpdateSource merges the provided fields over an existing source. Fetch
// metadata is preserved and the source id is immutable.
func (s *Service) UpdateSource(ctx context.Context, id string, in SourceInput) (SourceDetail, error) {
	existing, err := s.Store.GetSource(ctx, id)
	if err != nil {
		return SourceDetail{}, err
	}
	if in.ID != nil && strings.TrimSpace(*in.ID) != id {
		return SourceDetail{}, invalid("SOURCE_ID_IMMUTABLE", "source id is immutable")
	}
	updated := applySourcePatch(existing, in)
	if err := validateSource(updated); err != nil {
		return SourceDetail{}, err
	}
	settings, err := s.settingsSnapshot(ctx)
	if err != nil {
		return SourceDetail{}, err
	}
	if err := validateSourceContentSize(updated, settings); err != nil {
		return SourceDetail{}, err
	}
	if err := s.Store.UpdateSource(ctx, updated); err != nil {
		return SourceDetail{}, err
	}
	return s.Source(ctx, id)
}

// DeleteSource deletes a source; profiles selecting it block deletion with a
// conflict.
func (s *Service) DeleteSource(ctx context.Context, id string) error {
	return s.Store.DeleteSource(ctx, id)
}

// TestSource fetches and parses a draft source without writing storage.
func (s *Service) TestSource(ctx context.Context, in SourceInput) (SourceTest, error) {
	if in.Name == nil {
		return SourceTest{}, badRequest("NAME_REQUIRED", "source name is required")
	}
	settings, err := s.settingsSnapshot(ctx)
	if err != nil {
		return SourceTest{}, err
	}
	draft := sourceDefaults(in, settings)
	draft.ID = "draft"
	draft.LastStatus = domain.FetchStatusNever
	if err := validateSource(draft); err != nil {
		return SourceTest{}, err
	}
	if err := validateSourceContentSize(draft, settings); err != nil {
		return SourceTest{}, err
	}
	ctx, cancel := s.operationContext(ctx)
	defer cancel()
	parsed, _, diags, err := s.loadSource(ctx, draft, settings, false)
	if err != nil {
		return SourceTest{}, err
	}
	return buildSourceTest(draft.Kind(), draft.Kind() == domain.SourceKindURL, parsed, diags), nil
}

// buildSourceTest renders a source test response with stable, non-nil arrays.
// kind/refreshed describe the tested definition: fixed content is parsed in
// place and never reported as refreshed.
func buildSourceTest(kind domain.SourceKind, refreshed bool, parsed *ParsedSource, diags domain.Diagnostics) SourceTest {
	test := SourceTest{
		OK:          !diags.HasErrors(),
		Kind:        kind,
		Refreshed:   refreshed,
		Nodes:       NodeSummary{Types: map[string]int{}},
		Domains:     []string{},
		Resolver:    ResolverSummary{Servers: []string{}, Warnings: []string{}},
		Hosts:       []map[string]any{},
		Ignored:     []string{},
		Diagnostics: diags,
	}
	if test.Diagnostics == nil {
		test.Diagnostics = domain.Diagnostics{}
	}
	if parsed == nil {
		return test
	}
	test.Nodes = parsed.Nodes
	if test.Nodes.Types == nil {
		test.Nodes.Types = map[string]int{}
	}
	if parsed.Domains != nil {
		test.Domains = parsed.Domains
	}
	test.Resolver = parsed.Resolver
	if test.Resolver.Servers == nil {
		test.Resolver.Servers = []string{}
	}
	if test.Resolver.Warnings == nil {
		test.Resolver.Warnings = []string{}
	}
	if parsed.Hosts != nil {
		test.Hosts = parsed.Hosts
	} else if len(parsed.Snapshot.Hosts) > 0 {
		keys := make([]string, 0, len(parsed.Snapshot.Hosts))
		for key := range parsed.Snapshot.Hosts {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		hosts := make([]map[string]any, 0, len(keys))
		for _, key := range keys {
			hosts = append(hosts, map[string]any{key: parsed.Snapshot.Hosts[key]})
		}
		test.Hosts = hosts
	}
	if parsed.Snapshot.IgnoredSections != nil {
		test.Ignored = parsed.Snapshot.IgnoredSections
	}
	return test
}

// FetchSource refreshes one source's fetch cache and reports the parse summary.
// A fixed-content source needs no refresh: its stored body is parsed directly
// and the call performs no network access, writes no fetch cache entry and
// reports refreshed=false.
func (s *Service) FetchSource(ctx context.Context, id string) (SourceTest, error) {
	src, err := s.Store.GetSource(ctx, id)
	if err != nil {
		return SourceTest{}, err
	}
	settings, err := s.settingsSnapshot(ctx)
	if err != nil {
		return SourceTest{}, err
	}
	kind := src.Kind()
	refreshed := kind == domain.SourceKindURL
	ctx, cancel := s.operationContext(ctx)
	defer cancel()
	parsed, _, diags, err := s.loadSource(ctx, src, settings, refreshed)
	if err != nil {
		return SourceTest{}, err
	}
	return buildSourceTest(kind, refreshed, parsed, diags), nil
}

// loadSource resolves one source body: inline content is parsed directly, a URL
// source goes through the fetch cache with conditional revalidation. Failures
// fall back to cached content and mark the source stale; without cache they stay
// blocking diagnostics. persist controls the source-row status update (never
// done for drafts).
func (s *Service) loadSource(ctx context.Context, src domain.Source, settings domain.Settings, persist bool) (*ParsedSource, bool, domain.Diagnostics, error) {
	if s.Parser == nil {
		return nil, false, nil, unavailable("PARSER_UNAVAILABLE", "source parser is not wired")
	}
	content := []byte(src.Content)
	stale := false
	diags := domain.Diagnostics{}
	update := func(status domain.FetchStatus, lastErr, etag, lastModified string, fetchedAt *time.Time) {
		if !persist {
			return
		}
		src.LastStatus = status
		src.LastError = lastErr
		src.ETag = etag
		src.LastModified = lastModified
		src.LastFetchedAt = fetchedAt
		if err := s.Store.UpdateSource(ctx, src); err != nil {
			diags = append(diags, warnDiagnostic("SRC_STATUS", domain.ScopeSource, "source fetch status could not be stored: "+err.Error()))
		}
	}
	// Inline bodies are bounded by the same limit as fetched responses, so a
	// legacy or externally seeded oversized definition fails with a blocking,
	// diagnosable error instead of being parsed unconditionally.
	if kind := src.Kind(); kind == domain.SourceKindContent {
		if limit := settings.FetchMaxBodyBytes; limit > 0 && int64(len(content)) > limit {
			diags = append(diags, errDiagnostic("SRC_CONTENT_SIZE", domain.ScopeSource,
				fmt.Sprintf("source %s inline content is %d bytes, above the %d byte fetch_max_body_bytes limit", src.ID, len(content), limit)))
			return nil, false, diags, nil
		}
	}
	if strings.TrimSpace(src.Content) == "" {
		cache, cacheErr := s.Store.GetFetchCache(ctx, domain.FetchKindSource, src.ID)
		hasCache := cacheErr == nil
		if cacheErr != nil && !errors.Is(cacheErr, store.ErrNotFound) {
			return nil, false, nil, cacheErr
		}
		if s.Fetcher == nil {
			if hasCache {
				content = cache.Content
				stale = true
				diags = append(diags, warnDiagnostic("SRC_FETCH_CACHE", domain.ScopeSource, "fetcher is not wired; using cached source content"))
			} else {
				diags = append(diags, errDiagnostic("SRC_FETCH", domain.ScopeSource, "fetcher is not wired and source "+src.ID+" has no cached content"))
				return nil, false, diags, nil
			}
		} else {
			now := s.now().UTC()
			timeout := time.Duration(src.TimeoutMS) * time.Millisecond
			if src.TimeoutMS <= 0 {
				timeout = time.Duration(settings.FetchTimeoutMS) * time.Millisecond
			}
			req := FetchRequest{
				URL:                 src.URL,
				Headers:             mergedFetchHeaders(settings, src.Headers),
				Timeout:             timeout,
				AllowPrivate:        settings.AllowPrivateSources,
				MaxBody:             settings.FetchMaxBodyBytes,
				GitHubMirrorPrefix:  settings.GitHubMirrorPrefix,
				GitHubMirrorTargets: settings.GitHubMirrorTargets,
			}
			if hasCache {
				req.ETag = cache.ETag
				req.LastModified = cache.LastModified
			}
			result, fetchErr := s.Fetcher.Fetch(ctx, req)
			diags = append(diags, result.Warnings...)
			switch {
			case fetchErr != nil:
				if hasCache {
					content = cache.Content
					stale = true
					diags = append(diags, warnDiagnostic("SRC_FETCH_CACHE", domain.ScopeSource, "source "+src.ID+" fetch failed; using cached content: "+fetchErr.Error()))
					update(domain.FetchStatusStale, fetchErr.Error(), cache.ETag, cache.LastModified, &cache.FetchedAt)
				} else {
					diags = append(diags, fetchFailureDiagnostics(src.ID, fetchErr)...)
					update(domain.FetchStatusError, fetchErr.Error(), "", "", nil)
					return nil, false, diags, nil
				}
			case result.NotModified:
				if hasCache {
					content = cache.Content
					if persist {
						if err := s.Store.TouchFetchCache(ctx, domain.FetchKindSource, src.ID, now); err != nil {
							diags = append(diags, warnDiagnostic("SRC_CACHE", domain.ScopeSource, "source cache timestamp could not be updated: "+err.Error()))
						}
					}
					update(domain.FetchStatusOK, "", cache.ETag, cache.LastModified, &now)
				} else {
					diags = append(diags, errDiagnostic("SRC_CACHE", domain.ScopeSource, "source "+src.ID+" reported not-modified without cached content"))
					return nil, false, diags, nil
				}
			default:
				if len(result.Content) == 0 {
					diags = append(diags, errDiagnostic("SRC_EMPTY", domain.ScopeSource, "source "+src.ID+" returned an empty body"))
					update(domain.FetchStatusError, "empty response body", "", "", nil)
					return nil, false, diags, nil
				}
				content = result.Content
				if persist {
					if err := s.Store.PutFetchCache(ctx, domain.FetchCache{
						Kind:         domain.FetchKindSource,
						CacheKey:     src.ID,
						Content:      result.Content,
						ETag:         result.ETag,
						LastModified: result.LastModified,
						FetchedAt:    now,
					}); err != nil {
						diags = append(diags, warnDiagnostic("SRC_CACHE", domain.ScopeSource, "source cache could not be stored: "+err.Error()))
					}
				}
				update(domain.FetchStatusOK, "", result.ETag, result.LastModified, &now)
			}
		}
	}
	parsed, parseErr := s.Parser.Parse(ctx, src, content)
	if parseErr != nil {
		diags = append(diags, parseFailureDiagnostics(src.ID, parseErr)...)
		update(domain.FetchStatusError, parseErr.Error(), src.ETag, src.LastModified, src.LastFetchedAt)
		return nil, stale, diags, nil
	}
	// Parser warnings (ignored legacy sections, ignored proxy-providers, hosts
	// derivation notes) travel with the run so previews and source tests report
	// the same non-blocking findings as generation.
	diags = append(diags, parsed.Snapshot.Diagnostics...)
	if src.LastStatus == "" {
		src.LastStatus = domain.FetchStatusNever
	}
	return &parsed, stale, diags, nil
}

// fetchFailureDiagnostics returns the structured diagnostics of a failed pull,
// falling back to one SRC_FETCH diagnostic for opaque transport errors.
func fetchFailureDiagnostics(sourceID string, err error) domain.Diagnostics {
	if diags := diagnosticsFromError(err); len(diags) > 0 {
		return diags
	}
	return domain.Diagnostics{errDiagnostic("SRC_FETCH", domain.ScopeSource, "source "+sourceID+" fetch failed: "+err.Error())}
}

// parseFailureDiagnostics returns the structured diagnostics of a failed parse,
// falling back to one SRC_PARSE diagnostic for opaque parser errors.
func parseFailureDiagnostics(sourceID string, err error) domain.Diagnostics {
	if diags := diagnosticsFromError(err); len(diags) > 0 {
		return diags
	}
	return domain.Diagnostics{errDiagnostic("SRC_PARSE", domain.ScopeSource, "source "+sourceID+" could not be parsed: "+err.Error())}
}

// sourceLoad is one per-source slot of a generation run. Definitions are read
// in profile order, pulls run concurrently, and results are flattened in slot
// order afterwards so snapshot/diagnostic ordering stays deterministic.
type sourceLoad struct {
	definition domain.Source
	missing    bool
	parsed     *ParsedSource
	stale      bool
	diags      domain.Diagnostics
	err        error
}

// loadProfileSources resolves the enabled sources of a profile in profile
// order, reporting per-source diagnostics and whether cached content was used.
// Source pulls run in bounded parallel (settings.fetch_concurrency) but every
// result — snapshot, diagnostic and stale flag — is collected back in profile
// order. The stored source definitions are returned alongside the parsed
// snapshots because the generation stages need their prefix, filters and hosts
// policy.
func (s *Service) loadProfileSources(ctx context.Context, profile domain.Profile) ([]domain.SourceSnapshot, map[string]domain.Source, bool, domain.Diagnostics, error) {
	settings, err := s.settingsSnapshot(ctx)
	if err != nil {
		return nil, nil, false, nil, err
	}
	loads := make([]sourceLoad, len(profile.SourceIDs))
	active := make([]int, 0, len(profile.SourceIDs))
	for index, sourceID := range profile.SourceIDs {
		src, err := s.Store.GetSource(ctx, sourceID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				loads[index].missing = true
				continue
			}
			return nil, nil, false, nil, err
		}
		loads[index].definition = src
		if src.Enabled {
			active = append(active, index)
		}
	}
	forEachBounded(ctx, len(active), fetchConcurrency(settings.FetchConcurrency), func(position int) {
		index := active[position]
		loads[index].parsed, loads[index].stale, loads[index].diags, loads[index].err =
			s.loadSource(ctx, loads[index].definition, settings, true)
	})
	diags := domain.Diagnostics{}
	snapshots := make([]domain.SourceSnapshot, 0, len(profile.SourceIDs))
	definitions := make(map[string]domain.Source, len(profile.SourceIDs))
	stale := false
	for index := range loads {
		load := &loads[index]
		if load.err != nil {
			return nil, nil, false, nil, load.err
		}
		if load.missing {
			diags = append(diags, errDiagnostic("SRC_MISSING", domain.ScopeSource, "profile references missing source "+profile.SourceIDs[index]))
			continue
		}
		diags = append(diags, load.diags...)
		if load.parsed == nil {
			continue
		}
		if load.stale {
			stale = true
		}
		snapshot := load.parsed.Snapshot
		if snapshot.SourceID == "" {
			snapshot.SourceID = load.definition.ID
		}
		snapshots = append(snapshots, snapshot)
		definitions[load.definition.ID] = load.definition
	}
	return snapshots, definitions, stale, diags, nil
}

// mergedFetchHeaders builds the effective request headers: default UA and
// default headers first, per-source headers overriding case-insensitively.
func mergedFetchHeaders(settings domain.Settings, source map[string]string) map[string]string {
	headers := make(map[string]string, len(settings.DefaultHeaders)+len(source)+1)
	set := func(key, value string) {
		lower := strings.ToLower(key)
		for existing := range headers {
			if strings.ToLower(existing) == lower {
				delete(headers, existing)
			}
		}
		headers[key] = value
	}
	if settings.DefaultUserAgent != "" {
		set("User-Agent", settings.DefaultUserAgent)
	}
	for key, value := range settings.DefaultHeaders {
		set(key, value)
	}
	for key, value := range source {
		set(key, value)
	}
	return headers
}
