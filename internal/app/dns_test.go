package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
)

// dnsTestModel returns one complete model covering all roles and rule kinds.
// The rule-set rule expects a Base rule-provider named my-set.
func dnsTestModel() domain.DNSProfile {
	return domain.DNSProfile{
		Version: domain.DNSModelVersion,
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

func encodeDNSModelForTest(t *testing.T, model domain.DNSProfile) json.RawMessage {
	t.Helper()
	encoded, err := domain.EncodeDNSProfile(model)
	if err != nil {
		t.Fatalf("EncodeDNSProfile: %v", err)
	}
	return json.RawMessage(encoded)
}

func jsonRaw(t *testing.T, value any) json.RawMessage {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return encoded
}

// storedProfileDNS returns the persisted base and DNS model JSON of a profile.
func storedProfileDNS(t *testing.T, env *testEnv, id string) (string, string) {
	t.Helper()
	profile, err := env.store.GetProfile(context.Background(), id)
	if err != nil {
		t.Fatalf("GetProfile(%s): %v", id, err)
	}
	return profile.BaseYAML, profile.DNSConfig
}

// mustUpdateProfileDNS saves a model and optional advanced JSON through the
// service and returns the resulting view.
func mustUpdateProfileDNS(t *testing.T, env *testEnv, model domain.DNSProfile, advanced string) DNSView {
	t.Helper()
	update := ProfileDNSUpdate{Model: encodeDNSModelForTest(t, model)}
	if advanced != "" {
		update.Advanced = json.RawMessage(advanced)
	}
	view, err := env.service.UpdateProfileDNS(context.Background(), "router", update)
	if err != nil {
		t.Fatalf("UpdateProfileDNS: %v", err)
	}
	return view
}

func TestProfileDNSLegacyDerivesFromTemplateDefaults(t *testing.T) {
	env := newTestEnv(t)
	seedBaseProfile(t, env, "")
	ctx := context.Background()

	first, err := env.service.ProfileDNS(ctx, "router")
	if err != nil {
		t.Fatalf("ProfileDNS: %v", err)
	}
	if first.ProfileID != "router" || first.Source != "legacy" || !first.Derived {
		t.Fatalf("view header = %+v", first)
	}
	model := first.Model
	if model.Version != 1 || len(model.Policy.Rules) != 0 {
		t.Fatalf("derived model = %+v", model)
	}
	// Template nameserver/default-nameserver become the nameserver and
	// default-nameserver role groups, in order with stable source IDs.
	if len(model.Sources) != 4 {
		t.Fatalf("derived sources = %+v, want 4", model.Sources)
	}
	for index, source := range model.Sources {
		if source.ID != "s"+string(rune('1'+index)) || source.Name == "" {
			t.Fatalf("source[%d] = %+v", index, source)
		}
	}
	if model.Sources[0].Server != "https://dns.alidns.com/dns-query" ||
		model.Sources[1].Server != "https://doh.pub/dns-query" ||
		model.Sources[2].Server != "223.5.5.5" ||
		model.Sources[3].Server != "119.29.29.29" {
		t.Fatalf("source order = %+v", model.Sources)
	}
	if len(model.Groups) != 2 {
		t.Fatalf("groups = %+v", model.Groups)
	}
	if model.Groups[0].ID != "nameserver" || !reflect.DeepEqual(model.Groups[0].Sources, []string{"s1", "s2"}) {
		t.Fatalf("nameserver group = %+v", model.Groups[0])
	}
	if model.Groups[1].ID != "default-nameserver" || !reflect.DeepEqual(model.Groups[1].Sources, []string{"s3", "s4"}) {
		t.Fatalf("default-nameserver group = %+v", model.Groups[1])
	}
	if model.Policy.NameserverGroup != "nameserver" ||
		model.Policy.DefaultNameserverGroup != "default-nameserver" ||
		model.Policy.FallbackGroup != "" || model.Policy.DirectNameserverGroup != "" {
		t.Fatalf("derived policy = %+v", model.Policy)
	}

	// Advanced effective values: template + mihomo defaults.
	if first.Advanced["enable"] != true || first.Advanced["prefer-h3"] != false ||
		first.Advanced["ipv6"] != false || first.Advanced["ipv6-timeout"] != 100 ||
		first.Advanced["use-hosts"] != true || first.Advanced["use-system-hosts"] != true ||
		first.Advanced["enhanced-mode"] != "fake-ip" || first.Advanced["fake-ip-range"] != "198.18.0.1/16" ||
		first.Advanced["fake-ip-filter-mode"] != "blacklist" || first.Advanced["fake-ip-ttl"] != 1 ||
		first.Advanced["cache-max-size"] != 4096 || first.Advanced["direct-nameserver-follow-policy"] != false {
		t.Fatalf("advanced defaults = %+v", first.Advanced)
	}
	if got, ok := first.Advanced["fake-ip-filter"].([]string); !ok || len(got) != 2 || got[0] != "+.lan" {
		t.Fatalf("advanced fake-ip-filter = %#v", first.Advanced["fake-ip-filter"])
	}
	filter, ok := first.Advanced["fallback-filter"].(map[string]any)
	if !ok || filter["geoip"] != true || filter["geoip-code"] != "CN" {
		t.Fatalf("advanced fallback-filter = %#v", first.Advanced["fallback-filter"])
	}
	if got, ok := filter["geosite"].([]string); !ok || len(got) != 0 {
		t.Fatalf("advanced fallback-filter geosite = %#v", filter["geosite"])
	}

	// A legacy read never writes a model.
	if _, dnsConfig := storedProfileDNS(t, env, "router"); dnsConfig != "" {
		t.Fatalf("GET wrote a DNS model: %q", dnsConfig)
	}
	// Derivation is conveyed by source=legacy/derived=true; the derived model
	// from template defaults has no real warning to report.
	if len(first.Warnings) != 0 {
		t.Fatalf("warnings = %+v", first.Warnings)
	}
	if len(first.Managed.Keys) != 2 || len(first.Managed.Ignored) != 0 {
		t.Fatalf("managed = %+v", first.Managed)
	}

	// Repeated reads are stable.
	second, err := env.service.ProfileDNS(ctx, "router")
	if err != nil {
		t.Fatalf("ProfileDNS second: %v", err)
	}
	if !reflect.DeepEqual(first.Model, second.Model) || !reflect.DeepEqual(first.Advanced, second.Advanced) {
		t.Fatalf("legacy derivation is not stable:\nfirst:  %+v\nsecond: %+v", first, second)
	}
}

func TestProfileDNSLegacyDerivesFromBaseFields(t *testing.T) {
	env := newTestEnv(t)
	base := `dns:
  enable: true
  nameserver:
    - https://doh.one.test/dns-query
    - https://doh.two.test/dns-query
  fallback:
    - https://doh.fallback.test/dns-query
  default-nameserver:
    - 223.5.5.5
  direct-nameserver:
    - https://doh.direct.test/dns-query
  nameserver-policy:
    "+.plus.test":
      - https://doh.one.test/dns-query
    ".dot.test":
      - https://doh.fallback.test/dns-query
    "*.wild.test":
      - 1.1.1.1
    "geosite:cn":
      - https://doh.one.test/dns-query
    "rule-set:my-set":
      - https://doh.two.test/dns-query
  fallback-filter:
    geoip: false
    geosite:
      - gfw
  future-dns-field: keep-me
`
	seedBaseProfile(t, env, base)
	view, err := env.service.ProfileDNS(context.Background(), "router")
	if err != nil {
		t.Fatalf("ProfileDNS: %v", err)
	}
	model := view.Model
	// Sources deduplicate by server string in first-appearance order:
	// nameserver (one, two), fallback (fallback), default (223.5.5.5),
	// direct (direct); policy servers reuse existing sources.
	wantServers := []string{
		"https://doh.one.test/dns-query",
		"https://doh.two.test/dns-query",
		"https://doh.fallback.test/dns-query",
		"223.5.5.5",
		"https://doh.direct.test/dns-query",
	}
	if len(model.Sources) != len(wantServers) {
		t.Fatalf("sources = %+v, want %d", model.Sources, len(wantServers))
	}
	for index, want := range wantServers {
		if model.Sources[index].Server != want {
			t.Fatalf("source[%d] = %+v, want server %q", index, model.Sources[index], want)
		}
	}
	// Role groups are created for every non-empty list, in fixed order.
	wantGroups := []struct {
		id      string
		sources []string
	}{
		{"nameserver", []string{"s1", "s2"}},
		{"fallback", []string{"s3"}},
		{"default-nameserver", []string{"s4"}},
		{"direct-nameserver", []string{"s5"}},
		{"policy-1", []string{"s1"}},
		{"policy-2", []string{"s3"}},
		{"policy-3", []string{"s1"}},
		{"policy-4", []string{"s2"}},
	}
	if len(model.Groups) != len(wantGroups) {
		t.Fatalf("groups = %+v, want %d", model.Groups, len(wantGroups))
	}
	for index, want := range wantGroups {
		if model.Groups[index].ID != want.id || !reflect.DeepEqual(model.Groups[index].Sources, want.sources) {
			t.Fatalf("group[%d] = %+v, want %+v", index, model.Groups[index], want)
		}
	}
	if model.Policy.NameserverGroup != "nameserver" ||
		model.Policy.FallbackGroup != "fallback" ||
		model.Policy.DefaultNameserverGroup != "default-nameserver" ||
		model.Policy.DirectNameserverGroup != "direct-nameserver" {
		t.Fatalf("policy roles = %+v", model.Policy)
	}
	// Rules follow sorted legacy keys; the wildcard key cannot be represented
	// and is skipped with a warning.
	wantRules := []domain.DNSRule{
		{Kind: domain.DNSRuleKindSuffixPlus, Value: "plus.test", Group: "policy-1"},
		{Kind: domain.DNSRuleKindSuffixDot, Value: "dot.test", Group: "policy-2"},
		{Kind: domain.DNSRuleKindGeosite, Value: "cn", Group: "policy-3"},
		{Kind: domain.DNSRuleKindRuleSet, Value: "my-set", Group: "policy-4"},
	}
	if !reflect.DeepEqual(model.Policy.Rules, wantRules) {
		t.Fatalf("rules = %+v, want %+v", model.Policy.Rules, wantRules)
	}
	// The skipped wildcard key is not a valid model rule key, so the derived
	// model itself must still validate.
	if diags := model.Validate(); diags.HasErrors() {
		t.Fatalf("derived model is invalid: %+v", diags)
	}

	// Advanced Base fields are effective in the view; template enable etc.
	// are overridden by the Base; unknown fields are preserved.
	if view.Advanced["enable"] != true || view.Advanced["future-dns-field"] != "keep-me" {
		t.Fatalf("advanced = %+v", view.Advanced)
	}
	filter, _ := view.Advanced["fallback-filter"].(map[string]any)
	if filter["geoip"] != false {
		t.Fatalf("fallback-filter = %+v", filter)
	}
	if got, _ := filter["geosite"].([]string); len(got) != 1 || got[0] != "gfw" {
		t.Fatalf("fallback-filter geosite = %#v", filter["geosite"])
	}

	// Warnings explain the skipped key and the missing rule-provider; the
	// derivation itself is conveyed by source=legacy/derived=true.
	codes := map[domain.DiagnosticCode]int{}
	for _, warning := range view.Warnings {
		if warning.Severity != domain.SeverityWarning {
			t.Fatalf("non-warning warning entry: %+v", warning)
		}
		codes[warning.Code]++
	}
	if codes["DNS_MODEL_DERIVED"] != 0 {
		t.Fatalf("legacy derivation warning must not be emitted: %+v", view.Warnings)
	}
	if codes["DNS_MODEL_POLICY_KEY_SKIPPED"] != 1 || codes["DNS_MODEL_RULE_SET_MISSING"] != 1 {
		t.Fatalf("derivation warnings = %+v", view.Warnings)
	}
	if skipped := findWarning(t, view.Warnings, "DNS_MODEL_POLICY_KEY_SKIPPED"); !strings.Contains(skipped.Message, "*.wild.test") {
		t.Fatalf("skipped key warning = %+v", skipped)
	}
}

// findWarning returns the first warning with the given code.
func findWarning(t *testing.T, warnings domain.Diagnostics, code domain.DiagnosticCode) domain.Diagnostic {
	t.Helper()
	for _, warning := range warnings {
		if warning.Code == code {
			return warning
		}
	}
	t.Fatalf("warning %s not found in %+v", code, warnings)
	return domain.Diagnostic{}
}

func TestUpdateProfileDNSSavesModelAndAdvanced(t *testing.T) {
	env := newTestEnv(t)
	base := `# keep base comment
mixed-port: 7891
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
  # keep dns comment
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
  cache-max-size: 2048
  future-dns-field: keep-me
  fake-ip-filter:
    - "+.custom.test"
  fallback-filter:
    geosite:
      - gfw
`
	seedBaseProfile(t, env, base)
	ctx := context.Background()
	// Seed a published current config to verify model saving does not touch it.
	if err := env.store.ReplaceCurrentConfig(ctx, domain.CurrentConfig{
		ProfileID:  "router",
		Generation: "old-generation",
		ConfigYAML: []byte("mixed-port: 7890\n"),
		Status:     domain.ConfigStatusPublished,
	}, nil); err != nil {
		t.Fatalf("ReplaceCurrentConfig: %v", err)
	}

	model := dnsTestModel()
	advanced := `{
		"cache-max-size": 4096,
		"cache-algorithm": "arc",
		"fallback-filter": {"geosite": ["cn"], "geoip": false, "geoip-code": "US"},
		"fake-ip-filter": null,
		"future-field": {"enabled": true}
	}`
	view := mustUpdateProfileDNS(t, env, model, advanced)

	if view.Source != "model" || view.Derived {
		t.Fatalf("view source = %+v", view)
	}
	if !reflect.DeepEqual(view.Model, domain.NormalizeDNSProfile(model)) {
		t.Fatalf("stored model = %+v, want %+v", view.Model, model)
	}
	if len(view.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %+v", view.Warnings)
	}

	// Raw Base: model-owned keys removed, comments/other sections/unknown DNS
	// fields preserved, advanced edits applied.
	rawBase, storedModel := storedProfileDNS(t, env, "router")
	for _, needle := range []string{
		"# keep base comment",
		"# keep dns comment",
		"alpha-section:",
		"keep: true",
		"rule-providers:",
		"my-set:",
		"future-dns-field: keep-me",
		"fallback-filter:",
		"geosite:",
		"cache-max-size: 4096",
		"cache-algorithm: arc",
		"future-field:",
	} {
		if !strings.Contains(rawBase, needle) {
			t.Fatalf("saved base misses %q:\n%s", needle, rawBase)
		}
	}
	if strings.Contains(rawBase, "fake-ip-filter") {
		t.Fatalf("null advanced field was not deleted from Base:\n%s", rawBase)
	}
	doc, err := parseBaseDocument(rawBase)
	if err != nil {
		t.Fatalf("parse saved base: %v", err)
	}
	dns, _ := doc.mapping["dns"].(map[string]any)
	for _, owned := range domain.DNSModelOwnedKeys {
		if _, present := dns[owned]; present {
			t.Fatalf("model-owned dns.%s survived in Base:\n%s", owned, rawBase)
		}
	}
	filter, _ := dns["fallback-filter"].(map[string]any)
	if filter["geoip"] != false || filter["geoip-code"] != "US" {
		t.Fatalf("fallback-filter = %+v", filter)
	}
	if rawBase == base {
		t.Fatalf("base was not updated")
	}
	if storedModel == "" {
		t.Fatalf("DNS model was not stored")
	}

	// Effective advanced view reflects edits, template defaults for deleted
	// fields, preserved unknown Base fields and the newly written unknown field.
	if view.Advanced["cache-max-size"] != 4096 || view.Advanced["cache-algorithm"] != "arc" {
		t.Fatalf("advanced edits = %+v", view.Advanced)
	}
	if got, _ := view.Advanced["fake-ip-filter"].([]string); len(got) != 2 || got[0] != "+.lan" || got[1] != "*.local" {
		t.Fatalf("deleted fake-ip-filter did not fall back to template default: %#v", view.Advanced["fake-ip-filter"])
	}
	if view.Advanced["future-dns-field"] != "keep-me" {
		t.Fatalf("preserved unknown Base DNS field missing: %#v", view.Advanced["future-dns-field"])
	}
	if future, _ := view.Advanced["future-field"].(map[string]any); future["enabled"] != true {
		t.Fatalf("new unknown advanced field missing: %#v", view.Advanced["future-field"])
	}
	viewFilter, _ := view.Advanced["fallback-filter"].(map[string]any)
	if viewFilter["geoip"] != false || viewFilter["geoip-code"] != "US" {
		t.Fatalf("advanced fallback-filter = %#v", viewFilter)
	}
	if got, _ := viewFilter["geosite"].([]string); len(got) != 1 || got[0] != "cn" {
		t.Fatalf("advanced fallback-filter geosite = %#v", viewFilter["geosite"])
	}

	// GET returns the saved model without writing.
	got, err := env.service.ProfileDNS(ctx, "router")
	if err != nil {
		t.Fatalf("ProfileDNS: %v", err)
	}
	if got.Source != "model" || !reflect.DeepEqual(got.Model, view.Model) || !reflect.DeepEqual(got.Advanced, view.Advanced) {
		t.Fatalf("GET after save mismatch:\ngot:  %+v\nwant: %+v", got, view)
	}
	if !reflect.DeepEqual(got.Warnings, domain.Diagnostics{}) || len(got.Warnings) != 0 {
		t.Fatalf("GET warnings = %+v", got.Warnings)
	}

	// The published current config is untouched by a model save.
	current, err := env.store.GetCurrentConfig(ctx, "router")
	if err != nil {
		t.Fatalf("GetCurrentConfig: %v", err)
	}
	if current.Generation != "old-generation" || string(current.ConfigYAML) != "mixed-port: 7890\n" {
		t.Fatalf("model save changed current config: %+v", current)
	}
}

func TestUpdateProfileDNSAdvancedOmittedKeepsBase(t *testing.T) {
	env := newTestEnv(t)
	base := `rule-providers:
  my-set:
    type: http
    behavior: domain
    format: yaml
    url: https://example.test/my-set.yaml
    path: ./my-set.yaml
dns:
  enable: true
  cache-max-size: 1024
  fallback-filter:
    geoip: false
`
	seedBaseProfile(t, env, base)
	model := dnsTestModel()
	view := mustUpdateProfileDNS(t, env, model, "")
	rawBase, _ := storedProfileDNS(t, env, "router")
	if !strings.Contains(rawBase, "cache-max-size: 1024") || !strings.Contains(rawBase, "geoip: false") {
		t.Fatalf("omitted advanced request modified existing advanced fields:\n%s", rawBase)
	}
	if view.Advanced["cache-max-size"] != 1024 {
		t.Fatalf("advanced view = %+v", view.Advanced)
	}
}

func TestUpdateProfileDNSValidationErrors(t *testing.T) {
	env := newTestEnv(t)
	base := `# unchanged
dns:
  enable: true
  cache-max-size: 1024
`
	seedBaseProfile(t, env, base)
	ctx := context.Background()

	validModel := encodeDNSModelForTest(t, dnsTestModel())

	cases := []struct {
		name       string
		model      json.RawMessage
		advanced   string
		wantCode   string
		wantField  string
		wantDetail string
	}{
		{
			name:       "missing model",
			model:      nil,
			wantCode:   CodeDNSModelInvalid,
			wantField:  "model",
			wantDetail: "DNS model cannot be decoded",
		},
		{
			name:       "unknown model field",
			model:      json.RawMessage(`{"version":1,"bogus":true}`),
			wantCode:   CodeDNSModelInvalid,
			wantField:  "model",
			wantDetail: "DNS model cannot be decoded",
		},
		{
			name: "missing nameserver group",
			model: jsonRaw(t, func() domain.DNSProfile {
				model := dnsTestModel()
				model.Policy.NameserverGroup = ""
				return model
			}()),
			wantCode:   CodeDNSModelInvalid,
			wantField:  "model.policy.nameserver_group",
			wantDetail: "required",
		},
		{
			name: "geoip rule kind",
			model: jsonRaw(t, func() domain.DNSProfile {
				model := dnsTestModel()
				model.Policy.Rules[0] = domain.DNSRule{Kind: "geoip", Value: "cn", Group: "default"}
				return model
			}()),
			wantCode:   CodeDNSModelInvalid,
			wantField:  "model.policy.rules[0].kind",
			wantDetail: "geoip is not a valid nameserver-policy rule kind",
		},
		{
			name: "unknown rule-set provider",
			model: jsonRaw(t, func() domain.DNSProfile {
				model := dnsTestModel()
				model.Policy.Rules = []domain.DNSRule{{Kind: domain.DNSRuleKindRuleSet, Value: "missing-set", Group: "default"}}
				return model
			}()),
			wantCode:   CodeDNSModelInvalid,
			wantField:  "model.policy.rules[0].value",
			wantDetail: "unknown Base rule-provider",
		},
		{
			name:       "invalid source server",
			model:      jsonRaw(t, func() domain.DNSProfile { m := dnsTestModel(); m.Sources[0].Server = "not a server"; return m }()),
			wantCode:   CodeDNSModelInvalid,
			wantField:  "model.sources[0].server",
			wantDetail: "not a valid DNS server",
		},
		{
			name:       "invalid advanced boolean",
			model:      validModel,
			advanced:   `{"enable":"yes"}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.enable",
			wantDetail: "must be a boolean",
		},
		{
			name:       "invalid advanced fake-ip-range",
			model:      validModel,
			advanced:   `{"fake-ip-range":"not-a-cidr"}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.fake-ip-range",
			wantDetail: "IPv4 CIDR",
		},
		{
			name:       "invalid advanced fallback-filter geosite",
			model:      validModel,
			advanced:   `{"fallback-filter":{"geosite":["bad code"]}}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.fallback-filter.geosite",
			wantDetail: "not a valid geosite code",
		},
		{
			name:       "empty advanced geoip-code with geoip enabled",
			model:      validModel,
			advanced:   `{"fallback-filter":{"geoip":true,"geoip-code":"  "}}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.fallback-filter.geoip-code",
			wantDetail: "non-empty",
		},
		{
			name:       "empty advanced geoip-code with default geoip",
			model:      validModel,
			advanced:   `{"fallback-filter":{"geoip-code":""}}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.fallback-filter.geoip-code",
			wantDetail: "non-empty",
		},
		{
			name:       "invalid advanced fake-ip-range6",
			model:      validModel,
			advanced:   `{"fake-ip-range6":"198.18.0.1/16"}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.fake-ip-range6",
			wantDetail: "IPv6 CIDR",
		},
		{
			name:       "invalid advanced cache-algorithm",
			model:      validModel,
			advanced:   `{"cache-algorithm":"fifo"}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.cache-algorithm",
			wantDetail: "must be lru or arc",
		},
		{
			name:       "invalid advanced fake-ip-filter-mode",
			model:      validModel,
			advanced:   `{"fake-ip-filter-mode":"bogus"}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.fake-ip-filter-mode",
			wantDetail: "must be blacklist, whitelist or rule",
		},
		{
			name:       "negative advanced integer",
			model:      validModel,
			advanced:   `{"listen-routing-mark":-1}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.listen-routing-mark",
			wantDetail: "non-negative",
		},
		{
			name:       "non-integer advanced value",
			model:      validModel,
			advanced:   `{"ipv6-timeout":"fast"}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.ipv6-timeout",
			wantDetail: "must be an integer",
		},
		{
			name:       "unknown advanced fallback-filter key",
			model:      validModel,
			advanced:   `{"fallback-filter":{"unknown":true}}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.fallback-filter.unknown",
			wantDetail: "not a supported fallback-filter field",
		},
		{
			name:       "model-owned field in advanced",
			model:      validModel,
			advanced:   `{"nameserver":["1.1.1.1"]}`,
			wantCode:   CodeBaseInvalid,
			wantField:  "advanced.nameserver",
			wantDetail: "model-owned DNS field",
			// detail code is BASE_DNS_MODEL_MANAGED
		},
		{
			name:       "proxy-server in advanced",
			model:      validModel,
			advanced:   `{"proxy-server-nameserver":["1.1.1.1"]}`,
			wantCode:   CodeBaseManagedDNS,
			wantField:  "advanced.proxy-server-nameserver",
			wantDetail: "generated from sources",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			update := ProfileDNSUpdate{Model: tc.model}
			if tc.advanced != "" {
				update.Advanced = json.RawMessage(tc.advanced)
			}
			_, err := env.service.UpdateProfileDNS(ctx, "router", update)
			failure := assertKind(t, err, KindInvalid)
			if failure.Code != tc.wantCode {
				t.Fatalf("code = %q, want %q (%v)", failure.Code, tc.wantCode, failure)
			}
			found := false
			for _, detail := range failure.Diagnostics {
				if detail.Location["field"] == tc.wantField && strings.Contains(detail.Message, tc.wantDetail) {
					found = true
				}
			}
			if !found {
				t.Fatalf("details %+v missing field %q containing %q", failure.Diagnostics, tc.wantField, tc.wantDetail)
			}
			// Failures never modify storage.
			rawBase, modelJSON := storedProfileDNS(t, env, "router")
			if rawBase != base || modelJSON != "" {
				t.Fatalf("failed update changed storage: base=%q model=%q", rawBase, modelJSON)
			}
		})
	}
}

// TestUpdateProfileDNSAllowsEmptyGeoIPCodeWhenGeoIPDisabled verifies the
// conditional GeoIP rule: geoip-code is only required while geoip is enabled;
// disabling geoip ignores an empty geoip-code and keeps it in the Base.
func TestUpdateProfileDNSAllowsEmptyGeoIPCodeWhenGeoIPDisabled(t *testing.T) {
	env := newTestEnv(t)
	base := `rule-providers:
  my-set:
    type: http
    behavior: domain
    format: yaml
    url: https://example.test/my-set.yaml
    path: ./my-set.yaml
`
	seedBaseProfile(t, env, base)
	advanced := `{"fallback-filter":{"geoip":false,"geoip-code":"  ","geosite":["gfw"],"ipcidr":[],"domain":[]}}`
	view := mustUpdateProfileDNS(t, env, dnsTestModel(), advanced)

	filter, ok := view.Advanced["fallback-filter"].(map[string]any)
	if !ok || filter["geoip"] != false || filter["geoip-code"] != "" {
		t.Fatalf("advanced fallback-filter = %#v", view.Advanced["fallback-filter"])
	}
	rawBase, modelJSON := storedProfileDNS(t, env, "router")
	if modelJSON == "" {
		t.Fatalf("DNS model was not stored")
	}
	doc, err := parseBaseDocument(rawBase)
	if err != nil {
		t.Fatalf("parse saved base: %v", err)
	}
	dns, _ := doc.mapping["dns"].(map[string]any)
	storedFilter, _ := dns["fallback-filter"].(map[string]any)
	if storedFilter["geoip"] != false || storedFilter["geoip-code"] != "" {
		t.Fatalf("stored fallback-filter = %#v", storedFilter)
	}
}

// TestUpdateProfileDNSDefaultNameserverMustBePureIP verifies the default
// nameserver role rejects hostname resolvers at save time.
func TestUpdateProfileDNSDefaultNameserverMustBePureIP(t *testing.T) {
	env := newTestEnv(t)
	base := `rule-providers:
  my-set:
    type: http
    behavior: domain
    format: yaml
    url: https://example.test/my-set.yaml
    path: ./my-set.yaml
`
	seedBaseProfile(t, env, base)
	model := dnsTestModel()
	model.Policy.DefaultNameserverGroup = "default" // default group holds DoH URLs
	update := ProfileDNSUpdate{Model: encodeDNSModelForTest(t, model)}
	_, err := env.service.UpdateProfileDNS(context.Background(), "router", update)
	failure := assertKind(t, err, KindInvalid)
	if failure.Code != CodeDNSModelInvalid {
		t.Fatalf("code = %q, want %q", failure.Code, CodeDNSModelInvalid)
	}
	found := false
	for _, detail := range failure.Diagnostics {
		if detail.Location["field"] == "model.policy.default_nameserver_group" &&
			strings.Contains(detail.Message, "pure IP") {
			found = true
		}
	}
	if !found {
		t.Fatalf("details = %+v", failure.Diagnostics)
	}
	if rawBase, modelJSON := storedProfileDNS(t, env, "router"); rawBase != base || modelJSON != "" {
		t.Fatalf("rejected model modified storage: base=%q model=%q", rawBase, modelJSON)
	}
}

// TestUpdateProfileDNSRoundTripsAdvancedDefaults saves the materialized
// advanced view returned for a legacy profile back through PUT: every default
// value the API emits must be accepted as input, and the view stays stable.
func TestUpdateProfileDNSRoundTripsAdvancedDefaults(t *testing.T) {
	env := newTestEnv(t)
	base := `rule-providers:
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
  fallback-filter:
    geoip: false
    geosite: [gfw]
`
	seedBaseProfile(t, env, base)
	ctx := context.Background()
	legacy, err := env.service.ProfileDNS(ctx, "router")
	if err != nil {
		t.Fatalf("ProfileDNS legacy: %v", err)
	}
	advancedJSON, err := json.Marshal(legacy.Advanced)
	if err != nil {
		t.Fatalf("marshal advanced: %v", err)
	}
	saved := mustUpdateProfileDNS(t, env, dnsTestModel(), string(advancedJSON))
	legacyJSON, _ := json.Marshal(legacy.Advanced)
	savedJSON, _ := json.Marshal(saved.Advanced)
	if string(legacyJSON) != string(savedJSON) {
		t.Fatalf("advanced view changed after model save:\nlegacy: %s\nsaved:  %s", legacyJSON, savedJSON)
	}
	// Saving the same model + advanced again is a no-op for the stored data.
	rawBase, modelJSON := storedProfileDNS(t, env, "router")
	again := mustUpdateProfileDNS(t, env, dnsTestModel(), string(advancedJSON))
	rawBaseAgain, modelJSONAgain := storedProfileDNS(t, env, "router")
	if rawBaseAgain != rawBase || modelJSONAgain != modelJSON {
		t.Fatalf("repeated save changed storage")
	}
	againJSON, _ := json.Marshal(again.Advanced)
	if string(againJSON) != string(savedJSON) {
		t.Fatalf("repeated save changed advanced view")
	}
}

// TestProfileDNSModelWarnings verifies GET reports stale model-owned Base
// fields and compile risks of a stored model instead of hiding them.
func TestProfileDNSModelWarnings(t *testing.T) {
	env := newTestEnv(t)
	base := `rule-providers:
  my-set:
    type: http
    behavior: domain
    format: yaml
    url: https://example.test/my-set.yaml
    path: ./my-set.yaml
dns:
  enable: true
`
	seedBaseProfile(t, env, base)
	ctx := context.Background()
	mustUpdateProfileDNS(t, env, dnsTestModel(), "")

	// Simulate a Base edited outside the API: stale model-owned key and a
	// removed rule-provider while the stored model still references my-set.
	profile, err := env.store.GetProfile(ctx, "router")
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	profile.BaseYAML = "dns:\n  enable: true\n  nameserver: [https://doh.stale.example.test/dns-query]\n"
	if err := env.store.UpdateProfile(ctx, profile); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	view, err := env.service.ProfileDNS(ctx, "router")
	if err != nil {
		t.Fatalf("ProfileDNS: %v", err)
	}
	if view.Source != "model" || view.Derived {
		t.Fatalf("view source = %+v", view)
	}
	codes := map[domain.DiagnosticCode]int{}
	for _, warning := range view.Warnings {
		if warning.Severity != domain.SeverityWarning {
			t.Fatalf("unexpected non-warning: %+v", warning)
		}
		codes[warning.Code]++
	}
	if codes["DNS_MODEL_BASE_IGNORED"] != 1 || codes["DNS_MODEL_COMPILE"] == 0 {
		t.Fatalf("model warnings = %+v", view.Warnings)
	}
	if view.Advanced["enable"] != true {
		t.Fatalf("advanced = %+v", view.Advanced)
	}
	if _, present := view.Advanced["nameserver"]; present {
		t.Fatalf("stale model-owned Base field leaked into advanced: %+v", view.Advanced)
	}
}

// TestProfileDNSModelCompileFailureInPreview verifies a Raw Base edit that
// removes a rule-provider makes the stored model fail generation with
// locatable DNS_MODEL_INVALID diagnostics instead of publishing.
func TestProfileDNSModelCompileFailureInPreview(t *testing.T) {
	env := newRealGenerationEnv(t)
	ctx := context.Background()
	base := `rule-providers:
  my-set:
    type: http
    behavior: domain
    format: yaml
    url: https://example.test/my-set.yaml
    path: ./my-set.yaml
dns:
  enable: true
`
	seedProfile, err := env.store.GetProfile(ctx, "router")
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	seedProfile.BaseYAML = base
	if err := env.store.UpdateProfile(ctx, seedProfile); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	mustUpdateProfileDNS(t, env, dnsTestModel(), "")

	// Removing rule-providers is allowed because the Base carries no
	// model-owned DNS key; the model now fails to compile.
	if _, err := env.service.UpdateProfile(ctx, "router", ProfileInput{
		Base: ptr("dns:\n  enable: true\n"),
	}); err != nil {
		t.Fatalf("Raw base edit removing rule-provider: %v", err)
	}
	preview, err := env.service.PreviewProfile(ctx, "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if preview.OK || preview.Config != "" {
		t.Fatalf("preview should fail when the stored model cannot compile: %+v", preview)
	}
	found := false
	for _, diag := range preview.Diagnostics {
		if diag.Code == domain.CodeDNSModelInvalid &&
			diag.Location["field"] == "model.policy.rules[4].value" &&
			strings.Contains(diag.Message, "unknown Base rule-provider") {
			found = true
		}
	}
	if !found {
		t.Fatalf("preview diagnostics = %+v", preview.Diagnostics)
	}
	if _, err := env.store.GetCurrentConfig(ctx, "router"); err == nil {
		t.Fatalf("failed preview published a current config")
	}
}

// TestProfileDNSLegacyNameserverEmptyWarning verifies a legacy Base that
// compiles to no nameserver reports an incomplete derived model instead of
// fabricating one.
func TestProfileDNSLegacyNameserverEmptyWarning(t *testing.T) {
	env := newTestEnv(t)
	seedBaseProfile(t, env, "dns:\n  enable: true\n  nameserver: []\n")
	view, err := env.service.ProfileDNS(context.Background(), "router")
	if err != nil {
		t.Fatalf("ProfileDNS: %v", err)
	}
	if view.Model.Policy.NameserverGroup != "" {
		t.Fatalf("derived nameserver group = %q, want empty", view.Model.Policy.NameserverGroup)
	}
	found := false
	for _, warning := range view.Warnings {
		if warning.Code == "DNS_MODEL_NAMESERVER_EMPTY" {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %+v", view.Warnings)
	}
	// Saving the incomplete derived model is rejected with a real diagnostic.
	update := ProfileDNSUpdate{Model: jsonRaw(t, view.Model)}
	_, err = env.service.UpdateProfileDNS(context.Background(), "router", update)
	failure := assertKind(t, err, KindInvalid)
	if failure.Code != CodeDNSModelInvalid {
		t.Fatalf("save incomplete derived model code = %q", failure.Code)
	}
}

func TestUpdateProfileDNSRejectsManagedBase(t *testing.T) {
	env := newTestEnv(t)
	base := "dns:\n  enable: true\n  proxy-server-nameserver: [1.1.1.1]\n"
	seedBaseProfile(t, env, base)
	update := ProfileDNSUpdate{Model: encodeDNSModelForTest(t, dnsTestModel())}
	_, err := env.service.UpdateProfileDNS(context.Background(), "router", update)
	failure := assertKind(t, err, KindInvalid)
	if failure.Code != CodeBaseManagedDNS {
		t.Fatalf("code = %q, want BASE_MANAGED_DNS", failure.Code)
	}
	if len(failure.Diagnostics) == 0 || failure.Diagnostics[0].Location["field"] != "dns.proxy-server-nameserver" {
		t.Fatalf("details = %+v", failure.Diagnostics)
	}
	if rawBase, _ := storedProfileDNS(t, env, "router"); rawBase != base {
		t.Fatalf("managed base rejection modified storage: %q", rawBase)
	}
}

func TestModelOwnedBaseRejection(t *testing.T) {
	env := newTestEnv(t)
	base := `mixed-port: 7891
rule-providers:
  my-set:
    type: http
    behavior: domain
    format: yaml
    url: https://example.test/my-set.yaml
    path: ./my-set.yaml
dns:
  enable: true
  cache-max-size: 1024
`
	seedBaseProfile(t, env, base)
	ctx := context.Background()
	mustUpdateProfileDNS(t, env, dnsTestModel(), "")

	rawBase, modelJSON := storedProfileDNS(t, env, "router")
	if strings.Contains(rawBase, "nameserver") {
		t.Fatalf("model save left model-owned field in base:\n%s", rawBase)
	}

	// Raw PATCH /profiles carrying a model-owned DNS key is rejected.
	_, err := env.service.UpdateProfile(ctx, "router", ProfileInput{
		Base: ptr("dns:\n  nameserver: [1.1.1.1]\n"),
	})
	failure := assertKind(t, err, KindInvalid)
	if failure.Code != CodeBaseDNSModelManaged {
		t.Fatalf("raw save code = %q, want %q", failure.Code, CodeBaseDNSModelManaged)
	}
	if len(failure.Diagnostics) == 0 || failure.Diagnostics[0].Code != "BASE_DNS_MODEL_MANAGED" ||
		failure.Diagnostics[0].Location["field"] != "dns.nameserver" {
		t.Fatalf("raw save details = %+v", failure.Diagnostics)
	}
	// Preview draft with a model-owned Base field is rejected the same way.
	_, err = env.service.PreviewProfile(ctx, "router", &ProfileInput{
		Base: ptr("dns:\n  nameserver-policy:\n    example.test: [1.1.1.1]\n"),
	})
	if failure := assertKind(t, err, KindInvalid); failure.Code != CodeBaseDNSModelManaged {
		t.Fatalf("preview draft code = %q", failure.Code)
	}
	// Structured Base PATCH of any model-owned field (set or null) is rejected.
	basePatches := []BaseDNSPatch{
		{Nameserver: Nullable[[]string]{Set: true, Value: []string{"1.1.1.1"}}},
		{Nameserver: Nullable[[]string]{Set: true, Null: true}},
		{Fallback: Nullable[[]string]{Set: true, Value: []string{"1.1.1.1"}}},
		{DefaultNameserver: Nullable[[]string]{Set: true, Value: []string{"223.5.5.5"}}},
		{NameserverPolicy: Nullable[map[string][]string]{Set: true, Null: true}},
		{DirectNameserver: json.RawMessage(`["1.1.1.1"]`)},
	}
	for index, basePatch := range basePatches {
		_, err := env.service.UpdateProfileBase(ctx, "router", ProfileBasePatch{
			DNS: Nullable[BaseDNSPatch]{Set: true, Value: basePatch},
		})
		failure := assertKind(t, err, KindInvalid)
		if failure.Code != CodeBaseDNSModelManaged {
			t.Fatalf("base patch[%d] code = %q, want %q", index, failure.Code, CodeBaseDNSModelManaged)
		}
	}
	// A Base PATCH touching only advanced fields still succeeds and leaves the
	// model untouched.
	if _, err := env.service.UpdateProfileBase(ctx, "router", ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
			FallbackFilter: Nullable[BaseFallbackFilterPatch]{Set: true, Value: BaseFallbackFilterPatch{
				GeoSite: Nullable[[]string]{Set: true, Value: []string{"gfw"}},
			}},
		}},
	}); err != nil {
		t.Fatalf("advanced Base PATCH with model: %v", err)
	}
	if gotBase, gotModel := storedProfileDNS(t, env, "router"); gotModel != modelJSON {
		t.Fatalf("advanced Base PATCH changed DNS model")
	} else if gotBase == rawBase {
		t.Fatalf("advanced Base PATCH did not update base")
	}

	// Rejections never modified storage.
	if gotBase, gotModel := storedProfileDNS(t, env, "router"); gotModel != modelJSON || gotBase == "" {
		t.Fatalf("rejections corrupted storage")
	}

	// Legacy profiles (no model) keep the old behavior: raw Base and Base PATCH
	// may still edit regular DNS fields.
	legacy := newTestEnv(t)
	seedBaseProfile(t, legacy, base)
	if _, err := legacy.service.UpdateProfile(ctx, "router", ProfileInput{
		Base: ptr("dns:\n  enable: true\n  nameserver: [https://doh.legacy.test/dns-query]\n"),
	}); err != nil {
		t.Fatalf("legacy raw save: %v", err)
	}
	if _, err := legacy.service.UpdateProfileBase(ctx, "router", ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
			Fallback: Nullable[[]string]{Set: true, Value: []string{"https://doh.legacy-fallback.test/dns-query"}},
		}},
	}); err != nil {
		t.Fatalf("legacy Base PATCH: %v", err)
	}
	legacyView, err := legacy.service.ProfileDNS(ctx, "router")
	if err != nil {
		t.Fatalf("legacy ProfileDNS: %v", err)
	}
	if legacyView.Source != "legacy" || !legacyView.Derived {
		t.Fatalf("legacy view source = %+v", legacyView)
	}
	if legacyView.Model.Policy.FallbackGroup == "" {
		t.Fatalf("legacy Base PATCH fallback not reflected in derived model: %+v", legacyView.Model)
	}
}

func TestUpdateProfileDNSFlowsIntoPreview(t *testing.T) {
	env := newRealGenerationEnv(t)
	ctx := context.Background()
	model := domain.DNSProfile{
		Version: 1,
		Sources: []domain.DNSSource{
			{ID: "ali", Name: "AliDNS", Server: "https://dns.alidns.com/dns-query"},
			{ID: "ip", Name: "IP", Server: "223.5.5.5"},
		},
		Groups: []domain.DNSGroup{
			{ID: "default", Name: "Default", Sources: []string{"ali"}},
			{ID: "pure", Name: "Pure IP", Sources: []string{"ip"}},
		},
		Policy: domain.DNSPolicy{
			NameserverGroup:        "default",
			DefaultNameserverGroup: "pure",
			Rules: []domain.DNSRule{
				{Kind: domain.DNSRuleKindDomain, Value: "node.source.test", Group: "default"},
			},
		},
	}
	advanced := `{
		"prefer-h3": true,
		"fake-ip-filter": ["+.lan", "+.custom.test"],
		"fallback-filter": {"geoip": false, "geosite": ["gfw"]}
	}`
	view := mustUpdateProfileDNS(t, env, model, advanced)
	if view.Source != "model" {
		t.Fatalf("view source = %s", view.Source)
	}

	preview, err := env.service.PreviewProfile(ctx, "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if !preview.OK {
		t.Fatalf("preview failed: %+v", preview.Diagnostics)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(preview.Config), &doc); err != nil {
		t.Fatalf("decode generated config: %v\n%s", err, preview.Config)
	}
	dns, _ := doc["dns"].(map[string]any)
	nameserver := yamlStrings(t, dns["nameserver"])
	if !reflect.DeepEqual(nameserver, []string{"https://dns.alidns.com/dns-query"}) {
		t.Fatalf("generated nameserver = %v", nameserver)
	}
	if got := yamlStrings(t, dns["default-nameserver"]); !reflect.DeepEqual(got, []string{"223.5.5.5"}) {
		t.Fatalf("generated default-nameserver = %v", got)
	}
	for _, omitted := range []string{"fallback", "direct-nameserver"} {
		if _, present := dns[omitted]; present {
			t.Errorf("generated dns.%s should be omitted: %v", omitted, dns[omitted])
		}
	}
	policy, _ := dns["nameserver-policy"].(map[string]any)
	if got := yamlStrings(t, policy["node.source.test"]); !reflect.DeepEqual(got, []string{"https://dns.alidns.com/dns-query"}) {
		t.Fatalf("generated nameserver-policy = %v", policy)
	}
	// Proxy-server DNS is still generated from the source resolver, not from
	// the model.
	proxyNameserver := yamlStrings(t, dns["proxy-server-nameserver"])
	if len(proxyNameserver) != 1 || proxyNameserver[0] != "https://doh.source-resolver.example.test/dns-query" {
		t.Fatalf("generated proxy-server-nameserver = %v", proxyNameserver)
	}
	proxyPolicy, _ := dns["proxy-server-nameserver-policy"].(map[string]any)
	if got := yamlStrings(t, proxyPolicy["node.source.test"]); len(got) != 1 || got[0] != "https://doh.source-resolver.example.test/dns-query" {
		t.Fatalf("generated proxy-server-nameserver-policy = %v", proxyPolicy)
	}
	if dns["prefer-h3"] != true {
		t.Fatalf("generated prefer-h3 = %v", dns["prefer-h3"])
	}
	if got := yamlStrings(t, dns["fake-ip-filter"]); !reflect.DeepEqual(got, []string{"+.lan", "+.custom.test"}) {
		t.Fatalf("generated fake-ip-filter = %v", got)
	}
	filter, _ := dns["fallback-filter"].(map[string]any)
	if filter["geoip"] != false || !reflect.DeepEqual(yamlStrings(t, filter["geosite"]), []string{"gfw"}) {
		t.Fatalf("generated fallback-filter = %v", filter)
	}

	// The saved Base no longer holds model-owned keys.
	rawBase, _ := storedProfileDNS(t, env, "router")
	docBase, err := parseBaseDocument(rawBase)
	if err != nil {
		t.Fatalf("parse saved base: %v", err)
	}
	baseDNS, _ := docBase.mapping["dns"].(map[string]any)
	for _, owned := range domain.DNSModelOwnedKeys {
		if _, present := baseDNS[owned]; present {
			t.Fatalf("saved base still carries model-owned dns.%s:\n%s", owned, rawBase)
		}
	}
}

func yamlStrings(t *testing.T, raw any) []string {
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

func TestProfileBaseFallbackFilterGeositeEditable(t *testing.T) {
	env := newTestEnv(t)
	seedBaseProfile(t, env, "")
	ctx := context.Background()
	view, err := env.service.UpdateProfileBase(ctx, "router", ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
			FallbackFilter: Nullable[BaseFallbackFilterPatch]{Set: true, Value: BaseFallbackFilterPatch{
				GeoSite: Nullable[[]string]{Set: true, Value: []string{"gfw", "cn"}},
			}},
		}},
	})
	if err != nil {
		t.Fatalf("UpdateProfileBase: %v", err)
	}
	if got := view.DNS.Effective.FallbackFilter.GeoSite; !reflect.DeepEqual(got, []string{"gfw", "cn"}) {
		t.Fatalf("effective geosite = %v", got)
	}
	if view.DNS.Overrides.FallbackFilter == nil || view.DNS.Overrides.FallbackFilter.GeoSite == nil ||
		!reflect.DeepEqual(*view.DNS.Overrides.FallbackFilter.GeoSite, []string{"gfw", "cn"}) {
		t.Fatalf("geosite override = %+v", view.DNS.Overrides.FallbackFilter)
	}
	if !strings.Contains(view.Base, "geosite:") {
		t.Fatalf("raw base misses geosite:\n%s", view.Base)
	}
	// An invalid geosite code is rejected.
	_, err = env.service.UpdateProfileBase(ctx, "router", ProfileBasePatch{
		DNS: Nullable[BaseDNSPatch]{Set: true, Value: BaseDNSPatch{
			FallbackFilter: Nullable[BaseFallbackFilterPatch]{Set: true, Value: BaseFallbackFilterPatch{
				GeoSite: Nullable[[]string]{Set: true, Value: []string{"bad code"}},
			}},
		}},
	})
	failure := assertKind(t, err, KindInvalid)
	if failure.Code != CodeBaseInvalid {
		t.Fatalf("code = %q", failure.Code)
	}
}
