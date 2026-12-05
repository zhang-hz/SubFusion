package legacyini

import (
	"net/url"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

// testOrigin is one file origin used by unit tests.
func testOrigin() Origin {
	return Origin{Ref: "main.ini", Kind: sourceFile, Line: 1}
}

func TestParseGroupSelect(t *testing.T) {
	group, diagnostics := parseGroup("🚀 节点选择`select`.*`[]DIRECT`!!GROUPID=0-1", testOrigin())
	if diagnostics.HasErrors() {
		t.Fatalf("parseGroup diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if group.Name != "🚀 节点选择" || group.Type != domain.GroupTypeSelect {
		t.Fatalf("group = %+v", group)
	}
	if len(group.Members) != 3 {
		t.Fatalf("members = %d, want 3", len(group.Members))
	}
	if kind, ok := group.Members[0].Kind(); !ok || kind != domain.MemberMatch || group.Members[0].Value() != ".*" {
		t.Fatalf("match member = %+v", group.Members[0])
	}
	if kind, _ := group.Members[1].Kind(); kind != domain.MemberRef {
		t.Fatalf("ref member = %+v", group.Members[1])
	}
	if kind, _ := group.Members[2].Kind(); kind != domain.MemberGroupID || group.Members[2].Value() != "0-1" {
		t.Fatalf("group_id member = %+v", group.Members[2])
	}
	if group.Interval != 0 || group.URL != "" {
		t.Fatalf("select group must not set url/times: %+v", group)
	}
}

func TestParseGroupURLTestTimes(t *testing.T) {
	tests := []struct {
		name      string
		times     string
		interval  int
		timeout   int
		tolerance int
	}{
		{"interval only", "300", 300, 0, 0},
		{"interval timeout", "300,5", 300, 5, 0},
		{"interval empty timeout tolerance", "300,,50", 300, 0, 50},
		{"all fields", "300,5,50", 300, 5, 50},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := "🇭🇰 香港节点`url-test`(港|HK)`https://cp.example.test/generate_204`" + tt.times
			group, diagnostics := parseGroup(value, testOrigin())
			if diagnostics.HasErrors() {
				t.Fatalf("parseGroup diagnostics:\n%s", formatDiagnostics(diagnostics))
			}
			if group.Interval != tt.interval || group.Timeout != tt.timeout || group.Tolerance != tt.tolerance {
				t.Fatalf("times = %d,%d,%d want %d,%d,%d",
					group.Interval, group.Timeout, group.Tolerance, tt.interval, tt.timeout, tt.tolerance)
			}
			if group.URL != "https://cp.example.test/generate_204" {
				t.Fatalf("url = %q", group.URL)
			}
		})
	}
}

func TestParseGroupAllTypes(t *testing.T) {
	for _, groupType := range []string{"select", "url-test", "fallback", "load-balance"} {
		value := "g`" + groupType + "`.*"
		if groupType != "select" {
			value += "`https://cp.example.test/204`300"
		}
		group, diagnostics := parseGroup(value, testOrigin())
		if diagnostics.HasErrors() {
			t.Fatalf("%s diagnostics:\n%s", groupType, formatDiagnostics(diagnostics))
		}
		if string(group.Type) != groupType {
			t.Fatalf("type = %q, want %q", group.Type, groupType)
		}
	}
}

