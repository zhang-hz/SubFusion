package dnsfusion

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
	"subfusion/internal/nodes"
)

func testBaseDNS() map[string]any {
	return map[string]any{
		"enable":             true,
		"nameserver":         []any{"https://doh.base-resolver.example.test/dns-query"},
		"default-nameserver": []any{"192.0.2.53"},
	}
}

func testBase(dns map[string]any, hosts map[string]any) domain.BaseConfig {
	base := domain.BaseConfig{}
	if dns != nil {
		base["dns"] = dns
	}
	if hosts != nil {
		base["hosts"] = hosts
	}
	return base
}

func testNode(name, server string) map[string]any {
	return map[string]any{"name": name, "type": "anytls", "server": server, "port": 443}
}

func testSnapshot(id string, dns map[string]any, hosts domain.Hosts, raws ...map[string]any) domain.SourceSnapshot {
	snapshot := domain.SourceSnapshot{SourceID: id, DNS: dns, Hosts: hosts}
	for index, raw := range raws {
		snapshot.Nodes = append(snapshot.Nodes, domain.Node{Raw: raw, SourceID: id, SourceIndex: index})
	}
	return snapshot
}

func singleSourcePlan(t *testing.T, dns map[string]any, raws ...map[string]any) (Plan, domain.Diagnostics) {
	t.Helper()
	in := DNSInput{
		Sources: []domain.SourceSnapshot{testSnapshot("src", dns, nil, raws...)},
		Base:    testBase(testBaseDNS(), nil),
	}
	plan, diags, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: unexpected error: %v\ndiagnostics: %+v", err, diags)
	}
	return plan, diags
}

func hasCode(diags domain.Diagnostics, code domain.DiagnosticCode) bool {
	for _, diag := range diags {
		if diag.Code == code {
			return true
		}
	}
	return false
}

func diagsByCode(diags domain.Diagnostics, code domain.DiagnosticCode) domain.Diagnostics {
	var out domain.Diagnostics
	for _, diag := range diags {
		if diag.Code == code {
			out = append(out, diag)
		}
	}
	return out
}

func matrixRow(plan Plan, sourceID, domainName string) (MatrixRow, bool) {
	for _, row := range plan.Matrix {
		if row.SourceID == sourceID && row.Domain == domainName {
			return row, true
		}
	}
	return MatrixRow{}, false
}

func TestDerivationPriority(t *testing.T) {
	tests := []struct {
		name       string
		dns        map[string]any
		wantOrigin domain.ResolverOrigin
		wantPolicy string
		wantServer string
	}{
		{
			name: "proxy-server-nameserver-policy hit wins",
			dns: map[string]any{
				"enable":                         true,
				"listen":                         "0.0.0.0:7874",
				"proxy-server-nameserver":        []any{"1.1.1.1"},
				"proxy-server-nameserver-policy": map[string]any{"node.a.test": []any{"9.9.9.9"}},
				"nameserver-policy":              map[string]any{"node.a.test": []any{"8.8.8.8"}},
				"nameserver":                     []any{"7.7.7.7"},
			},
			wantOrigin: domain.ResolverOriginProxyServerNameserver,
			wantPolicy: "node.a.test",
			wantServer: "9.9.9.9",
		},
		{
			name: "proxy-server-nameserver direct",
			dns: map[string]any{
				"enable":                  true,
				"proxy-server-nameserver": []any{"udp://1.1.1.1:53"},
				"nameserver-policy":       map[string]any{"node.a.test": []any{"8.8.8.8"}},
				"nameserver":              []any{"7.7.7.7"},
			},
			wantOrigin: domain.ResolverOriginProxyServerNameserver,
			wantServer: "udp://1.1.1.1:53",
		},
		{
			name: "self listen dereferences into nameserver-policy",
			dns: map[string]any{
				"enable":                  true,
				"listen":                  "0.0.0.0:7874",
				"proxy-server-nameserver": []any{"udp://127.0.0.1:7874"},
				"nameserver-policy":       map[string]any{"node.a.test": []any{"https://doh.a.test/dns-query"}},
				"nameserver":              []any{"7.7.7.7"},
			},
			wantOrigin: domain.ResolverOriginSelfDeref,
			wantPolicy: "node.a.test",
			wantServer: "https://doh.a.test/dns-query",
		},
		{
			name: "self listen falls back to nameserver",
			dns: map[string]any{
				"enable":                  true,
				"listen":                  "0.0.0.0:7874",
				"proxy-server-nameserver": []any{"udp://127.0.0.1:7874"},
				"nameserver-policy":       map[string]any{"other.a.test": []any{"8.8.8.8"}},
				"nameserver":              []any{"7.7.7.7"},
			},
			wantOrigin: domain.ResolverOriginSelfDeref,
			wantServer: "7.7.7.7",
		},
		{
			name: "nameserver-policy without proxy-server-nameserver",
			dns: map[string]any{
				"enable":            true,
				"nameserver-policy": map[string]any{"node.a.test": []any{"8.8.8.8"}},
				"nameserver":        []any{"7.7.7.7"},
			},
			wantOrigin: domain.ResolverOriginNameserverPolicy,
			wantPolicy: "node.a.test",
			wantServer: "8.8.8.8",
		},
		{
			name: "nameserver fallback",
			dns: map[string]any{
				"enable":     true,
				"nameserver": []any{"7.7.7.7"},
			},
			wantOrigin: domain.ResolverOriginNameserver,
			wantServer: "7.7.7.7",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan, _ := singleSourcePlan(t, tt.dns, testNode("hk", "node.a.test"))
			if len(plan.Policy) != 1 || plan.Policy[0].Domain != "node.a.test" {
				t.Fatalf("policy = %+v, want one node.a.test entry", plan.Policy)
			}
			if got := plan.Policy[0].Servers; !reflect.DeepEqual(got, []string{tt.wantServer}) {
				t.Fatalf("policy servers = %v, want [%s]", got, tt.wantServer)
			}
			row, ok := matrixRow(plan, "src", "node.a.test")
			if !ok {
				t.Fatalf("matrix has no node.a.test row: %+v", plan.Matrix)
			}
			if row.Origin != tt.wantOrigin {
				t.Fatalf("origin = %q, want %q", row.Origin, tt.wantOrigin)
			}
			if row.PolicyKey != tt.wantPolicy {
				t.Fatalf("policy key = %q, want %q", row.PolicyKey, tt.wantPolicy)
			}
		})
	}
}

