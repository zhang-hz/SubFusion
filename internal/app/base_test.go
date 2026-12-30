package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

// seedBaseProfile stores a profile with the given raw base override, bypassing
// create/update validation so legacy bases can be exercised.
func seedBaseProfile(t *testing.T, env *testEnv, base string) {
	t.Helper()
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", testRoutingYAML)
	profile := domain.Profile{
		ID:              "router",
		Name:            "router",
		SourceIDs:       []string{"vpn1"},
		RoutingID:       "rt",
		BaseYAML:        base,
		OutputMode:      domain.OutputModeInline,
		ProviderOptions: domain.DefaultProviderOptions(),
		Enabled:         true,
	}
	if err := env.store.CreateProfile(context.Background(), profile); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
}

func TestProfileBaseTemplateDefaults(t *testing.T) {
	env := newTestEnv(t)
	seedBaseProfile(t, env, "")

	view, err := env.service.ProfileBase(context.Background(), "router")
	if err != nil {
		t.Fatalf("ProfileBase: %v", err)
	}
	if view.ProfileID != "router" || view.Base != "" {
		t.Fatalf("view header = %+v", view)
	}
	// Effective values start from the built-in template.
	if !view.DNS.Effective.Enable || view.DNS.Effective.EnhancedMode != "fake-ip" ||
		view.DNS.Effective.FakeIPRange != "198.18.0.1/16" {
		t.Fatalf("dns effective = %+v", view.DNS.Effective)
	}
	if len(view.DNS.Defaults.Nameserver) == 0 || len(view.DNS.Effective.Nameserver) == 0 {
		t.Fatalf("dns nameserver defaults missing: %+v", view.DNS)
	}
	if len(view.DNS.Effective.DefaultNameserver) == 0 || len(view.DNS.Effective.FakeIPFilter) == 0 {
		t.Fatalf("dns template defaults missing: %+v", view.DNS.Effective)
	}
	if !view.DNS.Effective.FallbackFilter.GeoIP || view.DNS.Effective.FallbackFilter.GeoIPCode != "CN" {
		t.Fatalf("mihomo fallback-filter default missing: %+v", view.DNS.Effective.FallbackFilter)
	}
	if view.DNS.Overrides.Enable != nil || view.DNS.Overrides.Nameserver != nil {
		t.Fatalf("empty base must not report overrides: %+v", view.DNS.Overrides)
	}
	// GeoIP defaults are the mihomo kernel defaults.
	if view.GeoIP.Effective.GeodataLoader != "memconservative" ||
		view.GeoIP.Effective.GeoUpdateInterval != 24 ||
		view.GeoIP.Effective.GeoAutoUpdate ||
		view.GeoIP.Effective.GeoXURL.GeoIP == "" || view.GeoIP.Effective.GeoXURL.GeoSite == "" ||
		view.GeoIP.Effective.GeoXURL.MMDB == "" || view.GeoIP.Effective.GeoXURL.ASN == "" {
		t.Fatalf("geoip defaults = %+v", view.GeoIP.Effective)
	}
	if view.GeoIP.Overrides.GeodataLoader != nil || view.GeoIP.Overrides.GeoXURL != nil {
		t.Fatalf("empty base must not report geoip overrides: %+v", view.GeoIP.Overrides)
	}
	if len(view.ManagedDNS.Keys) != 2 || len(view.ManagedDNS.Ignored) != 0 {
		t.Fatalf("managed dns = %+v", view.ManagedDNS)
	}
	// The response never exposes managed DNS as editable values.
	payload, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("decode view: %v", err)
	}
	dnsBlock, _ := decoded["dns"].(map[string]any)
	for _, part := range []string{"effective", "overrides", "defaults"} {
		block, _ := dnsBlock[part].(map[string]any)
		if _, present := block["proxy-server-nameserver"]; present {
			t.Fatalf("dns.%s exposes proxy-server-nameserver", part)
		}
		if _, present := block["proxy-server-nameserver-policy"]; present {
			t.Fatalf("dns.%s exposes proxy-server-nameserver-policy", part)
		}
	}
}

