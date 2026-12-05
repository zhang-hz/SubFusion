package source

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "fixtures", name)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return content
}

// parseSource parses fixture-style content through ParseFor and requires
// success.
func parseSource(t *testing.T, src domain.Source, content string) domain.SourceSnapshot {
	t.Helper()
	snapshot, err := NewParser().ParseFor(context.Background(), src, []byte(content))
	if err != nil {
		t.Fatalf("ParseFor(%s): %v", src.ID, err)
	}
	return snapshot
}

// firstDiagnosticCode returns the first diagnostic code of a parse error.
func firstDiagnosticCode(t *testing.T, err error) domain.DiagnosticCode {
	t.Helper()
	diags := AsDiagnostics(err)
	if len(diags) == 0 {
		t.Fatalf("error %v carries no diagnostics", err)
	}
	return diags[0].Code
}

func TestParseFixtureVPN1(t *testing.T) {
	snapshot := parseSource(t, domain.Source{ID: "vpn1", Format: domain.SourceFormatAuto}, string(readFixture(t, "vpn1.yaml")))
	if snapshot.SourceID != "vpn1" {
		t.Errorf("SourceID = %q", snapshot.SourceID)
	}
	if len(snapshot.Nodes) != 4 {
		t.Fatalf("nodes = %d, want 4", len(snapshot.Nodes))
	}
	for _, node := range snapshot.Nodes {
		if node.SourceID != "vpn1" {
			t.Errorf("node %v SourceID = %q", node.Raw["name"], node.SourceID)
		}
	}
	if got := snapshot.Nodes[0].Raw["name"]; got != "🇭🇰 香港 01" {
		t.Errorf("first node name = %v", got)
	}
	if got := snapshot.Nodes[0].Raw["type"]; got != "anytls" {
		t.Errorf("first node type = %v", got)
	}
	if got := snapshot.Nodes[2].Raw["dialer-proxy"]; got != "🇭🇰 香港 01" {
		t.Errorf("dialer-proxy = %v", got)
	}
	if snapshot.Nodes[0].Raw["password"] != "vpn1-fake-password-01" {
		t.Errorf("raw fields not preserved: %+v", snapshot.Nodes[0].Raw)
	}
	pseudo := snapshot.Nodes[3]
	if pseudo.Raw["server"] != "192.0.2.99" {
		t.Errorf("pseudo node server = %v", pseudo.Raw["server"])
	}
	if len(pseudo.Domains) != 0 {
		t.Errorf("IP node domains = %v, want empty", pseudo.Domains)
	}
	if len(snapshot.Nodes[0].Domains) != 1 || snapshot.Nodes[0].Domains[0] != "vpn1-node-01.example.test" {
		t.Errorf("node domains = %v", snapshot.Nodes[0].Domains)
	}
	if snapshot.DNS == nil || snapshot.DNS["enable"] != true {
		t.Errorf("dns = %+v", snapshot.DNS)
	}
	if len(snapshot.Hosts) != 2 {
		t.Errorf("hosts = %+v", snapshot.Hosts)
	}
	for _, section := range []string{"mixed-port", "mode", "sniffer", "proxy-groups", "rules"} {
		if !containsString(snapshot.IgnoredSections, section) {
			t.Errorf("ignored sections = %v, missing %q", snapshot.IgnoredSections, section)
		}
	}
	if len(snapshot.Diagnostics) != 0 {
		t.Errorf("unexpected diagnostics = %+v", snapshot.Diagnostics)
	}

	stats := SnapshotStats(snapshot)
	if stats.NodeCount != 4 {
		t.Errorf("stats node count = %d", stats.NodeCount)
	}
	if stats.NodeTypes["anytls"] != 3 || stats.NodeTypes["ss"] != 1 {
		t.Errorf("stats node types = %+v", stats.NodeTypes)
	}
	if len(stats.Domains) != 3 {
		t.Errorf("stats domains = %v", stats.Domains)
	}
	if stats.Hosts != 2 {
		t.Errorf("stats hosts = %d", stats.Hosts)
	}
}