func TestSelfListenDetection(t *testing.T) {
	tests := []struct {
		name   string
		listen string
		entry  string
		want   bool
	}{
		{"loopback on listen port", "0.0.0.0:7874", "udp://127.0.0.1:7874", true},
		{"wildcard on listen port", "127.0.0.1:7874", "udp://0.0.0.0:7874", true},
		{"ipv6 loopback", "0.0.0.0:7874", "udp://[::1]:7874", true},
		{"localhost", "0.0.0.0:7874", "udp://localhost:7874", true},
		{"tls scheme", "0.0.0.0:7874", "tls://127.0.0.1:7874", true},
		{"wrong port", "0.0.0.0:7874", "udp://127.0.0.1:7875", false},
		{"public host", "0.0.0.0:7874", "udp://192.0.2.1:7874", false},
		{"no listener", "", "udp://127.0.0.1:7874", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sd := &sourceDNS{listen: parseListen(tt.listen), nameserver: []string{"1.1.1.1"}}
			if got := sd.isSelfListen(tt.entry); got != tt.want {
				t.Fatalf("isSelfListen(%q) with listen %q = %v, want %v", tt.entry, tt.listen, got, tt.want)
			}
		})
	}
}

func TestSelfListenAddressIsNotCopied(t *testing.T) {
	dns := map[string]any{
		"enable":                  true,
		"listen":                  "0.0.0.0:7874",
		"proxy-server-nameserver": []any{"udp://127.0.0.1:7874"},
		"nameserver-policy":       map[string]any{"node.a.test": []any{"https://doh.a.test/dns-query"}},
		"nameserver":              []any{"7.7.7.7"},
	}
	plan, _ := singleSourcePlan(t, dns, testNode("hk", "node.a.test"))
	for _, server := range plan.NameServers {
		if strings.Contains(server, "127.0.0.1") || strings.Contains(server, "0.0.0.0") {
			t.Fatalf("self listener leaked into proxy-server-nameserver: %v", plan.NameServers)
		}
	}
	if !reflect.DeepEqual(plan.NameServers, []string{"https://doh.a.test/dns-query"}) {
		t.Fatalf("name servers = %v", plan.NameServers)
	}
}

func TestHostsAliasBFS(t *testing.T) {
	hosts := domain.Hosts{
		"node.a.test":  "alias.b.test",
		"alias.b.test": "alias.c.test",
		"alias.c.test": "192.0.2.10",
	}
	in := DNSInput{
		Sources: []domain.SourceSnapshot{testSnapshot("src", map[string]any{
			"enable":     true,
			"nameserver": []any{"1.1.1.1"},
		}, hosts, testNode("hk", "node.a.test"))},
		Base: testBase(testBaseDNS(), nil),
	}
	plan, diags, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v (%+v)", err, diags)
	}
	wantDomains := []string{"node.a.test", "alias.b.test", "alias.c.test"}
	if len(plan.Policy) != len(wantDomains) {
		t.Fatalf("policy = %+v, want %v", plan.Policy, wantDomains)
	}
	for i, want := range wantDomains {
		if plan.Policy[i].Domain != want {
			t.Fatalf("policy[%d] = %q, want %q", i, plan.Policy[i].Domain, want)
		}
	}
	if len(plan.NameServers) != 1 || plan.NameServers[0] != "1.1.1.1" {
		t.Fatalf("name servers = %v, want the single source resolver", plan.NameServers)
	}
}

func TestHostsAliasCycleWarns(t *testing.T) {
	hosts := domain.Hosts{"node.a.test": "loop.b.test", "loop.b.test": "node.a.test"}
	in := DNSInput{
		Sources: []domain.SourceSnapshot{testSnapshot("src", map[string]any{
			"enable":     true,
			"nameserver": []any{"1.1.1.1"},
		}, hosts, testNode("hk", "node.a.test"))},
		Base: testBase(testBaseDNS(), nil),
	}
	plan, diags, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if !hasCode(diags, CodeHostsCycle) {
		t.Fatalf("missing %s warning: %+v", CodeHostsCycle, diags)
	}
	if len(plan.Policy) != 2 {
		t.Fatalf("policy = %+v, want both chain members exactly once", plan.Policy)
	}
}

func TestResolverConflictAcrossSources(t *testing.T) {
	mk := func(id, resolver string) domain.SourceSnapshot {
		return testSnapshot(id, map[string]any{
			"enable":     true,
			"nameserver": []any{resolver},
		}, nil, testNode(id+"-hk", "node.a.test"))
	}
	in := DNSInput{
		Sources: []domain.SourceSnapshot{mk("src1", "1.1.1.1"), mk("src2", "2.2.2.2")},
		Base:    testBase(testBaseDNS(), nil),
	}
	plan, diags, err := Planner{}.Plan(context.Background(), in)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("Plan error = %v, want ErrConflict (%+v)", err, diags)
	}
	if !hasCode(diags, CodePolicyConflict) {
		t.Fatalf("missing %s diagnostic: %+v", CodePolicyConflict, diags)
	}
	if len(plan.Policy) != 0 {
		t.Fatalf("conflicting domain emitted a policy entry: %+v", plan.Policy)
	}
	row, ok := matrixRow(plan, "src1", "node.a.test")
	if !ok || !row.Conflict {
		t.Fatalf("matrix row not marked as conflict: %+v", plan.Matrix)
	}

	// Same resolver on both sources deduplicates into one policy entry.
	in.Sources = []domain.SourceSnapshot{mk("src1", "1.1.1.1"), mk("src2", "1.1.1.1")}
	plan, _, err = Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan with equal resolvers: %v", err)
	}
	if len(plan.Policy) != 1 || plan.Policy[0].Domain != "node.a.test" {
		t.Fatalf("policy = %+v, want one deduplicated entry", plan.Policy)
	}

	// A Base policy entry (legacy, ignored) cannot mask the cross-source
	// conflict: generation still fails with DNS_POLICY_CONFLICT.
	baseDNS := testBaseDNS()
	baseDNS["proxy-server-nameserver"] = []any{"1.1.1.1"}
	baseDNS["proxy-server-nameserver-policy"] = map[string]any{"node.a.test": []any{"9.9.9.9"}}
	in.Sources = []domain.SourceSnapshot{mk("src1", "1.1.1.1"), mk("src2", "2.2.2.2")}
	in.Base = testBase(baseDNS, nil)
	plan, diags, err = Planner{}.Plan(context.Background(), in)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("Plan with legacy base policy error = %v, want ErrConflict (%+v)", err, diags)
	}
	if !hasCode(diags, CodePolicyConflict) {
		t.Fatalf("missing %s diagnostic with legacy base policy: %+v", CodePolicyConflict, diags)
	}
	if len(plan.Policy) != 0 {
		t.Fatalf("conflicting domain emitted a policy entry: %+v", plan.Policy)
	}
}

