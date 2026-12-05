package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// ptr returns a pointer to v for optional JSON input fields.
func ptr[T any](v T) *T { return &v }

func TestSourceCRUD(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	created, err := env.service.CreateSource(ctx, SourceInput{
		Name: ptr("VPN1"),
		URL:  ptr("https://example.test/sub"),
	})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	if created.ID == "" || !domain.ValidID(created.ID) {
		t.Fatalf("generated id = %q", created.ID)
	}
	if created.Prefix != "[VPN1] " {
		t.Fatalf("default prefix = %q, want [VPN1] ", created.Prefix)
	}
	if created.Format != domain.SourceFormatAuto || created.Hosts != domain.HostsPolicyMerge || !created.Enabled {
		t.Fatalf("defaults = %+v", created)
	}
	if created.TimeoutMS <= 0 {
		t.Fatalf("default timeout = %d", created.TimeoutMS)
	}
	if created.LastStatus != domain.FetchStatusNever {
		t.Fatalf("last_status = %q", created.LastStatus)
	}

	sources, err := env.service.Sources(ctx)
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	if len(sources) != 1 || sources[0].URL != "https://example.test/sub" {
		t.Fatalf("sources = %+v", sources)
	}

	updated, err := env.service.UpdateSource(ctx, created.ID, SourceInput{
		Name:    ptr("VPN1 renamed"),
		Prefix:  ptr(""),
		Enabled: ptr(false),
	})
	if err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	if updated.Name != "VPN1 renamed" || updated.Prefix != "" || updated.Enabled {
		t.Fatalf("updated = %+v", updated)
	}
	if updated.URL != "https://example.test/sub" {
		t.Fatalf("partial update lost url: %+v", updated)
	}

	if err := env.service.DeleteSource(ctx, created.ID); err != nil {
		t.Fatalf("DeleteSource: %v", err)
	}
	if _, err := env.service.Source(ctx, created.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted source read = %v, want not found", err)
	}
}

func TestSourceValidation(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	cases := []struct {
		name  string
		input SourceInput
		kind  Kind
	}{
		{"missing name", SourceInput{URL: ptr("https://example.test")}, KindBadRequest},
		{"missing location", SourceInput{Name: ptr("x")}, KindInvalid},
		{"both locations", SourceInput{Name: ptr("x"), URL: ptr("https://example.test"), Content: ptr("proxies: []")}, KindInvalid},
		{"bad scheme", SourceInput{Name: ptr("x"), URL: ptr("ftp://example.test/x")}, KindInvalid},
		{"bad format", SourceInput{Name: ptr("x"), Content: ptr("proxies: []"), Format: ptr("sql")}, KindInvalid},
		{"bad hosts", SourceInput{Name: ptr("x"), Content: ptr("proxies: []"), Hosts: ptr("keep")}, KindInvalid},
		{"bad timeout", SourceInput{Name: ptr("x"), Content: ptr("proxies: []"), TimeoutMS: ptr(0)}, KindInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.service.CreateSource(ctx, tc.input)
			assertKind(t, err, tc.kind)
		})
	}

	if _, err := env.service.CreateSource(ctx, SourceInput{Name: ptr("dup"), Content: ptr("proxies: []"), ID: ptr("fixed")}); err != nil {
		t.Fatalf("CreateSource with id: %v", err)
	}
	_, err := env.service.CreateSource(ctx, SourceInput{Name: ptr("dup2"), Content: ptr("proxies: []"), ID: ptr("fixed")})
	failure := assertKind(t, err, KindInvalid)
	if failure.Code != "SOURCE_EXISTS" {
		t.Fatalf("duplicate code = %q", failure.Code)
	}
}

func TestDeleteReferencedSourceConflicts(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", testRoutingYAML)
	env.seedProfile(t, "router", []string{"vpn1"}, "rt", domain.OutputModeInline)

	err := env.service.DeleteSource(ctx, "vpn1")
	failure := assertKind(t, err, KindConflict)
	if failure.Code != "REFERENCED" {
		t.Fatalf("code = %q", failure.Code)
	}
}

