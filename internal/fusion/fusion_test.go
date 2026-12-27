package fusion_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
	"subfusion/internal/fusion"
	"subfusion/internal/routing"
	"subfusion/internal/source"
	"subfusion/internal/validate"
)

// fixedGeneration keeps provider URLs (and therefore goldens) stable.
const fixedGeneration = domain.Generation("g0123456789abcdef01234567")

// testBaseYAML replaces the deployment-specific DNS resolvers with reserved
// test names so goldens do not depend on public resolvers.
const testBaseYAML = `mixed-port: 7890
log-level: warning
ipv6: false
dns:
  enable: true
  ipv6: false
  enhanced-mode: fake-ip
  fake-ip-range: 198.18.0.1/16
  use-hosts: true
  default-nameserver:
    - 192.0.2.53
    - 198.51.100.53
  nameserver:
    - https://doh.base-resolver.example.test/dns-query
`

// testBaseYAMLProviders is the same base with an interval override for provider
// mode goldens.
const testBaseYAMLProviders = testBaseYAML

// fixtureProfile returns the profile context used by the golden builds.
func fixtureProfile(mode domain.OutputMode) domain.Profile {
	return domain.Profile{
		ID:              "router",
		Name:            "路由器",
		SourceIDs:       []string{"vpn1", "vpn2"},
		RoutingID:       "native",
		OutputMode:      mode,
		ProviderOptions: domain.ProviderOptions{Interval: 3600, HealthCheck: false},
		Enabled:         true,
	}
}

// loadFixtureSnapshot parses one synthetic source fixture through the real
// source parser with a stored-source definition.
func loadFixtureSnapshot(t *testing.T, sourceID, name, prefix, file string) domain.SourceSnapshot {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fixtures", file))
	if err != nil {
		t.Fatalf("read source fixture %s: %v", file, err)
	}
	parser := source.NewParser()
	snapshot, err := parser.ParseFor(context.Background(), domain.Source{
		ID:      sourceID,
		Name:    name,
		Prefix:  prefix,
		Format:  domain.SourceFormatAuto,
		Enabled: true,
	}, content)
	if err != nil {
		t.Fatalf("parse source fixture %s: %v", file, err)
	}
	return snapshot
}

// loadFixtureRouting parses the synthetic native routing fixture.
func loadFixtureRouting(t *testing.T) domain.Routing {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fixtures", "native-routing.yaml"))
	if err != nil {
		t.Fatalf("read routing fixture: %v", err)
	}
	model, err := routing.Parse(content)
	if err != nil {
		t.Fatalf("parse routing fixture: %v", err)
	}
	return model
}

// fixtureSources returns the ordered VPN1/VPN2 snapshots.
func fixtureSources(t *testing.T) []domain.SourceSnapshot {
	t.Helper()
	return []domain.SourceSnapshot{
		loadFixtureSnapshot(t, "vpn1", "VPN1", "[VPN1] ", "vpn1.yaml"),
		loadFixtureSnapshot(t, "vpn2", "VPN2", "[VPN2] ", "vpn2.yaml"),
	}
}

// fixtureDefinitions returns the stored source definitions of the fixtures.
func fixtureDefinitions() map[string]domain.Source {
	return map[string]domain.Source{
		"vpn1": {ID: "vpn1", Name: "VPN1", Prefix: "[VPN1] ", HostsPolicy: domain.HostsPolicyMerge},
		"vpn2": {ID: "vpn2", Name: "VPN2", Prefix: "[VPN2] ", HostsPolicy: domain.HostsPolicyMerge},
	}
}

// mihomoConfig resolves the fixed validation binary/geodata used for the
// end-to-end checks; tests skip when the environment does not provide them.
func mihomoConfig(t *testing.T) validate.Config {
	t.Helper()
	binary := os.Getenv("SUBFUSION_TEST_MIHOMO")
	if binary == "" {
		binary = "/tmp/mihomo"
	}
	geodata := os.Getenv("SUBFUSION_TEST_GEODATA")
	if geodata == "" {
		geodata = "/tmp/mihomo-home"
	}
	if _, err := os.Stat(binary); err != nil {
		t.Skipf("mihomo binary not available at %s: %v", binary, err)
	}
	if _, err := os.Stat(geodata); err != nil {
		t.Skipf("mihomo geodata not available at %s: %v", geodata, err)
	}
	return validate.Config{BinaryPath: binary, GeodataDir: geodata, TempDir: t.TempDir()}
}

// goldenBytes compares or, with UPDATE_GOLDEN=1, explicitly rewrites a golden
// file. Golden files never update automatically.
func goldenBytes(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "expected", name)
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create golden dir: %v", err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatalf("write golden %s: %v", path, err)
		}
		t.Logf("updated golden %s", path)
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run with UPDATE_GOLDEN=1 to create it)", path, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("golden %s mismatch\ngot:\n%s\nwant:\n%s", path, got, want)
	}
}