func TestBaseManagedDNSServersAreIgnored(t *testing.T) {
	baseDNS := testBaseDNS()
	baseDNS["proxy-server-nameserver"] = []any{"1.1.1.1"}
	baseDNS["proxy-server-nameserver-policy"] = map[string]any{
		"z.test":      []any{"6.6.6.6"},
		"+.a.test":    []any{"5.5.5.5"},
		".other.test": []any{"4.4.4.4"},
	}
	in := DNSInput{
		Sources: []domain.SourceSnapshot{testSnapshot("src", map[string]any{
			"enable":     true,
			"nameserver": []any{"9.9.9.9"},
		}, nil, testNode("hk", "node.a.test"))},
		Base: testBase(baseDNS, nil),
	}
	plan, diags, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v (%+v)", err, diags)
	}
	// Base proxy-server DNS is owned by the generator: it never enters the plan
	// and cannot mask the source-derived resolver.
	if len(plan.Policy) != 1 || plan.Policy[0].Domain != "node.a.test" ||
		!reflect.DeepEqual(plan.Policy[0].Servers, []string{"9.9.9.9"}) {
		t.Fatalf("policy = %+v, want only the generated node.a.test entry", plan.Policy)
	}
	if !reflect.DeepEqual(plan.NameServers, []string{"9.9.9.9"}) {
		t.Fatalf("name servers = %v, want generated resolver only", plan.NameServers)
	}
	row, _ := matrixRow(plan, "src", "node.a.test")
	if row.Origin != domain.ResolverOriginNameserver || row.PolicyKey != "" ||
		!reflect.DeepEqual(row.Servers, []string{"9.9.9.9"}) {
		t.Fatalf("matrix row = %+v, want the source nameserver resolver", row)
	}
}

func TestRuntimePolicyKeysIgnored(t *testing.T) {
	dns := map[string]any{
		"enable": true,
		"nameserver-policy": map[string]any{
			"geosite:cn":  []any{"1.1.1.1"},
			"rule-set:cn": []any{"2.2.2.2"},
			"node.a.test": []any{"3.3.3.3"},
		},
		"nameserver": []any{"7.7.7.7"},
	}
	plan, diags := singleSourcePlan(t, dns, testNode("hk", "node.a.test"))
	if !hasCode(diags, CodePolicyKeyIgnored) {
		t.Fatalf("missing %s warning: %+v", CodePolicyKeyIgnored, diags)
	}
	row, _ := matrixRow(plan, "src", "node.a.test")
	if row.Origin != domain.ResolverOriginNameserverPolicy || row.PolicyKey != "node.a.test" {
		t.Fatalf("exact key should still match: %+v", row)
	}

	// A node domain that only matches runtime keys falls back to nameserver with
	// a miss warning.
	plan, diags = singleSourcePlan(t, map[string]any{
		"enable":            true,
		"nameserver-policy": map[string]any{"geosite:cn": []any{"1.1.1.1"}},
		"nameserver":        []any{"7.7.7.7"},
	}, testNode("hk", "node.b.test"))
	if !hasCode(diags, CodePolicyMiss) {
		t.Fatalf("missing %s warning: %+v", CodePolicyMiss, diags)
	}
	if len(plan.Policy) != 1 || plan.Policy[0].Servers[0] != "7.7.7.7" {
		t.Fatalf("policy = %+v, want nameserver fallback", plan.Policy)
	}
}

func TestDisabledSourceFallsBack(t *testing.T) {
	in := DNSInput{
		Sources: []domain.SourceSnapshot{testSnapshot("src", map[string]any{
			"enable": false,
		}, nil, testNode("hk", "node.a.test"))},
		Base: testBase(testBaseDNS(), nil),
	}
	plan, diags, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if len(plan.Policy) != 0 {
		t.Fatalf("disabled source produced a policy: %+v", plan.Policy)
	}
	if !hasCode(diags, CodeNoResolver) {
		t.Fatalf("missing %s warning: %+v", CodeNoResolver, diags)
	}
	row, _ := matrixRow(plan, "src", "node.a.test")
	if !row.Fallback {
		t.Fatalf("matrix row not marked fallback: %+v", row)
	}
}

