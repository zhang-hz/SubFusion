package nodes

import (
	"strings"
	"testing"

	"subfusion/internal/domain"
)

func TestRewriteDNSServers(t *testing.T) {
	names := map[string]string{
		"旧节点": "[VPN1] 新节点",
		"组名":  "🚀 节点选择",
	}
	servers := []string{
		"https://dns.example.test/dns-query#旧节点",
		"8.8.8.8#RULES",
		"tls://1.1.1.1:853#h3=true",
		"https://dns.example.test/dns-query#en0",
		"udp://1.1.1.1:53#组名",
		"https://mozilla.cloudflare-dns.com/dns-query#组名&h3=true",
		"https://dns.example.test/dns-query#%E6%97%A7%E8%8A%82%E7%82%B9",
		"114.114.114.114",
	}
	rewritten, diags := RewriteDNSServers(servers, names)
	if len(diags) != 0 {
		t.Fatalf("diags = %+v", diags)
	}
	want := []string{
		"https://dns.example.test/dns-query#[VPN1] 新节点",
		"8.8.8.8#RULES",
		"tls://1.1.1.1:853#h3=true",
		"https://dns.example.test/dns-query#en0",
		"udp://1.1.1.1:53#🚀 节点选择",
		"https://mozilla.cloudflare-dns.com/dns-query#🚀 节点选择&h3=true",
		"https://dns.example.test/dns-query#[VPN1] 新节点",
		"114.114.114.114",
	}
	if strings.Join(rewritten, "\n") != strings.Join(want, "\n") {
		t.Errorf("rewritten =\n%v\nwant\n%v", rewritten, want)
	}
}

func TestRewriteDNSServersMissingTarget(t *testing.T) {
	servers := []string{
		"https://dns.example.test/dns-query#不存在",
		"tls://1.1.1.1:853#也不存在",
	}
	rewritten, diags := RewriteDNSServers(servers, map[string]string{"known": "final"})
	if len(rewritten) != 2 || rewritten[0] != servers[0] {
		t.Errorf("rewritten = %v", rewritten)
	}
	if len(diags) != 1 {
		t.Fatalf("diags = %+v", diags)
	}
	if diags[0].Code != CodeRefGroup || diags[0].Severity != domain.SeverityError {
		t.Errorf("diag = %+v", diags[0])
	}
	missing, _ := diags[0].Location["missing"].([]string)
	if len(missing) != 2 {
		t.Errorf("missing = %v", missing)
	}
}

func TestNameTable(t *testing.T) {
	exit := testNode("落地", "exit.example.test")
	chain := testNode("入口", "chain.example.test")
	chain["dialer-proxy"] = "落地"
	sources := []domain.SourceSnapshot{testSnapshot("a", exit, chain)}
	pool, _, err := applyPipeline(t, NodeInput{
		Sources:  sources,
		Prefixes: map[string]string{"a": "[A] "},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	table := NameTable(sources, pool)
	if got := table["落地"]; got != "[A] 落地" {
		t.Errorf("table[落地] = %q", got)
	}
	if got := table["入口"]; got != "[A] 入口" {
		t.Errorf("table[入口] = %q", got)
	}
	// The table feeds the DNS reference rewriting contract.
	if _, diags := RewriteDNSServers([]string{"https://dns.example.test/dns-query#落地"}, table); len(diags) != 0 {
		t.Errorf("DNS rewrite with name table diags = %+v", diags)
	}
}

func TestRewriteDNSServersKeepsFinalNames(t *testing.T) {
	// A DNS tag that already carries a final name must not be reported missing.
	rewritten, diags := RewriteDNSServers(
		[]string{"https://dns.example.test/dns-query#[VPN1] 新节点"},
		map[string]string{"旧节点": "[VPN1] 新节点"},
	)
	if len(diags) != 0 {
		t.Errorf("diags = %+v", diags)
	}
	if rewritten[0] != "https://dns.example.test/dns-query#[VPN1] 新节点" {
		t.Errorf("rewritten = %v", rewritten)
	}
}