// TestBuildInlineGolden builds the documented inline configuration from the
// synthetic fixtures and pins its serialized form.
func TestBuildInlineGolden(t *testing.T) {
	model := loadFixtureRouting(t)
	result, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation:        fixedGeneration,
		Profile:           fixtureProfile(domain.OutputModeInline),
		Sources:           fixtureSources(t),
		SourceDefinitions: fixtureDefinitions(),
		Routing:           model,
		BaseYAML:          testBaseYAML,
	})
	if err != nil {
		t.Fatalf("build inline configuration: %v", err)
	}
	if len(result.Providers) != 0 {
		t.Fatalf("inline mode produced %d provider documents", len(result.Providers))
	}
	goldenBytes(t, "inline.yaml", result.Config)
	if len(result.DNSMatrix) == 0 {
		t.Fatal("DNS matrix is empty")
	}
	if len(result.References) == 0 {
		t.Fatal("node reference report is empty")
	}
}

// TestBuildProviderGolden builds the documented provider-mode configuration and
// one provider document per source, then pins all of them.
func TestBuildProviderGolden(t *testing.T) {
	model := loadFixtureRouting(t)
	result, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation:        fixedGeneration,
		Profile:           fixtureProfile(domain.OutputModeProviders),
		Sources:           fixtureSources(t),
		SourceDefinitions: fixtureDefinitions(),
		Routing:           model,
		BaseYAML:          testBaseYAMLProviders,
		PublicBaseURL:     "https://subfusion.example.test",
	})
	if err != nil {
		t.Fatalf("build provider configuration: %v", err)
	}
	goldenBytes(t, "provider-config.yaml", result.Config)
	if len(result.Providers) != 2 {
		t.Fatalf("provider documents = %d, want 2", len(result.Providers))
	}
	bySource := map[string]domain.ProviderFile{}
	for _, provider := range result.Providers {
		bySource[provider.SourceID] = provider
	}
	for _, sourceID := range []string{"vpn1", "vpn2"} {
		provider, ok := bySource[sourceID]
		if !ok {
			t.Fatalf("missing provider document for %s", sourceID)
		}
		goldenBytes(t, "provider-"+sourceID+".yaml", provider.YAML)
	}
}

// TestBuiltinTemplateLoadsInMihomo checks the built-in base template alone (no
// profile base override, no sources yet) is loadable by the target binary.
func TestBuiltinTemplateLoadsInMihomo(t *testing.T) {
	cfg := mihomoConfig(t)
	// Only the merged built-in base is under test here: it must load without
	// node/group generated sections.
	template := fusion.BuiltinTemplate()
	if template == nil {
		t.Fatal("built-in template is nil")
	}
	for _, key := range []string{"mixed-port", "mode", "dns", "profile"} {
		if _, ok := template[key]; !ok {
			t.Fatalf("built-in template is missing %q", key)
		}
	}
	runner := validate.New(cfg)
	result, err := runner.Validate(context.Background(), validate.Candidate{
		Config:     encodeTemplateForValidation(t, template),
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("validate built-in template: %v", err)
	}
	if !result.OK {
		t.Fatalf("built-in template does not load in mihomo: %+v", result.Diags)
	}
}

// encodeTemplateForValidation renders the template as the minimal configuration
// mihomo needs (no proxies/groups required).
func encodeTemplateForValidation(t *testing.T, template domain.BaseConfig) []byte {
	t.Helper()
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(map[string]any(template)); err != nil {
		t.Fatalf("encode template: %v", err)
	}
	if err := encoder.Close(); err != nil {
		t.Fatalf("encode template: %v", err)
	}
	return buf.Bytes()
}

// TestGeneratedConfigurationsPassMihomo validates both generated candidates with
// the real binary and the provider synthesis check.
func TestGeneratedConfigurationsPassMihomo(t *testing.T) {
	cfg := mihomoConfig(t)
	model := loadFixtureRouting(t)
	sources := fixtureSources(t)
	validator := validate.New(cfg)

	inline, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation:        fixedGeneration,
		Profile:           fixtureProfile(domain.OutputModeInline),
		Sources:           sources,
		SourceDefinitions: fixtureDefinitions(),
		Routing:           model,
		BaseYAML:          testBaseYAML,
	})
	if err != nil {
		t.Fatalf("build inline configuration: %v", err)
	}
	inlineResult, err := validator.Validate(context.Background(), validate.Candidate{
		Config:     inline.Config,
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("validate inline configuration: %v", err)
	}
	if !inlineResult.OK {
		t.Fatalf("inline configuration rejected: %+v", inlineResult.Diags)
	}
	if inlineResult.Mihomo.Version == "" {
		t.Fatal("mihomo version was not reported")
	}

	providers, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation:        fixedGeneration,
		Profile:           fixtureProfile(domain.OutputModeProviders),
		Sources:           sources,
		SourceDefinitions: fixtureDefinitions(),
		Routing:           model,
		BaseYAML:          testBaseYAMLProviders,
		PublicBaseURL:     "https://subfusion.example.test",
	})
	if err != nil {
		t.Fatalf("build provider configuration: %v", err)
	}
	providerResult, err := validator.Validate(context.Background(), validate.Candidate{
		Config:     providers.Config,
		Providers:  providers.Providers,
		OutputMode: domain.OutputModeProviders,
	})
	if err != nil {
		t.Fatalf("validate provider configuration: %v", err)
	}
	if !providerResult.OK {
		t.Fatalf("provider configuration rejected: %+v", providerResult.Diags)
	}
	if !providerResult.ProviderMihomo.OK() {
		t.Fatalf("provider synthesis check did not run: %+v", providerResult.ProviderMihomo)
	}
}

