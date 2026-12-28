package fusion_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
	"subfusion/internal/fusion"
	"subfusion/internal/validate"
)

func encodeTestDNSModel(t *testing.T, model domain.DNSProfile) string {
	t.Helper()
	encoded, err := domain.EncodeDNSProfile(model)
	if err != nil {
		t.Fatalf("EncodeDNSProfile: %v", err)
	}
	return encoded
}

func dnsModelRouting() domain.Routing {
	model := domain.NewRouting()
	model.Groups = []domain.Group{{
		Name:    "Proxy",
		Type:    domain.GroupTypeSelect,
		Members: []domain.Member{{All: boolPtr(true)}},
	}}
	model.Rules = []domain.Rule{"MATCH,Proxy"}
	return model
}

func modelTestSnapshot(server string, dns map[string]any) domain.SourceSnapshot {
	return domain.SourceSnapshot{
		SourceID: "src",
		Nodes: []domain.Node{{
			Raw: map[string]any{"name": "node", "type": "socks5", "server": server, "port": 1081},
		}},
		DNS: dns,
	}
}

// modelTestBase carries legacy model-owned DNS fields, advanced DNS fields,
// a Base rule-provider and an unrelated section.
const modelTestBase = `mixed-port: 7891
alpha-section:
  keep: true
rule-providers:
  my-set:
    type: http
    behavior: domain
    format: yaml
    url: https://example.test/my-set.yaml
    path: ./my-set.yaml
dns:
  enable: true
  nameserver:
    - https://doh.legacy.example.test/dns-query
  fallback:
    - https://doh.legacy-fallback.example.test/dns-query
  default-nameserver:
    - 192.0.2.53
  nameserver-policy:
    legacy.example.test:
      - 198.51.100.53
  fake-ip-filter:
    - "+.lan"
    - "+.custom.example.test"
  fallback-filter:
    geoip: false
    geosite:
      - gfw
  cache-max-size: 2048
`

func fullModelTestDNSModel(t *testing.T) domain.DNSProfile {
	t.Helper()
	return domain.DNSProfile{
		Version: 1,
		Sources: []domain.DNSSource{
			{ID: "ali", Name: "AliDNS", Server: "https://dns.alidns.com/dns-query"},
			{ID: "cf", Name: "Cloudflare", Server: "https://1.1.1.1/dns-query"},
			{ID: "ip", Name: "IP", Server: "223.5.5.5"},
		},
		Groups: []domain.DNSGroup{
			{ID: "default", Name: "Default", Sources: []string{"ali", "cf"}},
			{ID: "fallback", Name: "Fallback", Sources: []string{"cf"}},
			{ID: "pure", Name: "Pure IP", Sources: []string{"ip"}},
			{ID: "domestic", Name: "Domestic", Sources: []string{"ali"}},
		},
		Policy: domain.DNSPolicy{
			NameserverGroup:        "default",
			FallbackGroup:          "fallback",
			DefaultNameserverGroup: "pure",
			DirectNameserverGroup:  "domestic",
			Rules: []domain.DNSRule{
				{Kind: domain.DNSRuleKindDomain, Value: "exact.example.test", Group: "default"},
				{Kind: domain.DNSRuleKindSuffixPlus, Value: "plus.example.test", Group: "fallback"},
				{Kind: domain.DNSRuleKindSuffixDot, Value: "dot.example.test", Group: "fallback"},
				{Kind: domain.DNSRuleKindGeosite, Value: "cn", Group: "default"},
				{Kind: domain.DNSRuleKindRuleSet, Value: "my-set", Group: "default"},
			},
		},
	}
}

// policyMappingOrder returns the nameserver-policy keys of a generated
// configuration in document order.
func policyMappingOrder(t *testing.T, config []byte, field string) []string {
	t.Helper()
	var document yaml.Node
	if err := yaml.Unmarshal(config, &document); err != nil {
		t.Fatalf("parse generated config: %v", err)
	}
	root := document.Content[0]
	dnsNode := mappingValue(root, "dns")
	if dnsNode == nil || dnsNode.Kind != yaml.MappingNode {
		t.Fatalf("generated config has no dns mapping")
	}
	policy := mappingValue(dnsNode, field)
	if policy == nil || policy.Kind != yaml.MappingNode {
		t.Fatalf("generated config has no dns.%s mapping", field)
	}
	keys := make([]string, 0, len(policy.Content)/2)
	for index := 0; index < len(policy.Content); index += 2 {
		keys = append(keys, policy.Content[index].Value)
	}
	return keys
}