func TestProfileBaseViewOverrides(t *testing.T) {
	base := `# keep this comment
mixed-port: 7891
dns:
  enable: false
  nameserver:
    - https://doh.custom.example.test/dns-query
  fallback:
    - https://doh.fallback.example.test/dns-query
  fallback-filter:
    geoip: false
    geoip-code: US
  nameserver-policy:
    "+.example.test":
      - https://doh.policy.example.test/dns-query
  cache-max-size: 2048
alpha:
  keep: true
geodata-loader: standard
geo-auto-update: true
geo-update-interval: 12
geox-url:
  geoip: https://geo.example.test/geoip.dat
  mmdb: https://geo.example.test/geoip.metadb
  custom: https://geo.example.test/custom.dat
`
	env := newTestEnv(t)
	seedBaseProfile(t, env, base)

	view, err := env.service.ProfileBase(context.Background(), "router")
	if err != nil {
		t.Fatalf("ProfileBase: %v", err)
	}
	if view.Base != base {
		t.Fatalf("raw base was not preserved verbatim")
	}
	if view.DNS.Overrides.Enable == nil || *view.DNS.Overrides.Enable {
		t.Fatalf("enable override = %+v", view.DNS.Overrides.Enable)
	}
	if view.DNS.Effective.Enable {
		t.Fatalf("effective enable = true, want false")
	}
	if view.DNS.Overrides.Nameserver == nil || len(*view.DNS.Overrides.Nameserver) != 1 {
		t.Fatalf("nameserver override = %+v", view.DNS.Overrides.Nameserver)
	}
	if view.DNS.Overrides.FallbackFilter == nil || view.DNS.Overrides.FallbackFilter.GeoIP == nil ||
		*view.DNS.Overrides.FallbackFilter.GeoIP || view.DNS.Overrides.FallbackFilter.GeoIPCode == nil ||
		*view.DNS.Overrides.FallbackFilter.GeoIPCode != "US" {
		t.Fatalf("fallback-filter override = %+v", view.DNS.Overrides.FallbackFilter)
	}
	if view.DNS.Effective.FallbackFilter.GeoIP || view.DNS.Effective.FallbackFilter.GeoIPCode != "US" {
		t.Fatalf("effective fallback-filter = %+v", view.DNS.Effective.FallbackFilter)
	}
	if view.DNS.Overrides.NameserverPolicy == nil || len(*view.DNS.Overrides.NameserverPolicy) != 1 {
		t.Fatalf("nameserver-policy override = %+v", view.DNS.Overrides.NameserverPolicy)
	}
	if got := view.DNS.Effective.NameserverPolicy["+.example.test"]; len(got) != 1 {
		t.Fatalf("effective nameserver-policy = %+v", view.DNS.Effective.NameserverPolicy)
	}
	// Values not present in the base keep their template/mihomo defaults.
	if !view.DNS.Effective.UseHosts || view.DNS.Effective.EnhancedMode != "fake-ip" {
		t.Fatalf("template defaults lost: %+v", view.DNS.Effective)
	}
	if view.GeoIP.Overrides.GeodataLoader == nil || *view.GeoIP.Overrides.GeodataLoader != "standard" ||
		view.GeoIP.Overrides.GeoAutoUpdate == nil || !*view.GeoIP.Overrides.GeoAutoUpdate ||
		view.GeoIP.Overrides.GeoUpdateInterval == nil || *view.GeoIP.Overrides.GeoUpdateInterval != 12 {
		t.Fatalf("geoip overrides = %+v", view.GeoIP.Overrides)
	}
	if view.GeoIP.Overrides.GeoXURL == nil || view.GeoIP.Overrides.GeoXURL.GeoIP == nil ||
		*view.GeoIP.Overrides.GeoXURL.GeoIP != "https://geo.example.test/geoip.dat" {
		t.Fatalf("geox-url overrides = %+v", view.GeoIP.Overrides.GeoXURL)
	}
	if view.GeoIP.Effective.GeoXURL.GeoSite != baseGeoIPDefaults().GeoXURL.GeoSite {
		t.Fatalf("unset geox-url lost default: %+v", view.GeoIP.Effective.GeoXURL)
	}
	if view.GeoIP.Effective.GeoXURL.MMDB != "https://geo.example.test/geoip.metadb" {
		t.Fatalf("geox-url effective mmdb = %+v", view.GeoIP.Effective.GeoXURL)
	}
}

