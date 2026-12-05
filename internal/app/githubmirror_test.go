package app

import (
	"context"
	"reflect"
	"testing"

	"subfusion/internal/domain"
	"subfusion/internal/githubmirror"
)

// TestSettingsGitHubMirrorPrefixNormalizesAndPersists pins the settings
// contract: a configured prefix is canonicalized (trailing "/") before it is
// stored and returned, an invalid value is a 422-class invalid failure, and an
// empty value disables mirroring.
func TestSettingsGitHubMirrorPrefixNormalizesAndPersists(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	settings, err := env.service.Settings(ctx)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if settings.GitHubMirrorPrefix != "" {
		t.Fatalf("default github_mirror_prefix = %q, want empty", settings.GitHubMirrorPrefix)
	}

	updated, err := env.service.UpdateSettings(ctx, SettingsPatch{GitHubMirrorPrefix: ptr("  https://ghproxy.example  ")})
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if updated.GitHubMirrorPrefix != "https://ghproxy.example/" {
		t.Fatalf("normalized prefix = %q, want trailing slash", updated.GitHubMirrorPrefix)
	}
	stored, err := env.store.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if stored.GitHubMirrorPrefix != "https://ghproxy.example/" {
		t.Fatalf("stored prefix = %q, want the normalized value", stored.GitHubMirrorPrefix)
	}

	// A path prefix keeps its path and only gains the trailing slash.
	updated, err = env.service.UpdateSettings(ctx, SettingsPatch{GitHubMirrorPrefix: ptr("https://ghproxy.example/gh")})
	if err != nil {
		t.Fatalf("UpdateSettings path prefix: %v", err)
	}
	if updated.GitHubMirrorPrefix != "https://ghproxy.example/gh/" {
		t.Fatalf("path prefix = %q", updated.GitHubMirrorPrefix)
	}

	invalid := []string{
		"ghproxy.example",
		"ftp://ghproxy.example/",
		"https://ghproxy.example/?token=1",
		"https://ghproxy.example/#fragment",
	}
	for _, raw := range invalid {
		_, err := env.service.UpdateSettings(ctx, SettingsPatch{GitHubMirrorPrefix: ptr(raw)})
		if err == nil {
			t.Fatalf("invalid prefix %q accepted", raw)
		}
		assertKind(t, err, KindInvalid)
	}
	// A rejected update leaves the previous value intact.
	current, err := env.service.Settings(ctx)
	if err != nil {
		t.Fatalf("Settings after invalid update: %v", err)
	}
	if current.GitHubMirrorPrefix != "https://ghproxy.example/gh/" {
		t.Fatalf("prefix changed by a rejected update: %q", current.GitHubMirrorPrefix)
	}

	updated, err = env.service.UpdateSettings(ctx, SettingsPatch{GitHubMirrorPrefix: ptr("")})
	if err != nil {
		t.Fatalf("clearing prefix: %v", err)
	}
	if updated.GitHubMirrorPrefix != "" {
		t.Fatalf("cleared prefix = %q", updated.GitHubMirrorPrefix)
	}
}

// TestSourceFetchPropagatesGitHubMirrorPrefix verifies the source fetch path
// hands the configured prefix to the fetch boundary while the source URL stays
// the original GitHub URL.
func TestSourceFetchPropagatesGitHubMirrorPrefix(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.GitHubMirrorPrefix = "https://ghproxy.example"
	})
	env.seedSource(t, testSource("vpn1"))
	const rawURL = "https://raw.githubusercontent.com/o/r/main/sub.yaml"
	if _, err := env.service.UpdateSource(ctx, "vpn1", SourceInput{URL: ptr(rawURL), Content: ptr("")}); err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	env.fetcher.results = map[string]FetchResult{
		rawURL: {Content: []byte("proxies: []\n"), Status: 200},
	}

	if _, err := env.service.FetchSource(ctx, "vpn1"); err != nil {
		t.Fatalf("FetchSource: %v", err)
	}
	if len(env.fetcher.calls) != 1 {
		t.Fatalf("fetch calls = %+v", env.fetcher.calls)
	}
	call := env.fetcher.calls[0]
	if call.URL != rawURL {
		t.Fatalf("fetch URL = %q, want the original GitHub URL", call.URL)
	}
	if call.GitHubMirrorPrefix != "https://ghproxy.example/" {
		t.Fatalf("fetch prefix = %q, want the normalized settings prefix", call.GitHubMirrorPrefix)
	}
	if !reflect.DeepEqual(call.GitHubMirrorTargets, githubmirror.DefaultTargets()) {
		t.Fatalf("fetch targets = %v, want the built-in defaults", call.GitHubMirrorTargets)
	}
}

