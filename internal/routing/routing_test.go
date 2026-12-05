package routing

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

func boolPtr(b bool) *bool    { return &b }
func strPtr(s string) *string { return &s }

func testNode(name, sourceID string, sourceIndex int, raw map[string]any) domain.Node {
	if raw == nil {
		raw = map[string]any{}
	}
	raw["name"] = name
	if sourceID != "" {
		raw["source_id"] = sourceID
	}
	return domain.Node{Raw: raw, SourceID: sourceID, SourceIndex: sourceIndex, FinalName: name}
}

func testBaseNode(name string, raw map[string]any) domain.Node {
	node := testNode(name, "", -1, raw)
	return node
}

// testPool builds a stable pool with two profile sources and one base node.
func testPool() domain.NodePool {
	return domain.NodePool{
		Nodes: []domain.Node{
			testNode("🇭🇰 香港 01", "vpn1", 0, map[string]any{"type": "anytls", "server": "vpn1-node-01.example.test", "port": 35101}),
			testNode("🇯🇵 日本 01", "vpn1", 0, map[string]any{"type": "anytls", "server": "vpn1-node-03.example.test", "port": 35103}),
			testNode("🇸🇬 新加坡 01", "vpn2", 1, map[string]any{"type": "ss", "server": "vpn2-node-02.example.test", "port": 35202}),
			testNode("🇺🇸 美国 01", "vpn2", 1, map[string]any{"type": "ss", "server": "vpn2-node-03.example.test", "port": 35203}),
		},
		BaseNodes: []domain.Node{
			testBaseNode("🏠 家庭节点", map[string]any{"type": "ss", "server": "base-node.example.test", "port": 9}),
		},
	}
}

func testCompileInput() CompileInput {
	return CompileInput{
		Pool:        testPool(),
		OutputMode:  domain.OutputModeInline,
		SourceOrder: []string{"vpn1", "vpn2"},
		SourceNames: map[string]string{"vpn1": "VPN1", "vpn2": "VPN2"},
	}
}

func mustParse(t *testing.T, yaml string) domain.Routing {
	t.Helper()
	model, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return model
}

func mustCompile(t *testing.T, model domain.Routing, in CompileInput) CompiledRouting {
	t.Helper()
	compiled, err := Compiler{}.Compile(context.Background(), model, in)
	if err != nil {
		t.Fatalf("Compile: %v\n%+v", err, compiled.Diagnostics)
	}
	return compiled
}

func selectGroup(name string, members ...domain.Member) domain.Group {
	return domain.Group{Name: name, Type: domain.GroupTypeSelect, Members: members}
}

func findGroup(t *testing.T, compiled CompiledRouting, name string) CompiledGroup {
	t.Helper()
	for _, group := range compiled.Groups {
		if group.Name == name {
			return group
		}
	}
	t.Fatalf("group %q not compiled: %+v", name, compiled.Groups)
	return CompiledGroup{}
}

func TestParseFixtureNativeRouting(t *testing.T) {
	path := filepath.Join("..", "..", "testdata", "fixtures", "native-routing.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	model, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse fixture: %v", err)
	}
	if model.Version != 1 {
		t.Fatalf("version = %d", model.Version)
	}
	if len(model.Groups) != 9 {
		t.Fatalf("groups = %d, want 9", len(model.Groups))
	}
	if len(model.Rulesets) != 4 {
		t.Fatalf("rulesets = %d, want 4", len(model.Rulesets))
	}
	if len(model.Rules) != 4 {
		t.Fatalf("rules = %d, want 4", len(model.Rules))
	}
	if !model.CompileOptions.EnableRules || !model.CompileOptions.OverwriteBaseRules {
		t.Fatalf("compile options = %+v, want defaults", model.CompileOptions)
	}
	nodeSelector := model.Groups[0].Members[5]
	if kind, ok := nodeSelector.Kind(); !ok || kind != domain.MemberGroupID || nodeSelector.Value() != "0-1" {
		t.Fatalf("group_id member not parsed: %+v", nodeSelector)
	}
	insertSelector := model.Groups[0].Members[6]
	if kind, ok := insertSelector.Kind(); !ok || kind != domain.MemberInsertGroupID || insertSelector.Value() != "0" {
		t.Fatalf("insert_group_id member not parsed: %+v", insertSelector)
	}
}

