package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"subfusion/internal/app"
	"subfusion/internal/domain"
)

// serverDNSModel returns one DNS model used by the HTTP tests.
func serverDNSModel() domain.DNSProfile {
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
		},
		Policy: domain.DNSPolicy{
			NameserverGroup:        "default",
			FallbackGroup:          "fallback",
			DefaultNameserverGroup: "pure",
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

func serverDNSModelJSON(t *testing.T) json.RawMessage {
	t.Helper()
	encoded, err := domain.EncodeDNSProfile(serverDNSModel())
	if err != nil {
		t.Fatalf("EncodeDNSProfile: %v", err)
	}
	return json.RawMessage(encoded)
}

// dnsAPIView mirrors the DNSView contract for response assertions.
type dnsAPIView struct {
	ProfileID string `json:"profile_id"`
	Source    string `json:"source"`
	Derived   bool   `json:"derived"`
	Model     struct {
		Version int `json:"version"`
		Sources []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Server string `json:"server"`
		} `json:"sources"`
		Groups []struct {
			ID      string   `json:"id"`
			Name    string   `json:"name"`
			Sources []string `json:"sources"`
		} `json:"groups"`
		Policy struct {
			NameserverGroup        string `json:"nameserver_group"`
			FallbackGroup          string `json:"fallback_group"`
			DefaultNameserverGroup string `json:"default_nameserver_group"`
			DirectNameserverGroup  string `json:"direct_nameserver_group"`
			Rules                  []struct {
				Kind  string `json:"kind"`
				Value string `json:"value"`
				Group string `json:"group"`
			} `json:"rules"`
		} `json:"policy"`
	} `json:"model"`
	Advanced map[string]any `json:"advanced"`
	Managed  struct {
		Keys    []string `json:"keys"`
		Ignored []string `json:"ignored"`
	} `json:"managed"`
	Warnings []struct {
		Severity string         `json:"severity"`
		Code     string         `json:"code"`
		Location map[string]any `json:"location"`
		Message  string         `json:"message"`
	} `json:"warnings"`
}

// legacyDNSBase is a Base carrying legacy model-owned DNS fields, advanced
// fields, a rule-provider and an unrelated section.
const legacyDNSBase = `# keep base comment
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
  fallback-filter:
    geosite:
      - gfw
`

