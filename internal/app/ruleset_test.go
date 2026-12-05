package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// rulesetRoutingYAML is a routing model referencing one URL ruleset.
const rulesetRoutingYAML = `version: 1
groups:
  - name: Proxy
    type: select
    members:
      - all: true
rulesets:
  - {group: Proxy, url: "https://example.test/rules.list"}
rules:
  - "MATCH,Proxy"
`

// seedPendingRuleset approves content v1 then stores v2 as pending.
func seedPendingRuleset(t *testing.T, env *testEnv) string {
	t.Helper()
	rawURL := "https://example.test/rules.list"
	rulesetID := domain.RulesetID(rawURL)
	ctx := context.Background()
	if err := env.store.SaveRulesetFetch(ctx, rulesetID, rawURL, []byte("DOMAIN,a.test\n"), ""); err != nil {
		t.Fatalf("SaveRulesetFetch approved: %v", err)
	}
	if err := env.store.SaveRulesetFetch(ctx, rulesetID, rawURL, []byte("DOMAIN,a.test\nDOMAIN,b.test\n"), ""); err != nil {
		t.Fatalf("SaveRulesetFetch pending: %v", err)
	}
	return rulesetID
}

func TestRulesetPendingApproveReject(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	rulesetID := seedPendingRuleset(t, env)

	items, err := env.service.PendingRulesets(ctx)
	if err != nil {
		t.Fatalf("PendingRulesets: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("pending items = %+v", items)
	}
	item := items[0]
	if item.RulesetID != rulesetID || item.URL != "https://example.test/rules.list" {
		t.Fatalf("item = %+v", item)
	}
	if item.ApprovedBytes != len("DOMAIN,a.test\n") || item.PendingBytes != len("DOMAIN,a.test\nDOMAIN,b.test\n") {
		t.Fatalf("sizes = %+v", item)
	}
	if item.ApprovedHash == "" || item.PendingHash == "" || item.ApprovedHash == item.PendingHash {
		t.Fatalf("hashes = %+v", item)
	}
	if item.FetchedAt.IsZero() {
		t.Fatalf("fetched_at is zero")
	}

	diff, err := env.service.RulesetDiff(ctx, rulesetID)
	if err != nil {
		t.Fatalf("RulesetDiff: %v", err)
	}
	if !strings.Contains(diff.UnifiedDiff, "--- approved") || !strings.Contains(diff.UnifiedDiff, "+++ pending") {
		t.Fatalf("diff = %q", diff.UnifiedDiff)
	}
	if !strings.Contains(diff.UnifiedDiff, "+DOMAIN,b.test") {
		t.Fatalf("diff misses pending line: %q", diff.UnifiedDiff)
	}

	if err := env.service.ApproveRuleset(ctx, rulesetID); err != nil {
		t.Fatalf("ApproveRuleset: %v", err)
	}
	snapshot, err := env.store.GetRulesetSnapshot(ctx, rulesetID)
	if err != nil {
		t.Fatalf("GetRulesetSnapshot: %v", err)
	}
	if snapshot.Pending != nil || snapshot.Approved == nil || !strings.Contains(string(snapshot.Approved.Content), "b.test") {
		t.Fatalf("approved snapshot = %+v", snapshot)
	}
	if items, err := env.service.PendingRulesets(ctx); err != nil || len(items) != 0 {
		t.Fatalf("pending after approve = %v %v", items, err)
	}

	// Re-seed pending and reject it; approved content must stay unchanged.
	if err := env.store.SaveRulesetFetch(ctx, rulesetID, "https://example.test/rules.list", []byte("DOMAIN,c.test\n"), ""); err != nil {
		t.Fatalf("SaveRulesetFetch pending 2: %v", err)
	}
	if err := env.service.RejectRuleset(ctx, rulesetID); err != nil {
		t.Fatalf("RejectRuleset: %v", err)
	}
	snapshot, err = env.store.GetRulesetSnapshot(ctx, rulesetID)
	if err != nil {
		t.Fatalf("GetRulesetSnapshot: %v", err)
	}
	if snapshot.Pending != nil || !strings.Contains(string(snapshot.Approved.Content), "b.test") {
		t.Fatalf("snapshot after reject = %+v", snapshot)
	}
}

func TestRulesetMissingStates(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	if _, err := env.service.RulesetDiff(ctx, "sha256:missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("diff missing = %v", err)
	}
	err := env.service.ApproveRuleset(ctx, "sha256:missing")
	assertKind(t, err, KindNotFound)
	err = env.service.RejectRuleset(ctx, "sha256:missing")
	assertKind(t, err, KindNotFound)

	// Approved-only ruleset has no pending diff.
	rulesetID := domain.RulesetID("https://example.test/rules.list")
	if err := env.store.SaveRulesetFetch(ctx, rulesetID, "https://example.test/rules.list", []byte("DOMAIN,a.test\n"), ""); err != nil {
		t.Fatalf("SaveRulesetFetch: %v", err)
	}
	_, err = env.service.RulesetDiff(ctx, rulesetID)
	assertKind(t, err, KindNotFound)
}

func TestGenerationUsesApprovedRulesetContent(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", rulesetRoutingYAML)
	env.seedProfile(t, "router", []string{"vpn1"}, "rt", domain.OutputModeInline)

	const rulesetURL = "https://example.test/rules.list"
	rulesetID := domain.RulesetID(rulesetURL)
	env.fetcher.results = map[string]FetchResult{
		rulesetURL: {Content: []byte("DOMAIN,a.test\n"), Status: 200},
	}
	if _, err := env.service.PreviewProfile(ctx, "router", nil); err != nil {
		t.Fatalf("first preview: %v", err)
	}
	request := env.generator.lastRequest()
	if got := string(request.Rulesets[rulesetID]); got != "DOMAIN,a.test\n" {
		t.Fatalf("first generation ruleset = %q", got)
	}

	// A changed upstream body becomes pending, but generation keeps using the
	// approved content.
	env.fetcher.results[rulesetURL] = FetchResult{Content: []byte("DOMAIN,a.test\nDOMAIN,b.test\n"), Status: 200}
	preview, err := env.service.PreviewProfile(ctx, "router", nil)
	if err != nil {
		t.Fatalf("second preview: %v", err)
	}
	if !preview.OK {
		t.Fatalf("second preview = %+v", preview)
	}
	request = env.generator.lastRequest()
	if got := string(request.Rulesets[rulesetID]); got != "DOMAIN,a.test\n" {
		t.Fatalf("generation used pending content %q", got)
	}
	if items, err := env.service.PendingRulesets(ctx); err != nil || len(items) != 1 {
		t.Fatalf("pending after change = %v %v", items, err)
	}
}

func TestGenerationFailsWithoutRulesetContent(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", rulesetRoutingYAML)
	env.seedProfile(t, "router", []string{"vpn1"}, "rt", domain.OutputModeInline)
	env.fetcher.errs = map[string]error{"https://example.test/rules.list": errors.New("network down")}

	preview, err := env.service.PreviewProfile(ctx, "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if preview.OK || !preview.Diagnostics.HasErrors() {
		t.Fatalf("preview = %+v", preview)
	}
	found := false
	for _, diag := range preview.Diagnostics {
		if diag.Code == "RULESET_FETCH" {
			found = true
		}
	}
	if !found {
		t.Fatalf("diagnostics = %+v", preview.Diagnostics)
	}
	if env.generator.callCount() != 0 {
		t.Fatalf("generator ran despite missing ruleset content")
	}
}

func TestImportPreviewAndCommit(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// Without the importer seam the endpoint reports an explicit error.
	if _, err := env.service.PreviewImport(ctx, ImportRequest{Entry: "main.ini"}); err == nil {
		t.Fatalf("PreviewImport without importer = nil error")
	} else {
		assertKind(t, err, KindUnavailable)
	}

	env.service.Importer = &fakeImporter{result: ImportResult{
		Routing: newImportTestRouting(t),
		Tree:    domain.ImportNode{Ref: "main.ini", Kind: "entry"},
		Report:  domain.ImportReport{Groups: 1},
	}}
	preview, err := env.service.PreviewImport(ctx, ImportRequest{Entry: "main.ini"})
	if err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	if preview.ImportID == nil || preview.Routing == nil || preview.Routing.Model == "" || preview.Routing.Counts.Groups != 1 {
		t.Fatalf("preview = %+v", preview)
	}
	// Remote import URLs inherit the instance-wide private-network policy.
	env.seedSettings(t, func(settings *domain.Settings) { settings.AllowPrivateSources = true })
	if _, err := env.service.PreviewImport(ctx, ImportRequest{Entry: "main.ini"}); err != nil {
		t.Fatalf("PreviewImport with allow-private: %v", err)
	}
	importer := env.service.Importer.(*fakeImporter)
	if !importer.last.AllowPrivate {
		t.Fatalf("allow_private_sources was not propagated to the importer: %+v", importer.last)
	}
	created, err := env.service.CreateRouting(ctx, RoutingCreateInput{ImportID: *preview.ImportID})
	if err != nil {
		t.Fatalf("CreateRouting from import: %v", err)
	}
	if created.ID == "" || created.Counts.Rules != 1 {
		t.Fatalf("created routing = %+v", created)
	}
	record, err := env.store.GetRouting(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	if record.ImportMeta == "" {
		t.Fatalf("import_meta was not stored")
	}
	// An import id can only be committed once.
	_, err = env.service.CreateRouting(ctx, RoutingCreateInput{ImportID: *preview.ImportID})
	assertKind(t, err, KindInvalid)
}

func TestImportPreviewFailureReturnsDiagnostics(t *testing.T) {
	env := newTestEnv(t)
	env.service.Importer = &fakeImporter{err: errorFromDiagnostics(domain.Diagnostics{
		errDiagnostic("INI002", domain.ScopeRouting, "import cycle"),
	})}
	preview, err := env.service.PreviewImport(context.Background(), ImportRequest{Entry: "main.ini"})
	if err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	if preview.ImportID != nil || !preview.Diagnostics.HasErrors() {
		t.Fatalf("preview = %+v", preview)
	}
}

func TestGroupTestWiring(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", testRoutingYAML)
	env.seedProfile(t, "router", []string{"vpn1"}, "rt", domain.OutputModeInline)
	_, err := env.service.TestGroup(ctx, "rt", GroupTestInput{ProfileID: "router", Group: "Proxy"})
	assertKind(t, err, KindUnavailable)

	env.service.GroupTester = &fakeGroupTester{}
	result, err := env.service.TestGroup(ctx, "rt", GroupTestInput{ProfileID: "router", Group: "Proxy"})
	if err != nil {
		t.Fatalf("TestGroup: %v", err)
	}
	if result.Group != "Proxy" || result.Total != 1 || len(result.Members) != 1 {
		t.Fatalf("group test = %+v", result)
	}
	_, err = env.service.TestGroup(ctx, "rt", GroupTestInput{ProfileID: "missing", Group: "Proxy"})
	assertKind(t, err, KindNotFound)
}

// fakeGroupTester reports a canned group expansion.
type fakeGroupTester struct{ calls int }

func (f *fakeGroupTester) TestGroup(_ context.Context, in GroupTestRequest) (GroupTestResult, error) {
	f.calls++
	return GroupTestResult{
		Group:   in.Group,
		Total:   len(in.Sources),
		Members: []GroupTestMember{{Kind: "all", Value: "true", Count: len(in.Sources), Sample: []string{"[vpn1] a"}}},
	}, nil
}