func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			return mapping.Content[index+1]
		}
	}
	return nil
}

func stringValues(t *testing.T, raw any) []string {
	t.Helper()
	items, ok := raw.([]any)
	if !ok {
		t.Fatalf("value %#v is not a sequence", raw)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("sequence entry %#v is not a string", item)
		}
		out = append(out, text)
	}
	return out
}

func equalList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

// TestDNSModelCompilesOverBase drives a model with every rule kind and role
// through fusion: the model wins over legacy Base model-owned fields, advanced
// fields and other Base sections survive, and the output passes mihomo.
func TestDNSModelCompilesOverBase(t *testing.T) {
	model := fullModelTestDNSModel(t)
	config := encodeTestDNSModel(t, model)
	result, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation: fixedGeneration,
		Profile: domain.Profile{
			ID: "p", SourceIDs: []string{"src"}, RoutingID: "r",
			OutputMode: domain.OutputModeInline, DNSConfig: config,
		},
		Sources:  []domain.SourceSnapshot{modelTestSnapshot("127.0.0.1", nil)},
		Routing:  dnsModelRouting(),
		BaseYAML: modelTestBase,
	})
	if err != nil {
		t.Fatalf("build with DNS model: %v", err)
	}
	ignored := map[string]bool{}
	for _, diag := range result.Diagnostics {
		if diag.Code == "CFG_MODEL_DNS_IGNORED" {
			if diag.Severity != domain.SeverityWarning {
				t.Fatalf("CFG_MODEL_DNS_IGNORED severity = %s", diag.Severity)
			}
			ignored[diag.Location["field"].(string)] = true
		}
	}
	for _, want := range []string{"nameserver", "fallback", "default-nameserver", "nameserver-policy"} {
		if !ignored[want] {
			t.Errorf("missing CFG_MODEL_DNS_IGNORED for %s: %+v", want, result.Diagnostics)
		}
	}
	if len(ignored) != 4 {
		t.Fatalf("ignored model-owned fields = %v, want 4", ignored)
	}

	doc := decodeGenerated(t, result.Config)
	dns, _ := doc["dns"].(map[string]any)
	wantNameserver := []string{"https://dns.alidns.com/dns-query", "https://1.1.1.1/dns-query"}
	wantFallback := []string{"https://1.1.1.1/dns-query"}
	wantDefault := []string{"223.5.5.5"}
	wantDirect := []string{"https://dns.alidns.com/dns-query"}
	if got := stringValues(t, dns["nameserver"]); !equalList(got, wantNameserver) {
		t.Fatalf("nameserver = %v, want %v", got, wantNameserver)
	}
	if got := stringValues(t, dns["fallback"]); !equalList(got, wantFallback) {
		t.Fatalf("fallback = %v, want %v", got, wantFallback)
	}
	if got := stringValues(t, dns["default-nameserver"]); !equalList(got, wantDefault) {
		t.Fatalf("default-nameserver = %v, want %v", got, wantDefault)
	}
	if got := stringValues(t, dns["direct-nameserver"]); !equalList(got, wantDirect) {
		t.Fatalf("direct-nameserver = %v, want %v", got, wantDirect)
	}
	policy, _ := dns["nameserver-policy"].(map[string]any)
	wantPolicy := map[string][]string{
		"exact.example.test":  wantNameserver,
		"+.plus.example.test": wantFallback,
		".dot.example.test":   wantFallback,
		"geosite:cn":          wantNameserver,
		"rule-set:my-set":     wantNameserver,
	}
	if len(policy) != len(wantPolicy) {
		t.Fatalf("nameserver-policy = %v, want %v", policy, wantPolicy)
	}
	for key, want := range wantPolicy {
		if got := stringValues(t, policy[key]); !equalList(got, want) {
			t.Fatalf("nameserver-policy[%q] = %v, want %v", key, got, want)
		}
	}
	wantOrder := []string{"exact.example.test", "+.plus.example.test", ".dot.example.test", "geosite:cn", "rule-set:my-set"}
	if got := policyMappingOrder(t, result.Config, "nameserver-policy"); !equalList(got, wantOrder) {
		t.Fatalf("nameserver-policy order = %v, want %v", got, wantOrder)
	}
	if _, leaked := policy["legacy.example.test"]; leaked {
		t.Fatalf("legacy Base nameserver-policy leaked into output")
	}

	// Advanced DNS fields and unrelated Base sections survive untouched.
	if got := stringValues(t, dns["fake-ip-filter"]); !equalList(got, []string{"+.lan", "+.custom.example.test"}) {
		t.Fatalf("fake-ip-filter = %v", got)
	}
	filter, _ := dns["fallback-filter"].(map[string]any)
	if filter["geoip"] != false {
		t.Fatalf("fallback-filter geoip = %v", filter["geoip"])
	}
	if got := stringValues(t, filter["geosite"]); !equalList(got, []string{"gfw"}) {
		t.Fatalf("fallback-filter geosite = %v", got)
	}
	if dns["cache-max-size"] != 2048 {
		t.Fatalf("cache-max-size = %v", dns["cache-max-size"])
	}
	alpha, _ := doc["alpha-section"].(map[string]any)
	if alpha["keep"] != true {
		t.Fatalf("alpha-section = %v", doc["alpha-section"])
	}
	if _, leaked := dns["proxy-server-nameserver"]; leaked {
		t.Fatalf("policy generated proxy-server-nameserver without source resolvers")
	}

	// The generated configuration passes internal validation and mihomo -t.
	validator := validate.New(mihomoConfig(t))
	validation, err := validator.Validate(context.Background(), validate.Candidate{
		Config:     result.Config,
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("validate generated config: %v", err)
	}
	if !validation.OK {
		t.Fatalf("generated DNS model config rejected: %+v\n%s", validation.Diags, result.Config)
	}
}

