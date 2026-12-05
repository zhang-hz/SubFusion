package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

// importPreviewSummaryModel is the intermediate model used by the structured
// import-preview tests: one group, one URL ruleset, one GEOSITE ruleset, one
// inline ruleset and the terminal MATCH rule.
const importPreviewSummaryModel = `version: 1
groups:
  - name: "🚀 SubProxy"
    type: select
    members:
      - all: true
      - ref: DIRECT
rulesets:
  - group: "🚀 SubProxy"
    url: https://raw.example.test/Siliconeer.list
    format: auto
  - group: "🚀 SubProxy"
    geosite: cn
  - group: "🚀 SubProxy"
    inline:
      - DOMAIN-SUFFIX,inline.example.test
rules:
  - "MATCH,🚀 SubProxy"
`

// TestImportPreviewSummarizesIntermediateModel pins the structured preview
// contract: the routing block carries group, ruleset and rule arrays that mirror
// the intermediate model, while ruleset contents are not expanded yet.
func TestImportPreviewSummarizesIntermediateModel(t *testing.T) {
	env := newTestEnv(t)
	model, err := defaultRoutingParser(context.Background(), []byte(importPreviewSummaryModel))
	if err != nil {
		t.Fatalf("parse routing: %v", err)
	}
	tree := domain.ImportTree{Ref: "https://raw.example.test/main.ini", Kind: "entry", Source: "url", Items: 106}
	unsupported := domain.Diagnostics{{
		Severity: domain.SeverityWarning,
		Code:     "INI013",
		Scope:    domain.ScopeRouting,
		Message:  `unsupported key "clash_use_new_field_name" in [node_pref]`,
	}}
	env.service.Importer = &fakeImporter{result: ImportResult{
		Routing: model,
		Tree:    tree,
		Report:  domain.ImportReport{Tree: tree, Groups: 1, Rulesets: 3, Rules: 1, Unsupported: unsupported, Diagnostics: unsupported},
	}}

	preview, err := env.service.PreviewImport(context.Background(), ImportRequest{Entry: tree.Ref})
	if err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	if preview.ImportID == nil {
		t.Fatalf("preview did not return an import id: %+v", preview.Diagnostics)
	}
	if preview.Tree == nil || preview.Tree.Ref != tree.Ref || preview.Tree.Kind != "entry" {
		t.Fatalf("tree = %+v, want the typed import tree", preview.Tree)
	}
	if preview.Report == nil || preview.Report.Groups != 1 || len(preview.Report.Unsupported) != 1 {
		t.Fatalf("report = %+v, want the typed import report", preview.Report)
	}

	if preview.Routing == nil {
		t.Fatalf("preview has no routing summary: %+v", preview)
	}
	summary := *preview.Routing
	if summary.Counts != (RoutingCounts{Groups: 1, Rulesets: 3, Rules: 1}) {
		t.Fatalf("counts = %+v", summary.Counts)
	}
	if len(summary.Groups) != 1 {
		t.Fatalf("groups = %+v, want one structured group", summary.Groups)
	}
	group := summary.Groups[0]
	if group.Name != "🚀 SubProxy" || group.Type != domain.GroupTypeSelect {
		t.Fatalf("group = %+v", group)
	}
	wantMembers := []ImportPreviewMember{{Kind: "all", Value: "true"}, {Kind: "ref", Value: "DIRECT"}}
	if len(group.Members) != len(wantMembers) {
		t.Fatalf("group members = %+v", group.Members)
	}
	for index, want := range wantMembers {
		if group.Members[index] != want {
			t.Fatalf("group member[%d] = %+v, want %+v", index, group.Members[index], want)
		}
	}

	if len(summary.Rulesets) != 3 {
		t.Fatalf("rulesets = %+v, want three structured rulesets", summary.Rulesets)
	}
	urlRuleset := summary.Rulesets[0]
	if urlRuleset.Group != "🚀 SubProxy" || urlRuleset.Kind != "url" ||
		urlRuleset.URL != "https://raw.example.test/Siliconeer.list" ||
		urlRuleset.Format != domain.RulesetFormatAuto {
		t.Fatalf("url ruleset = %+v", urlRuleset)
	}
	if geosite := summary.Rulesets[1]; geosite.Kind != "geosite" || geosite.Geosite != "cn" || geosite.Group != "🚀 SubProxy" {
		t.Fatalf("geosite ruleset = %+v", geosite)
	}
	if inline := summary.Rulesets[2]; inline.Kind != "inline" || inline.Items != 1 {
		t.Fatalf("inline ruleset = %+v", inline)
	}

	// The summary lists explicit model rules only; ruleset contents are inlined
	// by the routing compiler at generation, never by the import preview.
	if len(summary.Rules) != 1 || summary.Rules[0].Rule != "MATCH,🚀 SubProxy" || summary.Rules[0].Type != "MATCH" {
		t.Fatalf("rules = %+v", summary.Rules)
	}
	for _, rule := range summary.Rules {
		if strings.Contains(rule.Rule, "inline.example.test") {
			t.Fatalf("ruleset content leaked into the explicit rules: %+v", summary.Rules)
		}
	}

	// The response encodes typed objects, not opaque raw JSON blobs.
	encoded, err := json.Marshal(preview)
	if err != nil {
		t.Fatalf("marshal preview: %v", err)
	}
	var decoded struct {
		Tree    domain.ImportNode    `json:"tree"`
		Report  domain.ImportReport  `json:"report"`
		Routing ImportPreviewRouting `json:"routing"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if decoded.Report.Unsupported[0].Code != "INI013" || decoded.Tree.Ref != tree.Ref {
		t.Fatalf("encoded preview lost the structured tree/report: %s", encoded)
	}
	if len(decoded.Routing.Groups) != 1 || len(decoded.Routing.Rulesets) != 3 {
		t.Fatalf("encoded routing summary = %+v", decoded.Routing)
	}
}

// TestImportPreviewFailureOmitsStructuredPreview confirms a failed conversion
// reports diagnostics only instead of a fabricated tree/report/model.
func TestImportPreviewFailureOmitsStructuredPreview(t *testing.T) {
	env := newTestEnv(t)
	env.service.Importer = &fakeImporter{err: errorFromDiagnostics(domain.Diagnostics{{
		Severity: domain.SeverityError,
		Code:     "INI011",
		Scope:    domain.ScopeRouting,
		Message:  "import has no entrypoint",
	}})}

	preview, err := env.service.PreviewImport(context.Background(), ImportRequest{})
	if err != nil {
		t.Fatalf("PreviewImport converted failure = %v, want a successful preview with diagnostics", err)
	}
	if preview.ImportID != nil {
		t.Fatalf("import_id = %q, want nil for a failed conversion", *preview.ImportID)
	}
	if preview.Routing != nil || preview.Tree != nil || preview.Report != nil {
		t.Fatalf("failed preview fabricated routing/tree/report: routing=%+v tree=%+v report=%+v",
			preview.Routing, preview.Tree, preview.Report)
	}
	if len(preview.Diagnostics) == 0 || preview.Diagnostics[0].Code != "INI011" {
		t.Fatalf("diagnostics = %+v, want INI011", preview.Diagnostics)
	}
}
