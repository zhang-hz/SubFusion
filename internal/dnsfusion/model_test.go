package dnsfusion

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

func fullDNSModel() domain.DNSProfile {
	return domain.DNSProfile{
		Version: 1,
		Sources: []domain.DNSSource{
			{ID: "ali", Name: "AliDNS", Server: "https://dns.alidns.com/dns-query"},
			{ID: "dnspod", Name: "DNSPod", Server: "https://doh.pub/dns-query"},
			{ID: "cf", Name: "Cloudflare", Server: "https://1.1.1.1/dns-query"},
			{ID: "ip", Name: "IP", Server: "223.5.5.5"},
			{ID: "cf2", Name: "Cloudflare Alt", Server: "tls://1.0.0.1:853"},
		},
		Groups: []domain.DNSGroup{
			{ID: "domestic", Name: "Domestic", Sources: []string{"dnspod", "ali"}},
			{ID: "foreign", Name: "Foreign", Sources: []string{"cf", "cf2"}},
			{ID: "pure", Name: "Pure IP", Sources: []string{"ip"}},
			{ID: "doh", Name: "DoH Hostname", Sources: []string{"ali"}},
		},
		Policy: domain.DNSPolicy{
			NameserverGroup:        "domestic",
			FallbackGroup:          "foreign",
			DefaultNameserverGroup: "pure",
			DirectNameserverGroup:  "domestic",
			Rules: []domain.DNSRule{
				{Kind: domain.DNSRuleKindDomain, Value: "exact.example.com", Group: "domestic"},
				{Kind: domain.DNSRuleKindSuffixPlus, Value: "plus.example.com", Group: "domestic"},
				{Kind: domain.DNSRuleKindSuffixDot, Value: "dot.example.com", Group: "foreign"},
				{Kind: domain.DNSRuleKindGeosite, Value: "cn", Group: "domestic"},
				{Kind: domain.DNSRuleKindRuleSet, Value: "my-set", Group: "foreign"},
			},
		},
	}
}

func TestCompileModelExpandsRolesAndRules(t *testing.T) {
	model := fullDNSModel()
	compiled, diags, err := CompileModel(model, map[string]bool{"my-set": true})
	if err != nil {
		t.Fatalf("CompileModel: %v (diags %+v)", err, diags)
	}
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	wantNameserver := []string{"https://doh.pub/dns-query", "https://dns.alidns.com/dns-query"}
	if !reflect.DeepEqual(compiled.Nameserver, wantNameserver) {
		t.Fatalf("nameserver = %v, want %v", compiled.Nameserver, wantNameserver)
	}
	wantFallback := []string{"https://1.1.1.1/dns-query", "tls://1.0.0.1:853"}
	if !reflect.DeepEqual(compiled.Fallback, wantFallback) {
		t.Fatalf("fallback = %v, want %v", compiled.Fallback, wantFallback)
	}
	if !reflect.DeepEqual(compiled.DefaultNameserver, []string{"223.5.5.5"}) {
		t.Fatalf("default-nameserver = %v", compiled.DefaultNameserver)
	}
	if !reflect.DeepEqual(compiled.DirectNameserver, wantNameserver) {
		t.Fatalf("direct-nameserver = %v, want %v", compiled.DirectNameserver, wantNameserver)
	}
	wantPolicy := []domain.PolicyEntry{
		{Domain: "exact.example.com", Servers: wantNameserver},
		{Domain: "+.plus.example.com", Servers: wantNameserver},
		{Domain: ".dot.example.com", Servers: wantFallback},
		{Domain: "geosite:cn", Servers: wantNameserver},
		{Domain: "rule-set:my-set", Servers: wantFallback},
	}
	if !reflect.DeepEqual(compiled.Policy, wantPolicy) {
		t.Fatalf("policy = %+v, want %+v", compiled.Policy, wantPolicy)
	}
}

func TestCompileModelOmitsEmptyOptionalRoles(t *testing.T) {
	model := domain.DNSProfile{
		Version: 1,
		Sources: []domain.DNSSource{{ID: "s1", Name: "S1", Server: "https://dns.alidns.com/dns-query"}},
		Groups:  []domain.DNSGroup{{ID: "g1", Name: "G1", Sources: []string{"s1"}}},
		Policy:  domain.DNSPolicy{NameserverGroup: "g1"},
	}
	compiled, _, err := CompileModel(model, nil)
	if err != nil {
		t.Fatalf("CompileModel: %v", err)
	}
	if len(compiled.Nameserver) != 1 {
		t.Fatalf("nameserver = %v", compiled.Nameserver)
	}
	if compiled.Fallback != nil || compiled.DefaultNameserver != nil || compiled.DirectNameserver != nil {
		t.Fatalf("optional roles not omitted: %+v", compiled)
	}
	if compiled.Policy != nil {
		t.Fatalf("policy not omitted: %+v", compiled.Policy)
	}
}

