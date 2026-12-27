package app

import (
	"context"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
)

// sourceWithDNSContent is an inline source that contributes one node domain and
// its dedicated resolver to DNS planning.
const sourceWithDNSContent = `proxies:
  - name: node
    type: socks5
    server: node.source.test
    port: 1080
dns:
  enable: true
  nameserver:
    - https://doh.source-resolver.example.test/dns-query
`

// newRealGenerationEnv wires the real source parser and fusion generator over
// the test store; the validator stays a canned pass so the test stays offline.
func newRealGenerationEnv(t *testing.T) *testEnv {
	t.Helper()
	env := newTestEnv(t)
	env.service.Parser = NewSourceParser()
	env.service.Generator = NewFusionGenerator()
	env.seedSource(t, domain.Source{
		ID:          "vpn1",
		Name:        "VPN1",
		Content:     sourceWithDNSContent,
		Format:      domain.SourceFormatAuto,
		Headers:     map[string]string{},
		HostsPolicy: domain.HostsPolicyMerge,
		Enabled:     true,
		TimeoutMS:   5000,
	})
	env.seedRouting(t, "rt", testRoutingYAML)
	env.seedProfile(t, "router", []string{"vpn1"}, "rt", domain.OutputModeInline)
	return env
}

func decodeConfigMap(t *testing.T, config string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(config), &doc); err != nil {
		t.Fatalf("decode generated config: %v\n%s", err, config)
	}
	return doc
}

func stringList(t *testing.T, raw any) []string {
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

// TestProfileBaseUpdateFlowsIntoGeneratedConfig drives the real pipeline from
// structured Base updates to the generated configuration: regular DNS and GeoIP
// values come from the Base while the proxy-server DNS stays system-generated.
func TestProfileBaseUpdateFlowsIntoGeneratedConfig(t *testing.T) {
	env := newRealGenerationEnv(t)
	ctx := context.Background()
	_, err := env.service.UpdateProfileBase(ctx, "router", ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
			Nameserver:       Nullable[[]string]{Set: true, Value: []string{"https://doh.base-resolver.example.test/dns-query"}},
			Fallback:         Nullable[[]string]{Set: true, Value: []string{"https://doh.fallback.example.test/dns-query"}},
			FakeIPFilter:     Nullable[[]string]{Set: true, Value: []string{"+.lan", "*.local", "+.custom.test"}},
			RespectRules:     Nullable[bool]{Set: true, Value: false},
			NameserverPolicy: Nullable[map[string][]string]{Set: true, Value: map[string][]string{"example.test": {"https://doh.policy.example.test/dns-query"}}},
			FallbackFilter: Nullable[BaseFallbackFilterPatch]{Set: true, Value: BaseFallbackFilterPatch{
				GeoIP:     Nullable[bool]{Set: true, Value: false},
				GeoIPCode: Nullable[string]{Set: true, Value: "US"},
			}},
		}},
		GeoIP: Nullable[BaseGeoIPPatch]{Set: true, Value: BaseGeoIPPatch{
			GeodataMode:       Nullable[bool]{Set: true, Value: true},
			GeodataLoader:     Nullable[string]{Set: true, Value: "standard"},
			GeoAutoUpdate:     Nullable[bool]{Set: true, Value: true},
			GeoUpdateInterval: Nullable[int]{Set: true, Value: 6},
			GeoXURL: Nullable[BaseGeoXURLPatch]{Set: true, Value: BaseGeoXURLPatch{
				GeoIP: Nullable[string]{Set: true, Value: "https://geo.example.test/geoip.dat"},
			}},
		}},
	})
	if err != nil {
		t.Fatalf("UpdateProfileBase: %v", err)
	}

	preview, err := env.service.PreviewProfile(ctx, "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if !preview.OK {
		t.Fatalf("preview failed: %+v", preview.Diagnostics)
	}
	doc := decodeConfigMap(t, preview.Config)
	dns, _ := doc["dns"].(map[string]any)
	if got := stringList(t, dns["nameserver"]); len(got) != 1 || got[0] != "https://doh.base-resolver.example.test/dns-query" {
		t.Fatalf("base nameserver = %v", got)
	}
	if got := stringList(t, dns["fallback"]); len(got) != 1 || got[0] != "https://doh.fallback.example.test/dns-query" {
		t.Fatalf("base fallback = %v", got)
	}
	if got := stringList(t, dns["fake-ip-filter"]); len(got) != 3 || got[2] != "+.custom.test" {
		t.Fatalf("base fake-ip-filter = %v", got)
	}
	policy, _ := dns["nameserver-policy"].(map[string]any)
	if got := stringList(t, policy["example.test"]); len(got) != 1 || got[0] != "https://doh.policy.example.test/dns-query" {
		t.Fatalf("base nameserver-policy = %v", policy)
	}
	filter, _ := dns["fallback-filter"].(map[string]any)
	if filter["geoip"] != false || filter["geoip-code"] != "US" {
		t.Fatalf("base fallback-filter = %v", filter)
	}
	// System-generated DNS comes only from the source resolver.
	wantResolver := []string{"https://doh.source-resolver.example.test/dns-query"}
	if got := stringList(t, dns["proxy-server-nameserver"]); len(got) != 1 || got[0] != wantResolver[0] {
		t.Fatalf("proxy-server-nameserver = %v, want %v", got, wantResolver)
	}
	proxyPolicy, _ := dns["proxy-server-nameserver-policy"].(map[string]any)
	if got := stringList(t, proxyPolicy["node.source.test"]); len(got) != 1 || got[0] != wantResolver[0] {
		t.Fatalf("proxy-server-nameserver-policy = %v", proxyPolicy)
	}
	if len(proxyPolicy) != 1 {
		t.Fatalf("unexpected generated policy entries: %v", proxyPolicy)
	}
	// GeoIP/geodata fields apply at top level.
	if doc["geodata-mode"] != true || doc["geodata-loader"] != "standard" ||
		doc["geo-auto-update"] != true || doc["geo-update-interval"] != 6 {
		t.Fatalf("geo fields in generated config: mode=%v loader=%v auto=%v interval=%v",
			doc["geodata-mode"], doc["geodata-loader"], doc["geo-auto-update"], doc["geo-update-interval"])
	}
	geox, _ := doc["geox-url"].(map[string]any)
	if geox["geoip"] != "https://geo.example.test/geoip.dat" {
		t.Fatalf("geox-url = %v", geox)
	}
}