func TestParseStrict(t *testing.T) {
	valid := "version: 1\ngroups:\n  - name: g\n    type: select\n    members:\n      - all: true\nrules:\n  - \"MATCH,g\"\n"
	if _, err := Parse([]byte(valid)); err != nil {
		t.Fatalf("Parse valid document: %v", err)
	}

	tests := []struct {
		name string
		yaml string
		want string
	}{
		{"empty", "   \n", "empty"},
		{"unknown top level field", "version: 1\nextra: true\n", "field extra not found"},
		{"unknown group field", "version: 1\ngroups:\n  - {name: g, type: select, members: [{all: true}], bogus: 1}\n", "field bogus not found"},
		{"unknown member field", "version: 1\ngroups:\n  - {name: g, type: select, members: [{regex: x}]}\n", "field regex not found"},
		{"missing version", "groups: []\n", "version 0"},
		{"unsupported version", "version: 2\n", "version 2"},
		{"multiple documents", "version: 1\n---\nversion: 1\n", "single YAML document"},
		{"top level sequence", "- version: 1\n", "cannot unmarshal"},
		{"duplicate mapping key", "version: 1\nversion: 1\n", "already defined"},
		{"member with two keys", "version: 1\ngroups:\n  - name: g\n    type: select\n    members:\n      - {all: true, match: HK}\n",
			"exactly one key"},
		{"unknown group reference", "version: 1\ngroups:\n  - {name: g, type: select, members: [{ref: missing}]}\n", "unknown group"},
		{"group cycle", "version: 1\ngroups:\n  - {name: a, type: select, members: [{ref: b}]}\n  - {name: b, type: select, members: [{ref: a}]}\n", "cycle"},
		{"duplicate group name", "version: 1\ngroups:\n  - {name: a, type: select, members: [{all: true}]}\n  - {name: a, type: select, members: [{all: true}]}\n", "duplicate group name"},
		{"group type invalid", "version: 1\ngroups:\n  - {name: a, type: smart, members: [{all: true}]}\n", "unsupported type"},
		{"select with url", "version: 1\ngroups:\n  - {name: a, type: select, url: \"https://example.test/204\", members: [{all: true}]}\n", "must not set"},
		{"url-test without url", "version: 1\ngroups:\n  - {name: a, type: url-test, members: [{all: true}]}\n", "requires url"},
		{"ruleset with two sources", "version: 1\ngroups:\n  - {name: a, type: select, members: [{all: true}]}\nrulesets:\n  - {group: a, geosite: cn, geoip: CN}\n", "exactly one"},
		{"ruleset unknown group", "version: 1\ngroups:\n  - {name: a, type: select, members: [{all: true}]}\nrulesets:\n  - {group: missing, geosite: cn}\n", "unknown group"},
		{"multiple MATCH", "version: 1\nrules:\n  - \"MATCH,DIRECT\"\n  - \"MATCH,DIRECT\"\n", "exactly one"},
		{"MATCH not last", "version: 1\nrules:\n  - \"MATCH,DIRECT\"\n  - \"DOMAIN,x.test,DIRECT\"\n", "must be the last"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml))
			if err == nil {
				t.Fatalf("Parse succeeded, want error containing %q", tt.want)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Parse error %q does not contain %q", err.Error(), tt.want)
			}
			var validation *ValidationError
			if !errors.As(err, &validation) || len(validation.Diagnostics) == 0 {
				t.Fatalf("error does not carry diagnostics: %v", err)
			}
			if validation.Diagnostics[0].Code != CodeSchema {
				t.Fatalf("diagnostic code = %q, want %q", validation.Diagnostics[0].Code, CodeSchema)
			}
		})
	}
}

func TestParseCompileDefaults(t *testing.T) {
	model := mustParse(t, "version: 1\nrules:\n  - \"MATCH,DIRECT\"\n")
	if !model.CompileOptions.EnableRules || !model.CompileOptions.OverwriteBaseRules {
		t.Fatalf("compile defaults lost: %+v", model.CompileOptions)
	}
	explicit := mustParse(t, "version: 1\ncompile_options:\n  enable_rules: false\nrules: []\n")
	if explicit.CompileOptions.EnableRules {
		t.Fatalf("explicit enable_rules=false lost")
	}
	if !explicit.CompileOptions.OverwriteBaseRules {
		t.Fatalf("omitted overwrite_base_rules lost its default")
	}
}