func TestUpdateProfileBasePreservesUnknownFieldsAndOrder(t *testing.T) {
	base := `# top-level comment
mixed-port: 7891 # inline comment
alpha-section:
  keep: true
dns:
  # keep the dns comment
  enable: true
  nameserver:
    - https://doh.base.example.test/dns-query
  cache-max-size: 2048
  fallback-filter:
    geoip: true
    geosite:
      - cn
geox-url:
  geoip: https://geo.example.test/geoip.dat
  custom: https://geo.example.test/custom.dat
`
	env := newTestEnv(t)
	seedBaseProfile(t, env, base)
	dnsValue := []string{"https://doh.custom.example.test/dns-query", "https://doh.extra.example.test/dns-query"}
	filterValue := "US"
	geoxGeoIP := "https://geo2.example.test/geoip.dat"
	patch := ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{
			Set: true,
			Value: BaseDNSPatch{
				RespectRules:     Nullable[bool]{Set: true, Value: true},
				Listen:           Nullable[string]{Set: true, Value: "0.0.0.0:7874"},
				Nameserver:       Nullable[[]string]{Set: true, Value: dnsValue},
				FallbackFilter:   Nullable[BaseFallbackFilterPatch]{Set: true, Value: BaseFallbackFilterPatch{GeoIPCode: Nullable[string]{Set: true, Value: filterValue}}},
				NameserverPolicy: Nullable[map[string][]string]{Set: true, Value: map[string][]string{"node.example.test": {"1.1.1.1"}}},
			},
		},
		GeoIP: Nullable[BaseGeoIPPatch]{
			Set: true,
			Value: BaseGeoIPPatch{
				GeoAutoUpdate:     Nullable[bool]{Set: true, Value: true},
				GeoUpdateInterval: Nullable[int]{Set: true, Value: 6},
				GeoXURL:           Nullable[BaseGeoXURLPatch]{Set: true, Value: BaseGeoXURLPatch{GeoIP: Nullable[string]{Set: true, Value: geoxGeoIP}}},
			},
		},
	}

	view, err := env.service.UpdateProfileBase(context.Background(), "router", patch)
	if err != nil {
		t.Fatalf("UpdateProfileBase: %v", err)
	}
	raw := view.Base
	for _, needle := range []string{
		"# top-level comment",
		"# inline comment",
		"# keep the dns comment",
		"mixed-port: 7891",
		"alpha-section:",
		"keep: true",
		"cache-max-size: 2048",
		"geosite:",
		"custom: https://geo.example.test/custom.dat",
		"respect-rules: true",
		"listen: 0.0.0.0:7874",
		"geo-auto-update: true",
		"geo-update-interval: 6",
		"geoip: https://geo2.example.test/geoip.dat",
		"node.example.test:",
	} {
		if !strings.Contains(raw, needle) {
			t.Fatalf("updated base misses %q:\n%s", needle, raw)
		}
	}
	// Existing section/field order is preserved: mixed-port, the unknown alpha
	// section and dns keep their original positions.
	if !(strings.Index(raw, "mixed-port:") < strings.Index(raw, "alpha-section:") &&
		strings.Index(raw, "alpha-section:") < strings.Index(raw, "dns:") &&
		strings.Index(raw, "dns:") < strings.Index(raw, "geox-url:")) {
		t.Fatalf("top-level order changed:\n%s", raw)
	}
	if !strings.Contains(raw, "nameserver:\n") || !strings.Contains(raw, "cache-max-size: 2048") {
		t.Fatalf("dns fields lost:\n%s", raw)
	}
	if the := strings.Index(raw, "cache-max-size"); the < 0 || the < strings.Index(raw, "nameserver:") {
		t.Fatalf("existing unknown DNS field moved before nameserver:\n%s", raw)
	}
	if view.DNS.Overrides.RespectRules == nil || !*view.DNS.Overrides.RespectRules {
		t.Fatalf("dns overrides = %+v", view.DNS.Overrides)
	}
	if view.DNS.Effective.FallbackFilter.GeoIPCode != "US" || !view.DNS.Effective.FallbackFilter.GeoIP {
		t.Fatalf("fallback-filter effective = %+v", view.DNS.Effective.FallbackFilter)
	}
	if view.GeoIP.Overrides.GeoXURL == nil || view.GeoIP.Overrides.GeoXURL.MMDB != nil {
		t.Fatalf("geox-url overrides unexpectedly replaced unset subkey: %+v", view.GeoIP.Overrides.GeoXURL)
	}
	if view.GeoIP.Effective.GeoXURL.GeoIP != geoxGeoIP {
		t.Fatalf("geoip effective = %+v", view.GeoIP.Effective.GeoXURL)
	}

	// Stored profile matches the returned raw base.
	detail, err := env.service.Profile(context.Background(), "router")
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if detail.Base != raw {
		t.Fatalf("stored base differs from PATCH response")
	}
}