func TestParseGroupAdvancedMembers(t *testing.T) {
	value := "🔧 高级匹配`fallback`!!GROUP=VPN1`!!TYPE=anytls`!!PORT=35000-35999`!!SERVER=vpn1-node`!!GROUPID=0`!!INSERT=1`https://cp.example.test/204`300,5"
	group, diagnostics := parseGroup(value, testOrigin())
	if diagnostics.HasErrors() {
		t.Fatalf("parseGroup diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	assertKinds := []domain.MemberKind{
		domain.MemberSourceGroup, domain.MemberNodeType, domain.MemberPort,
		domain.MemberServer, domain.MemberGroupID, domain.MemberInsertGroupID,
	}
	if len(group.Members) != len(assertKinds) {
		t.Fatalf("members = %d, want %d", len(group.Members), len(assertKinds))
	}
	for index, want := range assertKinds {
		if kind, ok := group.Members[index].Kind(); !ok || kind != want {
			t.Fatalf("member[%d] kind = %s, want %s", index, kind, want)
		}
	}
	if group.Members[5].Value() != "1" {
		t.Fatalf("insert group id = %q", group.Members[5].Value())
	}
}

func TestParseGroupErrors(t *testing.T) {
	tests := []struct {
		name  string
		value string
		code  domain.DiagnosticCode
	}{
		{"too few segments", "g`select`", CodeSyntax},
		{"unsupported type", "g`relay`.*", CodeGroupType},
		{"smart type", "g`smart`.*", CodeGroupType},
		{"url-test too short", "g`url-test`.*`https://cp.example.test/204`", CodeSyntax},
		{"url-test missing url", "g`url-test`.*" + "``300", CodeSyntax},
		{"bad interval", "g`url-test`.*`https://cp.example.test/204`abc", CodeSyntax},
		{"zero interval", "g`url-test`.*`https://cp.example.test/204`0", CodeSyntax},
		{"negative timeout", "g`url-test`.*`https://cp.example.test/204`300,-1", CodeSyntax},
		{"too many times", "g`url-test`.*`https://cp.example.test/204`300,1,2,3", CodeSyntax},
		{"no members", "g`select``", CodeSyntax},
		{"script member", "g`select`script:test.js", CodeMember},
		{"provider member", "g`select`!!PROVIDER=foo", CodeMember},
		{"unknown selector", "g`select`!!BOGUS=x", CodeMember},
		{"pcRE lookbehind", "g`select`(?<=香港)节点", CodeMember},
		{"invalid regex", "g`select`([a-z)", CodeRegex},
		{"empty ref", "g`select`[]", CodeMember},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diagnostics := parseGroup(tt.value, testOrigin())
			requireCode(t, diagnostics, tt.code)
		})
	}
}

func TestParseGroupPCREVsRE2(t *testing.T) {
	// RE2-supported constructs must pass.
	for _, pattern := range []string{"(?i)香港", "香港|HK", `\d{2,3}`, `(?:港|HK)`, `\++`} {
		value := "g`select`" + pattern
		if _, diagnostics := parseGroup(value, testOrigin()); diagnostics.HasErrors() {
			t.Fatalf("RE2 pattern %q rejected:\n%s", pattern, formatDiagnostics(diagnostics))
		}
	}
	// PCRE-only constructs must report INI006.
	for _, pattern := range []string{"(?<=香港)", "(?<!香港)", "(?>香港)", `\K`, "a*+", "(?<name>x)"} {
		value := "g`select`" + pattern
		_, diagnostics := parseGroup(value, testOrigin())
		if !hasCode(diagnostics, CodeMember) {
			t.Fatalf("PCRE pattern %q not reported as INI006:\n%s", pattern, formatDiagnostics(diagnostics))
		}
	}
}