func TestProfileDNSAPIGetLegacyAndPut(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	setStoredBase(t, env, "router", legacyDNSBase)

	// GET derives a read-only model from the legacy Base.
	recorder := env.authRequest(t, http.MethodGet, "/api/profiles/router/dns", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET dns = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var legacy dnsAPIView
	decodeJSON(t, recorder, &legacy)
	if legacy.ProfileID != "router" || legacy.Source != "legacy" || !legacy.Derived {
		t.Fatalf("legacy view header = %+v", legacy)
	}
	if legacy.Model.Version != 1 || len(legacy.Model.Sources) != 4 || len(legacy.Model.Groups) != 4 {
		t.Fatalf("legacy model = %+v", legacy.Model)
	}
	if legacy.Model.Policy.NameserverGroup != "nameserver" ||
		legacy.Model.Policy.FallbackGroup != "fallback" ||
		legacy.Model.Policy.DefaultNameserverGroup != "default-nameserver" {
		t.Fatalf("legacy policy = %+v", legacy.Model.Policy)
	}
	if legacy.Advanced["enable"] != true || legacy.Advanced["cache-max-size"] != float64(2048) {
		t.Fatalf("legacy advanced = %+v", legacy.Advanced)
	}
	if len(legacy.Managed.Keys) != 2 || len(legacy.Managed.Ignored) != 0 {
		t.Fatalf("legacy managed = %+v", legacy.Managed)
	}
	// The derived source is conveyed by source=legacy/derived=true; the legacy
	// Base here has no real derivation warning.
	if len(legacy.Warnings) != 0 {
		t.Fatalf("legacy warnings = %+v", legacy.Warnings)
	}
	// GET never writes a model.
	var storedProfile domain.Profile
	profile, err := env.store.GetProfile(context.Background(), "router")
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	storedProfile = profile
	if storedProfile.DNSConfig != "" {
		t.Fatalf("GET dns wrote a model: %q", storedProfile.DNSConfig)
	}

	// PUT validates and saves the complete model plus advanced edits.
	body, err := json.Marshal(map[string]any{
		"model": serverDNSModel(),
		"advanced": map[string]any{
			"prefer-h3":       true,
			"cache-max-size":  4096,
			"fallback-filter": map[string]any{"geosite": []string{"gfw", "cn"}, "geoip": false, "geoip-code": ""},
			"fake-ip-filter":  nil,
		},
	})
	if err != nil {
		t.Fatalf("marshal PUT body: %v", err)
	}
	recorder = env.authRequest(t, http.MethodPut, "/api/profiles/router/dns", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT dns = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var saved dnsAPIView
	decodeJSON(t, recorder, &saved)
	if saved.ProfileID != "router" || saved.Source != "model" || saved.Derived {
		t.Fatalf("saved view header = %+v", saved)
	}
	if saved.Model.Policy.NameserverGroup != "default" || len(saved.Model.Policy.Rules) != 5 {
		t.Fatalf("saved model = %+v", saved.Model)
	}
	if saved.Advanced["prefer-h3"] != true || saved.Advanced["cache-max-size"] != float64(4096) {
		t.Fatalf("saved advanced = %+v", saved.Advanced)
	}
	filter, _ := saved.Advanced["fallback-filter"].(map[string]any)
	if filter["geoip"] != false {
		t.Fatalf("saved fallback-filter = %+v", filter)
	}
	if filter["geoip-code"] != "" {
		t.Fatalf("saved fallback-filter geoip-code = %#v, want empty when geoip is disabled", filter["geoip-code"])
	}
	if got, ok := filter["geosite"].([]any); !ok || len(got) != 2 || got[0] != "gfw" || got[1] != "cn" {
		t.Fatalf("saved fallback-filter geosite = %#v", filter["geosite"])
	}
	if got, ok := saved.Advanced["fake-ip-filter"].([]any); !ok || len(got) != 2 || got[0] != "+.lan" {
		t.Fatalf("deleted fake-ip-filter did not fall back to template default: %#v", saved.Advanced["fake-ip-filter"])
	}
	if len(saved.Warnings) != 0 {
		t.Fatalf("saved warnings = %+v", saved.Warnings)
	}

	// Storage: base updated in place with model-owned keys removed and other
	// content preserved; model JSON stored; profile detail reflects the base.
	rawBase := storedBase(t, env, "router")
	profile, err = env.store.GetProfile(context.Background(), "router")
	if err != nil {
		t.Fatalf("GetProfile after PUT: %v", err)
	}
	if profile.DNSConfig == "" {
		t.Fatalf("DNSConfig was not stored")
	}
	for _, needle := range []string{
		"# keep base comment", "# keep dns comment", "alpha-section:", "rule-providers:",
		"cache-max-size: 4096", "prefer-h3: true", "geosite:",
	} {
		if !strings.Contains(rawBase, needle) {
			t.Fatalf("saved base misses %q:\n%s", needle, rawBase)
		}
	}
	for _, owned := range domain.DNSModelOwnedKeys {
		if strings.Contains(rawBase, owned+":") {
			t.Fatalf("saved base still contains model-owned %s:\n%s", owned, rawBase)
		}
	}

	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/router", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET profile = %d", recorder.Code)
	}
	var detail struct {
		Base string `json:"base"`
	}
	decodeJSON(t, recorder, &detail)
	if detail.Base != rawBase {
		t.Fatalf("profile detail base out of sync with DNS save")
	}

	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/router/dns", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET dns after PUT = %d", recorder.Code)
	}
	var reread dnsAPIView
	decodeJSON(t, recorder, &reread)
	if reread.Source != "model" || reread.Derived || len(reread.Model.Policy.Rules) != 5 {
		t.Fatalf("reread view = %+v", reread)
	}
	if reread.Advanced["prefer-h3"] != true {
		t.Fatalf("reread advanced = %+v", reread.Advanced)
	}
}