func TestCompileGroupExpansion(t *testing.T) {
	model := domain.NewRouting()
	model.CompileOptions.EnableRules = false
	model.Groups = []domain.Group{
		selectGroup("all", domain.Member{All: boolPtr(true)}),
		selectGroup("hk", domain.Member{Match: strPtr("香港")}),
		{Name: "url", Type: domain.GroupTypeURLTest, URL: "https://cp.example.test/204",
			Members: []domain.Member{{Match: strPtr("香港|日本")}}},
		selectGroup("group-id", domain.Member{GroupID: strPtr("0-1")}),
		selectGroup("group-id-exclude", domain.Member{GroupID: strPtr("!0")}),
		selectGroup("base", domain.Member{GroupID: strPtr("-1")}),
		selectGroup("insert", domain.Member{InsertGroupID: strPtr("0")}),
		selectGroup("source", domain.Member{SourceGroup: strPtr("VPN2")}),
		selectGroup("type", domain.Member{NodeType: strPtr("ss")}),
		selectGroup("port", domain.Member{Port: strPtr("35101,35202-35203")}),
		selectGroup("server", domain.Member{Server: strPtr("vpn2")}),
		selectGroup("refs", domain.Member{Ref: strPtr("hk")}, domain.Member{Literal: strPtr("DIRECT")}),
		selectGroup("dedupe", domain.Member{Match: strPtr("香港")}, domain.Member{Match: strPtr("香港 01")}),
	}
	compiled := mustCompile(t, model, testCompileInput())
	for _, diag := range compiled.Diagnostics {
		if diag.Severity == domain.SeverityError {
			t.Fatalf("unexpected error diagnostic: %+v", diag)
		}
	}

	allNames := []string{"🇭🇰 香港 01", "🇯🇵 日本 01", "🇸🇬 新加坡 01", "🇺🇸 美国 01", "🏠 家庭节点"}
	if got := findGroup(t, compiled, "all").Proxies; !reflect.DeepEqual(got, allNames) {
		t.Fatalf("all = %v, want %v", got, allNames)
	}
	if got := findGroup(t, compiled, "hk").Proxies; !reflect.DeepEqual(got, []string{"🇭🇰 香港 01"}) {
		t.Fatalf("hk = %v", got)
	}
	if got := findGroup(t, compiled, "url").Proxies; !reflect.DeepEqual(got, []string{"🇭🇰 香港 01", "🇯🇵 日本 01"}) {
		t.Fatalf("url = %v", got)
	}
	// group_id "0-1" iterates the stable pool order, not the selector order.
	sourceNodes := []string{"🇭🇰 香港 01", "🇯🇵 日本 01", "🇸🇬 新加坡 01", "🇺🇸 美国 01"}
	if got := findGroup(t, compiled, "group-id").Proxies; !reflect.DeepEqual(got, sourceNodes) {
		t.Fatalf("group-id = %v, want %v", got, sourceNodes)
	}
	// "!0" starts from every source group except source 0.
	if got := findGroup(t, compiled, "group-id-exclude").Proxies; !reflect.DeepEqual(got, []string{"🇸🇬 新加坡 01", "🇺🇸 美国 01"}) {
		t.Fatalf("group-id-exclude = %v", got)
	}
	if got := findGroup(t, compiled, "base").Proxies; !reflect.DeepEqual(got, []string{"🏠 家庭节点"}) {
		t.Fatalf("base = %v", got)
	}
	if got := findGroup(t, compiled, "insert").Proxies; !reflect.DeepEqual(got, []string{"🏠 家庭节点"}) {
		t.Fatalf("insert = %v", got)
	}
	if got := findGroup(t, compiled, "source").Proxies; !reflect.DeepEqual(got, []string{"🇸🇬 新加坡 01", "🇺🇸 美国 01"}) {
		t.Fatalf("source = %v", got)
	}
	sourceNodesSS := []string{"🇸🇬 新加坡 01", "🇺🇸 美国 01", "🏠 家庭节点"}
	if got := findGroup(t, compiled, "type").Proxies; !reflect.DeepEqual(got, sourceNodesSS) {
		t.Fatalf("type = %v", got)
	}
	if got := findGroup(t, compiled, "port").Proxies; !reflect.DeepEqual(got, []string{"🇭🇰 香港 01", "🇸🇬 新加坡 01", "🇺🇸 美国 01"}) {
		t.Fatalf("port = %v", got)
	}
	if got := findGroup(t, compiled, "server").Proxies; !reflect.DeepEqual(got, []string{"🇸🇬 新加坡 01", "🇺🇸 美国 01"}) {
		t.Fatalf("server = %v", got)
	}
	if got := findGroup(t, compiled, "refs").Proxies; !reflect.DeepEqual(got, []string{"hk", "DIRECT"}) {
		t.Fatalf("refs = %v", got)
	}
	if got := findGroup(t, compiled, "dedupe").Proxies; !reflect.DeepEqual(got, []string{"🇭🇰 香港 01"}) {
		t.Fatalf("dedupe = %v", got)
	}

	urlGroup := findGroup(t, compiled, "url")
	if urlGroup.Interval != 0 || urlGroup.Map()["interval"] != 300 {
		t.Fatalf("url-test interval default not rendered: %+v", urlGroup.Map())
	}
	if urlGroup.Map()["url"] != "https://cp.example.test/204" {
		t.Fatalf("url option missing: %+v", urlGroup.Map())
	}
}

func TestCompileEmptyGroupFallsBackToDirect(t *testing.T) {
	model := domain.NewRouting()
	model.Groups = []domain.Group{
		{Name: "hk", Type: domain.GroupTypeSelect, Members: []domain.Member{{Match: strPtr("no-such-node")}}},
	}
	model.Rules = []domain.Rule{"MATCH,hk"}
	compiled := mustCompile(t, model, testCompileInput())
	group := findGroup(t, compiled, "hk")
	if !reflect.DeepEqual(group.Proxies, []string{"DIRECT"}) {
		t.Fatalf("empty group proxies = %v, want [DIRECT]", group.Proxies)
	}
	found := false
	for _, diag := range compiled.Diagnostics {
		if diag.Code == CodeGroupEmpty && diag.Severity == domain.SeverityWarning {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing %s warning: %+v", CodeGroupEmpty, compiled.Diagnostics)
	}
}

func compileError(t *testing.T, model domain.Routing, in CompileInput) (*ValidationError, domain.Diagnostics) {
	t.Helper()
	compiled, err := Compiler{}.Compile(context.Background(), model, in)
	if err == nil {
		t.Fatalf("Compile succeeded, want error")
	}
	var validation *ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("error is not *ValidationError: %v", err)
	}
	return validation, compiled.Diagnostics
}

