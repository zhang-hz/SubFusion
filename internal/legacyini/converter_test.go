package legacyini

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
	routingpkg "subfusion/internal/routing"
)

// fixtureLayer reads one fixture layer from the repository.
func fixtureLayer(t *testing.T, relative string) Layer {
	t.Helper()
	return Layer{Name: relative, Content: readFixture(t, relative)}
}

// fixtureMultiLayerRequest is the complete ACL4SSR fixture import: two override
// layers and the entry file that itself imports a base document and fragments.
func fixtureMultiLayerRequest(t *testing.T) ImportRequest {
	t.Helper()
	return ImportRequest{
		Entry: "testdata/fixtures/acl4ssr.ini",
		Layers: []Layer{
			fixtureLayer(t, "ini/layers/10-groups.ini"),
			fixtureLayer(t, "ini/layers/20-override.ini"),
		},
		ImportRoot: repoRoot(t),
	}
}

// groupNames renders the group names of a model.
func groupNames(routing domain.Routing) []string {
	names := make([]string, 0, len(routing.Groups))
	for _, group := range routing.Groups {
		names = append(names, group.Name)
	}
	return names
}

// findGroup returns one model group by name.
func findGroup(t *testing.T, routing domain.Routing, name string) domain.Group {
	t.Helper()
	for _, group := range routing.Groups {
		if group.Name == name {
			return group
		}
	}
	t.Fatalf("group %q not found in %v", name, groupNames(routing))
	return domain.Group{}
}

// findRuleset returns the ruleset with the given group and URL.
func findRuleset(t *testing.T, routing domain.Routing, group, url string) domain.Ruleset {
	t.Helper()
	for _, ruleset := range routing.Rulesets {
		if ruleset.Group == group && ruleset.URL == url {
			return ruleset
		}
	}
	t.Fatalf("ruleset (%q, %q) not found in %+v", group, url, routing.Rulesets)
	return domain.Ruleset{}
}

// memberKinds renders the member kinds of one group.
func memberKinds(group domain.Group) []domain.MemberKind {
	kinds := make([]domain.MemberKind, 0, len(group.Members))
	for _, member := range group.Members {
		kind, _ := member.Kind()
		kinds = append(kinds, kind)
	}
	return kinds
}