// TestDNSModelKeepsAutoProxyServerDNS verifies the model never owns the
// proxy-server DNS fields: dnsfusion still generates them from source
// resolvers, independently from the model nameserver-policy of the same domain.
func TestDNSModelKeepsAutoProxyServerDNS(t *testing.T) {
	model := fullModelTestDNSModel(t)
	model.Policy.Rules = append(model.Policy.Rules, domain.DNSRule{
		Kind: domain.DNSRuleKindDomain, Value: "node.source.test", Group: "fallback",
	})
	config := encodeTestDNSModel(t, model)
	snapshot := modelTestSnapshot("node.source.test", map[string]any{
		"enable":     true,
		"nameserver": []any{"https://doh.source-resolver.example.test/dns-query"},
	})
	input := fusion.BuildInput{
		Generation: fixedGeneration,
		Profile: domain.Profile{
			ID: "p", SourceIDs: []string{"src"}, RoutingID: "r",
			OutputMode: domain.OutputModeInline, DNSConfig: config,
		},
		Sources:  []domain.SourceSnapshot{snapshot},
		Routing:  dnsModelRouting(),
		BaseYAML: modelTestBase,
	}
	result, err := (fusion.Builder{}).Build(context.Background(), input)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	doc := decodeGenerated(t, result.Config)
	dns, _ := doc["dns"].(map[string]any)

	// Regular nameserver-policy comes from the model.
	policy, _ := dns["nameserver-policy"].(map[string]any)
	if got := stringValues(t, policy["node.source.test"]); !equalList(got, []string{"https://1.1.1.1/dns-query"}) {
		t.Fatalf("model nameserver-policy = %v", policy)
	}
	// Proxy-server DNS comes from the source planner.
	wantResolver := []string{"https://doh.source-resolver.example.test/dns-query"}
	if got := stringValues(t, dns["proxy-server-nameserver"]); !equalList(got, wantResolver) {
		t.Fatalf("proxy-server-nameserver = %v, want %v", got, wantResolver)
	}
	proxyPolicy, _ := dns["proxy-server-nameserver-policy"].(map[string]any)
	if got := stringValues(t, proxyPolicy["node.source.test"]); !equalList(got, wantResolver) {
		t.Fatalf("proxy-server-nameserver-policy = %v, want %v", proxyPolicy, wantResolver)
	}
	if got := stringValues(t, dns["nameserver"]); !equalList(got, []string{"https://dns.alidns.com/dns-query", "https://1.1.1.1/dns-query"}) {
		t.Fatalf("model nameserver was overwritten: %v", got)
	}

	// Stability: rebuilding yields identical bytes.
	again, err := (fusion.Builder{}).Build(context.Background(), input)
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if string(again.Config) != string(result.Config) {
		t.Fatalf("generated DNS model config is not stable")
	}

	validator := validate.New(mihomoConfig(t))
	validation, err := validator.Validate(context.Background(), validate.Candidate{
		Config:     result.Config,
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if !validation.OK {
		t.Fatalf("generated config rejected: %+v\n%s", validation.Diags, result.Config)
	}
}

// TestDNSModelOmitsEmptyOptionalRoles verifies empty fallback/default/direct
// roles and empty rules omit their generated fields even when the Base or the
// built-in template carries legacy values.
func TestDNSModelOmitsEmptyOptionalRoles(t *testing.T) {
	model := domain.DNSProfile{
		Version: 1,
		Sources: []domain.DNSSource{{ID: "s1", Name: "S1", Server: "https://dns.alidns.com/dns-query"}},
		Groups:  []domain.DNSGroup{{ID: "g1", Name: "G1", Sources: []string{"s1"}}},
		Policy:  domain.DNSPolicy{NameserverGroup: "g1"},
	}
	result, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation: fixedGeneration,
		Profile: domain.Profile{
			ID: "p", SourceIDs: []string{"src"}, RoutingID: "r",
			OutputMode: domain.OutputModeInline, DNSConfig: encodeTestDNSModel(t, model),
		},
		Sources:  []domain.SourceSnapshot{modelTestSnapshot("127.0.0.1", nil)},
		Routing:  dnsModelRouting(),
		BaseYAML: "dns:\n  enable: true\n  fallback:\n    - https://doh.legacy.example.test/dns-query\n  default-nameserver:\n    - 192.0.2.53\n",
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	doc := decodeGenerated(t, result.Config)
	dns, _ := doc["dns"].(map[string]any)
	if got := stringValues(t, dns["nameserver"]); !equalList(got, []string{"https://dns.alidns.com/dns-query"}) {
		t.Fatalf("nameserver = %v", got)
	}
	for _, omitted := range []string{"fallback", "default-nameserver", "direct-nameserver", "nameserver-policy"} {
		if _, present := dns[omitted]; present {
			t.Errorf("dns.%s should be omitted for an empty role, got %v", omitted, dns[omitted])
		}
	}
	// Even the built-in template's model-owned defaults are replaced by the
	// model: only the model nameserver remains.
	validator := validate.New(mihomoConfig(t))
	validation, err := validator.Validate(context.Background(), validate.Candidate{
		Config:     result.Config,
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if !validation.OK {
		t.Fatalf("generated config rejected: %+v\n%s", validation.Diags, result.Config)
	}
}

// TestDNSModelInvalidFailsBuild verifies a model conflicting with Base
// rule-providers fails generation with locatable DNS_MODEL_INVALID diagnostics.
func TestDNSModelInvalidFailsBuild(t *testing.T) {
	model := fullModelTestDNSModel(t)
	config := encodeTestDNSModel(t, model)
	// The Base has no rule-providers entry for the rule-set rule.
	_, err := (fusion.Builder{}).Build(context.Background(), fusion.BuildInput{
		Generation: fixedGeneration,
		Profile: domain.Profile{
			ID: "p", SourceIDs: []string{"src"}, RoutingID: "r",
			OutputMode: domain.OutputModeInline, DNSConfig: config,
		},
		Sources:  []domain.SourceSnapshot{modelTestSnapshot("127.0.0.1", nil)},
		Routing:  dnsModelRouting(),
		BaseYAML: "dns:\n  enable: true\n",
	})
	if err == nil {
		t.Fatalf("build with unresolved rule-set succeeded")
	}
	if !errors.Is(err, fusion.ErrOutput) {
		t.Fatalf("build error = %v, want fusion.ErrOutput", err)
	}
	var carrier interface{ DiagnosticsList() domain.Diagnostics }
	if !errors.As(err, &carrier) {
		t.Fatalf("build error %v carries no diagnostics", err)
	}
	diags := carrier.DiagnosticsList()
	found := false
	for _, diag := range diags {
		if diag.Code == domain.CodeDNSModelInvalid &&
			diag.Severity == domain.SeverityError &&
			diag.Location["field"] == "model.policy.rules[4].value" &&
			strings.Contains(diag.Message, "unknown Base rule-provider") {
			found = true
		}
	}
	if !found {
		t.Fatalf("diagnostics = %+v, want DNS_MODEL_INVALID on the rule-set rule", diags)
	}
}