func TestParseFixtureVPN2(t *testing.T) {
	snapshot := parseSource(t, domain.Source{ID: "vpn2", Format: domain.SourceFormatAuto}, string(readFixture(t, "vpn2.yaml")))
	if len(snapshot.Nodes) != 3 {
		t.Fatalf("nodes = %d, want 3", len(snapshot.Nodes))
	}
	for _, section := range []string{"sniffer", "proxy-groups", "rules"} {
		if !containsString(snapshot.IgnoredSections, section) {
			t.Errorf("ignored sections = %v, missing %q", snapshot.IgnoredSections, section)
		}
	}
	if snapshot.DNS == nil {
		t.Error("dns not parsed")
	}
	if len(snapshot.Hosts) != 2 {
		t.Errorf("hosts = %+v", snapshot.Hosts)
	}
}

func TestParseYAMLStrictErrors(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		wantCode domain.DiagnosticCode
		wantLine int
	}{
		{
			name:     "duplicate top-level key",
			content:  "proxies: []\nproxies: []\n",
			wantCode: CodeYAML,
			wantLine: 2,
		},
		{
			name: "duplicate nested key",
			content: `proxies:
  - name: n
    type: ss
    server: a.example.test
    port: 1
    cipher: aes-128-gcm
    password: p
    password: q
`,
			wantCode: CodeYAML,
		},
		{
			name: "multiple documents",
			content: `proxies:
  - {name: n, type: ss, server: a.example.test, port: 1, cipher: aes-128-gcm, password: p}
---
proxies: []
`,
			wantCode: CodeYAML,
		},
		{
			name:     "top-level sequence",
			content:  "- a\n- b\n",
			wantCode: CodeStruct,
		},
		{
			name:     "top-level scalar",
			content:  "just some text\n",
			wantCode: CodeStruct,
		},
		{
			name:     "proxies is a mapping",
			content:  "proxies:\n  name: n\n",
			wantCode: CodeStruct,
		},
		{
			name:     "proxy item is a scalar",
			content:  "proxies:\n  - just-a-string\n",
			wantCode: CodeStruct,
		},
		{
			name:     "proxies null",
			content:  "proxies:\n",
			wantCode: CodeNoProxies,
		},
		{
			name: "provider only",
			content: `proxy-providers:
  p:
    type: file
    path: x.yaml
`,
			wantCode: CodeProviderOnly,
		},
		{
			name:     "empty proxies with providers",
			content:  "proxies: []\nproxy-providers: {}\n",
			wantCode: CodeProviderOnly,
		},
		{
			name:     "no proxies",
			content:  "dns:\n  enable: true\n",
			wantCode: CodeNoProxies,
		},
		{
			name:     "empty content",
			content:  "  \n\t\n",
			wantCode: CodeEmpty,
		},
		{
			name:     "invalid yaml",
			content:  "proxies: [\n",
			wantCode: CodeYAML,
		},
		{
			name:     "non-string mapping key",
			content:  "proxies: []\n1: x\n",
			wantCode: CodeYAML,
		},
		{
			name:     "dns is not a mapping",
			content:  "proxies:\n  - {name: n}\ndns: []\n",
			wantCode: CodeStruct,
		},
	}
	parser := NewParser()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snapshot, err := parser.Parse(context.Background(), []byte(tt.content))
			if err == nil {
				t.Fatalf("Parse succeeded with %d nodes, want error", len(snapshot.Nodes))
			}
			var parseErr *ParseError
			if !errors.As(err, &parseErr) {
				t.Fatalf("error = %T %v, want *ParseError", err, err)
			}
			diags := parseErr.Diagnostics
			if len(diags) == 0 {
				t.Fatalf("no diagnostics in %v", err)
			}
			if diags[0].Code != tt.wantCode {
				t.Errorf("code = %q, want %q (error: %v)", diags[0].Code, tt.wantCode, err)
			}
			if tt.wantLine != 0 {
				if line, _ := diags[0].Location["line"].(int); line != tt.wantLine {
					t.Errorf("line = %v, want %d", diags[0].Location["line"], tt.wantLine)
				}
			}
			for _, diag := range diags {
				if diag.Severity != domain.SeverityError || diag.Scope != domain.ScopeSource {
					t.Errorf("diagnostic = %+v", diag)
				}
			}
		})
	}
}

func TestParseYAMLAliasCycle(t *testing.T) {
	content := "proxies: &p\n  - &node {name: n, type: ss, server: a.example.test, port: 1, cipher: aes-128-gcm, password: p, loop: *node}\n"
	_, err := NewParser().Parse(context.Background(), []byte(content))
	if err == nil {
		t.Fatal("Parse accepted an alias cycle")
	}
	if code := firstDiagnosticCode(t, err); code != CodeYAML {
		t.Errorf("code = %q, want %q", code, CodeYAML)
	}
}