func TestParseGroupBareLineMember(t *testing.T) {
	group, diagnostics := parseGroup("Direct`select`DIRECT", testOrigin())
	if diagnostics.HasErrors() {
		t.Fatalf("diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if kind, _ := group.Members[0].Kind(); kind != domain.MemberMatch {
		t.Fatalf("bare member kind = %s", kind)
	}
}

func TestPossessiveQuantifier(t *testing.T) {
	cases := map[string]bool{
		"a*+": true, "a++": true, "a?+": true, "a{2,3}+": true, "a{2}+": true,
		`\++`: false, "a+b": false, `a\+`: false, `a\*`: false, "(a)+": false, "a{2,3}?": false,
	}
	for pattern, want := range cases {
		if got := possessiveQuantifier(pattern); got != want {
			t.Fatalf("possessiveQuantifier(%q) = %v, want %v", pattern, got, want)
		}
	}
}

func TestParseRulesetURL(t *testing.T) {
	entry, diagnostics := parseRuleset("🎯 全球直连,https://rules.example.test/direct.list,86400", testOrigin(), nil)
	if diagnostics.HasErrors() {
		t.Fatalf("diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if entry.final {
		t.Fatalf("url ruleset reported as FINAL")
	}
	if entry.ruleset.Group != "🎯 全球直连" || entry.ruleset.URL != "https://rules.example.test/direct.list" {
		t.Fatalf("ruleset = %+v", entry.ruleset)
	}
	if entry.ruleset.Interval != 86400 || entry.ruleset.Format != domain.RulesetFormatAuto {
		t.Fatalf("ruleset metadata = %+v", entry.ruleset)
	}
}

func TestParseRulesetPseudo(t *testing.T) {
	tests := []struct {
		value   string
		geosite string
		geoip   string
		final   bool
	}{
		{"Direct,[]GEOSITE,gfw", "gfw", "", false},
		{"Direct,[]GEOIP,CN", "", "CN", false},
		{"Direct,[]FINAL", "", "", true},
	}
	for _, tt := range tests {
		entry, diagnostics := parseRuleset(tt.value, testOrigin(), nil)
		if diagnostics.HasErrors() {
			t.Fatalf("%s diagnostics:\n%s", tt.value, formatDiagnostics(diagnostics))
		}
		if entry.ruleset.Geosite != tt.geosite || entry.ruleset.Geoip != tt.geoip || entry.final != tt.final {
			t.Fatalf("%s = %+v final=%v", tt.value, entry.ruleset, entry.final)
		}
	}
}

func TestParseRulesetFormats(t *testing.T) {
	tests := []struct {
		value  string
		format domain.RulesetFormat
		url    string
	}{
		{"g,clash-domain:https://rules.example.test/domain.yaml", domain.RulesetFormatDomain, "https://rules.example.test/domain.yaml"},
		{"g,clash-ipcidr:https://rules.example.test/ip.yaml", domain.RulesetFormatIPCIDR, "https://rules.example.test/ip.yaml"},
		{"g,clash-classic:https://rules.example.test/classic.list", domain.RulesetFormatClassical, "https://rules.example.test/classic.list"},
		{"g,surge:https://rules.example.test/surge.list", domain.RulesetFormatClassical, "https://rules.example.test/surge.list"},
		{"g,quanx:https://rules.example.test/quanx.list", domain.RulesetFormatClassical, "https://rules.example.test/quanx.list"},
	}
	for _, tt := range tests {
		entry, diagnostics := parseRuleset(tt.value, testOrigin(), nil)
		if diagnostics.HasErrors() {
			t.Fatalf("%s diagnostics:\n%s", tt.value, formatDiagnostics(diagnostics))
		}
		if entry.ruleset.Format != tt.format || entry.ruleset.URL != tt.url {
			t.Fatalf("%s = %+v", tt.value, entry.ruleset)
		}
	}
}

func TestParseRulesetRelativeURL(t *testing.T) {
	base, err := url.Parse("https://example.test/config/entry.ini")
	if err != nil {
		t.Fatalf("parse base URL: %v", err)
	}
	entry, diagnostics := parseRuleset("g,surge:./lists/rules.list", testOrigin(), base)
	if diagnostics.HasErrors() {
		t.Fatalf("diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if entry.ruleset.URL != "https://example.test/config/lists/rules.list" {
		t.Fatalf("relative URL = %q", entry.ruleset.URL)
	}
}

func TestParseRulesetErrors(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{"no comma", "https://rules.example.test/list.txt"},
		{"empty group", ",https://rules.example.test/list.txt"},
		{"empty target", "g,"},
		{"empty pseudo", "g,[]"},
		{"unknown pseudo", "g,[]USER-AGENT,foo"},
		{"geosite without code", "g,[]GEOSITE"},
		{"geosite extra payload", "g,[]GEOSITE,cn,extra"},
		{"final with payload", "g,[]FINAL,extra"},
		{"relative without base", "g,./rules.list"},
		{"ftp scheme", "g,ftp://example.test/rules.list"},
		{"unsupported prefix", "g,clash-future:https://example.test/rules.list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diagnostics := parseRuleset(tt.value, testOrigin(), nil)
			if !diagnostics.HasErrors() {
				t.Fatalf("parseRuleset(%q) succeeded", tt.value)
			}
		})
	}
}

func TestParseRulesetDedupKey(t *testing.T) {
	first, diagnostics := parseRuleset("g,HTTPS://Rules.Example.TEST/list.txt#frag", testOrigin(), nil)
	if diagnostics.HasErrors() {
		t.Fatalf("diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	second, diagnostics := parseRuleset("g,https://rules.example.test/list.txt", testOrigin(), nil)
	if diagnostics.HasErrors() {
		t.Fatalf("diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if rulesetKey(first.ruleset) != rulesetKey(second.ruleset) {
		t.Fatalf("normalized targets differ: %q vs %q",
			rulesetKey(first.ruleset), rulesetKey(second.ruleset))
	}
}

func TestNormalizeURL(t *testing.T) {
	cases := map[string]string{
		"HTTPS://Rules.Example.TEST:443/list#fragment": "https://rules.example.test/list",
		"http://example.test:80/a":                     "http://example.test/a",
		"https://example.test/a?b=1":                   "https://example.test/a?b=1",
	}
	for input, want := range cases {
		if got := normalizeURL(input); got != want {
			t.Fatalf("normalizeURL(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSplitRuleFields(t *testing.T) {
	fields := splitRuleFields("AND,(DOMAIN,a.test),(NETWORK,udp),Group")
	if len(fields) != 4 || fields[1] != "(DOMAIN,a.test)" {
		t.Fatalf("fields = %v", fields)
	}
	if strings.TrimSpace(fields[3]) != "Group" {
		t.Fatalf("last field = %q", fields[3])
	}
}