// TestBuildIsStable rebuilds the same input twice and requires identical bytes.
func TestBuildIsStable(t *testing.T) {
	model := loadFixtureRouting(t)
	input := fusion.BuildInput{
		Generation:        fixedGeneration,
		Profile:           fixtureProfile(domain.OutputModeProviders),
		Sources:           fixtureSources(t),
		SourceDefinitions: fixtureDefinitions(),
		Routing:           model,
		BaseYAML:          testBaseYAMLProviders,
		PublicBaseURL:     "https://subfusion.example.test",
	}
	first, err := (fusion.Builder{}).Build(context.Background(), input)
	if err != nil {
		t.Fatalf("first build: %v", err)
	}
	second, err := (fusion.Builder{}).Build(context.Background(), input)
	if err != nil {
		t.Fatalf("second build: %v", err)
	}
	if !bytes.Equal(first.Config, second.Config) {
		t.Fatal("configuration bytes are not stable across builds")
	}
	if len(first.Providers) != len(second.Providers) {
		t.Fatalf("provider documents differ: %d vs %d", len(first.Providers), len(second.Providers))
	}
	for i := range first.Providers {
		if first.Providers[i].SourceID != second.Providers[i].SourceID {
			t.Fatalf("provider order is not stable at %d", i)
		}
		if !bytes.Equal(first.Providers[i].YAML, second.Providers[i].YAML) {
			t.Fatalf("provider %s bytes are not stable", first.Providers[i].SourceID)
		}
	}
}

// TestBaseMergeContract verifies recursive mapping merge, scalar/sequence
// override, unknown-field passthrough, base static nodes/groups/rules and
// generated-section injection.
func TestBaseMergeContract(t *testing.T) {
	baseYAML := `mixed-port: 7891
alpha-section:
  enabled: true
  nested:
    keep: base
dns:
  enable: true
  nameserver:
    - https://doh.base-resolver.example.test/dns-query
    - https://doh.extra-resolver.example.test/dns-query
  default-nameserver:
    - 192.0.2.53
proxies:
  - {name: "base-static", type: socks5, server: 127.0.0.1, port: 1080}
proxy-groups:
  - {name: "BASE EXTRA", type: select, proxies: [base-static, DIRECT]}
rules:
  - "DOMAIN-SUFFIX,base.example.test,DIRECT"
hosts:
  "base.example.test": 192.0.2.1
`
	model := domain.NewRouting()
	model.Groups = []domain.Group{{
		Name:    "ROUTING",
		Type:    domain.GroupTypeSelect,
		Members: []domain.Member{{Ref: strPtr("DIRECT")}},
	}}
	model.CompileOptions = domain.CompileOptions{EnableRules: true, OverwriteBaseRules: false}
	model.Rules = []domain.Rule{"MATCH,ROUTING"}
	snapshot := domain.SourceSnapshot{
		SourceID: "src",
		Nodes: []domain.Node{{
			Raw: map[string]any{"name": "node", "type": "socks5", "server": "127.0.0.1", "port": 1081},
		}},
		DNS: map[string]any{
			"enable":     true,
			"nameserver": []any{"https://doh.source.example.test/dns-query"},
		},
		Hosts: domain.Hosts{"alias.example.test": "target.example.test"},
	}
	result, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation:    fixedGeneration,
		Profile:       domain.Profile{ID: "p", SourceIDs: []string{"src"}, RoutingID: "r", OutputMode: domain.OutputModeInline},
		Sources:       []domain.SourceSnapshot{snapshot},
		Routing:       model,
		BaseYAML:      baseYAML,
		OutputMode:    domain.OutputModeInline,
		PublicBaseURL: "",
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	doc := decodeGenerated(t, result.Config)
	if doc["mixed-port"] != 7891 {
		t.Fatalf("base scalar override lost: mixed-port = %v", doc["mixed-port"])
	}
	alpha, ok := doc["alpha-section"].(map[string]any)
	if !ok || alpha["enabled"] != true {
		t.Fatalf("unknown base section did not pass through: %v", doc["alpha-section"])
	}
	nested, _ := alpha["nested"].(map[string]any)
	if nested["keep"] != "base" {
		t.Fatalf("unknown nested mapping did not pass through: %v", alpha)
	}
	dns, _ := doc["dns"].(map[string]any)
	nameservers, _ := dns["nameserver"].([]any)
	if len(nameservers) != 2 || nameservers[0] != "https://doh.base-resolver.example.test/dns-query" {
		t.Fatalf("base sequence override lost: %v", dns["nameserver"])
	}
	proxies, _ := doc["proxies"].([]any)
	if len(proxies) != 2 {
		t.Fatalf("proxies = %d entries, want source node + base static node", len(proxies))
	}
	groups, _ := doc["proxy-groups"].([]any)
	if len(groups) != 2 {
		t.Fatalf("proxy-groups = %d, want routing group + base extra group", len(groups))
	}
	rules, _ := doc["rules"].([]any)
	if len(rules) != 2 {
		t.Fatalf("rules = %v, want base fallback rule + MATCH", rules)
	}
	last := rules[len(rules)-1].(string)
	if last != "MATCH,ROUTING" {
		t.Fatalf("last rule = %q, want MATCH,ROUTING", last)
	}
	if rules[0] != "DOMAIN-SUFFIX,base.example.test,DIRECT" {
		t.Fatalf("base fallback rule was not inserted before MATCH: %v", rules)
	}
	hosts, ok := doc["hosts"].(map[string]any)
	if !ok {
		t.Fatalf("generated hosts section is missing or not a mapping: %v", doc["hosts"])
	}
	if hosts["base.example.test"] != "192.0.2.1" {
		t.Fatalf("base hosts entry lost: %v", hosts)
	}
	if hosts["alias.example.test"] != "target.example.test" {
		t.Fatalf("source hosts entry lost: %v", hosts)
	}
}