func TestCompileModelRuleSetRequiresBaseProvider(t *testing.T) {
	model := fullDNSModel()
	if _, _, err := CompileModel(model, nil); !errors.Is(err, ErrDNSModel) {
		t.Fatalf("CompileModel(missing provider) = %v, want ErrDNSModel", err)
	}
	_, diags, _ := CompileModel(model, map[string]bool{"other": true})
	found := false
	for _, diag := range diags {
		if diag.Code == domain.CodeDNSModelInvalid && diag.Location["field"] == "model.policy.rules[4].value" &&
			strings.Contains(diag.Message, "unknown Base rule-provider") {
			found = true
		}
	}
	if !found {
		t.Fatalf("rule-set missing diagnostics = %+v", diags)
	}
}

func TestCompileModelDefaultNameserverMustBePureIP(t *testing.T) {
	model := fullDNSModel()
	// The pure-IP default group is replaced by a DoH group holding a hostname.
	model.Policy.DefaultNameserverGroup = "doh"
	_, diags, err := CompileModel(model, map[string]bool{"my-set": true})
	if !errors.Is(err, ErrDNSModel) {
		t.Fatalf("CompileModel(non-IP default) = %v, want ErrDNSModel", err)
	}
	found := false
	for _, diag := range diags {
		if diag.Location["field"] == "model.policy.default_nameserver_group" &&
			strings.Contains(diag.Message, "pure IP") {
			found = true
		}
	}
	if !found {
		t.Fatalf("default-nameserver diagnostics = %+v", diags)
	}
}

func TestCompileModelRejectsInvalidModels(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*domain.DNSProfile)
		field  string
	}{
		{
			name:   "missing nameserver group",
			mutate: func(m *domain.DNSProfile) { m.Policy.NameserverGroup = "" },
			field:  "model.policy.nameserver_group",
		},
		{
			name:   "unknown group reference",
			mutate: func(m *domain.DNSProfile) { m.Policy.FallbackGroup = "ghost" },
			field:  "model.policy.fallback_group",
		},
		{
			name: "duplicate policy key",
			mutate: func(m *domain.DNSProfile) {
				m.Policy.Rules = append(m.Policy.Rules, domain.DNSRule{Kind: domain.DNSRuleKindDomain, Value: "exact.example.com", Group: "domestic"})
			},
			field: "model.policy.rules[5].value",
		},
		{
			name:   "invalid source server",
			mutate: func(m *domain.DNSProfile) { m.Sources[0].Server = "not a server" },
			field:  "model.sources[0].server",
		},
		{
			name:   "geoip rule kind",
			mutate: func(m *domain.DNSProfile) { m.Policy.Rules[0].Kind = "geoip" },
			field:  "model.policy.rules[0].kind",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := fullDNSModel()
			tc.mutate(&model)
			compiled, diags, err := CompileModel(model, map[string]bool{"my-set": true})
			if !errors.Is(err, ErrDNSModel) {
				t.Fatalf("err = %v, want ErrDNSModel", err)
			}
			if len(compiled.Nameserver) != 0 || len(compiled.Policy) != 0 {
				t.Fatalf("failed compile returned partial data: %+v", compiled)
			}
			found := false
			for _, diag := range diags {
				if diag.Code == domain.CodeDNSModelInvalid && diag.Location["field"] == tc.field {
					found = true
				}
			}
			if !found {
				t.Fatalf("diagnostics %+v missing field %s", diags, tc.field)
			}
		})
	}
}

func TestRuleProviderNames(t *testing.T) {
	base := map[string]any{
		"rule-providers": map[string]any{
			"my-set": map[string]any{"type": "http"},
			"other":  map[string]any{"type": "file"},
		},
	}
	names := RuleProviderNames(base)
	if len(names) != 2 || !names["my-set"] || !names["other"] {
		t.Fatalf("RuleProviderNames = %v", names)
	}
	if got := RuleProviderNames(map[string]any{"rule-providers": []any{"broken"}}); len(got) != 0 {
		t.Fatalf("malformed rule-providers returned %v", got)
	}
	if got := RuleProviderNames(nil); len(got) != 0 {
		t.Fatalf("nil base returned %v", got)
	}
}
