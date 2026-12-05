package legacyini

import (
	"context"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

// urlImportResponse builds a canned remote INI document from custom entries.
func urlImportResponse(lines ...string) []byte {
	return []byte("[custom]\n" + strings.Join(lines, "\n") + "\n")
}

// requestedCounts counts how often the fetcher saw one reference.
func requestedCounts(requested []string) map[string]int {
	counts := make(map[string]int, len(requested))
	for _, reference := range requested {
		counts[reference]++
	}
	return counts
}

// TestImportURLOnlyEntry covers a request that supplies a single URL and no
// entry, layer, files or import_root: the URL is the entrypoint.
func TestImportURLOnlyEntry(t *testing.T) {
	const entryURL = "https://cfg.example.test/imports/main.ini"
	fetcher := &fakeFetcher{responses: map[string][]byte{
		entryURL: urlImportResponse(
			"custom_proxy_group=🚀 节点选择`select`.*",
			"ruleset=🚀 节点选择,https://cfg.example.test/rules.list"),
	}}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
		URLs: []string{" " + entryURL + " "},
	})
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "🚀 节点选择" {
		t.Fatalf("groups = %v", got)
	}
	if len(preview.Routing.Rulesets) != 1 {
		t.Fatalf("rulesets = %+v", preview.Routing.Rulesets)
	}
	if preview.Tree.Kind != nodeKindEntry || preview.Tree.Ref != entryURL || preview.Tree.Source != sourceURL {
		t.Fatalf("tree = %+v, want the URL as the entry node", preview.Tree)
	}
	if len(preview.Tree.Children) != 0 {
		t.Fatalf("tree children = %+v, want none", preview.Tree.Children)
	}
	if got := requestedCounts(fetcher.requested); got[entryURL] != 1 || len(fetcher.requested) != 1 {
		t.Fatalf("requested = %v, want the entry URL exactly once", fetcher.requested)
	}
	for index, allowPrivate := range fetcher.private {
		if allowPrivate {
			t.Fatalf("fetch %d opted into private targets by default", index)
		}
	}
}

// TestImportURLOnlyMultipleURLs covers URL-only requests with several URLs: the
// first URL is the entrypoint and the rest are layers merged before it in list
// order, each fetched exactly once.
func TestImportURLOnlyMultipleURLs(t *testing.T) {
	const (
		entryURL = "https://cfg.example.test/imports/main.ini"
		baseURL  = "https://cfg.example.test/imports/base.ini"
		override = "https://cfg.example.test/imports/override.ini"
	)
	fetcher := &fakeFetcher{responses: map[string][]byte{
		entryURL: urlImportResponse(
			"custom_proxy_group=🚀 节点选择`select`.*",
			"custom_proxy_group=🎯 全球直连`select`[]DIRECT",
			"ruleset=🚀 节点选择,[]FINAL"),
		baseURL: urlImportResponse(
			"custom_proxy_group=🚀 节点选择`url-test`.*`https://cp.example.test/204`300",
			"custom_proxy_group=🇭🇰 香港节点`select`.*"),
		override: urlImportResponse(
			"custom_proxy_group=🛑 广告拦截`select`[]REJECT"),
	}}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
		URLs: []string{entryURL, baseURL, override},
	})
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	// Layers merge in URL list order before the entry: later definitions win.
	wantGroups := "🚀 节点选择|🇭🇰 香港节点|🛑 广告拦截|🎯 全球直连"
	if got := groupNames(preview.Routing); strings.Join(got, "|") != wantGroups {
		t.Fatalf("groups = %v, want %s", got, wantGroups)
	}
	if kind, _ := findGroup(t, preview.Routing, "🚀 节点选择").Members[0].Kind(); kind != domain.MemberMatch {
		t.Fatalf("the entry did not override the layer definition")
	}
	if preview.Tree.Kind != nodeKindEntry || preview.Tree.Ref != entryURL {
		t.Fatalf("tree root = %+v, want the first URL as entry", preview.Tree)
	}
	childRefs := make([]string, 0, len(preview.Tree.Children))
	for _, child := range preview.Tree.Children {
		if child.Kind != nodeKindLayer || child.Source != sourceURL {
			t.Fatalf("child = %+v, want a URL layer", child)
		}
		childRefs = append(childRefs, child.Ref)
	}
	if strings.Join(childRefs, "|") != baseURL+"|"+override {
		t.Fatalf("layer children = %v, want the remaining URLs in list order", childRefs)
	}
	wantOrder := []string{baseURL, override, entryURL}
	if strings.Join(fetcher.requested, "|") != strings.Join(wantOrder, "|") {
		t.Fatalf("fetch order = %v, want %v", fetcher.requested, wantOrder)
	}
	if counts := requestedCounts(fetcher.requested); len(counts) != 3 {
		t.Fatalf("fetch counts = %v, want each URL once", counts)
	}
}

