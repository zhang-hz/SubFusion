package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"subfusion/internal/domain"
	validation "subfusion/internal/validate"
)

// repoRoot resolves the repository root from internal/app.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	return root
}

// readFixture reads one file below testdata/fixtures.
func readFixture(t *testing.T, relative string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(repoRoot(t), "testdata", "fixtures", filepath.FromSlash(relative)))
	if err != nil {
		t.Fatalf("read fixture %s: %v", relative, err)
	}
	return content
}

// fixtureSourceDefinition builds the stored source definition of a fixture.
func fixtureSourceDefinition(id, name string) domain.Source {
	return domain.Source{
		ID:          id,
		Name:        name,
		Format:      domain.SourceFormatAuto,
		Headers:     map[string]string{},
		Prefix:      "[" + name + "] ",
		HostsPolicy: domain.HostsPolicyMerge,
		Enabled:     true,
		TimeoutMS:   5000,
	}
}

// parseFixtureSources parses both synthetic airport fixtures.
func parseFixtureSources(t *testing.T) ([]domain.SourceSnapshot, map[string]domain.Source) {
	t.Helper()
	parser := NewSourceParser()
	ctx := context.Background()
	definitions := []domain.Source{
		fixtureSourceDefinition("vpn1", "VPN1"),
		fixtureSourceDefinition("vpn2", "VPN2"),
	}
	snapshots := make([]domain.SourceSnapshot, 0, len(definitions))
	fixtureFiles := map[string]string{"vpn1": "vpn1.yaml", "vpn2": "vpn2.yaml"}
	byID := make(map[string]domain.Source, len(definitions))
	for _, definition := range definitions {
		parsed, err := parser.Parse(ctx, definition, readFixture(t, fixtureFiles[definition.ID]))
		if err != nil {
			t.Fatalf("parse %s: %v", definition.ID, err)
		}
		if parsed.Snapshot.SourceID != definition.ID {
			t.Fatalf("snapshot source id = %q, want %q", parsed.Snapshot.SourceID, definition.ID)
		}
		snapshots = append(snapshots, parsed.Snapshot)
		byID[definition.ID] = definition
	}
	return snapshots, byID
}

// TestSourceParserReportsFixtureSummary checks the source-test summary of both
// synthetic sources: node statistics, domains, resolver chain and ignored
// sections all come from the real parser and DNS planner.
func TestSourceParserReportsFixtureSummary(t *testing.T) {
	parser := NewSourceParser()
	ctx := context.Background()

	vpn1, err := parser.Parse(ctx, fixtureSourceDefinition("vpn1", "VPN1"), readFixture(t, "vpn1.yaml"))
	if err != nil {
		t.Fatalf("parse vpn1: %v", err)
	}
	if vpn1.Nodes.Total != 4 || vpn1.Nodes.Types["anytls"] != 3 || vpn1.Nodes.Types["ss"] != 1 {
		t.Fatalf("vpn1 node summary = %+v", vpn1.Nodes)
	}
	if len(vpn1.Domains) == 0 || !strings.HasPrefix(vpn1.Domains[0], "vpn1-node-01.") {
		t.Fatalf("vpn1 domains = %v", vpn1.Domains)
	}
	if vpn1.Resolver.Origin != string(domain.ResolverOriginSelfDeref) {
		t.Fatalf("vpn1 resolver origin = %q", vpn1.Resolver.Origin)
	}
	if len(vpn1.Resolver.Servers) != 1 || !strings.Contains(vpn1.Resolver.Servers[0], "doh-node.vpn1-resolver") {
		t.Fatalf("vpn1 resolver servers = %v", vpn1.Resolver.Servers)
	}
	foundIgnored := false
	for _, section := range vpn1.Snapshot.IgnoredSections {
		if section == "sniffer" {
			foundIgnored = true
		}
	}
	if !foundIgnored {
		t.Fatalf("vpn1 ignored sections = %v", vpn1.Snapshot.IgnoredSections)
	}
	if len(vpn1.Hosts) == 0 {
		t.Fatalf("vpn1 hosts summary is empty")
	}

	vpn2, err := parser.Parse(ctx, fixtureSourceDefinition("vpn2", "VPN2"), readFixture(t, "vpn2.yaml"))
	if err != nil {
		t.Fatalf("parse vpn2: %v", err)
	}
	if vpn2.Nodes.Total != 3 {
		t.Fatalf("vpn2 node summary = %+v", vpn2.Nodes)
	}
	if vpn2.Resolver.Origin != string(domain.ResolverOriginNameserver) {
		t.Fatalf("vpn2 resolver origin = %q", vpn2.Resolver.Origin)
	}
	if len(vpn2.Resolver.Servers) != 1 || !strings.Contains(vpn2.Resolver.Servers[0], "doh.vpn2-resolver") {
		t.Fatalf("vpn2 resolver servers = %v", vpn2.Resolver.Servers)
	}
}