func TestConvertFixtureACL4SSR(t *testing.T) {
	preview := importPreview(t, fixtureMultiLayerRequest(t))
	routing := preview.Routing

	if routing.Version != 1 {
		t.Fatalf("version = %d", routing.Version)
	}
	if !routing.CompileOptions.EnableRules || !routing.CompileOptions.OverwriteBaseRules {
		t.Fatalf("compile options = %+v, want both true", routing.CompileOptions)
	}

	wantGroups := []string{
		"🚀 节点选择", "🛑 广告拦截", "🧬 ChatGPT", "🇭🇰 香港节点", "🎯 全球直连",
		"🔧 高级匹配", "♻️ 自动选择", "🇸🇬 新加坡节点", "🇺🇸 美国节点", "🇯🇵 日本节点",
	}
	gotGroups := groupNames(routing)
	if strings.Join(gotGroups, "|") != strings.Join(wantGroups, "|") {
		t.Fatalf("group order =\n%v\nwant\n%v", gotGroups, wantGroups)
	}

	// The latest layer overrides the earlier same-name group in place.
	selector := findGroup(t, routing, "🚀 节点选择")
	if selector.Type != domain.GroupTypeSelect {
		t.Fatalf("selector type = %s", selector.Type)
	}
	if kinds := memberKinds(selector); strings.Join(kindsToStrings(kinds), "|") != "match|ref" {
		t.Fatalf("selector member kinds = %v", kinds)
	}

	// The entry file overrides the imported base group; base URL metadata is kept.
	hongkong := findGroup(t, routing, "🇭🇰 香港节点")
	if hongkong.Type != domain.GroupTypeURLTest || hongkong.Interval != 300 || hongkong.Tolerance != 50 {
		t.Fatalf("hongkong group = %+v", hongkong)
	}
	if hongkong.Members[0].Value() != "(香港|港|HK|Hong Kong)" {
		t.Fatalf("hongkong member = %+v", hongkong.Members[0])
	}

	advanced := findGroup(t, routing, "🔧 高级匹配")
	if advanced.Type != domain.GroupTypeFallback || advanced.Timeout != 5 || advanced.Interval != 300 {
		t.Fatalf("advanced group = %+v", advanced)
	}
	wantKinds := []domain.MemberKind{
		domain.MemberSourceGroup, domain.MemberNodeType, domain.MemberPort,
		domain.MemberServer, domain.MemberGroupID, domain.MemberInsertGroupID,
	}
	gotKinds := memberKinds(advanced)
	if strings.Join(kindsToStrings(gotKinds), "|") != strings.Join(kindsToStrings(wantKinds), "|") {
		t.Fatalf("advanced member kinds = %v", gotKinds)
	}

	// Rulesets: first definition wins on the duplicate, formats are mapped.
	if len(routing.Rulesets) != 7 {
		t.Fatalf("rulesets = %d, want 7: %+v", len(routing.Rulesets), routing.Rulesets)
	}
	directList := findRuleset(t, routing, "🎯 全球直连", "https://rules.example.test/direct.list")
	if directList.Format != domain.RulesetFormatAuto {
		t.Fatalf("direct.list format = %q", directList.Format)
	}
	domainList := findRuleset(t, routing, "🎯 全球直连", "https://rules.example.test/domain.yaml")
	if domainList.Format != domain.RulesetFormatDomain {
		t.Fatalf("domain ruleset format = %q", domainList.Format)
	}
	var geosite, geoip int
	for _, ruleset := range routing.Rulesets {
		if ruleset.Geosite != "" {
			geosite++
		}
		if ruleset.Geoip != "" {
			geoip++
		}
	}
	if geosite != 3 || geoip != 1 {
		t.Fatalf("geosite=%d geoip=%d, want 3 and 1", geosite, geoip)
	}

	// Node operations append across layers in merge order.
	if len(routing.NodeOps.Include) != 2 || routing.NodeOps.Include[0] != "(香港|日本|新加坡|美国)" {
		t.Fatalf("include filters = %v", routing.NodeOps.Include)
	}
	if len(routing.NodeOps.Exclude) != 2 || routing.NodeOps.Exclude[1] != "(重置|套餐|官网)" {
		t.Fatalf("exclude filters = %v", routing.NodeOps.Exclude)
	}
	if len(routing.NodeOps.Rename) != 2 {
		t.Fatalf("rename rules = %+v", routing.NodeOps.Rename)
	}
	if !routing.NodeOps.Emoji.Add || !routing.NodeOps.Emoji.RemoveOld || len(routing.NodeOps.Emoji.Rules) != 4 {
		t.Fatalf("emoji options = %+v", routing.NodeOps.Emoji)
	}

	// FINAL becomes the single terminal MATCH rule.
	if len(routing.Rules) != 1 || string(routing.Rules[0]) != "MATCH,🚀 节点选择" {
		t.Fatalf("rules = %v", routing.Rules)
	}

	// The report exposes counts, duplicates and warnings.
	if preview.Report.Groups != 10 || preview.Report.Rulesets != 7 || preview.Report.Rules != 1 {
		t.Fatalf("report counts = %+v", preview.Report)
	}
	if len(preview.Report.Unsupported) != 0 {
		t.Fatalf("unexpected unsupported diagnostics:\n%s", formatDiagnostics(preview.Report.Unsupported))
	}
	duplicateKinds := map[string]int{}
	for _, duplicate := range preview.Report.Duplicates {
		duplicateKinds[duplicate.Kind]++
	}
	if duplicateKinds["group"] != 2 || duplicateKinds["ruleset"] != 1 {
		t.Fatalf("duplicates = %+v", preview.Report.Duplicates)
	}
	if len(preview.Diagnostics) != 3 || preview.Diagnostics.HasErrors() {
		t.Fatalf("diagnostics = %+v", preview.Diagnostics)
	}
	for _, diag := range preview.Diagnostics {
		if diag.Code != CodeConflict || diag.Severity != domain.SeverityWarning {
			t.Fatalf("unexpected diagnostic %+v", diag)
		}
	}

	// The import tree keeps layers, documents and fragments with hashes.
	if preview.Tree.Kind != nodeKindEntry || !strings.HasSuffix(preview.Tree.Ref, "acl4ssr.ini") {
		t.Fatalf("tree root = %+v", preview.Tree)
	}
	if len(preview.Tree.Children) != 5 {
		t.Fatalf("tree children = %d, want 5: %+v", len(preview.Tree.Children), preview.Tree.Children)
	}
	if preview.Tree.Children[0].Kind != nodeKindLayer || preview.Tree.Children[1].Kind != nodeKindLayer {
		t.Fatalf("layer nodes = %+v", preview.Tree.Children[:2])
	}
	baseNode := preview.Tree.Children[2]
	if baseNode.Kind != nodeKindDocument || baseNode.Items != 8 || len(baseNode.Hash) != 64 {
		t.Fatalf("base document node = %+v", baseNode)
	}
	fragment := preview.Tree.Children[3]
	if fragment.Kind != nodeKindFragment || fragment.Items != 3 || len(fragment.Children) != 1 {
		t.Fatalf("fragment node = %+v", fragment)
	}

	// The converted model must pass the native routing schema round trip.
	encoded, err := yaml.Marshal(routing)
	if err != nil {
		t.Fatalf("marshal routing: %v", err)
	}
	parsed, err := routingpkg.Parse(encoded)
	if err != nil {
		t.Fatalf("native routing schema validation: %v", err)
	}
	reencoded, err := yaml.Marshal(parsed)
	if err != nil {
		t.Fatalf("marshal parsed routing: %v", err)
	}
	if !bytes.Equal(encoded, reencoded) {
		t.Fatalf("routing model is not schema-stable:\n%s\n---\n%s", encoded, reencoded)
	}
}