// TestLegacyBaseManagedDNSIgnoredInPreview verifies an old stored base cannot
// override the generated proxy-server DNS: generation succeeds with warnings,
// the generated policy is intact and the base managed entries are dropped.
func TestLegacyBaseManagedDNSIgnoredInPreview(t *testing.T) {
	env := newRealGenerationEnv(t)
	ctx := context.Background()
	legacy := `mixed-port: 7891
dns:
  enable: true
  nameserver:
    - https://doh.base-resolver.example.test/dns-query
  default-nameserver:
    - 192.0.2.53
  proxy-server-nameserver:
    - 1.1.1.1
  proxy-server-nameserver-policy:
    node.example.test:
      - 6.6.6.6
`
	profile, err := env.store.GetProfile(ctx, "router")
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	profile.BaseYAML = legacy
	if err := env.store.UpdateProfile(ctx, profile); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}

	preview, err := env.service.PreviewProfile(ctx, "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if !preview.OK {
		t.Fatalf("legacy base preview failed: %+v", preview.Diagnostics)
	}
	ignored := 0
	for _, diag := range preview.Diagnostics {
		if diag.Code == "CFG_MANAGED_DNS_IGNORED" && diag.Severity == domain.SeverityWarning {
			ignored++
		}
	}
	if ignored != 2 {
		t.Fatalf("managed DNS warnings = %d, want 2: %+v", ignored, preview.Diagnostics)
	}
	doc := decodeConfigMap(t, preview.Config)
	dns, _ := doc["dns"].(map[string]any)
	if got := stringList(t, dns["proxy-server-nameserver"]); len(got) != 1 ||
		got[0] != "https://doh.source-resolver.example.test/dns-query" {
		t.Fatalf("proxy-server-nameserver = %v, want generated source resolver", got)
	}
	proxyPolicy, _ := dns["proxy-server-nameserver-policy"].(map[string]any)
	if _, stale := proxyPolicy["node.example.test"]; stale {
		t.Fatalf("legacy base policy entry leaked: %v", proxyPolicy)
	}
	if got := stringList(t, proxyPolicy["node.source.test"]); len(got) != 1 ||
		got[0] != "https://doh.source-resolver.example.test/dns-query" {
		t.Fatalf("generated policy = %v", proxyPolicy)
	}
	if got := stringList(t, dns["nameserver"]); len(got) != 1 || got[0] != "https://doh.base-resolver.example.test/dns-query" {
		t.Fatalf("base regular nameserver lost: %v", got)
	}
	if _, leaked := dns["proxy-server-nameserver"].(map[string]any); leaked {
		t.Fatalf("unexpected managed field shape")
	}
}

// TestPreviewDraftManagedDNSRejected verifies Raw draft previews go through the
// same managed-DNS rejection as profile saves.
func TestPreviewDraftManagedDNSRejected(t *testing.T) {
	env := newRealGenerationEnv(t)
	ctx := context.Background()
	_, err := env.service.PreviewProfile(ctx, "router", &ProfileInput{
		Base: ptr("dns:\n  proxy-server-nameserver: [1.1.1.1]\n"),
	})
	failure := assertKind(t, err, KindInvalid)
	if failure.Code != CodeBaseManagedDNS {
		t.Fatalf("code = %q, want %q", failure.Code, CodeBaseManagedDNS)
	}
}

// TestProfileDefaultsGenerateWithoutSourceDNS verifies a profile whose source
// contributes no DNS resolver still generates from the built-in template: no
// proxy-server DNS is invented and the regular base DNS remains valid.
func TestProfileDefaultsGenerateWithoutSourceDNS(t *testing.T) {
	env := newTestEnv(t)
	env.service.Parser = NewSourceParser()
	env.service.Generator = NewFusionGenerator()
	env.seedSource(t, domain.Source{
		ID:          "vpn1",
		Name:        "VPN1",
		Content:     "proxies:\n  - {name: node, type: socks5, server: node.source.test, port: 1080}\n",
		Format:      domain.SourceFormatAuto,
		Headers:     map[string]string{},
		HostsPolicy: domain.HostsPolicyMerge,
		Enabled:     true,
		TimeoutMS:   5000,
	})
	env.seedRouting(t, "rt", testRoutingYAML)
	env.seedProfile(t, "router", []string{"vpn1"}, "rt", domain.OutputModeInline)

	preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if !preview.OK {
		t.Fatalf("preview failed: %+v", preview.Diagnostics)
	}
	if strings.Contains(preview.Config, "proxy-server-nameserver") {
		t.Fatalf("generated config invented proxy-server DNS without source resolvers:\n%s", preview.Config)
	}
	doc := decodeConfigMap(t, preview.Config)
	dns, _ := doc["dns"].(map[string]any)
	if !dns["enable"].(bool) || len(stringList(t, dns["nameserver"])) == 0 {
		t.Fatalf("template DNS missing: %v", dns)
	}
}
