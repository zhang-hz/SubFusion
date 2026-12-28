package domain

import (
	"strings"
	"testing"
)

// validDNSProfile returns a valid DNS model used as the base of validation tests.
func validDNSProfile() DNSProfile {
	return DNSProfile{
		Version: 1,
		Sources: []DNSSource{
			{ID: "ali", Name: "AliDNS", Server: "https://dns.alidns.com/dns-query#h3=true"},
			{ID: "cf", Name: "Cloudflare", Server: "https://1.1.1.1/dns-query"},
			{ID: "ip", Name: "Local IP", Server: "223.5.5.5"},
		},
		Groups: []DNSGroup{
			{ID: "default", Name: "Default", Sources: []string{"ali", "cf"}},
			{ID: "domestic", Name: "Domestic", Sources: []string{"ali", "ip"}},
		},
		Policy: DNSPolicy{
			NameserverGroup: "default",
			Rules: []DNSRule{
				{Kind: DNSRuleKindDomain, Value: "exact.example.com", Group: "domestic"},
				{Kind: DNSRuleKindSuffixPlus, Value: "plus.example.com", Group: "domestic"},
				{Kind: DNSRuleKindSuffixDot, Value: "dot.example.com", Group: "default"},
				{Kind: DNSRuleKindGeosite, Value: "cn", Group: "domestic"},
				{Kind: DNSRuleKindRuleSet, Value: "my-set", Group: "default"},
			},
		},
	}
}

func TestDNSProfileValidateAcceptsValidModel(t *testing.T) {
	model := validDNSProfile()
	if diags := model.Validate(); len(diags) != 0 {
		t.Fatalf("valid model diagnostics = %+v", diags)
	}
	model.Policy.FallbackGroup = "default"
	model.Policy.DefaultNameserverGroup = "domestic"
	model.Policy.DirectNameserverGroup = "domestic"
	model.Policy.Rules = nil
	if diags := model.Validate(); len(diags) != 0 {
		t.Fatalf("optional roles / empty rules diagnostics = %+v", diags)
	}
}