// TestImportEntryWithURLLayer covers an explicit URL entry combined with a URL
// layer: the layer merges before the entry and the entry still wins.
func TestImportEntryWithURLLayer(t *testing.T) {
	const (
		entryURL = "https://cfg.example.test/imports/main.ini"
		layerURL = "https://cfg.example.test/imports/override.ini"
	)
	fetcher := &fakeFetcher{responses: map[string][]byte{
		entryURL: urlImportResponse(
			"custom_proxy_group=🚀 节点选择`select`.*",
			"ruleset=🚀 节点选择,[]FINAL"),
		layerURL: urlImportResponse(
			"custom_proxy_group=🚀 节点选择`url-test`.*`https://cp.example.test/204`300",
			"custom_proxy_group=Extra`select`[]DIRECT"),
	}}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
		Entry: entryURL,
		URLs:  []string{layerURL},
	})
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "🚀 节点选择|Extra" {
		t.Fatalf("groups = %v", got)
	}
	if kind, _ := findGroup(t, preview.Routing, "🚀 节点选择").Members[0].Kind(); kind != domain.MemberMatch {
		t.Fatalf("explicit entry did not override the URL layer")
	}
	if preview.Tree.Ref != entryURL || len(preview.Tree.Children) != 1 || preview.Tree.Children[0].Ref != layerURL {
		t.Fatalf("tree = %+v, want entry %s with layer %s", preview.Tree, entryURL, layerURL)
	}
	if want := []string{layerURL, entryURL}; strings.Join(fetcher.requested, "|") != strings.Join(want, "|") {
		t.Fatalf("fetch order = %v, want %v", fetcher.requested, want)
	}
}

// TestImportURLOnlyRelativeReferences covers relative references inside a
// URL-only import: they resolve against the containing URL directory and stay
// inside the SSRF-checked fetcher.
func TestImportURLOnlyRelativeReferences(t *testing.T) {
	const (
		entryURL = "https://cfg.example.test/imports/main.ini"
		baseURL  = "https://cfg.example.test/imports/fragments/base.ini"
	)
	fetcher := &fakeFetcher{responses: map[string][]byte{
		entryURL: urlImportResponse(
			"import=./fragments/base.ini",
			"custom_proxy_group=🚀 节点选择`select`.*",
			"ruleset=🚀 节点选择,[]FINAL"),
		baseURL: urlImportResponse(
			"custom_proxy_group=🎯 全球直连`select`[]DIRECT"),
	}}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
		URLs: []string{entryURL},
	})
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	// The imported document is an earlier layer.
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "🎯 全球直连|🚀 节点选择" {
		t.Fatalf("groups = %v", got)
	}
	if want := []string{entryURL, baseURL}; strings.Join(fetcher.requested, "|") != strings.Join(want, "|") {
		t.Fatalf("fetch order = %v, want %v", fetcher.requested, want)
	}
	if preview.Tree.Ref != entryURL || len(preview.Tree.Children) != 1 {
		t.Fatalf("tree = %+v, want the relative import as one child", preview.Tree)
	}
	child := preview.Tree.Children[0]
	if child.Ref != baseURL || child.Kind != nodeKindDocument || child.Source != sourceURL {
		t.Fatalf("child = %+v, want the resolved relative URL document", child)
	}
}

// TestImportLayerAndURLWithoutEntry covers explicit layers combined with URLs
// and no entry: the documented precedence keeps the first layer as the
// entrypoint and the URLs as layers merged before it.
func TestImportLayerAndURLWithoutEntry(t *testing.T) {
	const layerURL = "https://cfg.example.test/imports/override.ini"
	fetcher := &fakeFetcher{responses: map[string][]byte{
		layerURL: urlImportResponse(
			"custom_proxy_group=Extra`select`[]DIRECT"),
	}}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
		Layers: []Layer{{Name: "main.ini", Content: []byte("[custom]\n" +
			"custom_proxy_group=🚀 节点选择`select`.*\n")}},
		URLs: []string{layerURL},
	})
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	if preview.Tree.Kind != nodeKindEntry || preview.Tree.Ref != "main.ini" {
		t.Fatalf("tree = %+v, want the first layer as entry", preview.Tree)
	}
	if len(preview.Tree.Children) != 1 || preview.Tree.Children[0].Ref != layerURL {
		t.Fatalf("tree children = %+v, want the URL layer", preview.Tree.Children)
	}
	// The layer is the entry, so it merges after the URL layer.
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "Extra|🚀 节点选择" {
		t.Fatalf("groups = %v", got)
	}
	if want := []string{layerURL}; strings.Join(fetcher.requested, "|") != strings.Join(want, "|") {
		t.Fatalf("fetch order = %v, want %v", fetcher.requested, want)
	}
}

// TestImportWithoutEntryOrURLStillFails confirms that input which names no
// entrypoint and no URL still reports INI011: uploaded files alone never become
// an implicit entry, and blank URL entries do not count as URLs.
func TestImportWithoutEntryOrURLStillFails(t *testing.T) {
	cases := []struct {
		name    string
		request ImportRequest
	}{
		{
			name: "files only",
			request: ImportRequest{Files: map[string][]byte{
				"main.ini": []byte("[custom]\n"),
			}},
		},
		{
			name:    "blank urls",
			request: ImportRequest{URLs: []string{"", "   "}},
		},
		{
			name:    "empty request",
			request: ImportRequest{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			preview := importFailure(t, tc.request)
			requireCode(t, preview.Diagnostics, CodeMissingEntry)
		})
	}
}