// TestGenerationPropagatesGitHubMirrorPrefix verifies that preview/subscription
// generation passes the same prefix to both source and ruleset pulls.
func TestGenerationPropagatesGitHubMirrorPrefix(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	const (
		sourceURL  = "https://raw.githubusercontent.com/o/r/main/sub.yaml"
		rulesetURL = "https://raw.githubusercontent.com/o/r/main/rules.list"
	)
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.GitHubMirrorPrefix = "https://ghproxy.example/"
	})
	env.seedSource(t, testSource("vpn1"))
	if _, err := env.service.UpdateSource(ctx, "vpn1", SourceInput{URL: ptr(sourceURL), Content: ptr("")}); err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	env.fetcher.results = map[string]FetchResult{
		sourceURL:  {Content: []byte("proxies: []\n"), Status: 200},
		rulesetURL: {Content: []byte("DOMAIN,a.test\n"), Status: 200},
	}
	routingYAML := `version: 1
groups:
  - name: Proxy
    type: select
    members:
      - all: true
rulesets:
  - {group: Proxy, url: "` + rulesetURL + `"}
rules:
  - "MATCH,Proxy"
`
	env.seedRouting(t, "rt", routingYAML)
	env.seedProfile(t, "router", []string{"vpn1"}, "rt", domain.OutputModeInline)

	preview, err := env.service.PreviewProfile(ctx, "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if !preview.OK {
		t.Fatalf("preview failed: %+v", preview.Diagnostics)
	}
	if len(env.fetcher.calls) != 2 {
		t.Fatalf("fetch calls = %+v, want one source and one ruleset pull", env.fetcher.calls)
	}
	seen := map[string]bool{}
	for _, call := range env.fetcher.calls {
		if call.GitHubMirrorPrefix != "https://ghproxy.example/" {
			t.Fatalf("fetch call %+v carries no mirror prefix", call)
		}
		if !reflect.DeepEqual(call.GitHubMirrorTargets, githubmirror.DefaultTargets()) {
			t.Fatalf("fetch call %+v carries the wrong target scope", call)
		}
		if call.URL != sourceURL && call.URL != rulesetURL {
			t.Fatalf("fetch URL %q is not the original URL", call.URL)
		}
		seen[call.URL] = true
	}
	if !seen[sourceURL] || !seen[rulesetURL] {
		t.Fatalf("fetch calls = %+v, want both source and ruleset pulls", env.fetcher.calls)
	}
	// The cache identity stays the original ruleset URL, not the mirror URL.
	if _, err := env.store.GetFetchCache(ctx, domain.FetchKindRuleset, domain.RulesetID(rulesetURL)); err != nil {
		t.Fatalf("ruleset cache is not keyed by the original URL: %v", err)
	}
}

// TestPreviewImportPropagatesGitHubMirrorPrefix verifies that the INI import
// use case hands the settings prefix to the importer.
func TestPreviewImportPropagatesGitHubMirrorPrefix(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.GitHubMirrorPrefix = "https://ghproxy.example"
	})
	env.service.Importer = &fakeImporter{result: ImportResult{
		Routing: newImportTestRouting(t),
		Tree:    domain.ImportNode{Ref: "main.ini", Kind: "entry"},
		Report:  domain.ImportReport{Groups: 1},
	}}

	if _, err := env.service.PreviewImport(ctx, ImportRequest{Entry: "main.ini"}); err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	importer := env.service.Importer.(*fakeImporter)
	if importer.last.GitHubMirrorPrefix != "https://ghproxy.example/" {
		t.Fatalf("importer prefix = %q, want the normalized settings prefix", importer.last.GitHubMirrorPrefix)
	}
	if !reflect.DeepEqual(importer.last.GitHubMirrorTargets, githubmirror.DefaultTargets()) {
		t.Fatalf("importer targets = %v, want the built-in defaults", importer.last.GitHubMirrorTargets)
	}
}