func TestProfileDNSAPIErrors(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	initialBase := `rule-providers:
  my-set:
    type: http
    behavior: domain
    format: yaml
    url: https://example.test/my-set.yaml
    path: ./my-set.yaml
`
	setStoredBase(t, env, "router", initialBase)
	ctx := context.Background()
	validModel := serverDNSModelJSON(t)

	// Authentication and CSRF.
	recorder := env.request(http.MethodGet, "/api/profiles/router/dns", nil, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET dns = %d", recorder.Code)
	}
	cookie, _ := env.login(t)
	body := []byte(`{"model":` + string(validModel) + `}`)
	recorder = env.request(http.MethodPut, "/api/profiles/router/dns", body, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("PUT dns without CSRF = %d", recorder.Code)
	}

	// Missing profile and method handling.
	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/absent/dns", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("GET missing profile dns = %d", recorder.Code)
	}
	recorder = env.authRequest(t, http.MethodDelete, "/api/profiles/router/dns", nil)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE dns = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if allow := recorder.Header().Get("Allow"); allow != "GET, PUT" {
		t.Fatalf("Allow = %q, want GET, PUT", allow)
	}

	// 400: malformed JSON and unknown top-level fields.
	for name, rawBody := range map[string]string{
		"malformed":         `{"model":`,
		"unknown top-level": `{"model":` + string(validModel) + `,"bogus":true}`,
	} {
		recorder = env.authRequest(t, http.MethodPut, "/api/profiles/router/dns", []byte(rawBody))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d body=%s", name, recorder.Code, recorder.Body.String())
		}
	}

	// 422 DNS_MODEL_INVALID with details.
	invalidModel := []byte(`{"model":{"version":1,"sources":[{"id":"s1","name":"A","server":"1.1.1.1"}],"groups":[{"id":"g1","name":"G","sources":["s1"]}],"policy":{"rules":[]}}}`)
	recorder = env.authRequest(t, http.MethodPut, "/api/profiles/router/dns", invalidModel)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid model = %d body=%s", recorder.Code, recorder.Body.String())
	}
	failure := decodeFailure(t, recorder)
	if failure.Code != "DNS_MODEL_INVALID" {
		t.Fatalf("invalid model code = %q", failure.Code)
	}
	found := false
	for _, detail := range failure.Details {
		if detail.Code == "DNS_MODEL_INVALID" && detail.Location["field"] == "model.policy.nameserver_group" {
			found = true
		}
	}
	if !found {
		t.Fatalf("invalid model details = %+v", failure.Details)
	}

	// 422 BASE_INVALID for an invalid advanced field and for a model-owned key.
	for name, advanced := range map[string]string{
		"invalid advanced":     `{"enable":"yes"}`,
		"empty geoip-code":     `{"fallback-filter":{"geoip":true,"geoip-code":" "}}`,
		"model-owned advanced": `{"nameserver":["1.1.1.1"]}`,
	} {
		rawBody := []byte(`{"model":` + string(validModel) + `,"advanced":` + advanced + `}`)
		recorder = env.authRequest(t, http.MethodPut, "/api/profiles/router/dns", rawBody)
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status = %d body=%s", name, recorder.Code, recorder.Body.String())
		}
		failure := decodeFailure(t, recorder)
		if failure.Code != "BASE_INVALID" {
			t.Fatalf("%s: code = %q, want BASE_INVALID", name, failure.Code)
		}
		if len(failure.Details) == 0 {
			t.Fatalf("%s: missing details", name)
		}
	}

	// 422 BASE_MANAGED_DNS for proxy-server fields in advanced.
	rawBody := []byte(`{"model":` + string(validModel) + `,"advanced":{"proxy-server-nameserver":["1.1.1.1"]}}`)
	recorder = env.authRequest(t, http.MethodPut, "/api/profiles/router/dns", rawBody)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("managed advanced = %d body=%s", recorder.Code, recorder.Body.String())
	}
	failure = decodeFailure(t, recorder)
	if failure.Code != "BASE_MANAGED_DNS" {
		t.Fatalf("managed advanced code = %q", failure.Code)
	}
	if len(failure.Details) == 0 || failure.Details[0].Location["field"] != "advanced.proxy-server-nameserver" {
		t.Fatalf("managed advanced details = %+v", failure.Details)
	}

	// None of the failures changed storage.
	if got := storedBase(t, env, "router"); got != initialBase {
		t.Fatalf("failed DNS updates modified base: %q", got)
	}
	profile, err := env.store.GetProfile(ctx, "router")
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	if profile.DNSConfig != "" {
		t.Fatalf("failed DNS updates stored a model: %q", profile.DNSConfig)
	}

	// A valid PUT saves the model; afterwards Raw base and Base PATCH cannot
	// write model-owned keys (BASE_DNS_MODEL_MANAGED).
	rawBody = []byte(`{"model":` + string(validModel) + `}`)
	recorder = env.authRequest(t, http.MethodPut, "/api/profiles/router/dns", rawBody)
	if recorder.Code != http.StatusOK {
		t.Fatalf("valid PUT = %d body=%s", recorder.Code, recorder.Body.String())
	}
	rawSave, _ := json.Marshal(map[string]any{"base": "dns:\n  nameserver: [1.1.1.1]\n"})
	recorder = env.authRequest(t, http.MethodPatch, "/api/profiles/router", rawSave)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("raw save with model-owned key = %d body=%s", recorder.Code, recorder.Body.String())
	}
	failure = decodeFailure(t, recorder)
	if failure.Code != "BASE_DNS_MODEL_MANAGED" {
		t.Fatalf("raw save code = %q, want BASE_DNS_MODEL_MANAGED", failure.Code)
	}
	if len(failure.Details) == 0 || failure.Details[0].Code != "BASE_DNS_MODEL_MANAGED" {
		t.Fatalf("raw save details = %+v", failure.Details)
	}
	recorder = env.authRequest(t, http.MethodPatch, "/api/profiles/router/base", []byte(`{"dns":{"nameserver":["1.1.1.1"]}}`))
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("base PATCH model-owned = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if failure := decodeFailure(t, recorder); failure.Code != "BASE_DNS_MODEL_MANAGED" {
		t.Fatalf("base PATCH code = %q", failure.Code)
	}
	recorder = env.authRequest(t, http.MethodPatch, "/api/profiles/router/base", []byte(`{"dns":{"direct-nameserver":["1.1.1.1"]}}`))
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("base PATCH direct-nameserver = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if failure := decodeFailure(t, recorder); failure.Code != "BASE_DNS_MODEL_MANAGED" {
		t.Fatalf("base PATCH direct-nameserver code = %q", failure.Code)
	}
}