func TestPreconditions(t *testing.T) {
	source := testSnapshot("src", map[string]any{
		"enable":     true,
		"nameserver": []any{"1.1.1.1"},
	}, nil, testNode("hk", "node.a.test"))

	t.Run("disabled base DNS is force enabled", func(t *testing.T) {
		in := DNSInput{
			Sources: []domain.SourceSnapshot{source},
			Base: testBase(map[string]any{
				"enable":             false,
				"nameserver":         []any{"https://doh.base.test/dns-query"},
				"default-nameserver": []any{"192.0.2.53"},
			}, nil),
		}
		plan, diags, err := Planner{}.Plan(context.Background(), in)
		if err != nil {
			t.Fatalf("Plan: %v (%+v)", err, diags)
		}
		if !plan.ForceEnable {
			t.Fatalf("ForceEnable = false, want true")
		}
		if !hasCode(diags, CodeEnableForced) {
			t.Fatalf("missing %s warning: %+v", CodeEnableForced, diags)
		}
	})

	t.Run("forced enable without nameserver fails", func(t *testing.T) {
		in := DNSInput{
			Sources: []domain.SourceSnapshot{source},
			Base: testBase(map[string]any{
				"enable":             false,
				"default-nameserver": []any{"192.0.2.53"},
			}, nil),
		}
		_, diags, err := Planner{}.Plan(context.Background(), in)
		if !errors.Is(err, ErrPrecondition) {
			t.Fatalf("Plan error = %v, want ErrPrecondition", err)
		}
		if !hasCode(diags, CodeNameserverEmpty) {
			t.Fatalf("missing %s diagnostic: %+v", CodeNameserverEmpty, diags)
		}
	})

	t.Run("missing default nameserver is derived from pure IP nameserver", func(t *testing.T) {
		in := DNSInput{
			Sources: []domain.SourceSnapshot{source},
			Base: testBase(map[string]any{
				"enable":     false,
				"nameserver": []any{"tls://192.0.2.54:853", "https://doh.base.test/dns-query"},
			}, nil),
		}
		plan, _, err := Planner{}.Plan(context.Background(), in)
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		if !reflect.DeepEqual(plan.ForceDefaultNameservers, []string{"tls://192.0.2.54:853"}) {
			t.Fatalf("ForceDefaultNameservers = %v", plan.ForceDefaultNameservers)
		}
	})

	t.Run("missing default nameserver without pure IP fails", func(t *testing.T) {
		in := DNSInput{
			Sources: []domain.SourceSnapshot{source},
			Base: testBase(map[string]any{
				"enable":             false,
				"nameserver":         []any{"https://doh.base.test/dns-query"},
				"default-nameserver": []any{},
			}, nil),
		}
		_, diags, err := Planner{}.Plan(context.Background(), in)
		if !errors.Is(err, ErrPrecondition) {
			t.Fatalf("Plan error = %v, want ErrPrecondition", err)
		}
		if !hasCode(diags, CodeDefaultNameserver) {
			t.Fatalf("missing %s diagnostic: %+v", CodeDefaultNameserver, diags)
		}
	})

	t.Run("non pure IP default nameserver fails", func(t *testing.T) {
		baseDNS := testBaseDNS()
		baseDNS["default-nameserver"] = []any{"dns.google"}
		in := DNSInput{
			Sources: []domain.SourceSnapshot{source},
			Base:    testBase(baseDNS, nil),
		}
		_, diags, err := Planner{}.Plan(context.Background(), in)
		if !errors.Is(err, ErrPrecondition) {
			t.Fatalf("Plan error = %v, want ErrPrecondition", err)
		}
		if !hasCode(diags, CodeDefaultNameserver) {
			t.Fatalf("missing %s diagnostic: %+v", CodeDefaultNameserver, diags)
		}
	})

	t.Run("respect rules requires generated proxy-server-nameserver", func(t *testing.T) {
		baseDNS := testBaseDNS()
		baseDNS["respect-rules"] = true
		// A base proxy-server-nameserver is ignored, so it cannot satisfy the
		// precondition when no source derives a resolver.
		baseDNS["proxy-server-nameserver"] = []any{"1.1.1.1"}
		baseDNS["proxy-server-nameserver-policy"] = map[string]any{"node.a.test": []any{"9.9.9.9"}}
		in := DNSInput{Base: testBase(baseDNS, nil)}
		_, diags, err := Planner{}.Plan(context.Background(), in)
		if !errors.Is(err, ErrPrecondition) {
			t.Fatalf("Plan error = %v, want ErrPrecondition", err)
		}
		if !hasCode(diags, CodePolicyPrecond) {
			t.Fatalf("missing %s diagnostic: %+v", CodePolicyPrecond, diags)
		}
	})
}

func TestHostsMerge(t *testing.T) {
	baseHosts := map[string]any{"base.test": "192.0.2.1", "shared.test": []any{"192.0.2.2"}}
	source := testSnapshot("src", map[string]any{
		"enable":     true,
		"nameserver": []any{"1.1.1.1"},
	}, domain.Hosts{
		"shared.test": "192.0.2.2",
		"src.test":    "192.0.2.3",
	}, testNode("hk", "node.a.test"))

	t.Run("merge keeps base form and source entries", func(t *testing.T) {
		in := DNSInput{Sources: []domain.SourceSnapshot{source}, Base: testBase(testBaseDNS(), baseHosts)}
		plan, _, err := Planner{}.Plan(context.Background(), in)
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		if !reflect.DeepEqual(plan.Hosts["shared.test"], []any{"192.0.2.2"}) {
			t.Fatalf("base hosts form not preserved: %#v", plan.Hosts["shared.test"])
		}
		if plan.Hosts["src.test"] != "192.0.2.3" {
			t.Fatalf("source hosts not merged: %#v", plan.Hosts)
		}
	})

	t.Run("different value fails", func(t *testing.T) {
		conflicting := testSnapshot("src", map[string]any{
			"enable":     true,
			"nameserver": []any{"1.1.1.1"},
		}, domain.Hosts{"base.test": "192.0.2.9"}, testNode("hk", "node.a.test"))
		in := DNSInput{Sources: []domain.SourceSnapshot{conflicting}, Base: testBase(testBaseDNS(), baseHosts)}
		_, diags, err := Planner{}.Plan(context.Background(), in)
		if !errors.Is(err, ErrHostsConflict) {
			t.Fatalf("Plan error = %v, want ErrHostsConflict", err)
		}
		if !hasCode(diags, CodeHostsConflict) {
			t.Fatalf("missing %s diagnostic: %+v", CodeHostsConflict, diags)
		}
	})

	t.Run("ignore policy skips source hosts", func(t *testing.T) {
		conflicting := testSnapshot("src", map[string]any{
			"enable":     true,
			"nameserver": []any{"1.1.1.1"},
		}, domain.Hosts{"base.test": "192.0.2.9", "ignored.test": "192.0.2.10"}, testNode("hk", "node.a.test"))
		in := DNSInput{
			Sources:       []domain.SourceSnapshot{conflicting},
			Base:          testBase(testBaseDNS(), baseHosts),
			HostsPolicies: map[string]domain.HostsPolicy{"src": domain.HostsPolicyIgnore},
		}
		plan, _, err := Planner{}.Plan(context.Background(), in)
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		if _, ok := plan.Hosts["ignored.test"]; ok {
			t.Fatalf("ignored source hosts leaked: %#v", plan.Hosts)
		}
	})
}

func TestMatchPolicySelection(t *testing.T) {
	entries, _ := parsePolicyMap(map[string]any{
		"+.a.test": []any{"suffix"},
		"a.test":   []any{"exact"},
		".b.test":  []any{"dot"},
	})
	hit, ok := matchPolicy("a.test", entries)
	if !ok || hit.key != "a.test" || hit.servers[0] != "exact" {
		t.Fatalf("exact match = %+v/%v", hit, ok)
	}
	hit, ok = matchPolicy("sub.a.test", entries)
	if !ok || hit.key != "+.a.test" || hit.servers[0] != "suffix" {
		t.Fatalf("suffix match = %+v/%v", hit, ok)
	}
	if hit, ok = matchPolicy("b.test", entries); ok {
		t.Fatalf(".suffix must not match the suffix domain itself: %+v", hit)
	}
	if hit, ok = matchPolicy("sub.b.test", entries); !ok || hit.key != ".b.test" {
		t.Fatalf(".suffix subdomain match = %+v/%v", hit, ok)
	}

	sorted, _ := parsePolicyMap(map[string]any{"z.test": "1", "a.test": "2"})
	if sorted[0].key != "a.test" || sorted[1].key != "z.test" {
		t.Fatalf("policy keys not sorted: %+v", sorted)
	}
}