// TestBaseGeneratedSectionsWin verifies the generated sections replace a base
// that was merged from a profile override.
func TestBaseGeneratedSectionsWin(t *testing.T) {
	baseYAML := `proxies:
  - {name: "stale", type: socks5, server: 127.0.0.1, port: 1080}
proxy-groups:
  - {name: "STALE", type: select, proxies: [stale]}
rules:
  - "MATCH,STALE"
`
	model := domain.NewRouting()
	model.Groups = []domain.Group{{
		Name:    "G",
		Type:    domain.GroupTypeSelect,
		Members: []domain.Member{{Ref: strPtr("DIRECT")}},
	}}
	model.Rules = []domain.Rule{"MATCH,G"}
	snapshot := domain.SourceSnapshot{SourceID: "src", Nodes: []domain.Node{{
		Raw: map[string]any{"name": "n", "type": "socks5", "server": "127.0.0.1", "port": 1082},
	}}}
	result, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation: fixedGeneration,
		Profile:    domain.Profile{ID: "p", SourceIDs: []string{"src"}, RoutingID: "r"},
		Sources:    []domain.SourceSnapshot{snapshot},
		Routing:    model,
		BaseYAML:   baseYAML,
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	doc := decodeGenerated(t, result.Config)
	proxies, _ := doc["proxies"].([]any)
	if len(proxies) != 2 {
		t.Fatalf("proxies = %d, want source node + base static node", len(proxies))
	}
	names := make([]string, 0, len(proxies))
	for _, item := range proxies {
		names = append(names, item.(map[string]any)["name"].(string))
	}
	if !strings.Contains(strings.Join(names, ","), "stale") {
		t.Fatalf("base static node lost from proxies: %v", names)
	}
	rules, _ := doc["rules"].([]any)
	// overwrite_base_rules defaults to true: the base MATCH must not survive.
	if len(rules) != 1 || rules[0] != "MATCH,G" {
		t.Fatalf("rules = %v", rules)
	}
}