func TestUpdateProfileBaseNullDeletesAndPrunes(t *testing.T) {
	base := `dns:
  enable: true
  nameserver:
    - https://doh.base.example.test/dns-query
  fallback-filter:
    geoip: false
    geoip-code: US
    ipcidr:
      - 203.0.113.0/24
  nameserver-policy:
    node.example.test:
      - 1.1.1.1
geox-url:
  geoip: https://geo.example.test/geoip.dat
  mmdb: https://geo.example.test/geoip.metadb
`
	env := newTestEnv(t)
	seedBaseProfile(t, env, base)

	patch := ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{
			Set: true,
			Value: BaseDNSPatch{
				FallbackFilter: Nullable[BaseFallbackFilterPatch]{
					Set: true,
					Value: BaseFallbackFilterPatch{
						GeoIP:     Nullable[bool]{Set: true, Null: true},
						GeoIPCode: Nullable[string]{Set: true, Null: true},
						IPCIDR:    Nullable[[]string]{Set: true, Null: true},
					},
				},
				NameserverPolicy: Nullable[map[string][]string]{Set: true, Null: true},
			},
		},
		GeoIP: Nullable[BaseGeoIPPatch]{
			Set: true,
			Value: BaseGeoIPPatch{
				GeoXURL: Nullable[BaseGeoXURLPatch]{Set: true, Value: BaseGeoXURLPatch{
					MMDB: Nullable[string]{Set: true, Null: true},
				}},
			},
		},
	}
	view, err := env.service.UpdateProfileBase(context.Background(), "router", patch)
	if err != nil {
		t.Fatalf("UpdateProfileBase: %v", err)
	}
	if strings.Contains(view.Base, "fallback-filter") {
		t.Fatalf("emptied fallback-filter was not pruned:\n%s", view.Base)
	}
	if strings.Contains(view.Base, "nameserver-policy") {
		t.Fatalf("nameserver-policy was not deleted:\n%s", view.Base)
	}
	if strings.Contains(view.Base, "mmdb") {
		t.Fatalf("deleted geox-url.mmdb survived:\n%s", view.Base)
	}
	if !strings.Contains(view.Base, "geoip: https://geo.example.test/geoip.dat") {
		t.Fatalf("untouched geox-url.geoip lost:\n%s", view.Base)
	}
	if view.DNS.Effective.FallbackFilter.GeoIP != true || view.DNS.Effective.FallbackFilter.GeoIPCode != "CN" {
		t.Fatalf("deleted fallback-filter reverted to mihomo defaults: %+v", view.DNS.Effective.FallbackFilter)
	}
	if view.DNS.Overrides.FallbackFilter != nil {
		t.Fatalf("fallback-filter override survived: %+v", view.DNS.Overrides.FallbackFilter)
	}
	if len(view.GeoIP.Effective.GeoXURL.MMDB) == 0 || view.GeoIP.Effective.GeoXURL.MMDB != baseGeoIPDefaults().GeoXURL.MMDB {
		t.Fatalf("deleted mmdb did not revert to default: %+v", view.GeoIP.Effective.GeoXURL)
	}

	// Deleting the remaining DNS/GeoIP overrides leaves an empty base.
	patch = ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{
			Set:   true,
			Value: BaseDNSPatch{Enable: Nullable[bool]{Set: true, Null: true}, Nameserver: Nullable[[]string]{Set: true, Null: true}},
		},
		GeoIP: Nullable[BaseGeoIPPatch]{
			Set:   true,
			Value: BaseGeoIPPatch{GeoXURL: Nullable[BaseGeoXURLPatch]{Set: true, Null: true}},
		},
	}
	view, err = env.service.UpdateProfileBase(context.Background(), "router", patch)
	if err != nil {
		t.Fatalf("UpdateProfileBase delete all: %v", err)
	}
	if view.Base != "" {
		t.Fatalf("empty base expected, got %q", view.Base)
	}
	if !view.DNS.Effective.Enable || len(view.DNS.Effective.Nameserver) == 0 {
		t.Fatalf("template defaults not restored: %+v", view.DNS.Effective)
	}
}

