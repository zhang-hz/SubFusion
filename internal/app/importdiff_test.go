package app

import (
	"context"
	"encoding/json"
	"testing"

	"subfusion/internal/domain"
)

// importTargetRoutingYAML is the stored routing of the re-import tests. Its
// groups, rulesets, rules, compile switches and node operations all differ from
// importSourceRoutingYAML.
const importTargetRoutingYAML = `version: 1
compile_options:
  enable_rules: true
  overwrite_base_rules: true
node_ops:
  include: ["Old"]
groups:
  - name: Proxy
    type: select
    members:
      - all: true
  - name: OldGroup
    type: url-test
    members:
      - all: true
    url: "https://example.test/health"
    interval: 300
rulesets:
  - {group: Proxy, url: "https://example.test/keep.list"}
  - {group: Proxy, url: "https://example.test/old.list"}
rules:
  - "DOMAIN,old.example.test,Proxy"
  - "DOMAIN,keep.example.test,Proxy"
  - "MATCH,Proxy"
`

// importSourceRoutingYAML is the freshly imported model of the re-import tests.
const importSourceRoutingYAML = `version: 1
compile_options:
  enable_rules: true
  overwrite_base_rules: false
node_ops:
  include: ["New"]
groups:
  - name: Proxy
    type: select
    members:
      - all: true
  - name: NewGroup
    type: url-test
    members:
      - all: true
    url: "https://example.test/health"
    interval: 600
rulesets:
  - {group: Proxy, url: "https://example.test/keep.list"}
  - {group: Proxy, url: "https://example.test/new.list"}
rules:
  - "DOMAIN,new.example.test,Proxy"
  - "DOMAIN,keep.example.test,Proxy"
  - "MATCH,Proxy"
`

// mustParseRoutingYAML parses one routing model with the built-in strict parser.
func mustParseRoutingYAML(t *testing.T, modelYAML string) domain.Routing {
	t.Helper()
	routing, err := defaultRoutingParser(context.Background(), []byte(modelYAML))
	if err != nil {
		t.Fatalf("parse routing: %v", err)
	}
	return routing
}

// installImportResult points the importer seam at one converted model.
func installImportResult(t *testing.T, env *testEnv, modelYAML string) {
	t.Helper()
	env.service.Importer = &fakeImporter{result: ImportResult{
		Routing: mustParseRoutingYAML(t, modelYAML),
		Tree:    domain.ImportNode{Ref: "main.ini", Kind: "entry"},
		Report:  domain.ImportReport{Groups: 2, Rulesets: 2, Rules: 3},
	}}
}

// findDiffEntry returns the first diff row matching kind, op and name.
func findDiffEntry(diff *ImportDiff, kind string, op ImportDiffOperation, name string) *ImportDiffEntry {
	if diff == nil {
		return nil
	}
	for i := range diff.Changes {
		entry := diff.Changes[i]
		if entry.Kind == kind && entry.Op == op && entry.Name == name {
			return &entry
		}
	}
	return nil
}

