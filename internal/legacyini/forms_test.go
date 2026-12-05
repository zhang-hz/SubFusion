package legacyini

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
)

// fixtureZip packages the ACL4SSR fixture entry and its references into a zip
// bundle rooted at the entry file.
func fixtureZip(t *testing.T) []byte {
	t.Helper()
	files := map[string]string{
		"acl4ssr.ini":                   "acl4ssr.ini",
		"ini/fragments/base.ini":        "ini/fragments/base.ini",
		"ini/snippets/groups.txt":       "ini/snippets/groups.txt",
		"ini/snippets/groups-extra.txt": "ini/snippets/groups-extra.txt",
		"ini/snippets/rulesets.txt":     "ini/snippets/rulesets.txt",
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, relative := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create zip member %s: %v", name, err)
		}
		if _, err := entry.Write(readFixture(t, relative)); err != nil {
			t.Fatalf("write zip member %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	return buffer.Bytes()
}

func TestImportSingleFile(t *testing.T) {
	preview := importPreview(t, ImportRequest{
		Entry:      "testdata/fixtures/ini/fragments/base.ini",
		ImportRoot: repoRoot(t),
	})
	routing := preview.Routing
	if got := groupNames(routing); strings.Join(got, "|") != "🇭🇰 香港节点|🎯 全球直连|🔧 高级匹配" {
		t.Fatalf("groups = %v", got)
	}
	if len(routing.Rulesets) != 3 {
		t.Fatalf("rulesets = %+v", routing.Rulesets)
	}
	if len(routing.NodeOps.Rename) != 1 || len(routing.NodeOps.Include) != 1 {
		t.Fatalf("node ops = %+v", routing.NodeOps)
	}
	if len(preview.Tree.Children) != 0 {
		t.Fatalf("single file tree should have no children: %+v", preview.Tree.Children)
	}
	if preview.Report.Groups != 3 {
		t.Fatalf("report groups = %d", preview.Report.Groups)
	}
}

func TestImportItemLevelFragments(t *testing.T) {
	request := ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"custom_proxy_group=!!import:groups.txt\n" +
				"custom_proxy_group=🚀 节点选择`select`.*\n" +
				"custom_proxy_group=🛑 广告拦截`select`[]REJECT\n" +
				"ruleset=!!import:rulesets.txt\n" +
				"ruleset=🚀 节点选择,[]FINAL\n"),
			"groups.txt":       readFixture(t, "ini/snippets/groups.txt"),
			"groups-extra.txt": readFixture(t, "ini/snippets/groups-extra.txt"),
			"rulesets.txt":     readFixture(t, "ini/snippets/rulesets.txt"),
		},
	}
	preview := importPreview(t, request)
	// Fragment items splice in place: the fragment groups precede the groups
	// defined after the !!import: line in the entry file.
	want := []string{
		"♻️ 自动选择", "🇸🇬 新加坡节点", "🇺🇸 美国节点", "🇯🇵 日本节点",
		"🚀 节点选择", "🛑 广告拦截",
	}
	if got := groupNames(preview.Routing); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("groups = %v, want %v", got, want)
	}
	if len(preview.Routing.Rulesets) != 2 {
		t.Fatalf("rulesets = %+v", preview.Routing.Rulesets)
	}
	if len(preview.Tree.Children) != 2 {
		t.Fatalf("root children = %d, want the two fragment documents", len(preview.Tree.Children))
	}
}