func TestUpdateProfileBaseCreatesYAMLFromEmptyBase(t *testing.T) {
	env := newTestEnv(t)
	seedBaseProfile(t, env, "")
	view, err := env.service.UpdateProfileBase(context.Background(), "router", ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
			Nameserver: Nullable[[]string]{Set: true, Value: []string{"https://doh.custom.example.test/dns-query"}},
			Listen:     Nullable[string]{Set: true, Value: "0.0.0.0:7874"},
		}},
		GeoIP: Nullable[BaseGeoIPPatch]{Set: true, Value: BaseGeoIPPatch{
			GeoAutoUpdate: Nullable[bool]{Set: true, Value: true},
			GeoXURL: Nullable[BaseGeoXURLPatch]{Set: true, Value: BaseGeoXURLPatch{
				GeoIP: Nullable[string]{Set: true, Value: "https://geo.example.test/geoip.dat"},
			}},
		}},
	})
	if err != nil {
		t.Fatalf("UpdateProfileBase: %v", err)
	}
	for _, needle := range []string{
		"dns:",
		"listen: 0.0.0.0:7874",
		"https://doh.custom.example.test/dns-query",
		"geo-auto-update: true",
		"geox-url:",
		"https://geo.example.test/geoip.dat",
	} {
		if !strings.Contains(view.Base, needle) {
			t.Fatalf("created base misses %q:\n%s", needle, view.Base)
		}
	}
	if len(view.DNS.Effective.Nameserver) != 1 || view.DNS.Effective.Nameserver[0] != "https://doh.custom.example.test/dns-query" {
		t.Fatalf("effective nameserver = %v", view.DNS.Effective.Nameserver)
	}
	if !view.GeoIP.Effective.GeoAutoUpdate || view.GeoIP.Effective.GeoXURL.GeoIP != "https://geo.example.test/geoip.dat" {
		t.Fatalf("effective geoip = %+v", view.GeoIP.Effective)
	}
	detail, err := env.service.Profile(context.Background(), "router")
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if detail.Base != view.Base {
		t.Fatalf("stored base differs from response")
	}
}

func TestUpdateProfileBaseManagedDNSRejected(t *testing.T) {
	env := newTestEnv(t)
	seedBaseProfile(t, env, "")
	ctx := context.Background()

	for name, patch := range map[string]ProfileBasePatch{
		"nameserver": {
			DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				ProxyServerNameserver: json.RawMessage(`["1.1.1.1"]`),
			}},
		},
		"policy": {
			DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				Enable:                      Nullable[bool]{Set: true, Value: true},
				ProxyServerNameserverPolicy: json.RawMessage(`{"node.example.test":["1.1.1.1"]}`),
			}},
		},
		"null-nameserver": {
			DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				ProxyServerNameserver: json.RawMessage(`null`),
			}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := env.service.UpdateProfileBase(ctx, "router", patch)
			failure := assertKind(t, err, KindInvalid)
			if failure.Code != CodeBaseManagedDNS {
				t.Fatalf("code = %q, want %q", failure.Code, CodeBaseManagedDNS)
			}
			if len(failure.Diagnostics) == 0 || failure.Diagnostics[0].Code != diagBaseManagedDNS {
				t.Fatalf("diagnostics = %+v", failure.Diagnostics)
			}
			if !strings.Contains(failure.Diagnostics[0].Message, "generated from sources") {
				t.Fatalf("diagnostic message = %q", failure.Diagnostics[0].Message)
			}
		})
	}
}

func TestProfileBaseLegacyManagedDNSIsIgnoredAndBlocked(t *testing.T) {
	legacy := `mixed-port: 7891
dns:
  enable: true
  nameserver:
    - https://doh.base.example.test/dns-query
  proxy-server-nameserver:
    - 1.1.1.1
  proxy-server-nameserver-policy:
    node.example.test:
      - 6.6.6.6
`
	env := newTestEnv(t)
	seedBaseProfile(t, env, legacy)
	ctx := context.Background()

	view, err := env.service.ProfileBase(ctx, "router")
	if err != nil {
		t.Fatalf("ProfileBase: %v", err)
	}
	if len(view.ManagedDNS.Ignored) != 2 {
		t.Fatalf("ignored managed DNS = %+v", view.ManagedDNS)
	}
	if view.DNS.Effective.Nameserver[0] != "https://doh.base.example.test/dns-query" {
		t.Fatalf("regular DNS lost: %+v", view.DNS.Effective)
	}
	if view.Base != legacy {
		t.Fatalf("legacy base was rewritten by GET")
	}

	_, err = env.service.UpdateProfileBase(ctx, "router", ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
			RespectRules: Nullable[bool]{Set: true, Value: true},
		}},
	})
	failure := assertKind(t, err, KindInvalid)
	if failure.Code != CodeBaseManagedDNS {
		t.Fatalf("code = %q, want %q", failure.Code, CodeBaseManagedDNS)
	}
	after, err := env.service.Profile(ctx, "router")
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if after.Base != legacy {
		t.Fatalf("legacy base was modified by rejected patch")
	}
}