func TestDefaultNameserverPurity(t *testing.T) {
	valid := []string{"192.0.2.53", "2001:db8::53", "system", "tls://192.0.2.53:853", "udp://127.0.0.1:53"}
	for _, entry := range valid {
		if !isPureIPDefaultNameserver(entry) {
			t.Errorf("isPureIPDefaultNameserver(%q) = false, want true", entry)
		}
	}
	invalid := []string{"", "dns.google", "dhcp://en0", "https://doh.example.test/dns-query"}
	for _, entry := range invalid {
		if isPureIPDefaultNameserver(entry) {
			t.Errorf("isPureIPDefaultNameserver(%q) = true, want false", entry)
		}
	}
}

func TestPlanDeterministic(t *testing.T) {
	in := DNSInput{
		Sources: []domain.SourceSnapshot{
			testSnapshot("src1", map[string]any{
				"enable":                  true,
				"listen":                  "0.0.0.0:7874",
				"proxy-server-nameserver": []any{"udp://127.0.0.1:7874"},
				"nameserver-policy": map[string]any{
					"node.b.test": []any{"https://doh.b.test/dns-query"},
				},
				"nameserver": []any{"1.1.1.1"},
			}, domain.Hosts{"node.a.test": "node.b.test"}, testNode("hk", "node.a.test")),
		},
		Base: testBase(testBaseDNS(), nil),
	}
	first, _, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	second, _, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("planner output is not deterministic")
	}
}

// --- fixture integration -----------------------------------------------------

type fixtureSource struct {
	ID    string
	Raw   map[string]any
	DNS   map[string]any
	Hosts map[string]any
}

func loadFixture(t *testing.T, name string) fixtureSource {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "fixtures", name)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(content, &raw); err != nil {
		t.Fatalf("decode fixture %s: %v", name, err)
	}
	source := fixtureSource{ID: strings.TrimSuffix(name, ".yaml"), Raw: raw}
	source.DNS, _ = raw["dns"].(map[string]any)
	source.Hosts, _ = raw["hosts"].(map[string]any)
	return source
}

func fixtureSnapshot(t *testing.T, source fixtureSource) domain.SourceSnapshot {
	t.Helper()
	snapshot := domain.SourceSnapshot{
		SourceID: source.ID,
		DNS:      source.DNS,
	}
	if len(source.Hosts) > 0 {
		snapshot.Hosts = domain.Hosts(source.Hosts)
	}
	proxies, ok := source.Raw["proxies"].([]any)
	if !ok {
		t.Fatalf("fixture %s has no proxies sequence", source.ID)
	}
	for index, item := range proxies {
		raw, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("fixture %s proxy %d is not a mapping", source.ID, index)
		}
		snapshot.Nodes = append(snapshot.Nodes, domain.Node{Raw: raw, SourceID: source.ID, SourceIndex: index})
	}
	return snapshot
}

func TestFixturesVPN1VPN2(t *testing.T) {
	vpn1 := fixtureSnapshot(t, loadFixture(t, "vpn1.yaml"))
	vpn2 := fixtureSnapshot(t, loadFixture(t, "vpn2.yaml"))
	in := DNSInput{
		Sources: []domain.SourceSnapshot{vpn1, vpn2},
		Base:    testBase(testBaseDNS(), nil),
	}
	plan, diags, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v\ndiagnostics: %+v", err, diags)
	}
	if len(diags) != 0 {
		t.Fatalf("fixture plan produced diagnostics: %+v", diags)
	}

	wantPolicy := []string{
		"vpn1-node-01.example.test",
		"vpn1-node-02.example.test",
		"vpn1-node-03.example.test",
		"vpn1-pool-a.example.test",
		"vpn2-node-01.example.test",
		"vpn2-node-02.example.test",
		"vpn2-node-03.example.test",
		"vpn2-pool-b.example.test",
	}
	if len(plan.Policy) != len(wantPolicy) {
		t.Fatalf("policy = %+v, want %v", plan.Policy, wantPolicy)
	}
	for i, want := range wantPolicy {
		if plan.Policy[i].Domain != want {
			t.Fatalf("policy[%d] = %q, want %q", i, plan.Policy[i].Domain, want)
		}
	}
	wantServers := map[string][]string{
		"vpn1-node-01.example.test": {"https://doh-node.vpn1-resolver.example.test/dns-query"},
		"vpn1-node-02.example.test": {"https://doh-node.vpn1-resolver.example.test/dns-query"},
		"vpn1-node-03.example.test": {"https://doh-node.vpn1-resolver.example.test/dns-query"},
		"vpn1-pool-a.example.test":  {"https://doh-node.vpn1-resolver.example.test/dns-query"},
		"vpn2-node-01.example.test": {"https://doh.vpn2-resolver.example.test/dns-query"},
		"vpn2-node-02.example.test": {"https://doh.vpn2-resolver.example.test/dns-query"},
		"vpn2-node-03.example.test": {"https://doh.vpn2-resolver.example.test/dns-query"},
		"vpn2-pool-b.example.test":  {"https://doh.vpn2-resolver.example.test/dns-query"},
	}
	for _, entry := range plan.Policy {
		if !reflect.DeepEqual(entry.Servers, wantServers[entry.Domain]) {
			t.Fatalf("policy %q servers = %v, want %v", entry.Domain, entry.Servers, wantServers[entry.Domain])
		}
	}
	wantNameServers := []string{
		"https://doh-node.vpn1-resolver.example.test/dns-query",
		"https://doh.vpn2-resolver.example.test/dns-query",
	}
	if !reflect.DeepEqual(plan.NameServers, wantNameServers) {
		t.Fatalf("name servers = %v, want %v", plan.NameServers, wantNameServers)
	}

	// vpn1 resolves by self-listen dereference into nameserver-policy, vpn2 by
	// nameserver fallback.
	origins := map[string]domain.ResolverOrigin{}
	for _, row := range plan.Matrix {
		origins[row.Domain] = row.Origin
	}
	for _, domainName := range wantPolicy[:4] {
		if origins[domainName] != domain.ResolverOriginSelfDeref {
			t.Fatalf("%s origin = %q, want self-deref", domainName, origins[domainName])
		}
	}
	for _, domainName := range wantPolicy[4:] {
		if origins[domainName] != domain.ResolverOriginNameserver {
			t.Fatalf("%s origin = %q, want nameserver", domainName, origins[domainName])
		}
	}

	wantHosts := []string{
		"vpn1-edge.example.test",
		"vpn1-node-01.example.test",
		"vpn2-edge.example.test",
		"vpn2-node-03.example.test",
	}
	if len(plan.Hosts) != len(wantHosts) {
		t.Fatalf("hosts = %#v, want keys %v", plan.Hosts, wantHosts)
	}
	for _, key := range wantHosts {
		if _, ok := plan.Hosts[key]; !ok {
			t.Fatalf("hosts key %q missing: %#v", key, plan.Hosts)
		}
	}

	if len(plan.Scopes) != 2 {
		t.Fatalf("scopes = %+v, want one per source", plan.Scopes)
	}
	if plan.Scopes[0].SourceID != "vpn1" || plan.Scopes[0].Origin != domain.ResolverOriginSelfDeref ||
		!reflect.DeepEqual(plan.Scopes[0].Domains, wantPolicy[:4]) {
		t.Fatalf("vpn1 scope = %+v", plan.Scopes[0])
	}
	if plan.Scopes[1].SourceID != "vpn2" || plan.Scopes[1].Origin != domain.ResolverOriginNameserver ||
		!reflect.DeepEqual(plan.Scopes[1].Domains, wantPolicy[4:]) {
		t.Fatalf("vpn2 scope = %+v", plan.Scopes[1])
	}
}