func TestImportWholeFile(t *testing.T) {
	request := ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"import=./base.ini\n" +
				"custom_proxy_group=🇭🇰 香港节点`select`[]DIRECT\n" +
				"custom_proxy_group=🛑 广告拦截`select`[]REJECT\n" +
				"ruleset=🛑 广告拦截,[]FINAL\n" +
				"rename=main@m\n"),
			"base.ini": []byte("[custom]\n" +
				"custom_proxy_group=🇭🇰 香港节点`url-test`.*`https://cp.example.test/204`300\n" +
				"custom_proxy_group=🎯 全球直连`select`[]DIRECT\n" +
				"rename=base@b\n"),
		},
	}
	preview := importPreview(t, request)
	routing := preview.Routing
	// The imported document is an earlier layer: the entry override keeps the
	// base position and its own new group is appended.
	if got := groupNames(routing); strings.Join(got, "|") != "🇭🇰 香港节点|🎯 全球直连|🛑 广告拦截" {
		t.Fatalf("groups = %v", got)
	}
	hongkong := findGroup(t, routing, "🇭🇰 香港节点")
	if hongkong.Type != domain.GroupTypeSelect {
		t.Fatalf("override kept old definition: %+v", hongkong)
	}
	if got := renameMatches(routing.NodeOps.Rename); strings.Join(got, "|") != "base|main" {
		t.Fatalf("rename order = %v", got)
	}
	if len(routing.Rules) != 1 || string(routing.Rules[0]) != "MATCH,🛑 广告拦截" {
		t.Fatalf("rules = %v", routing.Rules)
	}
	if len(preview.Tree.Children) != 1 || preview.Tree.Children[0].Kind != nodeKindDocument {
		t.Fatalf("tree children = %+v", preview.Tree.Children)
	}
}

func TestImportMultiLayer(t *testing.T) {
	preview := importPreview(t, fixtureMultiLayerRequest(t))
	if len(preview.Routing.Groups) != 10 || len(preview.Routing.Rulesets) != 7 {
		t.Fatalf("groups/rulesets = %d/%d, want 10/7", len(preview.Routing.Groups), len(preview.Routing.Rulesets))
	}
	if len(preview.Tree.Children) != 5 {
		t.Fatalf("tree children = %d, want 2 layers + 3 imports", len(preview.Tree.Children))
	}
	// Layer order matters: the later layer overrides the earlier group in place.
	if got := groupNames(preview.Routing)[0]; got != "🚀 节点选择" {
		t.Fatalf("first group = %q", got)
	}
	selector := findGroup(t, preview.Routing, "🚀 节点选择")
	if selector.Type != domain.GroupTypeSelect || len(selector.Members) != 2 {
		t.Fatalf("selector group = %+v", selector)
	}
}

func TestImportZipBundle(t *testing.T) {
	zipData := fixtureZip(t)
	request := ImportRequest{
		Entry:  "acl4ssr.ini",
		Zip:    zipData,
		Layers: []Layer{fixtureLayer(t, "ini/layers/10-groups.ini"), fixtureLayer(t, "ini/layers/20-override.ini")},
	}
	preview := importPreview(t, request)
	zipped, err := yaml.Marshal(preview.Routing)
	if err != nil {
		t.Fatalf("marshal zip routing: %v", err)
	}
	// A zip bundle produces the same model as the equivalent filesystem import.
	filesystem := importPreview(t, fixtureMultiLayerRequest(t))
	filesystemModel, err := yaml.Marshal(filesystem.Routing)
	if err != nil {
		t.Fatalf("marshal filesystem routing: %v", err)
	}
	if !bytes.Equal(zipped, filesystemModel) {
		t.Fatalf("zip and filesystem imports differ:\n%s\n---\n%s", zipped, filesystemModel)
	}
	if preview.Tree.Source != sourceZip {
		t.Fatalf("zip tree source = %q", preview.Tree.Source)
	}
	if len(preview.Tree.Children) != 5 {
		t.Fatalf("zip root children = %d, want the two layers plus three entry imports", len(preview.Tree.Children))
	}
}