func TestImportPreviewDiffReportsChanges(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	if err := env.store.CreateRouting(ctx, domain.RoutingRecord{ID: "rt", Name: "ACL4SSR DIY", ModelYAML: importTargetRoutingYAML}); err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
	installImportResult(t, env, importSourceRoutingYAML)

	preview, err := env.service.PreviewImport(ctx, ImportRequest{Entry: "main.ini", TargetRoutingID: "rt"})
	if err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	if preview.ImportID == nil {
		t.Fatalf("preview has no import id: %+v", preview)
	}
	diff := preview.Diff
	if diff == nil {
		t.Fatalf("preview has no diff")
	}
	if diff.TargetRoutingID != "rt" || !diff.Changed {
		t.Fatalf("diff header = %+v", diff)
	}
	// Groups: one removed, one added; Proxy is unchanged.
	if diff.Summary.Groups.Removed != 1 || diff.Summary.Groups.Added != 1 || diff.Summary.Groups.Modified != 0 {
		t.Fatalf("group counts = %+v", diff.Summary.Groups)
	}
	if entry := findDiffEntry(diff, diffKindGroups, ImportDiffRemoved, "OldGroup"); entry == nil {
		t.Fatalf("missing removed group: %+v", diff.Changes)
	}
	if entry := findDiffEntry(diff, diffKindGroups, ImportDiffAdded, "NewGroup"); entry == nil {
		t.Fatalf("missing added group: %+v", diff.Changes)
	}
	// Rulesets match by group and source.
	if diff.Summary.Rulesets.Removed != 1 || diff.Summary.Rulesets.Added != 1 {
		t.Fatalf("ruleset counts = %+v", diff.Summary.Rulesets)
	}
	if entry := findDiffEntry(diff, diffKindRulesets, ImportDiffAdded, "Proxy -> https://example.test/new.list"); entry == nil {
		t.Fatalf("missing added ruleset: %+v", diff.Changes)
	}
	// Rules match by text: changed rules are one removal plus one addition.
	if diff.Summary.Rules.Removed != 1 || diff.Summary.Rules.Added != 1 {
		t.Fatalf("rule counts = %+v", diff.Summary.Rules)
	}
	if entry := findDiffEntry(diff, diffKindRules, ImportDiffRemoved, "DOMAIN,old.example.test,Proxy"); entry == nil {
		t.Fatalf("missing removed rule: %+v", diff.Changes)
	}
	// Compile switch and node operations changes are modifications with values.
	if diff.Summary.CompileOptions.Modified != 1 {
		t.Fatalf("compile option counts = %+v", diff.Summary.CompileOptions)
	}
	option := findDiffEntry(diff, diffKindCompileOptions, ImportDiffModified, "overwrite_base_rules")
	if option == nil || option.Before != "true" || option.After != "false" {
		t.Fatalf("compile option entry = %+v", option)
	}
	if diff.Summary.NodeOps.Modified != 1 {
		t.Fatalf("node op counts = %+v", diff.Summary.NodeOps)
	}
	nodeOp := findDiffEntry(diff, diffKindNodeOps, ImportDiffModified, "include")
	if nodeOp == nil || nodeOp.Before != `["Old"]` || nodeOp.After != `["New"]` {
		t.Fatalf("node op entry = %+v", nodeOp)
	}
	// Totals sum every collection and JSON serialization is stable.
	if diff.Summary.Total.Added != 3 || diff.Summary.Total.Removed != 3 || diff.Summary.Total.Modified != 2 {
		t.Fatalf("total counts = %+v", diff.Summary)
	}
	first, err := json.Marshal(diff)
	if err != nil {
		t.Fatalf("marshal diff: %v", err)
	}
	recomputed := diffRoutingModels(mustParseRoutingYAML(t, importTargetRoutingYAML), mustParseRoutingYAML(t, importSourceRoutingYAML))
	recomputed.TargetRoutingID = "rt"
	second, err := json.Marshal(recomputed)
	if err != nil {
		t.Fatalf("marshal diff again: %v", err)
	}
	if string(first) != string(second) {
		t.Fatalf("diff is not deterministic:\n%s\n%s", first, second)
	}
}

func TestImportPreviewDiffDetectsReorderedCollections(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	if err := env.store.CreateRouting(ctx, domain.RoutingRecord{ID: "rt", Name: "rt", ModelYAML: importTargetRoutingYAML}); err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
	reordered := `version: 1
compile_options:
  enable_rules: true
  overwrite_base_rules: true
node_ops:
  include: ["Old"]
groups:
  - name: OldGroup
    type: url-test
    members:
      - all: true
    url: "https://example.test/health"
    interval: 300
  - name: Proxy
    type: select
    members:
      - all: true
rulesets:
  - {group: Proxy, url: "https://example.test/keep.list"}
  - {group: Proxy, url: "https://example.test/old.list"}
rules:
  - "DOMAIN,old.example.test,Proxy"
  - "DOMAIN,keep.example.test,Proxy"
  - "MATCH,Proxy"
`
	installImportResult(t, env, reordered)
	preview, err := env.service.PreviewImport(ctx, ImportRequest{Entry: "main.ini", TargetRoutingID: "rt"})
	if err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	diff := preview.Diff
	if diff == nil || !diff.Changed {
		t.Fatalf("diff = %+v", diff)
	}
	if !diff.Summary.Groups.Reordered || !diff.Summary.Total.Reordered {
		t.Fatalf("reorder was not reported: %+v", diff.Summary)
	}
	if diff.Summary.Groups.Added != 0 || diff.Summary.Groups.Removed != 0 || diff.Summary.Groups.Modified != 0 {
		t.Fatalf("reorder produced structural changes: %+v", diff.Summary.Groups)
	}
	if len(diff.Changes) != 0 {
		t.Fatalf("reorder should not fabricate rows: %+v", diff.Changes)
	}
}

func TestImportPreviewTargetMissing(t *testing.T) {
	env := newTestEnv(t)
	installImportResult(t, env, importSourceRoutingYAML)
	_, err := env.service.PreviewImport(context.Background(), ImportRequest{Entry: "main.ini", TargetRoutingID: "missing"})
	failure := assertKind(t, err, KindNotFound)
	if failure.Code != "ROUTING_NOT_FOUND" {
		t.Fatalf("failure = %+v", failure)
	}
}