func TestCompileMemberErrors(t *testing.T) {
	base := func(groups ...domain.Group) domain.Routing {
		model := domain.NewRouting()
		model.Groups = groups
		model.Rules = []domain.Rule{"MATCH,first"}
		return model
	}

	t.Run("invalid match regexp", func(t *testing.T) {
		model := base(selectGroup("first", domain.Member{Match: strPtr("(")}))
		_, diags := compileError(t, model, testCompileInput())
		assertCode(t, diags, CodeMember)
	})
	t.Run("literal not builtin", func(t *testing.T) {
		model := base(selectGroup("first", domain.Member{Literal: strPtr("MyProxy")}))
		_, diags := compileError(t, model, testCompileInput())
		assertCode(t, diags, CodeMember)
	})
	t.Run("group id out of range", func(t *testing.T) {
		model := base(selectGroup("first", domain.Member{GroupID: strPtr("0-2")}))
		_, diags := compileError(t, model, testCompileInput())
		assertCode(t, diags, CodeMember)
	})
	t.Run("insert group id beyond base segment", func(t *testing.T) {
		model := base(selectGroup("first", domain.Member{InsertGroupID: strPtr("1")}))
		_, diags := compileError(t, model, testCompileInput())
		assertCode(t, diags, CodeMember)
	})
	t.Run("invalid port", func(t *testing.T) {
		model := base(selectGroup("first", domain.Member{Port: strPtr("70000")}))
		_, diags := compileError(t, model, testCompileInput())
		assertCode(t, diags, CodeMember)
	})
	t.Run("models with cycles are rejected", func(t *testing.T) {
		model := base(
			selectGroup("a", domain.Member{Ref: strPtr("b")}),
			selectGroup("b", domain.Member{Ref: strPtr("a")}),
		)
		_, diags := compileError(t, model, testCompileInput())
		assertCode(t, diags, CodeCycle)
	})
	t.Run("models with invalid group types are rejected", func(t *testing.T) {
		invalid := domain.Routing{Version: 1, Groups: []domain.Group{{Name: "first", Type: "smart",
			Members: []domain.Member{{All: boolPtr(true)}}}}}
		_, diags := compileError(t, invalid, testCompileInput())
		assertCode(t, diags, CodeGroupType)
	})
}

func TestSelectorParsing(t *testing.T) {
	selected, err := parseGroupIDSpec("0-1,!1", 3)
	if err != nil {
		t.Fatalf("parseGroupIDSpec: %v", err)
	}
	if !selected[0] || selected[1] || selected[2] {
		t.Fatalf("group_id selection = %v", selected)
	}
	selected, err = parseGroupIDSpec("!1", 3)
	if err != nil {
		t.Fatalf("parseGroupIDSpec exclusion only: %v", err)
	}
	if !selected[0] || selected[1] || !selected[2] {
		t.Fatalf("exclusion-only selection = %v", selected)
	}
	if _, err := parseGroupIDSpec("0-3", 3); err == nil {
		t.Fatalf("out-of-range group_id accepted")
	}

	inserted, err := parseInsertGroupIDSpec("0")
	if err != nil || !inserted[-1] {
		t.Fatalf("insert_group_id 0 = %v, %v", inserted, err)
	}
	inserted, err = parseInsertGroupIDSpec("!0")
	if err != nil || len(inserted) != 0 {
		t.Fatalf("insert_group_id !0 = %v, %v", inserted, err)
	}
	if _, err := parseInsertGroupIDSpec("1"); err == nil {
		t.Fatalf("insert_group_id 1 accepted without a second insert group")
	}

	ports, err := parsePortSpec("443,8443-8444")
	if err != nil || !ports[443] || !ports[8443] || !ports[8444] || ports[8442] {
		t.Fatalf("port spec = %v, %v", ports, err)
	}
}

func TestSourceGroupDoesNotMatchBaseNodes(t *testing.T) {
	model := domain.NewRouting()
	model.CompileOptions.EnableRules = false
	model.Groups = []domain.Group{
		selectGroup("src", domain.Member{SourceGroup: strPtr(".*")}),
	}
	compiled := mustCompile(t, model, testCompileInput())
	group := findGroup(t, compiled, "src")
	for _, name := range group.Proxies {
		if name == "🏠 家庭节点" {
			t.Fatalf("source_group selected a base static node: %v", group.Proxies)
		}
	}
	if len(group.Proxies) != len(testPool().Nodes) {
		t.Fatalf("source_group proxies = %v", group.Proxies)
	}
}

func assertCode(t *testing.T, diags domain.Diagnostics, code domain.DiagnosticCode) {
	t.Helper()
	for _, diag := range diags {
		if diag.Code == code && diag.Severity == domain.SeverityError {
			return
		}
	}
	t.Fatalf("missing error diagnostic %q: %+v", code, diags)
}