func TestPolicyMissAndLoopWarnings(t *testing.T) {
	t.Run("self listen dereference loop warns and falls back", func(t *testing.T) {
		dns := map[string]any{
			"enable":                  true,
			"listen":                  "0.0.0.0:7874",
			"proxy-server-nameserver": []any{"udp://127.0.0.1:7874"},
			"nameserver-policy":       map[string]any{"node.a.test": []any{"udp://127.0.0.1:7874"}},
			"nameserver":              []any{"7.7.7.7"},
		}
		plan, diags := singleSourcePlan(t, dns, testNode("hk", "node.a.test"))
		if !hasCode(diags, CodeSelfDerefLoop) {
			t.Fatalf("missing %s warning: %+v", CodeSelfDerefLoop, diags)
		}
		if len(plan.Policy) != 1 || !reflect.DeepEqual(plan.Policy[0].Servers, []string{"7.7.7.7"}) {
			t.Fatalf("policy = %+v, want nameserver fallback", plan.Policy)
		}
	})

	t.Run("proxy-server-nameserver-policy without list is ignored", func(t *testing.T) {
		dns := map[string]any{
			"enable":                         true,
			"proxy-server-nameserver-policy": map[string]any{"node.a.test": []any{"9.9.9.9"}},
			"nameserver-policy":              map[string]any{"node.a.test": []any{"8.8.8.8"}},
			"nameserver":                     []any{"7.7.7.7"},
		}
		plan, diags := singleSourcePlan(t, dns, testNode("hk", "node.a.test"))
		if !hasCode(diags, CodePolicyPrecond) {
			t.Fatalf("missing %s warning: %+v", CodePolicyPrecond, diags)
		}
		row, _ := matrixRow(plan, "src", "node.a.test")
		if row.Origin != domain.ResolverOriginNameserverPolicy || !reflect.DeepEqual(row.Servers, []string{"8.8.8.8"}) {
			t.Fatalf("row = %+v, want nameserver-policy resolver", row)
		}
	})
}

func TestServerTagRewrite(t *testing.T) {
	sourceRaw := map[string]any{"name": "来源节点", "type": "ss", "server": "node.a.test", "port": 443}
	snapshot := testSnapshot("src", map[string]any{
		"enable": true,
		"nameserver": []any{
			"https://doh.a.test/dns-query#来源节点",
			"https://doh.b.test/dns-query#RULES",
			"https://doh.c.test/dns-query#h3=true",
			"https://doh.d.test/dns-query#香港节点",
		},
	}, nil, sourceRaw)
	pool := domain.NodePool{
		Nodes: []domain.Node{{
			Raw:         map[string]any{"name": "[VPN1] 香港 01"},
			FinalName:   "[VPN1] 香港 01",
			SourceID:    "src",
			SourceIndex: 0,
			Fingerprint: nodes.Fingerprint(sourceRaw),
		}},
		BaseNodes: []domain.Node{{Raw: map[string]any{"name": "Base Static"}, FinalName: "Base Static"}},
	}
	baseDNS := testBaseDNS()
	in := DNSInput{
		Sources:    []domain.SourceSnapshot{snapshot},
		Base:       testBase(baseDNS, nil),
		Pool:       &pool,
		GroupNames: []string{"香港节点"},
	}
	plan, diags, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v (%+v)", err, diags)
	}
	if len(plan.Policy) != 1 {
		t.Fatalf("policy = %+v, want one generated entry", plan.Policy)
	}
	wantGenerated := []string{
		"https://doh.a.test/dns-query#[VPN1] 香港 01",
		"https://doh.b.test/dns-query#RULES",
		"https://doh.c.test/dns-query#h3=true",
		"https://doh.d.test/dns-query#香港节点",
	}
	if got := plan.Policy[0].Servers; !reflect.DeepEqual(got, wantGenerated) {
		t.Fatalf("generated policy servers = %v, want %v", got, wantGenerated)
	}

	// An unresolvable tag fails generation with an REF_GROUP diagnostic.
	snapshot.DNS = map[string]any{"enable": true, "nameserver": []any{"https://doh.a.test/q#missing-group"}}
	in.Sources = []domain.SourceSnapshot{snapshot}
	_, diags, err = Planner{}.Plan(context.Background(), in)
	if !errors.Is(err, ErrServerTag) {
		t.Fatalf("Plan error = %v, want ErrServerTag (%+v)", err, diags)
	}
	found := false
	for _, diag := range diags {
		if diag.Code == "REF_GROUP" && diag.Severity == domain.SeverityError {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing REF_GROUP diagnostic: %+v", diags)
	}
}

func TestNameServersUnionComesFromGeneratedPolicy(t *testing.T) {
	baseDNS := testBaseDNS()
	baseDNS["proxy-server-nameserver"] = []any{"1.1.1.1"}
	baseDNS["proxy-server-nameserver-policy"] = map[string]any{
		"+.a.test":    []any{"5.5.5.5"},
		".other.test": []any{"4.4.4.4"},
		"z.test":      []any{"6.6.6.6"},
	}
	in := DNSInput{
		Sources: []domain.SourceSnapshot{
			testSnapshot("src-a", map[string]any{
				"enable":     true,
				"nameserver": []any{"9.9.9.9"},
			}, nil, testNode("hk", "node.a.test")),
			testSnapshot("src-b", map[string]any{
				"enable":     true,
				"nameserver": []any{"8.8.8.8"},
			}, nil, testNode("jp", "node.b.test")),
		},
		Base: testBase(baseDNS, nil),
	}
	plan, _, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	want := []string{"9.9.9.9", "8.8.8.8"}
	if !reflect.DeepEqual(plan.NameServers, want) {
		t.Fatalf("name servers = %v, want generated union %v", plan.NameServers, want)
	}
}