func TestProfileCreateAndUpdateRejectManagedDNSBase(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", testRoutingYAML)
	managed := "dns:\n  proxy-server-nameserver: [1.1.1.1]\n"

	_, err := env.service.CreateProfile(ctx, ProfileInput{
		Name:      ptr("Router"),
		SourceIDs: ptr([]string{"vpn1"}),
		RoutingID: ptr("rt"),
		Output:    &ProfileOutputInput{Mode: ptr("inline")},
		Base:      ptr(managed),
	})
	failure := assertKind(t, err, KindInvalid)
	if failure.Code != CodeBaseManagedDNS {
		t.Fatalf("create code = %q, want %q", failure.Code, CodeBaseManagedDNS)
	}

	env.seedProfile(t, "router", []string{"vpn1"}, "rt", domain.OutputModeInline)
	_, err = env.service.UpdateProfile(ctx, "router", ProfileInput{Base: ptr(managed)})
	failure = assertKind(t, err, KindInvalid)
	if failure.Code != CodeBaseManagedDNS {
		t.Fatalf("update code = %q, want %q", failure.Code, CodeBaseManagedDNS)
	}
	_, err = env.service.UpdateProfile(ctx, "router", ProfileInput{
		Base: ptr("dns:\n  proxy-server-nameserver-policy:\n    node.example.test: [1.1.1.1]\n"),
	})
	failure = assertKind(t, err, KindInvalid)
	if failure.Code != CodeBaseManagedDNS {
		t.Fatalf("update policy code = %q, want %q", failure.Code, CodeBaseManagedDNS)
	}

	// A YAML merge key that injects a managed field is detected on the decoded
	// mapping as well.
	merged := "managed: &m\n  proxy-server-nameserver: [1.1.1.1]\ndns:\n  <<: *m\n  enable: true\n"
	_, err = env.service.CreateProfile(ctx, ProfileInput{
		ID:        ptr("router2"),
		Name:      ptr("Router2"),
		SourceIDs: ptr([]string{"vpn1"}),
		RoutingID: ptr("rt"),
		Output:    &ProfileOutputInput{Mode: ptr("inline")},
		Base:      ptr(merged),
	})
	failure = assertKind(t, err, KindInvalid)
	if failure.Code != CodeBaseManagedDNS {
		t.Fatalf("merge-key code = %q, want %q", failure.Code, CodeBaseManagedDNS)
	}
}