func TestCompileRulesAndRulesets(t *testing.T) {
	model := mustParse(t, `
version: 1
groups:
  - {name: "Proxy", type: select, members: [{all: true}]}
  - {name: "Direct", type: select, members: [{ref: DIRECT}]}
rulesets:
  - {group: Proxy, geosite: gfw}
  - {group: Direct, geoip: CN}
  - {group: Direct, url: "https://rules.example.test/direct.list"}
  - {group: Proxy, inline: ["DOMAIN-SUFFIX,inline.example.test", "IP-CIDR,198.51.100.0/24,no-resolve"]}
rules:
  - "DOMAIN-SUFFIX,explicit.example.test,Direct"
  - "MATCH,Proxy"
`)
	in := testCompileInput()
	in.Rulesets = map[string][]byte{
		"https://rules.example.test/direct.list": []byte("# comment\r\nDOMAIN-SUFFIX,one.example.test\nDOMAIN-SUFFIX,one.example.test\n"),
	}
	compiled := mustCompile(t, model, in)
	want := []domain.Rule{
		"GEOSITE,gfw,Proxy",
		"GEOIP,CN,Direct",
		"DOMAIN-SUFFIX,one.example.test,Direct",
		"DOMAIN-SUFFIX,inline.example.test,Proxy",
		"IP-CIDR,198.51.100.0/24,Proxy,no-resolve",
		"DOMAIN-SUFFIX,explicit.example.test,Direct",
		"MATCH,Proxy",
	}
	if !reflect.DeepEqual(compiled.Rules, want) {
		t.Fatalf("rules = %#v, want %#v", compiled.Rules, want)
	}
	if !compiled.Rules[len(compiled.Rules)-1].IsMatch() {
		t.Fatalf("MATCH is not the last rule")
	}
}

func TestCompileRulesetContentFormats(t *testing.T) {
	tests := []struct {
		name    string
		ruleset domain.Ruleset
		content string
		want    []domain.Rule
	}{
		{
			name:    "payload yaml auto",
			ruleset: domain.Ruleset{Group: "G", URL: "https://rules.test/a"},
			content: "payload:\n  - example.com\n  - 192.0.2.0/24\n  - DOMAIN,exact.example.com\n",
			want: []domain.Rule{
				"DOMAIN-SUFFIX,example.com,G",
				"IP-CIDR,192.0.2.0/24,G",
				"DOMAIN,exact.example.com,G",
			},
		},
		{
			name:    "domain format",
			ruleset: domain.Ruleset{Group: "G", URL: "https://rules.test/b", Format: domain.RulesetFormatDomain},
			content: "example.com\n+.example.org\n*.wild.example\n",
			want: []domain.Rule{
				"DOMAIN-SUFFIX,example.com,G",
				"DOMAIN-SUFFIX,example.org,G",
				"DOMAIN-WILDCARD,*.wild.example,G",
			},
		},
		{
			name:    "ipcidr format",
			ruleset: domain.Ruleset{Group: "G", URL: "https://rules.test/c", Format: domain.RulesetFormatIPCIDR},
			content: "192.0.2.0/24\n2001:db8::/32\n192.0.2.7\n",
			want: []domain.Rule{
				"IP-CIDR,192.0.2.0/24,G",
				"IP-CIDR6,2001:db8::/32,G",
				"IP-CIDR,192.0.2.7/32,G",
			},
		},
		{
			name:    "classical with no-resolve and FINAL",
			ruleset: domain.Ruleset{Group: "G", URL: "https://rules.test/d", Format: domain.RulesetFormatClassical},
			content: "DOMAIN-SUFFIX,classic.example\nIP-CIDR,203.0.113.0/24,no-resolve\n",
			want: []domain.Rule{
				"DOMAIN-SUFFIX,classic.example,G",
				"IP-CIDR,203.0.113.0/24,G,no-resolve",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := domain.NewRouting()
			model.Groups = []domain.Group{
				selectGroup("G", domain.Member{All: boolPtr(true)}),
			}
			model.Rulesets = []domain.Ruleset{tt.ruleset}
			model.Rules = []domain.Rule{"MATCH,G"}
			in := testCompileInput()
			in.Rulesets = map[string][]byte{tt.ruleset.URL: []byte(tt.content)}
			compiled := mustCompile(t, model, in)
			finalIndex := len(compiled.Rules) - 1
			// The explicit MATCH terminates every result; a ruleset FINAL with
			// the same target deduplicates against it.
			want := append(append([]domain.Rule(nil), tt.want...), "MATCH,G")
			if !reflect.DeepEqual(compiled.Rules, want) {
				t.Fatalf("rules = %#v, want %#v", compiled.Rules, tt.want)
			}
			if !compiled.Rules[finalIndex].IsMatch() {
				t.Fatalf("last rule is not MATCH: %#v", compiled.Rules)
			}
		})
	}
}

func TestCompileRulesetFinalBecomesMatch(t *testing.T) {
	model := domain.NewRouting()
	model.Groups = []domain.Group{selectGroup("G", domain.Member{All: boolPtr(true)})}
	model.Rulesets = []domain.Ruleset{{Group: "G", Inline: []string{"[]FINAL"}}}
	compiled := mustCompile(t, model, testCompileInput())
	if !reflect.DeepEqual(compiled.Rules, []domain.Rule{"MATCH,G"}) {
		t.Fatalf("rules = %#v, want [MATCH,G]", compiled.Rules)
	}
}