func TestTestSourceWithInlineContent(t *testing.T) {
	env := newTestEnv(t)
	result, err := env.service.TestSource(context.Background(), SourceInput{
		Name:    ptr("inline"),
		Content: ptr("proxies: []\n"),
	})
	if err != nil {
		t.Fatalf("TestSource: %v", err)
	}
	if !result.OK || result.Nodes.Total != 2 || result.Nodes.Types["anytls"] != 2 {
		t.Fatalf("source test = %+v", result)
	}
	if len(result.Domains) != 1 || result.Domains[0] != "node.a.test" {
		t.Fatalf("domains = %v", result.Domains)
	}
	if result.Resolver.Origin != "self-deref" {
		t.Fatalf("resolver = %+v", result.Resolver)
	}
	if len(result.Ignored) != 1 || result.Ignored[0] != "rules" {
		t.Fatalf("ignored = %v", result.Ignored)
	}
}

func TestTestSourceDraftDoesNotPersist(t *testing.T) {
	env := newTestEnv(t)
	env.fetcher.results = map[string]FetchResult{
		"https://example.test/sub": {Content: []byte("proxies: []\n"), ETag: "v1", Status: 200},
	}
	result, err := env.service.TestSource(context.Background(), SourceInput{
		Name: ptr("draft"),
		URL:  ptr("https://example.test/sub"),
	})
	if err != nil {
		t.Fatalf("TestSource: %v", err)
	}
	if !result.OK {
		t.Fatalf("source test = %+v", result)
	}
	if sources, err := env.service.Sources(context.Background()); err != nil || len(sources) != 0 {
		t.Fatalf("draft source persisted: %v %v", sources, err)
	}
	if _, err := env.store.GetFetchCache(context.Background(), domain.FetchKindSource, "draft"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("draft fetch cache persisted: %v", err)
	}
}

func TestFetchSourceCachesAndUpdatesStatus(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSource(t, testSource("vpn1"))
	// URL sources need a url instead of inline content.
	src, err := env.service.Source(ctx, "vpn1")
	if err != nil {
		t.Fatalf("Source: %v", err)
	}
	if _, err := env.service.UpdateSource(ctx, "vpn1", SourceInput{URL: ptr("https://example.test/sub"), Content: ptr("")}); err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	_ = src
	env.fetcher.results = map[string]FetchResult{
		"https://example.test/sub": {Content: []byte("proxies: []\n"), ETag: "v1", LastModified: "Wed, 21 Oct 2026 07:28:00 GMT", Status: 200},
	}

	result, err := env.service.FetchSource(ctx, "vpn1")
	if err != nil {
		t.Fatalf("FetchSource: %v", err)
	}
	if !result.OK {
		t.Fatalf("fetch result = %+v", result)
	}
	cache, err := env.store.GetFetchCache(ctx, domain.FetchKindSource, "vpn1")
	if err != nil {
		t.Fatalf("GetFetchCache: %v", err)
	}
	if cache.ETag != "v1" || string(cache.Content) != "proxies: []\n" {
		t.Fatalf("cache = %+v", cache)
	}
	stored, err := env.store.GetSource(ctx, "vpn1")
	if err != nil {
		t.Fatalf("GetSource: %v", err)
	}
	if stored.LastStatus != domain.FetchStatusOK || stored.LastFetchedAt == nil {
		t.Fatalf("source status = %+v", stored)
	}
	if !stored.LastFetchedAt.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("last_fetched_at = %v", stored.LastFetchedAt)
	}
}