func TestUpdateProfileBaseValidation(t *testing.T) {
	env := newTestEnv(t)
	seedBaseProfile(t, env, "")
	ctx := context.Background()

	tests := []struct {
		name      string
		patch     ProfileBasePatch
		wantCode  string
		wantField string
	}{
		{
			name:     "dns null",
			patch:    ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Null: true}},
			wantCode: CodeBaseInvalid,
		},
		{
			name:     "geoip null",
			patch:    ProfileBasePatch{GeoIP: Nullable[BaseGeoIPPatch]{Set: true, Null: true}},
			wantCode: CodeBaseInvalid,
		},
		{
			name: "enhanced mode",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				EnhancedMode: Nullable[string]{Set: true, Value: "normal"},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.enhanced-mode",
		},
		{
			name: "fake-ip-range",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				FakeIPRange: Nullable[string]{Set: true, Value: "not-a-prefix"},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.fake-ip-range",
		},
		{
			name: "listen",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				Listen: Nullable[string]{Set: true, Value: "0.0.0.0"},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.listen",
		},
		{
			name: "nameserver server syntax",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				Nameserver: Nullable[[]string]{Set: true, Value: []string{"not a dns server"}},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.nameserver",
		},
		{
			name: "default nameserver not pure ip",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				DefaultNameserver: Nullable[[]string]{Set: true, Value: []string{"dns.google"}},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.default-nameserver",
		},
		{
			name: "fallback filter ipcidr",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				FallbackFilter: Nullable[BaseFallbackFilterPatch]{Set: true, Value: BaseFallbackFilterPatch{
					IPCIDR: Nullable[[]string]{Set: true, Value: []string{"bad-cidr"}},
				}},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.fallback-filter.ipcidr",
		},
		{
			name: "fallback filter empty geoip code",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				FallbackFilter: Nullable[BaseFallbackFilterPatch]{Set: true, Value: BaseFallbackFilterPatch{
					GeoIPCode: Nullable[string]{Set: true, Value: "  "},
				}},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.fallback-filter.geoip-code",
		},
		{
			name: "nameserver policy empty key",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				NameserverPolicy: Nullable[map[string][]string]{Set: true, Value: map[string][]string{"": {"1.1.1.1"}}},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.nameserver-policy",
		},
		{
			name: "nameserver policy empty servers",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				NameserverPolicy: Nullable[map[string][]string]{Set: true, Value: map[string][]string{"node.example.test": {}}},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.nameserver-policy",
		},
		{
			name: "nameserver policy duplicate normalized key",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				NameserverPolicy: Nullable[map[string][]string]{Set: true, Value: map[string][]string{
					"node.example.test":  {"1.1.1.1"},
					"NODE.example.test.": {"2.2.2.2"},
				}},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.nameserver-policy",
		},
		{
			name: "nameserver policy invalid server",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				NameserverPolicy: Nullable[map[string][]string]{Set: true, Value: map[string][]string{
					"node.example.test": {"bogus"},
				}},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.nameserver-policy",
		},
		{
			name: "enable without nameserver",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				Nameserver: Nullable[[]string]{Set: true, Value: []string{}},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.nameserver",
		},
		{
			name: "empty default nameserver",
			patch: ProfileBasePatch{DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
				DefaultNameserver: Nullable[[]string]{Set: true, Value: []string{}},
			}}},
			wantCode: CodeBaseInvalid, wantField: "dns.default-nameserver",
		},
		{
			name: "geodata loader",
			patch: ProfileBasePatch{GeoIP: Nullable[BaseGeoIPPatch]{Set: true, Value: BaseGeoIPPatch{
				GeodataLoader: Nullable[string]{Set: true, Value: "bogus"},
			}}},
			wantCode: CodeBaseInvalid, wantField: "geodata-loader",
		},
		{
			name: "geo update interval",
			patch: ProfileBasePatch{GeoIP: Nullable[BaseGeoIPPatch]{Set: true, Value: BaseGeoIPPatch{
				GeoUpdateInterval: Nullable[int]{Set: true, Value: 0},
			}}},
			wantCode: CodeBaseInvalid, wantField: "geo-update-interval",
		},
		{
			name: "geox url invalid scheme",
			patch: ProfileBasePatch{GeoIP: Nullable[BaseGeoIPPatch]{Set: true, Value: BaseGeoIPPatch{
				GeoXURL: Nullable[BaseGeoXURLPatch]{Set: true, Value: BaseGeoXURLPatch{
					GeoIP: Nullable[string]{Set: true, Value: "ftp://geo.example.test/geoip.dat"},
				}},
			}}},
			wantCode: CodeBaseInvalid, wantField: "geox-url.geoip",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := env.service.UpdateProfileBase(ctx, "router", test.patch)
			failure := assertKind(t, err, KindInvalid)
			if failure.Code != test.wantCode {
				t.Fatalf("code = %q, want %q", failure.Code, test.wantCode)
			}
			if test.wantField == "" {
				return
			}
			found := false
			for _, diag := range failure.Diagnostics {
				if field, _ := diag.Location["field"].(string); field == test.wantField {
					found = true
				}
			}
			if !found {
				t.Fatalf("diagnostics %+v miss field %q", failure.Diagnostics, test.wantField)
			}
		})
	}
	detail, err := env.service.Profile(ctx, "router")
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if detail.Base != "" {
		t.Fatalf("rejected patches modified the base: %q", detail.Base)
	}
}