func TestDNSProfileValidateErrors(t *testing.T) {
	cases := []struct {
		name      string
		mutate    func(*DNSProfile)
		wantField string
		wantText  string
	}{
		{
			name:      "unsupported version",
			mutate:    func(m *DNSProfile) { m.Version = 2 },
			wantField: "model.version",
			wantText:  "version 2",
		},
		{
			name:      "no sources",
			mutate:    func(m *DNSProfile) { m.Sources = nil },
			wantField: "model.sources",
			wantText:  "at least one source",
		},
		{
			name:      "empty source id",
			mutate:    func(m *DNSProfile) { m.Sources[0].ID = " " },
			wantField: "model.sources[0].id",
			wantText:  "must not be empty",
		},
		{
			name:      "duplicate source id",
			mutate:    func(m *DNSProfile) { m.Sources[1].ID = "ali" },
			wantField: "model.sources[1].id",
			wantText:  "already defined",
		},
		{
			name:      "empty source name",
			mutate:    func(m *DNSProfile) { m.Sources[0].Name = "" },
			wantField: "model.sources[0].name",
			wantText:  "must not be empty",
		},
		{
			name:      "duplicate source name",
			mutate:    func(m *DNSProfile) { m.Sources[1].Name = "AliDNS" },
			wantField: "model.sources[1].name",
			wantText:  "already defined",
		},
		{
			name:      "empty server",
			mutate:    func(m *DNSProfile) { m.Sources[0].Server = "  " },
			wantField: "model.sources[0].server",
			wantText:  "must not be empty",
		},
		{
			name:      "invalid server",
			mutate:    func(m *DNSProfile) { m.Sources[0].Server = "not a server" },
			wantField: "model.sources[0].server",
			wantText:  "not a valid DNS server",
		},
		{
			name:      "empty group id",
			mutate:    func(m *DNSProfile) { m.Groups[0].ID = "" },
			wantField: "model.groups[0].id",
			wantText:  "must not be empty",
		},
		{
			name:      "duplicate group id",
			mutate:    func(m *DNSProfile) { m.Groups[1].ID = "default" },
			wantField: "model.groups[1].id",
			wantText:  "already defined",
		},
		{
			name:      "empty group name",
			mutate:    func(m *DNSProfile) { m.Groups[0].Name = "" },
			wantField: "model.groups[0].name",
			wantText:  "must not be empty",
		},
		{
			name:      "duplicate group name",
			mutate:    func(m *DNSProfile) { m.Groups[1].Name = "Default" },
			wantField: "model.groups[1].name",
			wantText:  "already defined",
		},
		{
			name:      "empty group sources",
			mutate:    func(m *DNSProfile) { m.Groups[0].Sources = nil },
			wantField: "model.groups[0].sources",
			wantText:  "at least one source",
		},
		{
			name:      "unknown group source",
			mutate:    func(m *DNSProfile) { m.Groups[0].Sources = []string{"ghost"} },
			wantField: "model.groups[0].sources[0]",
			wantText:  "unknown source",
		},
		{
			name:      "duplicate group source",
			mutate:    func(m *DNSProfile) { m.Groups[0].Sources = []string{"ali", "ali"} },
			wantField: "model.groups[0].sources[1]",
			wantText:  "more than once",
		},
		{
			name:      "missing nameserver group",
			mutate:    func(m *DNSProfile) { m.Policy.NameserverGroup = "" },
			wantField: "model.policy.nameserver_group",
			wantText:  "required",
		},
		{
			name:      "unknown nameserver group",
			mutate:    func(m *DNSProfile) { m.Policy.NameserverGroup = "ghost" },
			wantField: "model.policy.nameserver_group",
			wantText:  "unknown DNS group",
		},
		{
			name:      "unknown fallback group",
			mutate:    func(m *DNSProfile) { m.Policy.FallbackGroup = "ghost" },
			wantField: "model.policy.fallback_group",
			wantText:  "unknown DNS group",
		},
		{
			name:      "unknown default group",
			mutate:    func(m *DNSProfile) { m.Policy.DefaultNameserverGroup = "ghost" },
			wantField: "model.policy.default_nameserver_group",
			wantText:  "unknown DNS group",
		},
		{
			name:      "unknown direct group",
			mutate:    func(m *DNSProfile) { m.Policy.DirectNameserverGroup = "ghost" },
			wantField: "model.policy.direct_nameserver_group",
			wantText:  "unknown DNS group",
		},
		{
			name: "unsupported kind",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules[0].Kind = "cidr"
			},
			wantField: "model.policy.rules[0].kind",
			wantText:  "unsupported DNS rule kind",
		},
		{
			name: "geoip kind rejected",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules[0].Kind = "geoip"
				m.Policy.Rules[0].Value = "cn"
			},
			wantField: "model.policy.rules[0].kind",
			wantText:  "geoip is not a valid nameserver-policy rule kind",
		},
		{
			name: "empty rule value",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules[0].Value = ""
			},
			wantField: "model.policy.rules[0].value",
			wantText:  "must not be empty",
		},
		{
			name: "geoip value rejected in domain rule",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules[0].Value = "geoip:cn"
			},
			wantField: "model.policy.rules[0].value",
			wantText:  "geoip",
		},
		{
			name: "prefix in suffix_plus value",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules[1].Value = "+.example.com"
			},
			wantField: "model.policy.rules[1].value",
			wantText:  "bare domain",
		},
		{
			name: "wildcard in domain value",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules[0].Value = "*.example.com"
			},
			wantField: "model.policy.rules[0].value",
			wantText:  "not a valid domain",
		},
		{
			name: "empty geosite value",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules[3].Value = " "
			},
			wantField: "model.policy.rules[3].value",
			wantText:  "must not be empty",
		},
		{
			name: "invalid rule_set value",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules[4].Value = "has space"
			},
			wantField: "model.policy.rules[4].value",
			wantText:  "not a valid rule-set name",
		},
		{
			name: "empty rule group",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules[0].Group = ""
			},
			wantField: "model.policy.rules[0].group",
			wantText:  "required",
		},
		{
			name: "unknown rule group",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules[0].Group = "ghost"
			},
			wantField: "model.policy.rules[0].group",
			wantText:  "unknown DNS group",
		},
		{
			name: "duplicate domain key differing in case",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules = append(m.Policy.Rules, DNSRule{Kind: DNSRuleKindDomain, Value: "EXACT.example.com", Group: "default"})
			},
			wantField: "model.policy.rules[5].value",
			wantText:  "already declared",
		},
		{
			name: "duplicate suffix key across kinds",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules = append(m.Policy.Rules, DNSRule{Kind: DNSRuleKindSuffixPlus, Value: "dot.example.com", Group: "default"})
				// "+.dot.example.com" is distinct from ".dot.example.com"; add a
				// real duplicate of the existing suffix_plus rule instead.
				m.Policy.Rules[5].Kind = DNSRuleKindSuffixPlus
				m.Policy.Rules[5].Value = "plus.example.com"
			},
			wantField: "model.policy.rules[5].value",
			wantText:  "already declared",
		},
		{
			name: "duplicate geosite key differing in case",
			mutate: func(m *DNSProfile) {
				m.Policy.Rules = append(m.Policy.Rules, DNSRule{Kind: DNSRuleKindGeosite, Value: "CN", Group: "default"})
			},
			wantField: "model.policy.rules[5].value",
			wantText:  "already declared",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := validDNSProfile()
			tc.mutate(&model)
			diags := model.Validate()
			if len(diags) == 0 {
				t.Fatalf("Validate() returned no diagnostics")
			}
			found := false
			for _, diag := range diags {
				if diag.Code != CodeDNSModelInvalid || diag.Severity != SeverityError || diag.Scope != ScopeDNS {
					t.Fatalf("unexpected diagnostic shape: %+v", diag)
				}
				if diag.Location["field"] == tc.wantField && strings.Contains(diag.Message, tc.wantText) {
					found = true
				}
			}
			if !found {
				t.Fatalf("diagnostics %+v missing %s containing %q", diags, tc.wantField, tc.wantText)
			}
		})
	}
}

