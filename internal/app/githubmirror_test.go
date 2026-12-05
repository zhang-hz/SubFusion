package app

import (
	"context"
	"testing"

	"subfusion/internal/domain"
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
}