func TestImportNativeYAMLImports(t *testing.T) {
	request := ImportRequest{
		Entry: "entry.yaml",
		Files: map[string][]byte{
			"entry.yaml": []byte("version: 1\n" +
				"imports:\n" +
				"  - ./base.ini\n" +
				"  - ./native.yaml\n" +
				"rules:\n" +
				"  - \"MATCH,🚀 节点选择\"\n"),
			"base.ini": []byte("[custom]\n" +
				"custom_proxy_group=🚀 节点选择`select`.*\n" +
				"custom_proxy_group=🎯 全球直连`select`[]DIRECT\n" +
				"ruleset=🎯 全球直连,[]GEOIP,CN\n" +
				"ruleset=🎯 全球直连,[]FINAL\n"),
			"native.yaml": []byte("version: 1\n" +
				"node_ops:\n" +
				"  include:\n" +
				"    - \"(香港)\"\n" +
				"groups:\n" +
				"  - name: Extra\n" +
				"    type: select\n" +
				"    members:\n" +
				"      - {ref: DIRECT}\n" +
				"rules:\n" +
				"  - \"DOMAIN-SUFFIX,example.test,Extra\"\n" +
				"  - \"MATCH,Extra\"\n"),
		},
	}
	preview := importPreview(t, request)
	routing := preview.Routing
	if got := groupNames(routing); strings.Join(got, "|") != "🚀 节点选择|🎯 全球直连|Extra" {
		t.Fatalf("groups = %v", got)
	}
	if len(routing.Rulesets) != 1 || routing.Rulesets[0].Geoip != "CN" {
		t.Fatalf("rulesets = %+v", routing.Rulesets)
	}
	if len(routing.NodeOps.Include) != 1 || routing.NodeOps.Include[0] != "(香港)" {
		t.Fatalf("include ops = %v", routing.NodeOps.Include)
	}
	wantRules := []string{"DOMAIN-SUFFIX,example.test,Extra", "MATCH,🚀 节点选择"}
	gotRules := make([]string, 0, len(routing.Rules))
	for _, rule := range routing.Rules {
		gotRules = append(gotRules, string(rule))
	}
	if strings.Join(gotRules, "|") != strings.Join(wantRules, "|") {
		t.Fatalf("rules = %v, want %v", gotRules, wantRules)
	}
	if !hasCode(preview.Diagnostics, CodeConflict) {
		t.Fatalf("expected FINAL/MATCH override warning:\n%s", formatDiagnostics(preview.Diagnostics))
	}
	if len(preview.Tree.Children) != 2 {
		t.Fatalf("native entry children = %d", len(preview.Tree.Children))
	}
}

func TestImportNativeLayer(t *testing.T) {
	request := ImportRequest{
		Layers: []Layer{{
			Name: "overrides.yaml",
			Content: []byte("version: 1\n" +
				"node_ops:\n" +
				"  emoji:\n" +
				"    add: true\n" +
				"    rules:\n" +
				"      - {match: \"(港)\", emoji: \"🇭🇰\"}\n" +
				"groups:\n" +
				"  - name: Extra\n" +
				"    type: select\n" +
				"    members:\n" +
				"      - {ref: DIRECT}\n"),
		}},
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"custom_proxy_group=🚀 节点选择`select`.*\n" +
				"ruleset=🚀 节点选择,[]FINAL\n"),
		},
	}
	preview := importPreview(t, request)
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "Extra|🚀 节点选择" {
		t.Fatalf("groups = %v", got)
	}
	if !preview.Routing.NodeOps.Emoji.Add || len(preview.Routing.NodeOps.Emoji.Rules) != 1 {
		t.Fatalf("native node ops not merged: %+v", preview.Routing.NodeOps)
	}
}

func TestImportURLReferences(t *testing.T) {
	fetcher := &fakeFetcher{responses: map[string][]byte{
		"https://cfg.example.test/imports/main.ini": []byte("[custom]\n" +
			"import=./base.ini\n" +
			"custom_proxy_group=🚀 节点选择`select`.*\n" +
			"ruleset=🚀 节点选择,[]FINAL\n"),
		"https://cfg.example.test/imports/base.ini": []byte("[custom]\n" +
			"custom_proxy_group=🎯 全球直连`select`[]DIRECT\n"),
	}}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
		Entry: "https://cfg.example.test/imports/main.ini",
	})
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "🎯 全球直连|🚀 节点选择" {
		t.Fatalf("groups = %v", got)
	}
	if len(fetcher.requested) != 2 {
		t.Fatalf("fetched %v", fetcher.requested)
	}
	if fetcher.requested[1] != "https://cfg.example.test/imports/base.ini" {
		t.Fatalf("relative URL import resolved to %q", fetcher.requested[1])
	}
	for _, allowPrivate := range fetcher.private {
		if allowPrivate {
			t.Fatalf("allowPrivate must default to false")
		}
	}
}