func TestDNSProfileValidateAllowsDistinctSuffixKinds(t *testing.T) {
	model := validDNSProfile()
	model.Policy.Rules = []DNSRule{
		{Kind: DNSRuleKindSuffixPlus, Value: "example.com", Group: "default"},
		{Kind: DNSRuleKindSuffixDot, Value: "example.com", Group: "default"},
		{Kind: DNSRuleKindDomain, Value: "example.com", Group: "default"},
		{Kind: DNSRuleKindRuleSet, Value: "MySet", Group: "default"},
		{Kind: DNSRuleKindRuleSet, Value: "myset", Group: "default"},
	}
	if diags := model.Validate(); len(diags) != 0 {
		t.Fatalf("distinct keys rejected: %+v", diags)
	}
}

func TestDNSRulePolicyKey(t *testing.T) {
	cases := []struct {
		rule DNSRule
		want string
		ok   bool
	}{
		{DNSRule{Kind: DNSRuleKindDomain, Value: "Example.COM"}, "Example.COM", true},
		{DNSRule{Kind: DNSRuleKindDomain, Value: "example.com."}, "example.com.", true},
		{DNSRule{Kind: DNSRuleKindSuffixPlus, Value: "example.com"}, "+.example.com", true},
		{DNSRule{Kind: DNSRuleKindSuffixDot, Value: "example.com"}, ".example.com", true},
		{DNSRule{Kind: DNSRuleKindGeosite, Value: "cn"}, "geosite:cn", true},
		{DNSRule{Kind: DNSRuleKindGeosite, Value: "geolocation-!cn"}, "geosite:geolocation-!cn", true},
		{DNSRule{Kind: DNSRuleKindRuleSet, Value: "my-set"}, "rule-set:my-set", true},
		{DNSRule{Kind: DNSRuleKindSuffixPlus, Value: "+.example.com"}, "", false},
		{DNSRule{Kind: DNSRuleKindSuffixDot, Value: ".example.com"}, "", false},
		{DNSRule{Kind: DNSRuleKindGeosite, Value: "geosite:cn"}, "", false},
		{DNSRule{Kind: DNSRuleKindRuleSet, Value: "rule-set:my-set"}, "", false},
		{DNSRule{Kind: DNSRuleKindDomain, Value: "127.0.0.1"}, "", false},
		{DNSRule{Kind: "geoip", Value: "cn"}, "", false},
	}
	for _, tc := range cases {
		got, ok := tc.rule.PolicyKey()
		if ok != tc.ok || got != tc.want {
			t.Errorf("PolicyKey(%+v) = %q, %v; want %q, %v", tc.rule, got, ok, tc.want, tc.ok)
		}
	}
}