// TestSourceParserMapsParseErrors checks that parse failures keep the structured
// source diagnostics instead of a flattened error string.
func TestSourceParserMapsParseErrors(t *testing.T) {
	parser := NewSourceParser()
	_, err := parser.Parse(context.Background(), fixtureSourceDefinition("bad", "bad"), []byte("proxies: [unclosed\n"))
	if err == nil {
		t.Fatalf("parse of invalid YAML = nil error")
	}
	diags := diagnosticsFromError(err)
	if len(diags) == 0 {
		t.Fatalf("parse error carries no diagnostics: %v", err)
	}
	if diags[0].Code != "SRC_YAML" {
		t.Fatalf("diagnostics = %+v", diags)
	}
}

// TestFusionGeneratorInline runs the real fusion build for the inline mode and
// checks that the generated document passes the internal semantic validator.
func TestFusionGeneratorInline(t *testing.T) {
	ctx := context.Background()
	snapshots, definitions := parseFixtureSources(t)
	routing, err := NewRoutingParser().Parse(ctx, readFixture(t, "native-routing.yaml"))
	if err != nil {
		t.Fatalf("parse routing: %v", err)
	}
	profile := domain.Profile{
		ID:              "build",
		Name:            "build",
		SourceIDs:       []string{"vpn1", "vpn2"},
		RoutingID:       "rt",
		OutputMode:      domain.OutputModeInline,
		ProviderOptions: domain.DefaultProviderOptions(),
		Enabled:         true,
	}
	result, err := NewFusionGenerator().Generate(ctx, GenerateRequest{
		Generation:        "gtest",
		Profile:           profile,
		Sources:           snapshots,
		SourceDefinitions: definitions,
		Routing:           routing,
		OutputMode:        domain.OutputModeInline,
		ProviderOptions:   profile.ProviderOptions,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(result.Config) == 0 || len(result.Providers) != 0 {
		t.Fatalf("result = config %d bytes, %d providers", len(result.Config), len(result.Providers))
	}
	if len(result.DNSMatrix) == 0 {
		t.Fatalf("DNS matrix is empty")
	}
	validationResult, err := validation.ValidateInternal(validation.Candidate{Config: result.Config, OutputMode: domain.OutputModeInline})
	if err != nil || !validationResult.OK {
		t.Fatalf("generated inline config is not internally valid: %v %+v", err, validationResult.Diags)
	}
	config := string(result.Config)
	for _, fragment := range []string{"[VPN1] 🇭🇰 香港 01", "proxy-groups:", "MATCH,🚀 节点选择", "proxy-server-nameserver-policy"} {
		if !strings.Contains(config, fragment) {
			t.Fatalf("generated config does not contain %q", fragment)
		}
	}
}

// TestFusionGeneratorProviders runs the real provider-mode build: provider
// documents per source, generation-scoped provider URLs carrying the global
// token, and an internally valid main configuration.
func TestFusionGeneratorProviders(t *testing.T) {
	ctx := context.Background()
	snapshots, definitions := parseFixtureSources(t)
	routing, err := NewRoutingParser().Parse(ctx, readFixture(t, "native-routing.yaml"))
	if err != nil {
		t.Fatalf("parse routing: %v", err)
	}
	profile := domain.Profile{
		ID:              "router",
		Name:            "router",
		SourceIDs:       []string{"vpn1", "vpn2"},
		RoutingID:       "rt",
		OutputMode:      domain.OutputModeProviders,
		ProviderOptions: domain.DefaultProviderOptions(),
		Enabled:         true,
	}
	token := domain.SubscriptionToken("test-token")
	result, err := NewFusionGenerator().Generate(ctx, GenerateRequest{
		Generation:        "gtest",
		Profile:           profile,
		Sources:           snapshots,
		SourceDefinitions: definitions,
		Routing:           routing,
		OutputMode:        domain.OutputModeProviders,
		ProviderOptions:   profile.ProviderOptions,
		PublicBaseURL:     "https://sub.example.test",
		ProviderURL: func(sourceID string) string {
			return publicProviderURL("https://sub.example.test", profile.ID, "gtest", sourceID, token)
		},
		SubscriptionToken: token,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(result.Providers) != 2 {
		t.Fatalf("providers = %d, want 2", len(result.Providers))
	}
	if !strings.Contains(string(result.Config), "proxy-providers:") {
		t.Fatalf("main config has no proxy-providers section")
	}
	if !strings.Contains(string(result.Config), "token=test-token") {
		t.Fatalf("provider URL does not carry the subscription token")
	}
	for _, provider := range result.Providers {
		if !strings.Contains(string(provider.YAML), "proxies:") {
			t.Fatalf("provider %q has no proxies section", provider.SourceID)
		}
	}
	validationResult, err := validation.ValidateInternal(validation.Candidate{
		Config:     result.Config,
		Providers:  result.Providers,
		OutputMode: domain.OutputModeProviders,
	})
	if err != nil || !validationResult.OK {
		t.Fatalf("generated provider config is not internally valid: %v %+v", err, validationResult.Diags)
	}
}

// TestGroupTesterExpandsRoutingGroup runs the real node pipeline and routing
// compiler for the group-match trial.
func TestGroupTesterExpandsRoutingGroup(t *testing.T) {
	ctx := context.Background()
	snapshots, definitions := parseFixtureSources(t)
	routing, err := NewRoutingParser().Parse(ctx, readFixture(t, "native-routing.yaml"))
	if err != nil {
		t.Fatalf("parse routing: %v", err)
	}
	profile := domain.Profile{
		ID:              "router",
		Name:            "router",
		SourceIDs:       []string{"vpn1", "vpn2"},
		RoutingID:       "rt",
		OutputMode:      domain.OutputModeInline,
		ProviderOptions: domain.DefaultProviderOptions(),
		Enabled:         true,
	}
	tester := NewGroupTester()

	hongKong, err := tester.TestGroup(ctx, GroupTestRequest{
		Profile:           profile,
		Routing:           routing,
		Sources:           snapshots,
		SourceDefinitions: definitions,
		Group:             "🇭🇰 香港节点",
	})
	if err != nil {
		t.Fatalf("TestGroup 香港: %v", err)
	}
	if hongKong.Group != "🇭🇰 香港节点" || len(hongKong.Members) != 1 || hongKong.Members[0].Kind != "match" {
		t.Fatalf("香港 group test = %+v", hongKong)
	}
	for _, sample := range hongKong.Members[0].Sample {
		if !strings.Contains(sample, "香港") {
			t.Fatalf("香港 member sample %q does not match the pattern", sample)
		}
	}
	if hongKong.Total != 3 || hongKong.Members[0].Count != 3 {
		t.Fatalf("香港 expansion = total %d member %d, want 3/3", hongKong.Total, hongKong.Members[0].Count)
	}
	if len(hongKong.Nodes) != hongKong.Total {
		t.Fatalf("香港 nodes = %v, want %d entries", hongKong.Nodes, hongKong.Total)
	}
	for _, node := range hongKong.Nodes {
		if !strings.Contains(node, "香港") {
			t.Fatalf("香港 node %q does not match the group pattern", node)
		}
	}
	if hongKong.Nodes[0] != hongKong.Members[0].Sample[0] {
		t.Fatalf("香港 nodes[0] = %q, sample[0] = %q", hongKong.Nodes[0], hongKong.Members[0].Sample[0])
	}

	all, err := tester.TestGroup(ctx, GroupTestRequest{
		Profile:           profile,
		Routing:           routing,
		Sources:           snapshots,
		SourceDefinitions: definitions,
		Group:             "♻️ 自动选择",
	})
	if err != nil {
		t.Fatalf("TestGroup all: %v", err)
	}
	if all.Members[0].Kind != "all" || all.Total != 6 || all.Members[0].Count != 6 {
		t.Fatalf("all expansion = %+v", all)
	}
	if len(all.Nodes) != 6 {
		t.Fatalf("all nodes = %v, want 6 entries", all.Nodes)
	}
	if len(all.Members[0].Sample) != groupTestSampleSize {
		t.Fatalf("all sample = %v", all.Members[0].Sample)
	}

	_, err = tester.TestGroup(ctx, GroupTestRequest{
		Profile:           profile,
		Routing:           routing,
		Sources:           snapshots,
		SourceDefinitions: definitions,
		Group:             "missing group",
	})
	if err == nil {
		t.Fatalf("group test of a missing group = nil error")
	}
	if diags := diagnosticsFromError(err); len(diags) == 0 {
		t.Fatalf("missing group error carries no diagnostics: %v", err)
	}
}

// TestGroupTesterEmptyGroupReportsNoNodes pins the empty-expansion rule: the
// compiler falls back to DIRECT for an empty group, but the trial reports zero
// matched nodes and an empty node list instead of that fallback sentinel.
func TestGroupTesterEmptyGroupReportsNoNodes(t *testing.T) {
	ctx := context.Background()
	model, err := NewRoutingParser().Parse(ctx, []byte(`version: 1
groups:
  - name: "Proxy"
    type: select
    members:
      - {ref: DIRECT}
  - name: "Empty"
    type: select
    members:
      - {match: "no-such-node-pattern"}
`))
	if err != nil {
		t.Fatalf("parse routing: %v", err)
	}
	result, err := NewGroupTester().TestGroup(ctx, GroupTestRequest{
		Profile: domain.Profile{ID: "router"},
		Routing: model,
		Group:   "Empty",
	})
	if err != nil {
		t.Fatalf("TestGroup empty: %v", err)
	}
	if result.Total != 0 || len(result.Nodes) != 0 {
		t.Fatalf("empty group = total %d nodes %v, want 0 and []", result.Total, result.Nodes)
	}
	if result.Nodes == nil {
		t.Fatal("empty group nodes = nil, want a JSON-ready empty list")
	}
	if len(result.Members) != 1 || result.Members[0].Count != 0 {
		t.Fatalf("empty group members = %+v", result.Members)
	}

	// A group that explicitly selects DIRECT is not an empty expansion: it keeps
	// the sentinel as a real matched entry.
	direct, err := NewGroupTester().TestGroup(ctx, GroupTestRequest{
		Profile: domain.Profile{ID: "router"},
		Routing: model,
		Group:   "Proxy",
	})
	if err != nil {
		t.Fatalf("TestGroup direct: %v", err)
	}
	if direct.Total != 1 || len(direct.Nodes) != 1 || direct.Nodes[0] != "DIRECT" {
		t.Fatalf("direct group = total %d nodes %v, want 1 and [DIRECT]", direct.Total, direct.Nodes)
	}
}

// TestRoutingParserAdapter checks the strict native routing adapter.
func TestRoutingParserAdapter(t *testing.T) {
	routing, err := NewRoutingParser().Parse(context.Background(), readFixture(t, "native-routing.yaml"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(routing.Groups) != 9 || len(routing.Rulesets) != 4 {
		t.Fatalf("routing = %d groups, %d rulesets", len(routing.Groups), len(routing.Rulesets))
	}
	_, err = NewRoutingParser().Parse(context.Background(), []byte("version: 2\n"))
	if err == nil {
		t.Fatalf("unsupported version = nil error")
	}
	if diags := diagnosticsFromError(err); len(diags) == 0 {
		t.Fatalf("invalid routing error carries no diagnostics: %v", err)
	}
}

// TestLegacyImporterAdapter converts the ACL4SSR fixture through the real
// importer and checks the routing model and import metadata.
func TestLegacyImporterAdapter(t *testing.T) {
	root := repoRoot(t)
	request := ImportRequest{
		Entry:      "testdata/fixtures/acl4ssr.ini",
		ImportRoot: root,
		Layers: []ImportLayer{
			{Name: "ini/layers/10-groups.ini", Content: readFixture(t, "ini/layers/10-groups.ini")},
			{Name: "ini/layers/20-override.ini", Content: readFixture(t, "ini/layers/20-override.ini")},
		},
	}
	result, err := NewLegacyINIImporter().Preview(context.Background(), request)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if result.Diagnostics.HasErrors() {
		t.Fatalf("import diagnostics = %+v", result.Diagnostics)
	}
	if len(result.Routing.Groups) == 0 || len(result.Routing.Rulesets) == 0 || len(result.Routing.Rules) == 0 {
		t.Fatalf("converted routing = %+v", result.Routing)
	}
	if result.Tree.Ref == "" || result.Report.Groups == 0 {
		t.Fatalf("import metadata is missing: tree=%+v report=%+v", result.Tree, result.Report)
	}

	_, err = NewLegacyINIImporter().Preview(context.Background(), ImportRequest{
		Entry:      "testdata/fixtures/missing.ini",
		ImportRoot: root,
	})
	if err == nil {
		t.Fatalf("missing entry = nil error")
	}
	if diags := diagnosticsFromError(err); len(diags) == 0 {
		t.Fatalf("import error carries no diagnostics: %v", err)
	}
}

// TestFetchCacheStoreMissSemantics checks the store-backed source.Cache adapter:
// a missing row is a cache miss, not a storage failure.
func TestFetchCacheStoreMissSemantics(t *testing.T) {
	database := openTestDB(t)
	cache := fetchCacheStore{database: database}
	ctx := context.Background()

	_, found, err := cache.Get(ctx, domain.FetchKindSource, "absent")
	if err != nil || found {
		t.Fatalf("miss = found %v err %v, want a cache miss", found, err)
	}
	entry := domain.FetchCache{
		Kind:        domain.FetchKindSource,
		CacheKey:    "vpn1",
		Content:     []byte("proxies: []\n"),
		ContentHash: domain.HashContent([]byte("proxies: []\n")),
		ETag:        "v1",
	}
	if err := cache.Put(ctx, entry); err != nil {
		t.Fatalf("Put: %v", err)
	}
	stored, found, err := cache.Get(ctx, domain.FetchKindSource, "vpn1")
	if err != nil || !found || stored.ETag != "v1" {
		t.Fatalf("hit = %+v found %v err %v", stored, found, err)
	}
	if err := cache.Touch(ctx, domain.FetchKindSource, "vpn1", stored.FetchedAt.AddDate(0, 0, 1)); err != nil {
		t.Fatalf("Touch: %v", err)
	}
}

// TestSourceFetcherAdapterConditionalRequests checks the app request/result
// mapping at the HTTP boundary: ETag revalidation is passed through as
// NotModified, and a blocked private target carries structured SRC_SSRF
// diagnostics.
func TestSourceFetcherAdapterConditionalRequests(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte("proxies: []\n"))
	}))
	defer server.Close()

	fetcher := NewSourceFetcher()
	ctx := context.Background()
	first, err := fetcher.Fetch(ctx, FetchRequest{URL: server.URL, AllowPrivate: true})
	if err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	if first.NotModified || first.ETag != `"v1"` || string(first.Content) != "proxies: []\n" {
		t.Fatalf("first fetch = %+v", first)
	}
	second, err := fetcher.Fetch(ctx, FetchRequest{URL: server.URL, AllowPrivate: true, ETag: `"v1"`})
	if err != nil {
		t.Fatalf("revalidating fetch: %v", err)
	}
	if !second.NotModified || len(second.Content) != 0 {
		t.Fatalf("revalidating fetch = %+v", second)
	}
	if requests != 2 {
		t.Fatalf("upstream requests = %d, want 2", requests)
	}

	_, err = fetcher.Fetch(ctx, FetchRequest{URL: server.URL})
	if err == nil {
		t.Fatalf("private target without allow_private = nil error")
	}
	diags := diagnosticsFromError(err)
	if len(diags) != 1 || diags[0].Code != "SRC_SSRF" {
		t.Fatalf("blocked target diagnostics = %+v", diags)
	}
}

// TestSourceFetcherAdapterAppliesGitHubMirror checks the production fetch
// adapter end-to-end: the mirror prefix reaches source.HTTPFetcher and the
// actual request path is prefix + original GitHub URL.
func TestSourceFetcherAdapterAppliesGitHubMirror(t *testing.T) {
	var paths []string
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/https://raw.githubusercontent.com/o/r/main/sub.yaml" {
			_, _ = w.Write([]byte("proxies: []\n"))
			return
		}
		http.Error(w, "mirror failed", http.StatusBadGateway)
	}))
	defer mirror.Close()

	fetcher := NewSourceFetcher()
	ctx := context.Background()
	const original = "https://raw.githubusercontent.com/o/r/main/sub.yaml"
	result, err := fetcher.Fetch(ctx, FetchRequest{
		URL:                original,
		AllowPrivate:       true,
		GitHubMirrorPrefix: mirror.URL + "/",
	})
	if err != nil {
		t.Fatalf("mirrored adapter fetch: %v", err)
	}
	if string(result.Content) != "proxies: []\n" {
		t.Fatalf("content = %q", result.Content)
	}
	if len(paths) != 1 || paths[0] != "/https://raw.githubusercontent.com/o/r/main/sub.yaml" {
		t.Fatalf("mirror paths = %v", paths)
	}

	// A mirror failure surfaces as a structured fetch diagnostic: no fallback,
	// and the diagnostic target stays the original GitHub URL.
	_, err = fetcher.Fetch(ctx, FetchRequest{
		URL:                "https://raw.githubusercontent.com/o/r/main/missing.yaml",
		AllowPrivate:       true,
		GitHubMirrorPrefix: mirror.URL + "/",
	})
	if err == nil {
		t.Fatalf("mirror failure = nil error")
	}
	diags := diagnosticsFromError(err)
	if len(diags) == 0 || diags[0].Code != "SRC_FETCH" {
		t.Fatalf("mirror failure diagnostics = %+v", diags)
	}
	if len(paths) != 2 {
		t.Fatalf("mirror paths = %v, want exactly one request per fetch (no fallback)", paths)
	}
}

// TestLegacyImporterAdapterPassesGitHubMirrorPrefix checks the production
// importer adapter maps the mirror prefix onto the legacyini import request.
func TestLegacyImporterAdapterPassesGitHubMirrorPrefix(t *testing.T) {
	_, err := NewLegacyINIImporter().Preview(context.Background(), ImportRequest{
		GitHubMirrorPrefix: "ftp://mirror.example/",
	})
	if err == nil {
		t.Fatalf("invalid mirror prefix = nil error")
	}
	diags := diagnosticsFromError(err)
	if len(diags) == 0 {
		t.Fatalf("invalid mirror prefix carries no diagnostics: %v", err)
	}
	found := false
	for _, diag := range diags {
		if diag.Code == "INI009" && strings.Contains(diag.Message, "github_mirror_prefix") {
			found = true
		}
	}
	if !found {
		t.Fatalf("diagnostics = %+v, want INI009 mentioning github_mirror_prefix", diags)
	}
}