// TestUpdateProfileBaseAllowsEmptyGeoIPCodeWhenGeoIPDisabled verifies the
// conditional GeoIP rule on the structured Base endpoint: disabling geoip
// allows an empty geoip-code, while the effective view preserves both values.
func TestUpdateProfileBaseAllowsEmptyGeoIPCodeWhenGeoIPDisabled(t *testing.T) {
	env := newTestEnv(t)
	seedBaseProfile(t, env, "")
	ctx := context.Background()
	view, err := env.service.UpdateProfileBase(ctx, "router", ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
			FallbackFilter: Nullable[BaseFallbackFilterPatch]{Set: true, Value: BaseFallbackFilterPatch{
				GeoIP:     Nullable[bool]{Set: true, Value: false},
				GeoIPCode: Nullable[string]{Set: true, Value: "  "},
			}},
		}},
	})
	if err != nil {
		t.Fatalf("UpdateProfileBase: %v", err)
	}
	if view.DNS.Effective.FallbackFilter.GeoIP || view.DNS.Effective.FallbackFilter.GeoIPCode != "" {
		t.Fatalf("effective fallback-filter = %+v", view.DNS.Effective.FallbackFilter)
	}
	override := view.DNS.Overrides.FallbackFilter
	if override == nil || override.GeoIP == nil || *override.GeoIP ||
		override.GeoIPCode == nil || *override.GeoIPCode != "" {
		t.Fatalf("fallback-filter override = %+v", override)
	}
	doc, err := parseBaseDocument(view.Base)
	if err != nil {
		t.Fatalf("parse updated base: %v", err)
	}
	dns, _ := doc.mapping["dns"].(map[string]any)
	filter, _ := dns["fallback-filter"].(map[string]any)
	if filter["geoip"] != false || filter["geoip-code"] != "" {
		t.Fatalf("stored fallback-filter = %#v", filter)
	}
	// Reading the base back through GET keeps accepting the empty code.
	reloaded, err := env.service.ProfileBase(ctx, "router")
	if err != nil {
		t.Fatalf("ProfileBase: %v", err)
	}
	if reloaded.DNS.Effective.FallbackFilter.GeoIP || reloaded.DNS.Effective.FallbackFilter.GeoIPCode != "" {
		t.Fatalf("reloaded fallback-filter = %+v", reloaded.DNS.Effective.FallbackFilter)
	}
}

func TestUpdateProfileBaseAcceptsMemcLoaderAlias(t *testing.T) {
	env := newTestEnv(t)
	seedBaseProfile(t, env, "")
	view, err := env.service.UpdateProfileBase(context.Background(), "router", ProfileBasePatch{
		GeoIP: Nullable[BaseGeoIPPatch]{Set: true, Value: BaseGeoIPPatch{
			GeodataLoader: Nullable[string]{Set: true, Value: "memc"},
		}},
	})
	if err != nil {
		t.Fatalf("UpdateProfileBase: %v", err)
	}
	if view.GeoIP.Effective.GeodataLoader != "memc" || view.GeoIP.Overrides.GeodataLoader == nil {
		t.Fatalf("geodata-loader = %+v / %+v", view.GeoIP.Effective, view.GeoIP.Overrides)
	}
}

func TestUpdateProfileBaseAliasAndMergeFallback(t *testing.T) {
	base := `x-net: &net
  geoip: false
dns:
  enable: true
  fallback-filter:
    <<: *net
    geoip-code: US
geox-url:
  geoip: https://geo.example.test/geoip.dat
`
	env := newTestEnv(t)
	seedBaseProfile(t, env, base)
	patch := ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
			FallbackFilter: Nullable[BaseFallbackFilterPatch]{Set: true, Value: BaseFallbackFilterPatch{
				IPCIDR: Nullable[[]string]{Set: true, Value: []string{"203.0.113.0/24"}},
			}},
		}},
		GeoIP: Nullable[BaseGeoIPPatch]{Set: true, Value: BaseGeoIPPatch{
			GeoAutoUpdate: Nullable[bool]{Set: true, Value: true},
		}},
	}
	view, err := env.service.UpdateProfileBase(context.Background(), "router", patch)
	if err != nil {
		t.Fatalf("UpdateProfileBase: %v", err)
	}
	for _, needle := range []string{"x-net:", "geoip-code: US", "203.0.113.0/24", "geo-auto-update: true", "geoip: https://geo.example.test/geoip.dat"} {
		if !strings.Contains(view.Base, needle) {
			t.Fatalf("updated alias base misses %q:\n%s", needle, view.Base)
		}
	}
	if view.DNS.Effective.FallbackFilter.GeoIP || view.DNS.Effective.FallbackFilter.GeoIPCode != "US" ||
		len(view.DNS.Effective.FallbackFilter.IPCIDR) != 1 {
		t.Fatalf("merged fallback-filter = %+v", view.DNS.Effective.FallbackFilter)
	}
	if !view.GeoIP.Effective.GeoAutoUpdate {
		t.Fatalf("geo-auto-update not applied: %+v", view.GeoIP.Effective)
	}
}