func TestConvertFixtureGolden(t *testing.T) {
	preview := importPreview(t, fixtureMultiLayerRequest(t))
	encoded, err := yaml.Marshal(preview.Routing)
	if err != nil {
		t.Fatalf("marshal routing: %v", err)
	}
	goldenPath := filepath.Join("testdata", "golden", "acl4ssr-routing.yaml")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatalf("create golden directory: %v", err)
		}
		if err := os.WriteFile(goldenPath, encoded, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
	}
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden %s (run UPDATE_GOLDEN=1 once to create it): %v", goldenPath, err)
	}
	if !bytes.Equal(encoded, want) {
		t.Fatalf("golden mismatch for %s (run UPDATE_GOLDEN=1 and review the diff):\ngot:\n%s\nwant:\n%s",
			goldenPath, encoded, want)
	}
}

func TestConvertMergeSemantics(t *testing.T) {
	layer := func(name, content string) Layer {
		return Layer{Name: name, Content: []byte(content)}
	}
	request := ImportRequest{
		Layers: []Layer{
			layer("first.ini", "[custom]\n"+
				"custom_proxy_group=A`select`.*\n"+
				"custom_proxy_group=B`select`[]DIRECT\n"+
				"ruleset=A,https://rules.example.test/shared.list\n"+
				"ruleset=B,https://rules.example.test/shared.list\n"+
				"rename=first@1\n"+
				"enable_rule_generator=false\n"+
				"overwrite_original_rules=false\n"),
			layer("second.ini", "[custom]\n"+
				"custom_proxy_group=A`url-test`.*`https://cp.example.test/204`300,5\n"+
				"custom_proxy_group=C`select`[]REJECT\n"+
				"ruleset=A,https://rules.example.test/shared.list\n"+
				"ruleset=A,https://rules.example.test/second.list\n"+
				"rename=second@2\n"+
				"enable_rule_generator=true\n"+
				"ruleset=A,[]FINAL\n"),
		},
		Entry: "entry.ini",
		Files: map[string][]byte{
			"entry.ini": []byte("[custom]\n" +
				"ruleset=B,[]FINAL\n" +
				"rename=entry@3\n"),
		},
	}
	preview := importPreview(t, request)
	routing := preview.Routing

	// Groups: override keeps position; new groups append.
	if got := groupNames(routing); strings.Join(got, "|") != "A|B|C" {
		t.Fatalf("group order = %v", got)
	}
	if group := findGroup(t, routing, "A"); group.Type != domain.GroupTypeURLTest || group.Timeout != 5 {
		t.Fatalf("overridden group A = %+v", group)
	}

	// Rulesets deduplicate by (group, normalized target) keeping the first.
	if len(routing.Rulesets) != 3 {
		t.Fatalf("rulesets = %d, want 3: %+v", len(routing.Rulesets), routing.Rulesets)
	}
	if routing.Rulesets[0].URL != "https://rules.example.test/shared.list" {
		t.Fatalf("first ruleset = %+v", routing.Rulesets[0])
	}
	if routing.Rulesets[1].Group != "B" {
		t.Fatalf("same URL with a different group must be kept: %+v", routing.Rulesets)
	}

	// Node operations append in layer order.
	if got := renameMatches(routing.NodeOps.Rename); strings.Join(got, "|") != "first|second|entry" {
		t.Fatalf("rename order = %v", got)
	}

	// Scalars: last definition wins.
	if !routing.CompileOptions.EnableRules || routing.CompileOptions.OverwriteBaseRules {
		t.Fatalf("compile options = %+v", routing.CompileOptions)
	}

	// FINAL: the last one wins and warns about the override.
	if len(routing.Rules) != 1 || string(routing.Rules[0]) != "MATCH,B" {
		t.Fatalf("rules = %v", routing.Rules)
	}
	if len(preview.Report.Duplicates) == 0 {
		t.Fatalf("expected duplicate/conflict entries")
	}
	foundFinalWarning := false
	for _, diag := range preview.Diagnostics {
		if diag.Code == CodeConflict && strings.Contains(diag.Message, "overrides the earlier terminal rule") {
			foundFinalWarning = true
		}
	}
	if !foundFinalWarning {
		t.Fatalf("missing FINAL override warning:\n%s", formatDiagnostics(preview.Diagnostics))
	}
}