// TestLegacyBaseManagedDNSIsIgnored verifies the generation invariant that the
// system-generated proxy-server DNS always wins: a legacy profile base carrying
// dns.proxy-server-nameserver / -policy is stripped with warnings, the source
// derived policy is generated unchanged, and the regular base DNS survives.
func TestLegacyBaseManagedDNSIsIgnored(t *testing.T) {
	baseYAML := `mixed-port: 7893
dns:
  enable: true
  nameserver:
    - https://doh.base-resolver.example.test/dns-query
  fallback:
    - https://doh.fallback.example.test/dns-query
  default-nameserver:
    - 192.0.2.53
  fake-ip-filter:
    - "+.lan"
  fallback-filter:
    geoip: false
    geoip-code: US
  proxy-server-nameserver:
    - 1.1.1.1
  proxy-server-nameserver-policy:
    node.example.test:
      - 6.6.6.6
`
	model := domain.NewRouting()
	model.Groups = []domain.Group{{
		Name:    "G",
		Type:    domain.GroupTypeSelect,
		Members: []domain.Member{{Ref: strPtr("DIRECT")}},
	}}
	model.Rules = []domain.Rule{"MATCH,G"}
	snapshot := domain.SourceSnapshot{
		SourceID: "src",
		Nodes: []domain.Node{{
			Raw: map[string]any{"name": "node", "type": "socks5", "server": "node.source.test", "port": 1083},
		}},
		DNS: map[string]any{
			"enable":     true,
			"nameserver": []any{"https://doh.source-resolver.example.test/dns-query"},
		},
	}
	result, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation: fixedGeneration,
		Profile:    domain.Profile{ID: "p", SourceIDs: []string{"src"}, RoutingID: "r", OutputMode: domain.OutputModeInline},
		Sources:    []domain.SourceSnapshot{snapshot},
		Routing:    model,
		BaseYAML:   baseYAML,
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	ignored := 0
	for _, diag := range result.Diagnostics {
		if diag.Code == "CFG_MANAGED_DNS_IGNORED" && diag.Severity == domain.SeverityWarning {
			ignored++
		}
	}
	if ignored != 2 {
		t.Fatalf("managed DNS warnings = %d, want 2: %+v", ignored, result.Diagnostics)
	}
	doc := decodeGenerated(t, result.Config)
	dns, _ := doc["dns"].(map[string]any)
	proxyServers, _ := dns["proxy-server-nameserver"].([]any)
	wantServers := []any{"https://doh.source-resolver.example.test/dns-query"}
	if !reflect.DeepEqual(proxyServers, wantServers) {
		t.Fatalf("proxy-server-nameserver = %v, want generated %v", proxyServers, wantServers)
	}
	policy, _ := dns["proxy-server-nameserver-policy"].(map[string]any)
	if _, stale := policy["node.example.test"]; stale {
		t.Fatalf("legacy base policy entry survived: %v", policy)
	}
	if got, _ := policy["node.source.test"].([]any); !reflect.DeepEqual(got, wantServers) {
		t.Fatalf("generated policy = %v, want node.source.test -> %v", policy, wantServers)
	}
	// Regular base DNS is untouched.
	nameservers, _ := dns["nameserver"].([]any)
	if len(nameservers) != 1 || nameservers[0] != "https://doh.base-resolver.example.test/dns-query" {
		t.Fatalf("base nameserver lost: %v", dns["nameserver"])
	}
	fallback, _ := dns["fallback"].([]any)
	if len(fallback) != 1 || fallback[0] != "https://doh.fallback.example.test/dns-query" {
		t.Fatalf("base fallback lost: %v", dns["fallback"])
	}
	filter, _ := dns["fallback-filter"].(map[string]any)
	if filter["geoip"] != false || filter["geoip-code"] != "US" {
		t.Fatalf("base fallback-filter lost: %v", dns["fallback-filter"])
	}
}

// TestLegacyBaseManagedDNSOnlyIsStripped verifies an old base that only set the
// managed DNS keys no longer injects them: without source resolvers the output
// carries neither key and still builds from the regular base DNS.
func TestLegacyBaseManagedDNSOnlyIsStripped(t *testing.T) {
	baseYAML := `dns:
  enable: true
  nameserver: [https://doh.base.example.test/dns-query]
  default-nameserver: [192.0.2.53]
  proxy-server-nameserver: [1.1.1.1]
  proxy-server-nameserver-policy:
    other.example.test: [6.6.6.6]
`
	model := domain.NewRouting()
	model.Groups = []domain.Group{{
		Name:    "G",
		Type:    domain.GroupTypeSelect,
		Members: []domain.Member{{Ref: strPtr("DIRECT")}},
	}}
	model.Rules = []domain.Rule{"MATCH,G"}
	input := minimalInput(t, "src", model)
	input.BaseYAML = baseYAML
	result, err := (fusion.Builder{}).Build(context.Background(), input)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	doc := decodeGenerated(t, result.Config)
	dns, _ := doc["dns"].(map[string]any)
	if _, present := dns["proxy-server-nameserver"]; present {
		t.Fatalf("legacy proxy-server-nameserver leaked into output: %v", dns)
	}
	if _, present := dns["proxy-server-nameserver-policy"]; present {
		t.Fatalf("legacy proxy-server-nameserver-policy leaked into output: %v", dns)
	}
	if result.Diagnostics == nil || !hasDiagCode(result.Diagnostics, "CFG_MANAGED_DNS_IGNORED") {
		t.Fatalf("missing CFG_MANAGED_DNS_IGNORED warning: %+v", result.Diagnostics)
	}
}