func TestParseYAMLWarningsAndAliases(t *testing.T) {
	content := `proxies:
  - &node {name: n, type: ss, server: a.example.test, port: 1, cipher: aes-128-gcm, password: p}
  - *node
proxy-providers:
  p:
    type: file
    path: x.yaml
Proxy: []
`
	snapshot := parseSource(t, domain.Source{ID: "s", Format: domain.SourceFormatYAML}, content)
	if len(snapshot.Nodes) != 2 {
		t.Fatalf("nodes = %d, want 2 (alias resolved)", len(snapshot.Nodes))
	}
	if snapshot.Nodes[1].Raw["name"] != "n" {
		t.Errorf("alias node raw = %+v", snapshot.Nodes[1].Raw)
	}
	if !containsString(snapshot.IgnoredSections, "proxy-providers") || !containsString(snapshot.IgnoredSections, "Proxy") {
		t.Errorf("ignored sections = %v", snapshot.IgnoredSections)
	}
	codes := make(map[domain.DiagnosticCode]int)
	for _, diag := range snapshot.Diagnostics {
		if diag.Severity != domain.SeverityWarning {
			t.Errorf("diagnostic = %+v, want warning", diag)
		}
		codes[diag.Code]++
	}
	if codes[CodeProviderOnly] != 1 || codes[CodeYAML] != 1 {
		t.Errorf("warning codes = %v", codes)
	}
}

func TestParsePreservesUnknownFields(t *testing.T) {
	content := `proxies:
  - name: n
    type: tailscale
    custom-alpha: true
    nested:
      keep: [1, 2, 3]
dns:
  enable: true
hosts:
  alias.example.test: target.example.test
`
	snapshot := parseSource(t, domain.Source{ID: "s", Format: domain.SourceFormatAuto}, content)
	raw := snapshot.Nodes[0].Raw
	if raw["custom-alpha"] != true {
		t.Errorf("unknown field lost: %+v", raw)
	}
	nested, _ := raw["nested"].(map[string]any)
	if nested == nil || nested["keep"] == nil {
		t.Errorf("nested unknown field lost: %+v", raw["nested"])
	}
	if snapshot.Hosts["alias.example.test"] != "target.example.test" {
		t.Errorf("hosts = %+v", snapshot.Hosts)
	}
}

func TestParsePlainLinkSubscription(t *testing.T) {
	content := `# subscription comment
vless://11111111-1111-1111-1111-111111111111@a.example.test:443?type=ws&security=tls&path=%2Fws#Node A

trojan://password@b.example.test:443?sni=b.example.test#Node B
`
	snapshot := parseSource(t, domain.Source{ID: "sub", Format: domain.SourceFormatAuto}, content)
	if len(snapshot.Nodes) != 2 {
		t.Fatalf("nodes = %d, want 2", len(snapshot.Nodes))
	}
	names := []string{snapshot.Nodes[0].Raw["name"].(string), snapshot.Nodes[1].Raw["name"].(string)}
	if names[0] != "Node A" || names[1] != "Node B" {
		t.Errorf("names = %v", names)
	}
	for _, node := range snapshot.Nodes {
		if node.SourceID != "sub" {
			t.Errorf("node SourceID = %q", node.SourceID)
		}
	}
	if len(snapshot.Nodes[0].Domains) != 1 || snapshot.Nodes[0].Domains[0] != "a.example.test" {
		t.Errorf("domains = %v", snapshot.Nodes[0].Domains)
	}
}

func TestParseBase64LinkSubscription(t *testing.T) {
	links := strings.Join([]string{
		"vless://22222222-2222-2222-2222-222222222222@c.example.test:443?security=tls#Node C",
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:pw")) + "@d.example.test:8388#Node D",
	}, "\n")
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		t.Run(encoding.EncodeToString([]byte("x"))[0:1], func(t *testing.T) {
			content := encoding.EncodeToString([]byte(links))
			snapshot := parseSource(t, domain.Source{ID: "sub", Format: domain.SourceFormatAuto}, content)
			if len(snapshot.Nodes) != 2 {
				t.Fatalf("nodes = %d, want 2", len(snapshot.Nodes))
			}
		})
	}
	// Explicit links format also accepts the base64 wrapper.
	content := base64.StdEncoding.EncodeToString([]byte(links))
	snapshot := parseSource(t, domain.Source{ID: "sub", Format: domain.SourceFormatLinks}, content)
	if len(snapshot.Nodes) != 2 {
		t.Errorf("explicit links base64 nodes = %d", len(snapshot.Nodes))
	}
}