func TestImportURLLayer(t *testing.T) {
	fetcher := &fakeFetcher{responses: map[string][]byte{
		"https://cfg.example.test/layers/override.ini": []byte("[custom]\n" +
			"custom_proxy_group=🚀 节点选择`select`[]DIRECT\n" +
			"custom_proxy_group=Extra`select`[]DIRECT\n"),
	}}
	request := ImportRequest{
		URLs:  []string{"https://cfg.example.test/layers/override.ini"},
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"custom_proxy_group=🚀 节点选择`select`.*\n" +
				"custom_proxy_group=🎯 全球直连`select`[]DIRECT\n" +
				"ruleset=🚀 节点选择,[]FINAL\n"),
		},
	}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), request)
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "🚀 节点选择|Extra|🎯 全球直连" {
		t.Fatalf("groups = %v", got)
	}
	// The entry is the last input, so its definition overrides the URL layer.
	selector := findGroup(t, preview.Routing, "🚀 节点选择")
	if kind, _ := selector.Members[0].Kind(); kind != domain.MemberMatch {
		t.Fatalf("entry group definition lost: %+v", selector)
	}
}

func TestImportReimportDiffModel(t *testing.T) {
	build := func(groupType string) ImportRequest {
		return ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\n" +
					"custom_proxy_group=🚀 节点选择`" + groupType + "`.*`https://cp.example.test/204`300\n" +
					"custom_proxy_group=🎯 全球直连`select`[]DIRECT\n" +
					"ruleset=🚀 节点选择,[]FINAL\n"),
			},
		}
	}
	first, err := Importer{}.Preview(context.Background(), build("url-test"))
	if err != nil {
		t.Fatalf("first preview: %v", err)
	}
	second, err := Importer{}.Preview(context.Background(), build("url-test"))
	if err != nil {
		t.Fatalf("second preview: %v", err)
	}
	if !reflect.DeepEqual(first.Routing, second.Routing) {
		t.Fatalf("re-import is not deterministic")
	}
	changed, err := Importer{}.Preview(context.Background(), build("fallback"))
	if err != nil {
		t.Fatalf("changed preview: %v", err)
	}
	if reflect.DeepEqual(first.Routing, changed.Routing) {
		t.Fatalf("changed input produced the same model")
	}
	if len(first.Routing.Groups) != len(changed.Routing.Groups) {
		t.Fatalf("unexpected structural change: %d vs %d", len(first.Routing.Groups), len(changed.Routing.Groups))
	}
	if findGroup(t, first.Routing, "🚀 节点选择").Type == findGroup(t, changed.Routing, "🚀 节点选择").Type {
		t.Fatalf("changed group type not reflected")
	}
}

func TestImportFailureLeavesRoutingZero(t *testing.T) {
	preview := importFailure(t, ImportRequest{
		Entry: "missing.ini",
		Files: map[string][]byte{},
	})
	if !reflect.DeepEqual(preview.Routing, domain.Routing{}) {
		t.Fatalf("failed import returned a routing: %+v", preview.Routing)
	}
}

func TestImportMissingEntry(t *testing.T) {
	preview := importFailure(t, ImportRequest{})
	requireCode(t, preview.Diagnostics, CodeMissingEntry)
}

func TestImportCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Importer{}.Preview(ctx, ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{"main.ini": []byte("[custom]\n")},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled preview error = %v", err)
	}
}