// TestSettingsGitHubMirrorTargetsNormalizesAndPersists pins the target scope
// settings contract: defaults on a fresh instance, canonicalization on save,
// invalid hosts are a 422-class invalid failure, and an explicit empty list is
// preserved as "mirror nothing" rather than falling back to defaults.
func TestSettingsGitHubMirrorTargetsNormalizesAndPersists(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	settings, err := env.service.Settings(ctx)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if !reflect.DeepEqual(settings.GitHubMirrorTargets, githubmirror.DefaultTargets()) {
		t.Fatalf("default github_mirror_targets = %v, want the built-in defaults", settings.GitHubMirrorTargets)
	}

	updated, err := env.service.UpdateSettings(ctx, SettingsPatch{
		GitHubMirrorTargets: &[]string{" Files.GH.Example ", "raw.githubusercontent.com", "files.gh.example"},
	})
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	want := []string{"files.gh.example", "raw.githubusercontent.com"}
	if !reflect.DeepEqual(updated.GitHubMirrorTargets, want) {
		t.Fatalf("normalized targets = %v, want %v", updated.GitHubMirrorTargets, want)
	}
	stored, err := env.store.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if !reflect.DeepEqual(stored.GitHubMirrorTargets, want) {
		t.Fatalf("stored targets = %v, want the normalized value", stored.GitHubMirrorTargets)
	}

	invalid := [][]string{
		{"https://github.com"},
		{"github.com:443"},
		{"github.com/o/r"},
		{"*.github.com"},
		{""},
	}
	for _, raw := range invalid {
		raw := raw
		_, err := env.service.UpdateSettings(ctx, SettingsPatch{GitHubMirrorTargets: &raw})
		if err == nil {
			t.Fatalf("invalid targets %v accepted", raw)
		}
		assertKind(t, err, KindInvalid)
	}
	// A rejected update leaves the previous scope intact.
	current, err := env.service.Settings(ctx)
	if err != nil {
		t.Fatalf("Settings after invalid update: %v", err)
	}
	if !reflect.DeepEqual(current.GitHubMirrorTargets, want) {
		t.Fatalf("targets changed by a rejected update: %v", current.GitHubMirrorTargets)
	}

	// Clearing the list disables every rewrite; it does not restore defaults.
	updated, err = env.service.UpdateSettings(ctx, SettingsPatch{GitHubMirrorTargets: &[]string{}})
	if err != nil {
		t.Fatalf("clearing targets: %v", err)
	}
	if updated.GitHubMirrorTargets == nil || len(updated.GitHubMirrorTargets) != 0 {
		t.Fatalf("cleared targets = %v, want an explicit empty list", updated.GitHubMirrorTargets)
	}
	reloaded, err := env.service.Settings(ctx)
	if err != nil {
		t.Fatalf("Settings after clearing: %v", err)
	}
	if reloaded.GitHubMirrorTargets == nil || len(reloaded.GitHubMirrorTargets) != 0 {
		t.Fatalf("reloaded targets = %v, want an explicit empty list", reloaded.GitHubMirrorTargets)
	}

	// A patch without the field keeps the stored scope.
	updated, err = env.service.UpdateSettings(ctx, SettingsPatch{DefaultUserAgent: ptr("ua/1.0")})
	if err != nil {
		t.Fatalf("unrelated update: %v", err)
	}
	if updated.GitHubMirrorTargets == nil || len(updated.GitHubMirrorTargets) != 0 {
		t.Fatalf("unrelated update changed the scope: %v", updated.GitHubMirrorTargets)
	}
}

// TestSourceFetchPropagatesCustomGitHubMirrorTargets verifies that a configured
// scope reaches the fetch boundary unchanged.
func TestSourceFetchPropagatesCustomGitHubMirrorTargets(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.GitHubMirrorPrefix = "https://ghproxy.example/"
		settings.GitHubMirrorTargets = []string{"files.gh.example"}
	})
	env.seedSource(t, testSource("vpn1"))
	const rawURL = "https://files.gh.example/o/r/main/sub.yaml"
	if _, err := env.service.UpdateSource(ctx, "vpn1", SourceInput{URL: ptr(rawURL), Content: ptr("")}); err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	env.fetcher.results = map[string]FetchResult{
		rawURL: {Content: []byte("proxies: []\n"), Status: 200},
	}
	if _, err := env.service.FetchSource(ctx, "vpn1"); err != nil {
		t.Fatalf("FetchSource: %v", err)
	}
	if len(env.fetcher.calls) != 1 {
		t.Fatalf("fetch calls = %+v", env.fetcher.calls)
	}
	if got := env.fetcher.calls[0].GitHubMirrorTargets; !reflect.DeepEqual(got, []string{"files.gh.example"}) {
		t.Fatalf("fetch targets = %v, want the configured custom scope", got)
	}
}

// TestGenerationPropagatesEmptyGitHubMirrorTargets verifies that the explicit
// "mirror nothing" scope is passed through as an empty list, never as nil (which
// the fetch boundary would resolve back to the defaults).
func TestGenerationPropagatesEmptyGitHubMirrorTargets(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	const sourceURL = "https://raw.githubusercontent.com/o/r/main/sub.yaml"
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.GitHubMirrorPrefix = "https://ghproxy.example/"
		settings.GitHubMirrorTargets = []string{}
	})
	env.seedSource(t, testSource("vpn1"))
	if _, err := env.service.UpdateSource(ctx, "vpn1", SourceInput{URL: ptr(sourceURL), Content: ptr("")}); err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	env.fetcher.results = map[string]FetchResult{
		sourceURL: {Content: []byte("proxies: []\n"), Status: 200},
	}
	if _, err := env.service.FetchSource(ctx, "vpn1"); err != nil {
		t.Fatalf("FetchSource: %v", err)
	}
	if len(env.fetcher.calls) != 1 {
		t.Fatalf("fetch calls = %+v", env.fetcher.calls)
	}
	if got := env.fetcher.calls[0].GitHubMirrorTargets; got == nil || len(got) != 0 {
		t.Fatalf("fetch targets = %v, want an explicit empty list", got)
	}
}