func TestValidDNSModelServer(t *testing.T) {
	valid := []string{
		"223.5.5.5",
		"223.5.5.5:53",
		"[2001:4860:4860::8888]:53",
		"2001:4860:4860::8888",
		"system",
		"system://",
		"udp://1.1.1.1:53",
		"tcp://1.1.1.1:53",
		"tls://dns.example.com:853",
		"http://dns.example.com/dns-query",
		"https://dns.alidns.com/dns-query",
		"https://dns.alidns.com:8443/dns-query?x=1",
		"https://dns.alidns.com/dns-query#h3=true",
		"https://1.1.1.1/dns-query#Proxy",
		"quic://dns.adguard.com:784",
		"h3://dns.google/dns-query",
		"dhcp://en0",
		"rcode://success",
		"ts://tailscale-node",
		"et://easytier-node",
		"ftp://1.1.1.1", // syntactically usable; unknown scheme is deferred to mihomo
	}
	for _, server := range valid {
		if !ValidDNSModelServer(server) {
			t.Errorf("ValidDNSModelServer(%q) = false, want true", server)
		}
	}
	invalid := []string{
		"",
		"   ",
		"not a server",
		"dns.example.com", // hostnames require an explicit scheme
		"https://",
		"https:///dns-query",
		"udp://",
		"udp://1.1.1.1:0",
		"udp://1.1.1.1:70000",
		"tls://dns.example.com:abc",
		"tls://dns.example.com/path",
		"udp://1.1.1.1?x=1",
		"https://bad host/dns-query",
		"https://dns.example.com:99999/dns-query",
		"1.1.1.1/path",
		"1.1.1.1:0",
		"://1.1.1.1",
	}
	for _, server := range invalid {
		if ValidDNSModelServer(server) {
			t.Errorf("ValidDNSModelServer(%q) = true, want false", server)
		}
	}
}

func TestValidDNSServerEntry(t *testing.T) {
	valid := []string{
		"223.5.5.5", "system", "https://dns.alidns.com/dns-query#h3=true",
		"tls://1.1.1.1:853", "quic://dns.adguard.com:784", "udp://1.1.1.1:53",
		"tcp://1.1.1.1:53", "http://dns.example.com/dns-query", "rcode://success",
		"dhcp://en0", "ts://node", "et://node",
	}
	for _, entry := range valid {
		if !ValidDNSServerEntry(entry) {
			t.Errorf("ValidDNSServerEntry(%q) = false, want true", entry)
		}
	}
	for _, entry := range []string{"", "not a server", "dns.example.com", "ftp://1.1.1.1", "1.1.1.1:53"} {
		if ValidDNSServerEntry(entry) {
			t.Errorf("ValidDNSServerEntry(%q) = true, want false", entry)
		}
	}
}