func TestParseLinkErrors(t *testing.T) {
	content := "vless://33333333-3333-3333-3333-333333333333@e.example.test:443#Node E\nnot-a-link\n"
	snapshot, err := NewParser().ParseFor(context.Background(), domain.Source{ID: "sub", Format: domain.SourceFormatLinks}, []byte(content))
	if err == nil {
		t.Fatalf("ParseFor succeeded with %+v", snapshot.Nodes)
	}
	diags := AsDiagnostics(err)
	if len(diags) != 1 {
		t.Fatalf("diagnostics = %+v, want one", diags)
	}
	if diags[0].Code != CodeLink || diags[0].Severity != domain.SeverityError {
		t.Errorf("diagnostic = %+v", diags[0])
	}
	if line, _ := diags[0].Location["line"].(int); line != 2 {
		t.Errorf("line = %v, want 2", diags[0].Location["line"])
	}

	// A base64 subscription with one invalid link reports it per line instead
	// of a generic YAML/structure error.
	valid := "vless://44444444-4444-4444-4444-444444444444@f.example.test:443#Node F"
	wrapped := base64.StdEncoding.EncodeToString([]byte(valid + "\nnot-a-link\n"))
	_, err = NewParser().Parse(context.Background(), []byte(wrapped))
	diags = AsDiagnostics(err)
	if len(diags) != 1 || diags[0].Code != CodeLink {
		t.Fatalf("base64 invalid link diags = %+v", diags)
	}
	if line, _ := diags[0].Location["line"].(int); line != 2 {
		t.Errorf("base64 subscription line = %v, want 2", diags[0].Location["line"])
	}

	// An unknown scheme is a link error, not a YAML error.
	_, err = NewParser().Parse(context.Background(), []byte("http://example.com/sub\n"))
	if code := firstDiagnosticCode(t, err); code != CodeLink {
		t.Errorf("unknown scheme code = %q, want %q", code, CodeLink)
	}
}

func TestParseFormats(t *testing.T) {
	parser := NewParser()
	if _, err := parser.ParseFor(context.Background(), domain.Source{ID: "s", Format: domain.SourceFormatYAML}, []byte("vless://uuid@host:443#n\n")); err == nil {
		t.Fatal("yaml format accepted a link subscription")
	} else if code := firstDiagnosticCode(t, err); code != CodeStruct {
		t.Errorf("yaml format code = %q, want %q", code, CodeStruct)
	}
	if _, err := parser.ParseFor(context.Background(), domain.Source{ID: "s", Format: domain.SourceFormatLinks}, []byte("proxies: []\n")); err == nil {
		t.Fatal("links format accepted a YAML document")
	} else if code := firstDiagnosticCode(t, err); code != CodeLink {
		t.Errorf("links format code = %q, want %q", code, CodeLink)
	}
	if _, err := parser.ParseFor(context.Background(), domain.Source{ID: "s", Format: domain.SourceFormat("magic")}, []byte("proxies: []\n")); err == nil {
		t.Fatal("invalid format accepted")
	} else if code := firstDiagnosticCode(t, err); code != CodeFormat {
		t.Errorf("format code = %q, want %q", code, CodeFormat)
	}
}

func TestParseBOMAndCRLF(t *testing.T) {
	content := "\xEF\xBB\xBFproxies:\r\n  - name: n\r\n    type: ss\r\n    server: a.example.test\r\n    port: 1\r\n    cipher: aes-128-gcm\r\n    password: p\r\n"
	snapshot := parseSource(t, domain.Source{ID: "s"}, content)
	if len(snapshot.Nodes) != 1 {
		t.Fatalf("nodes = %d, want 1", len(snapshot.Nodes))
	}
}

func TestParseContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewParser().Parse(ctx, []byte("proxies: []\n")); err == nil {
		t.Fatal("Parse with canceled context succeeded")
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