func TestFetchSourceFailureFallsBackToCache(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSource(t, testSource("vpn1"))
	if _, err := env.service.UpdateSource(ctx, "vpn1", SourceInput{URL: ptr("https://example.test/sub"), Content: ptr("")}); err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	if err := env.store.PutFetchCache(ctx, domain.FetchCache{
		Kind:      domain.FetchKindSource,
		CacheKey:  "vpn1",
		Content:   []byte("proxies: []\n"),
		FetchedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		ETag:      "cached",
	}); err != nil {
		t.Fatalf("PutFetchCache: %v", err)
	}
	env.fetcher.errs = map[string]error{"https://example.test/sub": errors.New("upstream down")}

	result, err := env.service.FetchSource(ctx, "vpn1")
	if err != nil {
		t.Fatalf("FetchSource: %v", err)
	}
	if !result.OK {
		t.Fatalf("cached fetch should still parse: %+v", result)
	}
	found := false
	for _, diag := range result.Diagnostics {
		if diag.Code == "SRC_FETCH_CACHE" && diag.Severity == domain.SeverityWarning {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing stale-cache warning: %+v", result.Diagnostics)
	}
	stored, err := env.store.GetSource(ctx, "vpn1")
	if err != nil {
		t.Fatalf("GetSource: %v", err)
	}
	if stored.LastStatus != domain.FetchStatusStale {
		t.Fatalf("last_status = %q, want stale", stored.LastStatus)
	}
}

func TestFetchSourceWithoutFetcherAndNoCache(t *testing.T) {
	env := newTestEnv(t)
	env.service.Fetcher = nil
	ctx := context.Background()
	env.seedSource(t, testSource("vpn1"))
	if _, err := env.service.UpdateSource(ctx, "vpn1", SourceInput{URL: ptr("https://example.test/sub"), Content: ptr("")}); err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	result, err := env.service.FetchSource(ctx, "vpn1")
	if err != nil {
		t.Fatalf("FetchSource: %v", err)
	}
	if result.OK || !result.Diagnostics.HasErrors() {
		t.Fatalf("fetch without fetcher = %+v", result)
	}
}

func TestSourceTestReportsExplicitWiringErrors(t *testing.T) {
	env := newTestEnv(t)
	env.service.Parser = nil
	_, err := env.service.TestSource(context.Background(), SourceInput{Name: ptr("x"), Content: ptr("proxies: []")})
	failure := assertKind(t, err, KindUnavailable)
	if failure.Code != "PARSER_UNAVAILABLE" {
		t.Fatalf("code = %q", failure.Code)
	}
}

func TestSourceContentOnlyLocationIsExclusive(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	content := "# 固定内容\nproxies: []\n"

	created, err := env.service.CreateSource(ctx, SourceInput{
		Name:    ptr("fixed"),
		Content: ptr(content),
		Format:  ptr("yaml"),
	})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	if created.Kind != domain.SourceKindContent || created.ContentBytes != len(content) || created.URL != "" {
		t.Fatalf("content source summary = %+v", created.SourceSummary)
	}
	if created.Content != content {
		t.Fatalf("detail content = %q", created.Content)
	}

	summaries, err := env.service.Sources(ctx)
	if err != nil {
		t.Fatalf("Sources: %v", err)
	}
	if len(summaries) != 1 || summaries[0].Kind != domain.SourceKindContent ||
		summaries[0].ContentBytes != len(content) || summaries[0].URL != "" {
		t.Fatalf("list summary = %+v", summaries)
	}

	// Switching an existing source to a URL clears the inline body, and back.
	updated, err := env.service.UpdateSource(ctx, created.ID, SourceInput{
		URL:     ptr("https://example.test/sub"),
		Content: ptr(""),
	})
	if err != nil {
		t.Fatalf("UpdateSource to url: %v", err)
	}
	if updated.Kind != domain.SourceKindURL || updated.URL != "https://example.test/sub" ||
		updated.Content != "" || updated.ContentBytes != 0 {
		t.Fatalf("url source = %+v", updated)
	}

	updated, err = env.service.UpdateSource(ctx, created.ID, SourceInput{
		URL:     ptr(""),
		Content: ptr(content),
	})
	if err != nil {
		t.Fatalf("UpdateSource back to content: %v", err)
	}
	if updated.Kind != domain.SourceKindContent || updated.URL != "" ||
		updated.Content != content || updated.ContentBytes != len(content) {
		t.Fatalf("content source after switch = %+v", updated)
	}
}

func TestFetchContentOnlySourceStaysOffline(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSource(t, testSource("fixed"))

	result, err := env.service.FetchSource(ctx, "fixed")
	if err != nil {
		t.Fatalf("FetchSource: %v", err)
	}
	if !result.OK || result.Kind != domain.SourceKindContent || result.Refreshed {
		t.Fatalf("content fetch result = %+v", result)
	}
	if calls := env.fetcher.callCount(); calls != 0 {
		t.Fatalf("content-only fetch made %d network calls", calls)
	}
	if _, err := env.store.GetFetchCache(ctx, domain.FetchKindSource, "fixed"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("content-only fetch wrote a fetch cache entry: %v", err)
	}
	for _, diag := range result.Diagnostics {
		if diag.Code == "SRC_FETCH_CACHE" || diag.Code == "SRC_FETCH" {
			t.Fatalf("content-only fetch produced a fetch diagnostic: %+v", diag)
		}
	}
	stored, err := env.store.GetSource(ctx, "fixed")
	if err != nil {
		t.Fatalf("GetSource: %v", err)
	}
	if stored.LastStatus != domain.FetchStatusNever || stored.LastFetchedAt != nil {
		t.Fatalf("content-only fetch changed fetch metadata: %+v", stored)
	}
}

func TestTestSourceContentOnlyStaysOffline(t *testing.T) {
	env := newTestEnv(t)
	result, err := env.service.TestSource(context.Background(), SourceInput{
		Name:    ptr("draft"),
		Content: ptr("proxies: []\n"),
	})
	if err != nil {
		t.Fatalf("TestSource: %v", err)
	}
	if result.Kind != domain.SourceKindContent || result.Refreshed || !result.OK {
		t.Fatalf("content-only source test = %+v", result)
	}
	if calls := env.fetcher.callCount(); calls != 0 {
		t.Fatalf("content-only source test made %d network calls", calls)
	}
	if sources, err := env.service.Sources(context.Background()); err != nil || len(sources) != 0 {
		t.Fatalf("draft source persisted: %v %v", sources, err)
	}
}

func TestSourceContentSizeLimit(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.FetchMaxBodyBytes = 32
	})
	big := strings.Repeat("x", 33)

	_, err := env.service.CreateSource(ctx, SourceInput{Name: ptr("big"), Content: ptr(big)})
	failure := assertKind(t, err, KindInvalid)
	if failure.Code != "SOURCE_CONTENT_SIZE" {
		t.Fatalf("create size code = %q", failure.Code)
	}

	_, err = env.service.TestSource(ctx, SourceInput{Name: ptr("big"), Content: ptr(big)})
	failure = assertKind(t, err, KindInvalid)
	if failure.Code != "SOURCE_CONTENT_SIZE" {
		t.Fatalf("test size code = %q", failure.Code)
	}

	created, err := env.service.CreateSource(ctx, SourceInput{Name: ptr("ok"), Content: ptr("proxies: []\n")})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	_, err = env.service.UpdateSource(ctx, created.ID, SourceInput{Content: ptr(big)})
	failure = assertKind(t, err, KindInvalid)
	if failure.Code != "SOURCE_CONTENT_SIZE" {
		t.Fatalf("update size code = %q", failure.Code)
	}

	// A URL source is not bounded by the inline content limit.
	if _, err := env.service.CreateSource(ctx, SourceInput{Name: ptr("url"), URL: ptr("https://example.test/sub")}); err != nil {
		t.Fatalf("CreateSource url: %v", err)
	}
}

