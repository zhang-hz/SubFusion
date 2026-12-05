package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

// seedPendingRuleset approves v1 content and stores v2 as pending.
func seedPendingRuleset(t *testing.T, env *testServer) string {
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

func TestRulesetsPendingAPI(t *testing.T) {
	env := newTestServer(t)
	rulesetID := seedPendingRuleset(t, env)

	recorder := env.authRequest(t, http.MethodGet, "/api/rulesets/pending", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("pending = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var list struct {
		Items []struct {
			RulesetID     string `json:"ruleset_id"`
			URL           string `json:"url"`
			ApprovedHash  string `json:"approved_hash"`
			PendingHash   string `json:"pending_hash"`
			ApprovedBytes int    `json:"approved_bytes"`
			PendingBytes  int    `json:"pending_bytes"`
			FetchedAt     string `json:"fetched_at"`
		} `json:"items"`
	}
	decodeJSON(t, recorder, &list)
	if len(list.Items) != 1 {
		t.Fatalf("items = %+v", list.Items)
	}
	item := list.Items[0]
	if item.RulesetID != rulesetID || item.URL != "https://example.test/rules.list" ||
		item.ApprovedHash == "" || item.PendingHash == "" || item.ApprovedBytes == 0 || item.PendingBytes == 0 || item.FetchedAt == "" {
		t.Fatalf("item = %+v", item)
	}

	recorder = env.authRequest(t, http.MethodGet, "/api/rulesets/"+rulesetID+"/diff", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("diff = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var diff struct {
		RulesetID   string `json:"ruleset_id"`
		URL         string `json:"url"`
		UnifiedDiff string `json:"unified_diff"`
	}
	decodeJSON(t, recorder, &diff)
	if diff.RulesetID != rulesetID || !strings.Contains(diff.UnifiedDiff, "--- approved") || !strings.Contains(diff.UnifiedDiff, "+DOMAIN,b.test") {
		t.Fatalf("diff = %+v", diff)
	}

	recorder = env.authRequest(t, http.MethodPost, "/api/rulesets/"+rulesetID+"/approve", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("approve = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder := env.authRequest(t, http.MethodGet, "/api/rulesets/"+rulesetID+"/diff", nil); recorder.Code != http.StatusNotFound {
		t.Fatalf("diff after approve = %d", recorder.Code)
	}
	if recorder := env.authRequest(t, http.MethodPost, "/api/rulesets/"+rulesetID+"/approve", nil); recorder.Code != http.StatusNotFound {
		t.Fatalf("second approve = %d", recorder.Code)
	}
}

func TestRulesetRejectAPI(t *testing.T) {
	env := newTestServer(t)
	rulesetID := seedPendingRuleset(t, env)
	recorder := env.authRequest(t, http.MethodPost, "/api/rulesets/"+rulesetID+"/reject", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("reject = %d body=%s", recorder.Code, recorder.Body.String())
	}
	snapshot, err := env.store.GetRulesetSnapshot(context.Background(), rulesetID)
	if err != nil {
		t.Fatalf("GetRulesetSnapshot: %v", err)
	}
	if snapshot.Pending != nil {
		t.Fatalf("pending row survived reject")
	}
	if recorder := env.authRequest(t, http.MethodGet, "/api/rulesets/pending", nil); strings.Contains(recorder.Body.String(), rulesetID) {
		t.Fatalf("pending list still contains rejected ruleset: %s", recorder.Body.String())
	}
}

func TestRulesetsPendingRequiresSession(t *testing.T) {
	env := newTestServer(t)
	recorder := env.request(http.MethodGet, "/api/rulesets/pending", nil, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("pending without session = %d", recorder.Code)
	}
}

var _ = json.Marshal