// TestProfileDNSAPIRealPreview drives the real parser and fusion generator over
// HTTP: PUT model/advanced, preview the final configuration and inspect the
// generated DNS sections.
func TestProfileDNSAPIRealPreview(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	setStoredBase(t, env, "router", legacyDNSBase)
	env.service.Parser = app.NewSourceParser()
	env.service.Generator = app.NewFusionGenerator()

	// Give the source a node domain and its own DNS resolver so the proxy-server
	// DNS planner also runs alongside the model.
	source, err := env.store.GetSource(context.Background(), "vpn1")
	if err != nil {
		t.Fatalf("GetSource: %v", err)
	}
	source.Content = `proxies:
  - name: node
    type: socks5
    server: node.source.test
    port: 1080
dns:
  enable: true
  nameserver:
    - https://doh.source-resolver.example.test/dns-query
`
	if err := env.store.UpdateSource(context.Background(), source); err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}

	body, err := json.Marshal(map[string]any{
		"model": serverDNSModel(),
		"advanced": map[string]any{
			"prefer-h3":       true,
			"fake-ip-filter":  []string{"+.lan", "+.custom.test"},
			"fallback-filter": map[string]any{"geoip": false, "geosite": []string{"gfw"}},
		},
	})
	if err != nil {
		t.Fatalf("marshal PUT: %v", err)
	}
	recorder := env.authRequest(t, http.MethodPut, "/api/profiles/router/dns", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT dns = %d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = env.authRequest(t, http.MethodPost, "/api/profiles/router/preview", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var preview struct {
		OK     bool   `json:"ok"`
		Config string `json:"config"`
	}
	decodeJSON(t, recorder, &preview)
	if !preview.OK {
		t.Fatalf("preview failed: %s", recorder.Body.String())
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(preview.Config), &doc); err != nil {
		t.Fatalf("decode preview config: %v\n%s", err, preview.Config)
	}
	dns, _ := doc["dns"].(map[string]any)
	assertYAMLStrings(t, dns["nameserver"], []string{"https://dns.alidns.com/dns-query", "https://1.1.1.1/dns-query"})
	assertYAMLStrings(t, dns["fallback"], []string{"https://1.1.1.1/dns-query"})
	assertYAMLStrings(t, dns["default-nameserver"], []string{"223.5.5.5"})
	assertYAMLStrings(t, dns["proxy-server-nameserver"], []string{"https://doh.source-resolver.example.test/dns-query"})
	policy, _ := dns["nameserver-policy"].(map[string]any)
	assertYAMLStrings(t, policy["exact.example.test"], []string{"https://dns.alidns.com/dns-query", "https://1.1.1.1/dns-query"})
	assertYAMLStrings(t, policy["+.plus.example.test"], []string{"https://1.1.1.1/dns-query"})
	assertYAMLStrings(t, policy[".dot.example.test"], []string{"https://1.1.1.1/dns-query"})
	assertYAMLStrings(t, policy["geosite:cn"], []string{"https://dns.alidns.com/dns-query", "https://1.1.1.1/dns-query"})
	assertYAMLStrings(t, policy["rule-set:my-set"], []string{"https://dns.alidns.com/dns-query", "https://1.1.1.1/dns-query"})
	proxyPolicy, _ := dns["proxy-server-nameserver-policy"].(map[string]any)
	assertYAMLStrings(t, proxyPolicy["node.source.test"], []string{"https://doh.source-resolver.example.test/dns-query"})
	if dns["prefer-h3"] != true {
		t.Fatalf("generated prefer-h3 = %v", dns["prefer-h3"])
	}
	assertYAMLStrings(t, dns["fake-ip-filter"], []string{"+.lan", "+.custom.test"})
	filter, _ := dns["fallback-filter"].(map[string]any)
	if filter["geoip"] != false {
		t.Fatalf("generated fallback-filter = %v", filter)
	}
	assertYAMLStrings(t, filter["geosite"], []string{"gfw"})

	// The preview generation did not publish.
	if _, err := env.store.GetCurrentConfig(context.Background(), "router"); err == nil {
		t.Fatalf("preview published a current config")
	}
}

func assertYAMLStrings(t *testing.T, raw any, want []string) {
	t.Helper()
	items, ok := raw.([]any)
	if !ok {
		t.Fatalf("value %#v is not a sequence", raw)
	}
	got := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("sequence entry %#v is not a string", item)
		}
		got = append(got, text)
	}
	if len(got) != len(want) {
		t.Fatalf("value = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("value = %v, want %v", got, want)
		}
	}
}