func TestConvertPrefSectionsAndUnsupported(t *testing.T) {
	request := ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[proxy_groups]\n" +
				"custom_proxy_group=🚀 节点选择`select`.*\n" +
				"custom_proxy_group=🎯 全球直连`select`[]DIRECT\n" +
				"[rulesets]\n" +
				"enabled=false\n" +
				"ruleset=🎯 全球直连,[]GEOIP,CN\n" +
				"overwrite_original_rules=false\n" +
				"[node_pref]\n" +
				"rename_node=old@new\n" +
				"[emojis]\n" +
				"add_emoji=true\n" +
				"remove_old_emoji=true\n" +
				"rule=(港|HK),🇭🇰\n" +
				"[custom]\n" +
				"clash_rule_base=./base.yaml\n" +
				"clash_proxies_style=flow\n" +
				"[Profile]\n" +
				"url=./profile.ini\n" +
				"[unknown_section]\n" +
				"key=value\n" +
				"[custom]\n" +
				"ruleset=🎯 全球直连,[]FINAL\n"),
		},
	}
	preview := importPreview(t, request)
	routing := preview.Routing
	if routing.CompileOptions.EnableRules {
		t.Fatalf("enable rules survived")
	}
	if routing.CompileOptions.OverwriteBaseRules {
		t.Fatalf("overwrite base rules survived")
	}
	if len(routing.NodeOps.Emoji.Rules) != 1 || len(routing.NodeOps.Rename) != 1 {
		t.Fatalf("node ops = %+v", routing.NodeOps)
	}
	if len(routing.Rules) != 1 || string(routing.Rules[0]) != "MATCH,🎯 全球直连" {
		t.Fatalf("rules = %v", routing.Rules)
	}
	if !hasCode(preview.Diagnostics, CodeUnsupported) {
		t.Fatalf("expected INI013 warnings:\n%s", formatDiagnostics(preview.Diagnostics))
	}
	if len(preview.Report.Unsupported) == 0 {
		t.Fatalf("report has no unsupported diagnostics")
	}
	// Unsupported keys/sections are warnings only.
	if preview.Diagnostics.HasErrors() {
		t.Fatalf("unsupported entries blocked import:\n%s", formatDiagnostics(preview.Diagnostics))
	}
}