func TestCompileRuleErrors(t *testing.T) {
	baseGroups := []domain.Group{
		selectGroup("Proxy", domain.Member{All: boolPtr(true)}),
	}
	baseModel := func(rulesets []domain.Ruleset, rules []domain.Rule) domain.Routing {
		model := domain.NewRouting()
		model.Groups = baseGroups
		model.Rulesets = rulesets
		model.Rules = rules
		return model
	}

	t.Run("missing ruleset content", func(t *testing.T) {
		model := baseModel([]domain.Ruleset{{Group: "Proxy", URL: "https://rules.test/missing"}}, []domain.Rule{"MATCH,Proxy"})
		_, diags := compileError(t, model, testCompileInput())
		assertCode(t, diags, CodeRuleset)
	})
	t.Run("malformed ruleset item", func(t *testing.T) {
		model := baseModel([]domain.Ruleset{{Group: "Proxy", URL: "https://rules.test/bad", Format: domain.RulesetFormatClassical}}, []domain.Rule{"MATCH,Proxy"})
		in := testCompileInput()
		in.Rulesets = map[string][]byte{"https://rules.test/bad": []byte("NOT-A-TYPE,value\n")}
		_, diags := compileError(t, model, in)
		assertCode(t, diags, CodeRulesetParse)
	})
	t.Run("missing MATCH", func(t *testing.T) {
		model := baseModel(nil, []domain.Rule{"DOMAIN,x.test,Proxy"})
		_, diags := compileError(t, model, testCompileInput())
		assertCode(t, diags, CodeMatch)
	})
	t.Run("conflicting MATCH targets", func(t *testing.T) {
		model := baseModel([]domain.Ruleset{{Group: "Proxy", Inline: []string{"FINAL"}}}, []domain.Rule{"MATCH,DIRECT"})
		_, diags := compileError(t, model, testCompileInput())
		assertCode(t, diags, CodeMatch)
	})
	t.Run("unknown rule type", func(t *testing.T) {
		model := baseModel(nil, []domain.Rule{"FOO,bar,Proxy", "MATCH,Proxy"})
		_, diags := compileError(t, model, testCompileInput())
		assertCode(t, diags, CodeRuleType)
	})
	t.Run("missing rule target", func(t *testing.T) {
		model := baseModel(nil, []domain.Rule{"DOMAIN-SUFFIX,x.test,Missing", "MATCH,Proxy"})
		_, diags := compileError(t, model, testCompileInput())
		assertCode(t, diags, CodeRuleTarget)
	})
	t.Run("base rules must not define MATCH", func(t *testing.T) {
		model := baseModel(nil, []domain.Rule{"MATCH,Proxy"})
		model.CompileOptions.OverwriteBaseRules = false
		in := testCompileInput()
		in.BaseRules = []domain.Rule{"MATCH,Proxy"}
		_, diags := compileError(t, model, in)
		assertCode(t, diags, CodeBaseRule)
	})
}

func TestCompileBaseRulesInsertion(t *testing.T) {
	model := mustParse(t, `
version: 1
compile_options:
  overwrite_base_rules: false
groups:
  - {name: Proxy, type: select, members: [{all: true}]}
  - {name: Direct, type: select, members: [{ref: DIRECT}]}
rules:
  - "DOMAIN-SUFFIX,routing.example.test,Direct"
  - "MATCH,Proxy"
`)
	in := testCompileInput()
	in.BaseRules = []domain.Rule{
		"DOMAIN-SUFFIX,base.example.test,BaseGroup",
		"DOMAIN-SUFFIX,base.example.test,BaseGroup",
	}
	in.BaseGroups = []string{"BaseGroup"}
	compiled := mustCompile(t, model, in)
	want := []domain.Rule{
		"DOMAIN-SUFFIX,routing.example.test,Direct",
		"DOMAIN-SUFFIX,base.example.test,BaseGroup",
		"MATCH,Proxy",
	}
	if !reflect.DeepEqual(compiled.Rules, want) {
		t.Fatalf("rules = %#v, want %#v", compiled.Rules, want)
	}

	// overwrite_base_rules=true ignores base rules entirely.
	model.CompileOptions.OverwriteBaseRules = true
	compiled = mustCompile(t, model, in)
	if !reflect.DeepEqual(compiled.Rules, []domain.Rule{"DOMAIN-SUFFIX,routing.example.test,Direct", "MATCH,Proxy"}) {
		t.Fatalf("rules = %#v", compiled.Rules)
	}
}

func TestCompileRulesDisabled(t *testing.T) {
	model := mustParse(t, `
version: 1
compile_options:
  enable_rules: false
groups:
  - {name: Proxy, type: select, members: [{all: true}]}
rules:
  - "DOMAIN-SUFFIX,x.test,Proxy"
  - "MATCH,Proxy"
`)
	compiled := mustCompile(t, model, testCompileInput())
	if len(compiled.Rules) != 0 {
		t.Fatalf("rules = %#v, want none when enable_rules=false", compiled.Rules)
	}
	// Base fallback rules are still honored when overwrite_base_rules=false.
	model.CompileOptions.OverwriteBaseRules = false
	in := testCompileInput()
	in.BaseRules = []domain.Rule{"DOMAIN-SUFFIX,base.test,Proxy"}
	compiled = mustCompile(t, model, in)
	if !reflect.DeepEqual(compiled.Rules, []domain.Rule{"DOMAIN-SUFFIX,base.test,Proxy"}) {
		t.Fatalf("rules = %#v", compiled.Rules)
	}
}