func TestValidDefaultNameserverEntry(t *testing.T) {
	valid := []string{"223.5.5.5", "system", "tls://223.5.5.5:853", "https://223.5.5.5/dns-query", "udp://[2001:4860:4860::8888]:53"}
	for _, entry := range valid {
		if !ValidDefaultNameserverEntry(entry) {
			t.Errorf("ValidDefaultNameserverEntry(%q) = false, want true", entry)
		}
	}
	for _, entry := range []string{"", "dns.alidns.com", "dhcp://en0", "https://dns.alidns.com/dns-query", "not a server", "system://"} {
		if ValidDefaultNameserverEntry(entry) {
			t.Errorf("ValidDefaultNameserverEntry(%q) = true, want false", entry)
		}
	}
}

func TestDecodeDNSProfileStrictAndNormalized(t *testing.T) {
	model, err := DecodeDNSProfile(`{
		"version": 1,
		"sources": [{"id":"s1","name":"A","server":"1.1.1.1"}],
		"groups": [{"id":"g1","name":"G","sources":["s1"]}],
		"policy": {"nameserver_group":"g1"}
	}`)
	if err != nil {
		t.Fatalf("DecodeDNSProfile: %v", err)
	}
	if model.Policy.Rules == nil || len(model.Policy.Rules) != 0 {
		t.Fatalf("rules not normalized to empty slice: %#v", model.Policy.Rules)
	}
	if model.Policy.FallbackGroup != "" || model.Policy.DefaultNameserverGroup != "" || model.Policy.DirectNameserverGroup != "" {
		t.Fatalf("empty roles = %+v", model.Policy)
	}
	if diags := model.Validate(); len(diags) != 0 {
		t.Fatalf("decoded model invalid: %+v", diags)
	}
	for name, raw := range map[string]string{
		"empty":            "",
		"malformed":        `{"version":`,
		"unknown field":    `{"version":1,"bogus":true}`,
		"trailing value":   `{"version":1} {"version":1}`,
		"wrong field type": `{"version":"1"}`,
	} {
		if _, err := DecodeDNSProfile(raw); err == nil {
			t.Errorf("DecodeDNSProfile(%s) accepted invalid input", name)
		}
	}

	encoded, err := EncodeDNSProfile(model)
	if err != nil {
		t.Fatalf("EncodeDNSProfile: %v", err)
	}
	decoded, err := DecodeDNSProfile(encoded)
	if err != nil {
		t.Fatalf("DecodeDNSProfile(roundtrip): %v", err)
	}
	if got, want := mustMarshal(t, decoded), mustMarshal(t, model); got != want {
		t.Fatalf("roundtrip mismatch:\ngot:  %s\nwant: %s", got, want)
	}
}

func mustMarshal(t *testing.T, model DNSProfile) string {
	t.Helper()
	raw, err := EncodeDNSProfile(model)
	if err != nil {
		t.Fatalf("EncodeDNSProfile: %v", err)
	}
	return raw
}

func TestProfileValidateRejectsInvalidDNSModel(t *testing.T) {
	profile := Profile{
		ID:         "router",
		Name:       "router",
		SourceIDs:  []string{"vpn1"},
		RoutingID:  "rt",
		OutputMode: OutputModeInline,
	}
	if err := profile.Validate(); err != nil {
		t.Fatalf("valid profile without model: %v", err)
	}
	profile.DNSConfig = `{"version":1,"sources":[],"groups":[],"policy":{}}`
	if err := profile.Validate(); err == nil || !strings.Contains(err.Error(), "DNS model") {
		t.Fatalf("invalid DNS model error = %v", err)
	}
	encoded, err := EncodeDNSProfile(validDNSProfile())
	if err != nil {
		t.Fatalf("EncodeDNSProfile: %v", err)
	}
	profile.DNSConfig = encoded
	if err := profile.Validate(); err != nil {
		t.Fatalf("valid DNS model rejected: %v", err)
	}
}