func TestOversizedStoredContentIsDiagnosed(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSource(t, testSource("fixed"))
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.FetchMaxBodyBytes = 4
	})

	result, err := env.service.FetchSource(ctx, "fixed")
	if err != nil {
		t.Fatalf("FetchSource: %v", err)
	}
	if result.OK || result.Kind != domain.SourceKindContent || result.Refreshed {
		t.Fatalf("oversized content result = %+v", result)
	}
	found := false
	for _, diag := range result.Diagnostics {
		if diag.Code == "SRC_CONTENT_SIZE" && diag.Severity == domain.SeverityError {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing SRC_CONTENT_SIZE diagnostic: %+v", result.Diagnostics)
	}
	if calls := env.fetcher.callCount(); calls != 0 {
		t.Fatalf("oversized inline content made %d network calls", calls)
	}
}

func TestContentOnlyGenerationAndSubscriptionSkipNetwork(t *testing.T) {
	env := newTestEnv(t)
	token := "test-subscription-token"
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.SubscriptionToken = domain.SubscriptionToken(token)
	})
	seedBasicProfile(t, env, domain.OutputModeInline)
	ctx := context.Background()

	if _, err := env.service.PreviewProfile(ctx, "router", nil); err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if calls := env.fetcher.callCount(); calls != 0 {
		t.Fatalf("content-only preview made %d network calls", calls)
	}
	if _, err := env.service.Subscription(ctx, "router", token); err != nil {
		t.Fatalf("Subscription: %v", err)
	}
	if calls := env.fetcher.callCount(); calls != 0 {
		t.Fatalf("content-only subscription made %d network calls", calls)
	}
	if _, err := env.store.GetFetchCache(ctx, domain.FetchKindSource, "vpn1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("content-only generation wrote a fetch cache entry: %v", err)
	}
}
