package legacyini

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestImportItemLevelNodeOperations(t *testing.T) {
	request := ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"custom_proxy_group=A`select`.*\n" +
				"rename=!!import:rename.txt\n" +
				"emoji=!!import:emoji.txt\n" +
				"include_remarks=!!import:include.txt\n" +
				"exclude_remarks=!!import:exclude.txt\n" +
				"ruleset=A,[]FINAL\n"),
			"rename.txt":  []byte("first@1\nsecond@2\n"),
			"emoji.txt":   []byte("(港|HK),🇭🇰\n(日|JP),🇯🇵\n"),
			"include.txt": []byte("(香港|日本)\n"),
			"exclude.txt": []byte("(剩余流量)\n"),
		},
	}
	preview := importPreview(t, request)
	routing := preview.Routing
	if len(routing.NodeOps.Rename) != 2 {
		t.Fatalf("rename = %+v", routing.NodeOps.Rename)
	}
	if len(routing.NodeOps.Emoji.Rules) != 2 {
		t.Fatalf("emoji rules = %+v", routing.NodeOps.Emoji.Rules)
	}
	if len(routing.NodeOps.Include) != 1 || len(routing.NodeOps.Exclude) != 1 {
		t.Fatalf("remarks = %+v", routing.NodeOps)
	}
}

func TestImportFragmentFromURL(t *testing.T) {
	fetcher := &fakeFetcher{responses: map[string][]byte{
		"https://cfg.example.test/snippets/groups.txt": []byte("A`select`.*\nB`select`[]DIRECT\n"),
	}}
	request := ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"custom_proxy_group=!!import:https://cfg.example.test/snippets/groups.txt\n" +
				"ruleset=B,[]FINAL\n"),
		},
	}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), request)
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "A|B" {
		t.Fatalf("groups = %v", got)
	}
	if len(fetcher.requested) != 1 {
		t.Fatalf("requested = %v", fetcher.requested)
	}
}

func TestImportDoesNotFetchRulesetURLs(t *testing.T) {
	fetcher := &fakeFetcher{errs: map[string]error{}}
	request := ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"custom_proxy_group=A`select`.*\n" +
				"ruleset=A,https://rules.example.test/list.txt\n" +
				"ruleset=A,clash-domain:https://rules.example.test/domain.yaml\n" +
				"ruleset=A,[]GEOSITE,gfw\n" +
				"ruleset=A,[]FINAL\n"),
		},
	}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), request)
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	if len(fetcher.requested) != 0 {
		t.Fatalf("ruleset URLs were fetched at import time: %v", fetcher.requested)
	}
	if len(preview.Routing.Rulesets) != 3 {
		t.Fatalf("rulesets = %+v", preview.Routing.Rulesets)
	}
}

func TestImportInlineLayerBaseURL(t *testing.T) {
	fetcher := &fakeFetcher{responses: map[string][]byte{
		"https://cfg.example.test/layers/imported.ini": []byte("[custom]\n" +
			"custom_proxy_group=Extra`select`[]DIRECT\n"),
	}}
	request := ImportRequest{
		Layers: []Layer{{
			Name:    "override.ini",
			BaseURL: "https://cfg.example.test/layers/override.ini",
			Content: []byte("[custom]\nimport=./imported.ini\n"),
		}},
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"custom_proxy_group=🚀 节点选择`select`.*\n" +
				"ruleset=🚀 节点选择,[]FINAL\n"),
		},
	}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), request)
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "Extra|🚀 节点选择" {
		t.Fatalf("groups = %v", got)
	}
	if len(fetcher.requested) != 1 || fetcher.requested[0] != "https://cfg.example.test/layers/imported.ini" {
		t.Fatalf("requested = %v", fetcher.requested)
	}
}

func TestImportNativeYAMLLocalFile(t *testing.T) {
	dir := t.TempDir()
	writeImportFile(t, dir, "entry.yaml", []byte("version: 1\n"+
		"imports:\n"+
		"  - ./base.ini\n"+
		"groups:\n"+
		"  - name: Extra\n"+
		"    type: select\n"+
		"    members:\n"+
		"      - {ref: DIRECT}\n"+
		"rules:\n"+
		"  - \"MATCH,Extra\"\n"))
	writeImportFile(t, dir, "base.ini", []byte("[custom]\n"+
		"custom_proxy_group=🚀 节点选择`select`.*\n"+
		"ruleset=Extra,[]GEOSITE,cn\n"+
		"ruleset=Extra,[]FINAL\n"))
	preview := importPreview(t, ImportRequest{Entry: "entry.yaml", ImportRoot: dir})
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "🚀 节点选择|Extra" {
		t.Fatalf("groups = %v", got)
	}
	if len(preview.Routing.Rulesets) != 1 || preview.Routing.Rulesets[0].Geosite != "cn" {
		t.Fatalf("rulesets = %+v", preview.Routing.Rulesets)
	}
	if len(preview.Routing.Rules) != 1 || string(preview.Routing.Rules[0]) != "MATCH,Extra" {
		t.Fatalf("rules = %v", preview.Routing.Rules)
	}
}

func TestImportInvalidNativeYAML(t *testing.T) {
	preview := importFailure(t, ImportRequest{
		Entry: "entry.yaml",
		Files: map[string][]byte{
			"entry.yaml": []byte("version: 1\nunknown_field: true\n"),
		},
	})
	requireCode(t, preview.Diagnostics, CodeSyntax)
}

func TestImportMultipleWholeFileImports(t *testing.T) {
	request := ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"import=./first.ini\n" +
				"import=./second.ini\n" +
				"custom_proxy_group=D`select`[]DIRECT\n" +
				"ruleset=D,[]FINAL\n"),
			"first.ini": []byte("[custom]\n" +
				"custom_proxy_group=A`select`.*\n" +
				"rename=first@1\n"),
			"second.ini": []byte("[custom]\n" +
				"custom_proxy_group=A`fallback`.*`https://cp.example.test/204`300\n" +
				"rename=second@2\n"),
		},
	}
	preview := importPreview(t, request)
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "A|D" {
		t.Fatalf("groups = %v", got)
	}
	if group := findGroup(t, preview.Routing, "A"); group.Type != "fallback" {
		t.Fatalf("second import did not win: %+v", group)
	}
	if got := renameMatches(preview.Routing.NodeOps.Rename); strings.Join(got, "|") != "first|second" {
		t.Fatalf("rename order = %v", got)
	}
}

func TestImportTreeHashes(t *testing.T) {
	preview := importPreview(t, ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\ncustom_proxy_group=A`select`.*\nruleset=A,[]FINAL\n"),
		},
	})
	digest := sha256.Sum256([]byte("[custom]\ncustom_proxy_group=A`select`.*\nruleset=A,[]FINAL\n"))
	want := hex.EncodeToString(digest[:])
	if preview.Tree.Hash != want {
		t.Fatalf("tree hash = %q, want %q", preview.Tree.Hash, want)
	}
	if preview.Report.Tree.Hash != want {
		t.Fatalf("report tree hash mismatch")
	}
}

func TestImportPreviewRoundTripSchema(t *testing.T) {
	// The preview routing must already be schema-valid before it is persisted.
	preview := importPreview(t, fixtureMultiLayerRequest(t))
	if err := preview.Routing.Validate(); err != nil {
		t.Fatalf("preview routing invalid: %v", err)
	}
}