func TestPolicyMissAggregatedPerSource(t *testing.T) {
	// AirportA-like source: the self-listening proxy-server-nameserver dereferences
	// through a nameserver-policy that only scopes +.ts.net, so no node domain
	// hits it. Every node domain must still get an exact policy entry pointing
	// at the source nameserver, and all misses collapse into one warning.
	sourceNameservers := []string{
		"https://zone.example.test:8443/dns-query/token-secret",
		"https://radar.example.test/dns-query",
	}
	var raws []map[string]any
	wantDomains := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		domainName := fmt.Sprintf("fz%02dra.node.example.test", i)
		wantDomains = append(wantDomains, domainName)
		raws = append(raws, testNode(fmt.Sprintf("node-%02d", i), domainName))
	}
	dns := map[string]any{
		"enable": true,
		"listen": "0.0.0.0:7874",
		// Two self-listen entries record the same miss twice; aggregation must
		// count domains, not dereference attempts.
		"proxy-server-nameserver": []any{"udp://127.0.0.1:7874", "udp://localhost:7874"},
		"nameserver-policy":       map[string]any{"+.ts.net": []any{"100.100.100.100"}},
		"nameserver":              []any{sourceNameservers[0], sourceNameservers[1]},
	}
	in := DNSInput{
		Sources: []domain.SourceSnapshot{testSnapshot("AirportA", dns, nil, raws...)},
		Base:    testBase(testBaseDNS(), nil),
	}
	plan, diags, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v (%+v)", err, diags)
	}
	if len(diags) != 1 {
		t.Fatalf("diagnostics = %+v, want exactly the aggregated warning", diags)
	}
	misses := diagsByCode(diags, CodePolicyMiss)
	if len(misses) != 1 {
		t.Fatalf("got %d %s warnings, want 1: %+v", len(misses), CodePolicyMiss, diags)
	}
	diag := misses[0]
	if diag.Severity != domain.SeverityWarning || diag.Scope != domain.ScopeDNS {
		t.Fatalf("diagnostic = %+v, want a DNS warning", diag)
	}
	for _, want := range []string{
		"10 node domain(s)",
		wantDomains[0],
		wantDomains[4],
		"and 5 more",
		"exact proxy-server-nameserver-policy entry",
		"documented fallback rather than a DNS scope failure",
		"https://zone.example.test:8443",
		"https://radar.example.test",
	} {
		if !strings.Contains(diag.Message, want) {
			t.Fatalf("message %q does not contain %q", diag.Message, want)
		}
	}
	for _, secret := range []string{"token-secret", "dns-query"} {
		if strings.Contains(diag.Message, secret) || strings.Contains(fmt.Sprint(diag.Location), secret) {
			t.Fatalf("diagnostic leaks the DoH path %q: %+v", secret, diag)
		}
	}
	if !strings.Contains(diag.Hint, "nameserver-policy") || !strings.Contains(diag.Hint, "suffix") {
		t.Fatalf("hint = %q, want a nameserver-policy key hint", diag.Hint)
	}
	if got := diag.Location["source"]; got != "AirportA" {
		t.Fatalf("location source = %v, want AirportA", got)
	}
	if got := diag.Location["origin"]; got != string(domain.ResolverOriginSelfDeref) {
		t.Fatalf("location origin = %v, want self-deref", got)
	}
	if got := diag.Location["domain_count"]; got != 10 {
		t.Fatalf("location domain_count = %v, want 10", got)
	}
	samples, ok := diag.Location["domains"].([]string)
	if !ok || len(samples) != 5 || samples[0] != wantDomains[0] || samples[4] != wantDomains[4] {
		t.Fatalf("location domains = %#v, want the first five samples", diag.Location["domains"])
	}
	resolvers, ok := diag.Location["resolvers"].([]string)
	if !ok || !reflect.DeepEqual(resolvers, []string{"https://zone.example.test:8443", "https://radar.example.test"}) {
		t.Fatalf("location resolvers = %#v, want the redacted source nameservers", diag.Location["resolvers"])
	}

	// The generated policy is unchanged: one exact key per node domain, all
	// pointing at the raw source nameserver entries.
	if len(plan.Policy) != len(wantDomains) {
		t.Fatalf("policy = %+v, want %d exact entries", plan.Policy, len(wantDomains))
	}
	for i, want := range wantDomains {
		if plan.Policy[i].Domain != want {
			t.Fatalf("policy[%d] = %q, want %q", i, plan.Policy[i].Domain, want)
		}
		if !reflect.DeepEqual(plan.Policy[i].Servers, sourceNameservers) {
			t.Fatalf("policy %q servers = %v, want %v", want, plan.Policy[i].Servers, sourceNameservers)
		}
	}
	if !reflect.DeepEqual(plan.NameServers, sourceNameservers) {
		t.Fatalf("name servers = %v, want %v", plan.NameServers, sourceNameservers)
	}

	// Every row keeps its resolver derivation and none is marked fallback.
	if len(plan.Matrix) != len(wantDomains) {
		t.Fatalf("matrix rows = %d, want %d", len(plan.Matrix), len(wantDomains))
	}
	for _, row := range plan.Matrix {
		if row.Fallback {
			t.Fatalf("matrix row fallback changed: %+v", row)
		}
		if row.Origin != domain.ResolverOriginSelfDeref {
			t.Fatalf("matrix row origin = %q, want self-deref: %+v", row.Origin, row)
		}
	}
}