// TestBuildDiagnostics covers the generation failure matrix.
func TestBuildDiagnostics(t *testing.T) {
	newRoutingWithMATCH := func() domain.Routing {
		model := domain.NewRouting()
		model.Groups = []domain.Group{{
			Name:    "G",
			Type:    domain.GroupTypeSelect,
			Members: []domain.Member{{Ref: strPtr("DIRECT")}},
		}}
		model.Rules = []domain.Rule{"MATCH,G"}
		return model
	}

	tests := []struct {
		name   string
		mutate func(t *testing.T) fusion.BuildInput
		code   domain.DiagnosticCode
	}{
		{
			name: "same domain different resolvers",
			mutate: func(t *testing.T) fusion.BuildInput {
				base := `dns:
  enable: true
  nameserver: [https://doh.base.example.test/dns-query]
  default-nameserver: [192.0.2.53]
`
				snapshots := []domain.SourceSnapshot{
					{
						SourceID: "a",
						Nodes:    []domain.Node{{Raw: map[string]any{"name": "a", "type": "socks5", "server": "shared.example.test", "port": 443}}},
						DNS:      map[string]any{"enable": true, "nameserver": []any{"https://doh.a.example.test/dns-query"}},
					},
					{
						SourceID: "b",
						Nodes:    []domain.Node{{Raw: map[string]any{"name": "b", "type": "socks5", "server": "shared.example.test", "port": 443}}},
						DNS:      map[string]any{"enable": true, "nameserver": []any{"https://doh.b.example.test/dns-query"}},
					},
				}
				return fusion.BuildInput{
					Profile:    domain.Profile{ID: "p", SourceIDs: []string{"a", "b"}, RoutingID: "r", OutputMode: domain.OutputModeInline},
					Sources:    snapshots,
					Routing:    newRoutingWithMATCH(),
					BaseYAML:   base,
					OutputMode: domain.OutputModeInline,
				}
			},
			code: "DNS_POLICY_CONFLICT",
		},
		{
			name: "missing dialer-proxy reference",
			mutate: func(t *testing.T) fusion.BuildInput {
				base := `dns:
  enable: true
  nameserver: [https://doh.base.example.test/dns-query]
  default-nameserver: [192.0.2.53]
`
				snapshot := domain.SourceSnapshot{SourceID: "a", Nodes: []domain.Node{{
					Raw: map[string]any{
						"name": "node", "type": "socks5", "server": "127.0.0.1", "port": 1080,
						"dialer-proxy": "missing-node",
					},
				}}}
				return fusion.BuildInput{
					Profile:    domain.Profile{ID: "p", SourceIDs: []string{"a"}, RoutingID: "r", OutputMode: domain.OutputModeInline},
					Sources:    []domain.SourceSnapshot{snapshot},
					Routing:    newRoutingWithMATCH(),
					BaseYAML:   base,
					OutputMode: domain.OutputModeInline,
				}
			},
			code: "REF_PROXY",
		},
		{
			name: "group cycle",
			mutate: func(t *testing.T) fusion.BuildInput {
				model := domain.NewRouting()
				model.Groups = []domain.Group{
					{Name: "A", Type: domain.GroupTypeSelect, Members: []domain.Member{{Ref: strPtr("B")}}},
					{Name: "B", Type: domain.GroupTypeSelect, Members: []domain.Member{{Ref: strPtr("A")}}},
				}
				model.Rules = []domain.Rule{"MATCH,A"}
				return minimalInput(t, "src", model)
			},
			code: "RTE_CYCLE",
		},
		{
			name: "rule target missing",
			mutate: func(t *testing.T) fusion.BuildInput {
				model := newRoutingWithMATCH()
				model.Rules = []domain.Rule{"DOMAIN-SUFFIX,example.test,Missing", "MATCH,G"}
				return minimalInput(t, "src", model)
			},
			code: "RTE_RULE_TARGET",
		},
		{
			name: "duplicate MATCH",
			mutate: func(t *testing.T) fusion.BuildInput {
				model := newRoutingWithMATCH()
				model.Rules = []domain.Rule{"MATCH,G", "MATCH,G"}
				return minimalInput(t, "src", model)
			},
			code: "RTE_MATCH",
		},
		{
			name: "dns prerequisite failure",
			mutate: func(t *testing.T) fusion.BuildInput {
				base := `dns:
  enable: true
  respect-rules: true
  nameserver: [https://doh.base.example.test/dns-query]
  default-nameserver: [192.0.2.53]
`
				input := minimalInput(t, "src", newRoutingWithMATCH())
				input.BaseYAML = base
				return input
			},
			code: "DNS_POLICY_PRECOND",
		},
		{
			name: "legacy capitalised key",
			mutate: func(t *testing.T) fusion.BuildInput {
				input := minimalInput(t, "src", newRoutingWithMATCH())
				input.BaseYAML = "Proxy:\n  - {name: legacy, type: socks5, server: 127.0.0.1, port: 1080}\n"
				return input
			},
			code: "CFG_LEGACY_KEY",
		},
		{
			name: "provider mode without public base url",
			mutate: func(t *testing.T) fusion.BuildInput {
				input := minimalInput(t, "src", newRoutingWithMATCH())
				input.OutputMode = domain.OutputModeProviders
				input.PublicBaseURL = ""
				return input
			},
			code: "CFG_PROVIDER",
		},
		{
			name: "base group name conflicts with routing group",
			mutate: func(t *testing.T) fusion.BuildInput {
				input := minimalInput(t, "src", newRoutingWithMATCH())
				input.BaseYAML = "proxy-groups:\n  - {name: G, type: select, proxies: [DIRECT]}\n"
				return input
			},
			code: "REF_GROUP",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := test.mutate(t)
			_, err := (fusion.Builder{}).Build(context.Background(), input)
			if err == nil {
				t.Fatal("build unexpectedly succeeded")
			}
			diags := diagnosticsOf(t, err)
			if !hasDiagCode(diags, test.code) {
				t.Fatalf("diagnostics %+v do not contain %s", diags, test.code)
			}
		})
	}
}