func TestConvertEmptyValuesAreWarnings(t *testing.T) {
	request := ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"custom_proxy_group=\n" +
				"ruleset=\n" +
				"rename=\n" +
				"=lonely-value\n"),
		},
	}
	preview := importPreview(t, request)
	if !hasCode(preview.Diagnostics, CodeUnsupported) {
		t.Fatalf("expected INI013 warnings:\n%s", formatDiagnostics(preview.Diagnostics))
	}
	if len(preview.Routing.Groups) != 0 || len(preview.Routing.Rulesets) != 0 {
		t.Fatalf("empty values produced definitions: %+v", preview.Routing)
	}
}

func TestConvertValidationErrors(t *testing.T) {
	tests := []struct {
		name  string
		ini   string
		code  domain.DiagnosticCode
		match string
	}{
		{
			name:  "unknown group reference",
			ini:   "[custom]\ncustom_proxy_group=A`select`[]Missing\n",
			code:  CodeMember,
			match: "references unknown group",
		},
		{
			name:  "unknown ruleset target",
			ini:   "[custom]\ncustom_proxy_group=A`select`.*\nruleset=Missing,[]GEOIP,CN\n",
			code:  CodeSyntax,
			match: "targets unknown group",
		},
		{
			name:  "unknown final target",
			ini:   "[custom]\ncustom_proxy_group=A`select`.*\nruleset=Missing,[]FINAL\n",
			code:  CodeSyntax,
			match: "targets unknown group",
		},
		{
			name:  "group cycle",
			ini:   "[custom]\ncustom_proxy_group=A`select`[]B\ncustom_proxy_group=B`select`[]A\n",
			code:  CodeConflict,
			match: "cycle",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			preview := importFailure(t, ImportRequest{
				Entry: "main.ini",
				Files: map[string][]byte{"main.ini": []byte(tt.ini)},
			})
			_ = preview
			diag := requireCode(t, preview.Diagnostics, tt.code)
			if !strings.Contains(diag.Message, tt.match) {
				t.Fatalf("diagnostic %q does not contain %q", diag.Message, tt.match)
			}
		})
	}
}

// kindsToStrings renders member kinds as strings.
func kindsToStrings(kinds []domain.MemberKind) []string {
	rendered := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		rendered = append(rendered, string(kind))
	}
	return rendered
}

// renameMatches renders the match patterns of rename rules.
func renameMatches(rules []domain.RenameRule) []string {
	matches := make([]string, 0, len(rules))
	for _, rule := range rules {
		matches = append(matches, rule.Match)
	}
	return matches
}