func TestImportPreviewNewModeHasNoDiff(t *testing.T) {
	env := newTestEnv(t)
	installImportResult(t, env, importSourceRoutingYAML)
	preview, err := env.service.PreviewImport(context.Background(), ImportRequest{Entry: "main.ini"})
	if err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	if preview.Diff != nil {
		t.Fatalf("new-mode preview has a diff: %+v", preview.Diff)
	}
	if preview.ImportID == nil {
		t.Fatalf("new-mode preview misses an import id")
	}
}

func TestCommitImportReplacesRouting(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	if err := env.store.CreateRouting(ctx, domain.RoutingRecord{ID: "rt", Name: "ACL4SSR DIY", ModelYAML: importTargetRoutingYAML}); err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
	before, err := env.store.GetRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	installImportResult(t, env, importSourceRoutingYAML)
	preview, err := env.service.PreviewImport(ctx, ImportRequest{Entry: "main.ini", TargetRoutingID: "rt"})
	if err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	replaced, err := env.service.CreateRouting(ctx, RoutingCreateInput{ImportID: *preview.ImportID, RoutingID: "rt"})
	if err != nil {
		t.Fatalf("CreateRouting replace: %v", err)
	}
	if replaced.ID != "rt" || replaced.Name != "ACL4SSR DIY" {
		t.Fatalf("replacement changed identity: %+v", replaced)
	}
	if preview.Routing == nil || replaced.Model != preview.Routing.Model {
		t.Fatalf("replacement model = %q, want %+v", replaced.Model, preview.Routing)
	}
	after, err := env.store.GetRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("GetRouting after replace: %v", err)
	}
	if after.ImportMeta == "" {
		t.Fatalf("replacement did not store import_meta")
	}
	if after.Name != before.Name || !after.CreatedAt.Equal(before.CreatedAt) {
		t.Fatalf("replacement changed immutable fields: before=%+v after=%+v", before, after)
	}
	if after.ModelYAML == before.ModelYAML {
		t.Fatalf("replacement kept the old model")
	}
	if len(after.ModelYAML) == 0 || replaced.Counts.Rules != 3 {
		t.Fatalf("replaced routing counts = %+v", replaced.Counts)
	}
	// An import preview is consumed exactly once; a failed reuse does not
	// modify the routing.
	_, err = env.service.CreateRouting(ctx, RoutingCreateInput{ImportID: *preview.ImportID, RoutingID: "rt"})
	assertKind(t, err, KindInvalid)
	unchanged, err := env.store.GetRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("GetRouting after failed reuse: %v", err)
	}
	if unchanged.ModelYAML != after.ModelYAML || unchanged.ImportMeta != after.ImportMeta || !unchanged.UpdatedAt.Equal(after.UpdatedAt) {
		t.Fatalf("failed replacement modified the routing")
	}
}

func TestCommitImportReplaceFailures(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	if err := env.store.CreateRouting(ctx, domain.RoutingRecord{ID: "rt", Name: "rt", ModelYAML: importTargetRoutingYAML}); err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
	before, err := env.store.GetRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	installImportResult(t, env, importSourceRoutingYAML)

	// Missing target routing is a 404 and creates nothing.
	_, err = env.service.CreateRouting(ctx, RoutingCreateInput{ImportID: "imp-missing", RoutingID: "absent"})
	assertKind(t, err, KindNotFound)
	routings, err := env.store.ListRoutings(ctx)
	if err != nil {
		t.Fatalf("ListRoutings: %v", err)
	}
	if len(routings) != 1 {
		t.Fatalf("failed replace created a routing: %+v", routings)
	}

	// A replacement must commit an import preview, not a raw model.
	_, err = env.service.CreateRouting(ctx, RoutingCreateInput{Model: importSourceRoutingYAML, RoutingID: "rt"})
	failure := assertKind(t, err, KindBadRequest)
	if failure.Code != "IMPORT_REQUIRED" {
		t.Fatalf("failure = %+v", failure)
	}

	// A conflicting id must be rejected before touching storage.
	_, err = env.service.CreateRouting(ctx, RoutingCreateInput{ID: "other", ImportID: "imp-missing", RoutingID: "rt"})
	failure = assertKind(t, err, KindBadRequest)
	if failure.Code != "ROUTING_ID_CONFLICT" {
		t.Fatalf("failure = %+v", failure)
	}

	// An unknown or expired import preview does not modify the target.
	_, err = env.service.CreateRouting(ctx, RoutingCreateInput{ImportID: "imp-missing", RoutingID: "rt"})
	assertKind(t, err, KindInvalid)
	after, err := env.store.GetRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("GetRouting after failures: %v", err)
	}
	if after.ModelYAML != before.ModelYAML || after.ImportMeta != before.ImportMeta || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("failed replacements modified the routing")
	}
}