func TestCompilerProviderMode(t *testing.T) {
	model := mustParse(t, `
version: 1
groups:
  - {name: All, type: select, members: [{all: true}]}
  - {name: HK, type: url-test, url: "https://cp.example.test/204", members: [{match: "香港"}]}
  - {name: Source, type: select, members: [{group_id: "1"}, {insert_group_id: "0"}]}
  - {name: Targets, type: select, members: [{ref: HK}, {literal: DIRECT}]}
  - {name: Advanced, type: fallback, url: "https://cp.example.test/204", members: [{node_type: "ss"}]}
rules:
  - "DOMAIN-SUFFIX,match.example.test,HK"
  - "MATCH,All"
`)
	in := testCompileInput()
	in.OutputMode = domain.OutputModeProviders
	in.ProviderIDs = []string{"provider-vpn1", "provider-vpn2"}
	compiled := mustCompile(t, model, in)

	all := findGroup(t, compiled, "All")
	if !all.IncludeAllProviders || all.Filter != "" {
		t.Fatalf("all group provider rendering = %+v", all)
	}
	if !reflect.DeepEqual(all.Proxies, []string{"🏠 家庭节点"}) {
		t.Fatalf("all group explicit proxies = %v, want the base node", all.Proxies)
	}

	hk := findGroup(t, compiled, "HK")
	if !hk.IncludeAllProviders || hk.Filter != "香港" || len(hk.Proxies) != 0 {
		t.Fatalf("hk group provider rendering = %+v", hk)
	}

	source := findGroup(t, compiled, "Source")
	if !source.IncludeAllProviders {
		t.Fatalf("source group must include providers: %+v", source)
	}
	if strings.Contains(source.Filter, "🇭🇰") || strings.Contains(source.Filter, "🇯🇵") {
		t.Fatalf("group_id 1 filter leaked source 0 nodes: %q", source.Filter)
	}
	if !strings.Contains(source.Filter, "新加坡") || !strings.Contains(source.Filter, "美国") {
		t.Fatalf("group_id filter = %q", source.Filter)
	}
	if source.Filter[:1] != "^" || !strings.HasSuffix(source.Filter, "$") {
		t.Fatalf("exact name filter must be anchored: %q", source.Filter)
	}
	if !reflect.DeepEqual(source.Proxies, []string{"🏠 家庭节点"}) {
		t.Fatalf("insert group base node missing from proxies: %v", source.Proxies)
	}

	targets := findGroup(t, compiled, "Targets")
	if targets.IncludeAllProviders || targets.Filter != "" {
		t.Fatalf("targets group should not include providers: %+v", targets)
	}
	if !reflect.DeepEqual(targets.Proxies, []string{"HK", "DIRECT"}) {
		t.Fatalf("targets proxies = %v", targets.Proxies)
	}

	advanced := findGroup(t, compiled, "Advanced")
	if !advanced.IncludeAllProviders || !strings.Contains(advanced.Filter, "新加坡") {
		t.Fatalf("advanced group provider rendering = %+v", advanced)
	}
}

func TestCompiledGroupSerialization(t *testing.T) {
	group := CompiledGroup{
		Name:                "Provider",
		Type:                domain.GroupTypeSelect,
		Proxies:             []string{"DIRECT", "Other"},
		IncludeAllProviders: true,
		Filter:              "^hk$",
	}
	m := group.Map()
	if m["name"] != "Provider" || m["type"] != "select" || m["include-all-providers"] != true || m["filter"] != "^hk$" {
		t.Fatalf("group map = %#v", m)
	}
	if !reflect.DeepEqual(m["proxies"], []string{"DIRECT", "Other"}) {
		t.Fatalf("proxies = %#v", m["proxies"])
	}
	urlTest := CompiledGroup{Name: "Auto", Type: domain.GroupTypeURLTest, URL: "https://cp.example.test/204"}
	urlMap := urlTest.Map()
	if urlMap["interval"] != 300 || urlMap["url"] != "https://cp.example.test/204" {
		t.Fatalf("url-test map = %#v", urlMap)
	}
	if _, ok := urlMap["include-all-providers"]; ok {
		t.Fatalf("inline group must not set include-all-providers")
	}
}