func TestConvertItemSyntaxDiagnostics(t *testing.T) {
	tests := []struct {
		name string
		item string
		code domain.DiagnosticCode
	}{
		{"invalid boolean", "enable_rule_generator=maybe", CodeSyntax},
		{"rename without separator", "rename=no-at-sign", CodeSyntax},
		{"emoji without comma", "emoji=no-comma", CodeSyntax},
		{"invalid rename regex", "rename=([a-z)@x", CodeRegex},
		{"invalid emoji regex", "emoji=([a-z),🇭🇰", CodeRegex},
		{"pcre rename", "rename=(?<=x)y@z", CodeMember},
		{"invalid include regex", "include_remarks=([a-z)", CodeRegex},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			preview := importFailure(t, ImportRequest{
				Entry: "main.ini",
				Files: map[string][]byte{
					"main.ini": []byte("[custom]\n" + tt.item + "\n"),
				},
			})
			requireCode(t, preview.Diagnostics, tt.code)
		})
	}
}

func TestConvertUnresolvedItemImport(t *testing.T) {
	_, _, err := Converter{}.Convert(Resolved{Segments: []Segment{{
		Kind: SegmentINI,
		Items: []Item{{
			Section: "custom",
			Key:     "custom_proxy_group",
			Value:   "!!import:unresolved.txt",
			Origin:  testOrigin(),
		}},
	}}})
	if err == nil {
		t.Fatalf("Convert accepted an unresolved item import")
	}
	requireCode(t, diagnosticsOf(err), CodeSyntax)
}

func TestConvertWrongBoolTypes(t *testing.T) {
	for _, item := range []string{
		"[rulesets]\nenabled=maybe\n",
		"[custom]\noverwrite_original_rules=maybe\n",
		"[custom]\nadd_emoji=maybe\n",
		"[custom]\nremove_old_emoji=maybe\n",
	} {
		preview := importFailure(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{"main.ini": []byte(item)},
		})
		requireCode(t, preview.Diagnostics, CodeSyntax)
	}
}

func TestConvertedRoutingCompiles(t *testing.T) {
	// The imported model must be consumable by the routing compiler: group
	// selectors expand, rulesets inline and the terminal MATCH stays last.
	request := ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"custom_proxy_group=🚀 节点选择`select`[]♻️ 自动选择`!!GROUPID=0-1`\n" +
				"custom_proxy_group=♻️ 自动选择`url-test`.*`https://cp.example.test/204`300,,50\n" +
				"custom_proxy_group=🎯 全球直连`select`[]DIRECT\n" +
				"ruleset=🎯 全球直连,https://rules.example.test/direct.list\n" +
				"ruleset=🎯 全球直连,[]GEOIP,CN\n" +
				"ruleset=🚀 节点选择,[]FINAL\n"),
		},
	}
	preview := importPreview(t, request)
	pool := domain.NodePool{
		Nodes: []domain.Node{
			{
				Raw:         map[string]any{"name": "🇭🇰 香港 01", "type": "anytls", "server": "vpn1-node-01.example.test", "port": 35101},
				SourceID:    "vpn1",
				SourceIndex: 0,
				FinalName:   "🇭🇰 香港 01",
			},
			{
				Raw:         map[string]any{"name": "🇯🇵 日本 01", "type": "ss", "server": "vpn2-node-01.example.test", "port": 35201},
				SourceID:    "vpn2",
				SourceIndex: 1,
				FinalName:   "🇯🇵 日本 01",
			},
		},
	}
	compiled, err := routingpkg.Compiler{}.Compile(context.Background(), preview.Routing, routingpkg.CompileInput{
		Pool:        pool,
		OutputMode:  domain.OutputModeInline,
		SourceOrder: []string{"vpn1", "vpn2"},
		Rulesets: map[string][]byte{
			"https://rules.example.test/direct.list": []byte("DOMAIN-SUFFIX,example.test\nIP-CIDR,192.0.2.0/24,no-resolve\n"),
		},
	})
	if err != nil {
		t.Fatalf("compile converted routing: %v", err)
	}
	if len(compiled.Groups) != 3 {
		t.Fatalf("compiled groups = %+v", compiled.Groups)
	}
	last := compiled.Rules[len(compiled.Rules)-1]
	if !last.IsMatch() || string(last) != "MATCH,🚀 节点选择" {
		t.Fatalf("last rule = %q", last)
	}
}