// minimalInput returns a valid base build input with one source snapshot.
func minimalInput(t *testing.T, sourceID string, model domain.Routing) fusion.BuildInput {
	t.Helper()
	base := `dns:
  enable: true
  nameserver: [https://doh.base.example.test/dns-query]
  default-nameserver: [192.0.2.53]
`
	return fusion.BuildInput{
		Generation: fixedGeneration,
		Profile: domain.Profile{
			ID:         "p",
			SourceIDs:  []string{sourceID},
			RoutingID:  "r",
			OutputMode: domain.OutputModeInline,
		},
		Sources: []domain.SourceSnapshot{{SourceID: sourceID, Nodes: []domain.Node{{
			Raw: map[string]any{"name": "node", "type": "socks5", "server": "node.example.test", "port": 1080},
		}}}},
		Routing:    model,
		BaseYAML:   base,
		OutputMode: domain.OutputModeInline,
	}
}

// decodeGenerated decodes one generated configuration into a generic mapping.
func decodeGenerated(t *testing.T, config []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(config, &doc); err != nil {
		t.Fatalf("decode generated configuration: %v\n%s", err, config)
	}
	return doc
}

// diagnosticsOf extracts the blocking diagnostics carried by a build error.
func diagnosticsOf(t *testing.T, err error) domain.Diagnostics {
	t.Helper()
	var carrier interface {
		DiagnosticsList() domain.Diagnostics
	}
	if !errors.As(err, &carrier) {
		t.Fatalf("build error %v does not carry diagnostics", err)
	}
	return carrier.DiagnosticsList()
}

// hasDiagCode reports whether the diagnostics contain an error with the code.
func hasDiagCode(diags domain.Diagnostics, code domain.DiagnosticCode) bool {
	for _, diag := range diags {
		if string(diag.Code) == string(code) {
			return true
		}
	}
	return false
}

// strPtr returns a pointer to value.
func strPtr(value string) *string { return &value }

// TestProviderURLUsesGenerationAndSourceID pins the provider URL contract.
func TestProviderURLUsesGenerationAndSourceID(t *testing.T) {
	model := loadFixtureRouting(t)
	result, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation:        fixedGeneration,
		Profile:           fixtureProfile(domain.OutputModeProviders),
		Sources:           fixtureSources(t),
		SourceDefinitions: fixtureDefinitions(),
		Routing:           model,
		BaseYAML:          testBaseYAMLProviders,
		PublicBaseURL:     "https://subfusion.example.test/",
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	text := string(result.Config)
	url := "https://subfusion.example.test/p/router/g0123456789abcdef01234567/vpn1.yaml"
	if !strings.Contains(text, url) {
		t.Fatalf("provider URL %q missing from configuration:\n%s", url, text)
	}
	if !strings.Contains(text, "/p/router/g0123456789abcdef01234567/vpn2.yaml") {
		t.Fatal("vpn2 provider URL missing from configuration")
	}
}

// TestRulesetContentKeyNormalization verifies approved ruleset bodies are found
// whether the caller keys them by the raw URL or by domain.RulesetID.
func TestRulesetContentKeyNormalization(t *testing.T) {
	const rulesetURL = "https://rules.example.test/gfw.list"
	content := []byte("DOMAIN-SUFFIX,example.test\n")
	base := `dns:
  enable: true
  nameserver: [https://doh.base.example.test/dns-query]
  default-nameserver: [192.0.2.53]
`
	newModel := func() domain.Routing {
		model := domain.NewRouting()
		model.Groups = []domain.Group{{
			Name:    "G",
			Type:    domain.GroupTypeSelect,
			Members: []domain.Member{{Ref: strPtr("DIRECT")}},
		}}
		model.Rulesets = []domain.Ruleset{{Group: "G", URL: rulesetURL}}
		model.Rules = []domain.Rule{"MATCH,G"}
		return model
	}
	for _, test := range []struct {
		name string
		key  string
	}{
		{name: "raw url key", key: rulesetURL},
		{name: "stable ruleset id key", key: domain.RulesetID(rulesetURL)},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := minimalInput(t, "src", newModel())
			input.BaseYAML = base
			input.Rulesets = map[string][]byte{test.key: content}
			result, err := (fusion.Builder{}).Build(context.Background(), input)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			text := string(result.Config)
			if !strings.Contains(text, "DOMAIN-SUFFIX,example.test,G") {
				t.Fatalf("inlined ruleset rule missing:\n%s", text)
			}
		})
	}
}