func TestCompileFixtureIntegration(t *testing.T) {
	path := filepath.Join("..", "..", "testdata", "fixtures", "native-routing.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	model, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse fixture: %v", err)
	}
	in := testCompileInput()
	in.Pool = fixturePool(t)
	compiled := mustCompile(t, model, in)

	if len(compiled.Groups) != 9 {
		t.Fatalf("compiled groups = %d, want 9", len(compiled.Groups))
	}
	chooser := findGroup(t, compiled, "🚀 节点选择")
	wantChooserPrefix := []string{"♻️ 自动选择", "🇭🇰 香港节点", "🇯🇵 日本节点", "🇸🇬 新加坡节点", "🇺🇸 美国节点"}
	if !reflect.DeepEqual(chooser.Proxies[:len(wantChooserPrefix)], wantChooserPrefix) {
		t.Fatalf("chooser prefix = %v", chooser.Proxies)
	}
	wantNodes := []string{"[VPN1] 🇭🇰 香港 01", "[VPN1] 🇯🇵 日本 01", "[VPN2] 🇭🇰 香港 01", "[VPN2] 🇸🇬 新加坡 01"}
	for _, want := range wantNodes {
		if !containsString(chooser.Proxies, want) {
			t.Fatalf("chooser misses group_id expansion node %q: %v", want, chooser.Proxies)
		}
	}
	if !containsString(chooser.Proxies, "Base Static") || chooser.Proxies[len(chooser.Proxies)-1] != "DIRECT" {
		t.Fatalf("chooser insert/DIRECT tail = %v", chooser.Proxies)
	}
	// No duplicate proxy names are allowed in one group.
	seen := map[string]bool{}
	for _, name := range chooser.Proxies {
		if seen[name] {
			t.Fatalf("group proxies contain duplicate %q: %v", name, chooser.Proxies)
		}
		seen[name] = true
	}

	auto := findGroup(t, compiled, "♻️ 自动选择")
	if len(auto.Proxies) != len(in.Pool.Nodes)+len(in.Pool.BaseNodes) {
		t.Fatalf("auto group expands to %d nodes, want the whole pool", len(auto.Proxies))
	}
	if !containsString(auto.Proxies, "Base Static") {
		t.Fatalf("all member must include base static nodes: %v", auto.Proxies)
	}

	wantRules := []domain.Rule{
		"GEOSITE,gfw,🚀 节点选择",
		"GEOSITE,cn,🎯 全球直连",
		"GEOIP,CN,🎯 全球直连",
		"GEOSITE,category-ads-all,🛑 广告拦截",
		"DOMAIN-SUFFIX,example.test,🎯 全球直连",
		"DOMAIN-SUFFIX,openai.example.test,🧬 ChatGPT",
		"IP-CIDR,192.0.2.0/24,🎯 全球直连,no-resolve",
		"MATCH,🚀 节点选择",
	}
	if !reflect.DeepEqual(compiled.Rules, wantRules) {
		t.Fatalf("rules = %#v, want %#v", compiled.Rules, wantRules)
	}
}

// fixturePool is the final node pool shape of the vpn1/vpn2 fixtures after the
// node pipeline (prefix + rename + pseudo filtering are simulated).
func fixturePool(t *testing.T) domain.NodePool {
	t.Helper()
	pool := domain.NodePool{}
	add := func(sourceID string, sourceIndex int, name, typ, server string, port int) {
		pool.Nodes = append(pool.Nodes, domain.Node{
			Raw:         map[string]any{"name": "[VPN" + sourceIndexTag(sourceIndex) + "] " + name, "type": typ, "server": server, "port": port},
			SourceID:    sourceID,
			SourceIndex: sourceIndex,
			FinalName:   "[" + strings.ToUpper(sourceID) + "] " + name,
		})
	}
	add("vpn1", 0, "🇭🇰 香港 01", "anytls", "vpn1-node-01.example.test", 35101)
	add("vpn1", 0, "🇭🇰 香港 02", "anytls", "vpn1-node-02.example.test", 35102)
	add("vpn1", 0, "🇯🇵 日本 01", "anytls", "vpn1-node-03.example.test", 35103)
	add("vpn2", 1, "🇭🇰 香港 01", "anytls", "vpn2-node-01.example.test", 35201)
	add("vpn2", 1, "🇸🇬 新加坡 01", "anytls", "vpn2-node-02.example.test", 35202)
	add("vpn2", 1, "🇺🇸 美国 01", "anytls", "vpn2-node-03.example.test", 35203)
	pool.BaseNodes = []domain.Node{{
		Raw:       map[string]any{"name": "Base Static", "type": "ss", "server": "base.example.test", "port": 9},
		FinalName: "Base Static",
	}}
	return pool
}

func sourceIndexTag(index int) string {
	if index == 0 {
		return "1"
	}
	return "2"
}

func TestCompileDeterministic(t *testing.T) {
	model := mustParse(t, `
version: 1
groups:
  - {name: All, type: select, members: [{all: true}]}
  - {name: HK, type: url-test, url: "https://cp.example.test/204", members: [{match: "香港"}, {group_id: "0-1"}, {insert_group_id: "0"}]}
rulesets:
  - {group: HK, geosite: cn}
rules:
  - "DOMAIN-SUFFIX,x.test,All"
  - "MATCH,All"
`)
	in := testCompileInput()
	in.OutputMode = domain.OutputModeProviders
	in.ProviderIDs = []string{"p1", "p2"}
	first := mustCompile(t, model, in)
	second := mustCompile(t, model, in)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("compiler output is not deterministic")
	}
}