func TestPolicyMissSilentWithoutSourcePolicy(t *testing.T) {
	// Without a nameserver-policy the nameserver fallback is the documented
	// normal derivation; it must not warn per domain.
	dns := map[string]any{
		"enable":                  true,
		"listen":                  "0.0.0.0:7874",
		"proxy-server-nameserver": []any{"udp://127.0.0.1:7874"},
		"nameserver":              []any{"https://doh.a.test/dns-query"},
	}
	plan, diags := singleSourcePlan(t, dns, testNode("hk", "node.a.test"), testNode("jp", "node.b.test"))
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %+v, want none", diags)
	}
	if len(plan.Policy) != 2 {
		t.Fatalf("policy = %+v, want exact entries for both node domains", plan.Policy)
	}
	for _, entry := range plan.Policy {
		if !reflect.DeepEqual(entry.Servers, []string{"https://doh.a.test/dns-query"}) {
			t.Fatalf("policy %q servers = %v, want the source nameserver", entry.Domain, entry.Servers)
		}
	}
	for _, row := range plan.Matrix {
		if row.Fallback || row.Origin != domain.ResolverOriginSelfDeref {
			t.Fatalf("matrix row = %+v, want a non-fallback self-deref row", row)
		}
	}
}

func TestPolicyMissAggregatedPerSourceAndReason(t *testing.T) {
	selfDerefSource := testSnapshot("src-self", map[string]any{
		"enable":                  true,
		"listen":                  "0.0.0.0:7874",
		"proxy-server-nameserver": []any{"udp://127.0.0.1:7874"},
		"nameserver-policy":       map[string]any{"+.ts.net": []any{"100.100.100.100"}},
		"nameserver":              []any{"https://doh.self.test/dns-query"},
	}, nil,
		testNode("a", "node.a.test"), testNode("b", "node.b.test"), testNode("c", "node.c.test"))
	fallbackSource := testSnapshot("src-fallback", map[string]any{
		"enable":            true,
		"nameserver-policy": map[string]any{"+.ts.net": []any{"100.100.100.100"}},
		"nameserver":        []any{"https://doh.fallback.test/dns-query"},
	}, nil,
		testNode("d", "node.d.test"), testNode("e", "node.e.test"))
	in := DNSInput{
		Sources: []domain.SourceSnapshot{selfDerefSource, fallbackSource},
		Base:    testBase(testBaseDNS(), nil),
	}
	plan, diags, err := Planner{}.Plan(context.Background(), in)
	if err != nil {
		t.Fatalf("Plan: %v (%+v)", err, diags)
	}
	misses := diagsByCode(diags, CodePolicyMiss)
	if len(misses) != 2 {
		t.Fatalf("got %d %s warnings, want one per source and reason: %+v", len(misses), CodePolicyMiss, diags)
	}
	want := []struct {
		source    string
		origin    domain.ResolverOrigin
		count     int
		resolvers []string
	}{
		{"src-self", domain.ResolverOriginSelfDeref, 3, []string{"https://doh.self.test"}},
		{"src-fallback", domain.ResolverOriginNameserver, 2, []string{"https://doh.fallback.test"}},
	}
	for i, expected := range want {
		diag := misses[i]
		if got := diag.Location["source"]; got != expected.source {
			t.Fatalf("warning %d source = %v, want %q", i, got, expected.source)
		}
		if got := diag.Location["origin"]; got != string(expected.origin) {
			t.Fatalf("warning %d origin = %v, want %q", i, got, expected.origin)
		}
		if got := diag.Location["domain_count"]; got != expected.count {
			t.Fatalf("warning %d domain_count = %v, want %d", i, got, expected.count)
		}
		if got := diag.Location["resolvers"]; !reflect.DeepEqual(got, expected.resolvers) {
			t.Fatalf("warning %d resolvers = %v, want %v", i, got, expected.resolvers)
		}
	}
	// Both sources still contribute exact policy entries.
	if len(plan.Policy) != 5 {
		t.Fatalf("policy = %+v, want five exact entries", plan.Policy)
	}
}

func TestDiagnosticServerRedaction(t *testing.T) {
	tests := []struct {
		name  string
		entry string
		want  string
	}{
		{"doH path token and credentials dropped", "https://user:pass@dns.example.test:8443/query/token?x=1#RULES", "https://dns.example.test:8443"},
		{"doH default port stays out", "https://dns.example.test/dns-query", "https://dns.example.test"},
		{"fragment dropped from doT", "tls://dns.example.test:853#RULES", "tls://dns.example.test:853"},
		{"plain udp entry kept", "udp://192.0.2.53:53", "udp://192.0.2.53:53"},
		{"system kept", "system", "system"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := diagnosticServer(tt.entry); got != tt.want {
				t.Fatalf("diagnosticServer(%q) = %q, want %q", tt.entry, got, tt.want)
			}
		})
	}

	long := "https://" + strings.Repeat("a", 200) + ".example.test/dns-query"
	truncated := diagnosticServer(long)
	if runes := []rune(truncated); len(runes) != maxDiagnosticServerRunes+1 || !strings.HasSuffix(truncated, "…") {
		t.Fatalf("long server = %q, want %d runes plus an ellipsis", truncated, maxDiagnosticServerRunes)
	}

	servers, remaining := diagnosticServerList([]string{
		"udp://1.1.1.1", "udp://2.2.2.2", "udp://3.3.3.3", "udp://4.4.4.4", "udp://1.1.1.1",
	})
	if !reflect.DeepEqual(servers, []string{"udp://1.1.1.1", "udp://2.2.2.2", "udp://3.3.3.3"}) || remaining != 1 {
		t.Fatalf("diagnosticServerList = %v/%d, want three servers and one omitted", servers, remaining)
	}
}

func TestPolicyMissFallbackTargetsExcludeSelfListener(t *testing.T) {
	// The direct nameserver-policy fallback must report the resolver actually
	// written into the generated policy, not the raw nameserver list that still
	// contains the source's own listener.
	dns := map[string]any{
		"enable":            true,
		"listen":            "0.0.0.0:7874",
		"nameserver-policy": map[string]any{"+.other.test": []any{"100.100.100.100"}},
		"nameserver":        []any{"udp://127.0.0.1:7874", "https://doh.fallback.test/dns-query"},
	}
	plan, diags := singleSourcePlan(t, dns, testNode("hk", "node.a.test"))
	misses := diagsByCode(diags, CodePolicyMiss)
	if len(misses) != 1 {
		t.Fatalf("got %d %s warnings, want 1: %+v", len(misses), CodePolicyMiss, diags)
	}
	resolvers, ok := misses[0].Location["resolvers"].([]string)
	if !ok || !reflect.DeepEqual(resolvers, []string{"https://doh.fallback.test"}) {
		t.Fatalf("location resolvers = %#v, want only the effective fallback", misses[0].Location["resolvers"])
	}
	if !reflect.DeepEqual(plan.Policy[0].Servers, []string{"https://doh.fallback.test/dns-query"}) {
		t.Fatalf("policy servers = %v, want the effective fallback", plan.Policy[0].Servers)
	}
}