// TestRulesetURLExpandsToInlineFinalRule is the regression test for a routing
// model that references a remote ruleset by URL: the generated configuration must
// contain the ruleset's inlined rule and must not contain the ruleset URL or a
// rule-provider section.
func TestRulesetURLExpandsToInlineFinalRule(t *testing.T) {
	const rulesetURL = "https://raw.githubusercontent.com/zhang-hz/ACL4SSR/master/Clash/Siliconeer.list"
	const targetGroup = "🚀 SubProxy"
	wantRule := "DOMAIN-SUFFIX,siliconeer.tech," + targetGroup

	model := domain.NewRouting()
	model.Groups = []domain.Group{{
		Name:    targetGroup,
		Type:    domain.GroupTypeSelect,
		Members: []domain.Member{{All: boolPtr(true)}},
	}}
	model.Rulesets = []domain.Ruleset{{
		Group:  targetGroup,
		URL:    rulesetURL,
		Format: domain.RulesetFormatAuto,
	}}
	model.Rules = []domain.Rule{"MATCH," + targetGroup}

	input := minimalInput(t, "src", model)
	input.Rulesets = map[string][]byte{rulesetURL: []byte("DOMAIN-SUFFIX,siliconeer.tech\n")}
	result, err := (fusion.Builder{}).Build(context.Background(), input)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	text := string(result.Config)
	if !strings.Contains(text, wantRule) {
		t.Fatalf("inlined ruleset rule %q missing from the generated configuration:\n%s", wantRule, text)
	}
	if strings.Contains(text, rulesetURL) {
		t.Fatalf("ruleset URL leaked into the generated configuration:\n%s", text)
	}
	if strings.Contains(text, "rule-providers") {
		t.Fatalf("generated configuration contains a rule-provider section:\n%s", text)
	}

	doc := decodeGenerated(t, result.Config)
	if _, ok := doc["rule-providers"]; ok {
		t.Fatalf("decoded configuration contains rule-providers: %v", doc["rule-providers"])
	}
	rules, ok := doc["rules"].([]any)
	if !ok || len(rules) == 0 {
		t.Fatalf("rules = %v, want the inlined final rules", doc["rules"])
	}
	matched := false
	for _, raw := range rules {
		rule, ok := raw.(string)
		if !ok {
			t.Fatalf("rule entry is not a string: %T", raw)
		}
		if rule == wantRule {
			matched = true
		}
		if strings.Contains(rule, ".list") {
			t.Fatalf("ruleset reference leaked into final rules: %q", rule)
		}
	}
	if !matched {
		t.Fatalf("final rules do not contain %q: %v", wantRule, rules)
	}
}

// TestProviderURLWiringOverride verifies the HTTP-layer provider URL seam wins
// over the default URL builder (it carries the subscription token).
func TestProviderURLWiringOverride(t *testing.T) {
	model := loadFixtureRouting(t)
	result, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation:        fixedGeneration,
		Profile:           fixtureProfile(domain.OutputModeProviders),
		Sources:           fixtureSources(t),
		SourceDefinitions: fixtureDefinitions(),
		Routing:           model,
		BaseYAML:          testBaseYAMLProviders,
		PublicBaseURL:     "https://ignored.example.test",
		ProviderURL: func(sourceID string) string {
			return "https://wired.example.test/custom/" + sourceID + ".yaml?token=fake"
		},
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	text := string(result.Config)
	if !strings.Contains(text, "https://wired.example.test/custom/vpn1.yaml?token=fake") {
		t.Fatalf("wired provider URL missing:\n%s", text)
	}
	if strings.Contains(text, "ignored.example.test") {
		t.Fatal("default provider URL builder was used despite the wiring override")
	}
}

// TestProviderModeKeepsBaseStaticNodes verifies base static nodes stay inline in
// the main configuration while provider groups pull provider nodes in.
func TestProviderModeKeepsBaseStaticNodes(t *testing.T) {
	baseYAML := `proxies:
  - {name: "base-static", type: socks5, server: 127.0.0.1, port: 1080}
`
	model := domain.NewRouting()
	model.Groups = []domain.Group{{
		Name:    "G",
		Type:    domain.GroupTypeSelect,
		Members: []domain.Member{{All: boolPtr(true)}},
	}}
	model.Rules = []domain.Rule{"MATCH,G"}
	input := minimalInput(t, "src", model)
	input.BaseYAML = baseYAML
	input.OutputMode = domain.OutputModeProviders
	input.PublicBaseURL = "https://subfusion.example.test"
	result, err := (fusion.Builder{}).Build(context.Background(), input)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	doc := decodeGenerated(t, result.Config)
	proxies, _ := doc["proxies"].([]any)
	if len(proxies) != 1 || proxies[0].(map[string]any)["name"] != "base-static" {
		t.Fatalf("main proxies = %v, want only the base static node", proxies)
	}
	groups, _ := doc["proxy-groups"].([]any)
	group := groups[0].(map[string]any)
	members, _ := group["proxies"].([]any)
	if len(members) != 1 || members[0] != "base-static" {
		t.Fatalf("provider group explicit members = %v, want the base static node", members)
	}
	if group["include-all-providers"] != true {
		t.Fatalf("provider group lost include-all-providers: %v", group)
	}
}

// boolPtr returns a pointer to value.
func boolPtr(value bool) *bool { return &value }
