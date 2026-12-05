package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"subfusion/internal/app"
	"subfusion/internal/domain"
	"subfusion/internal/store"
)

func TestSourcesCRUDAPI(t *testing.T) {
	env := newTestServer(t)

	// List is empty.
	recorder := env.authRequest(t, http.MethodGet, "/api/sources", nil)
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != "[]" {
		t.Fatalf("list = %d %s", recorder.Code, recorder.Body.String())
	}

	// Create.
	body, _ := json.Marshal(map[string]any{
		"name":   "VPN1",
		"url":    "https://example.test/sub",
		"prefix": "[VPN1] ",
	})
	recorder = env.authRequest(t, http.MethodPost, "/api/sources", body)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var created struct {
		ID         string            `json:"id"`
		Name       string            `json:"name"`
		Format     string            `json:"format"`
		Headers    map[string]string `json:"headers"`
		Hosts      string            `json:"hosts"`
		Enabled    bool              `json:"enabled"`
		LastStatus string            `json:"last_status"`
	}
	decodeJSON(t, recorder, &created)
	if created.ID == "" || created.Format != "auto" || created.Hosts != "merge" || !created.Enabled || created.LastStatus != "never" {
		t.Fatalf("created = %+v", created)
	}

	// List does not expose content bodies or header values. content_bytes is a
	// size summary, not the body, so only the value-bearing fields are checked.
	recorder = env.authRequest(t, http.MethodGet, "/api/sources", nil)
	if strings.Contains(recorder.Body.String(), `"headers"`) || strings.Contains(recorder.Body.String(), `"content":`) {
		t.Fatalf("list leaks detail fields: %s", recorder.Body.String())
	}

	// Detail includes them.
	recorder = env.authRequest(t, http.MethodGet, "/api/sources/"+created.ID, nil)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"headers"`) {
		t.Fatalf("detail = %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = env.authRequest(t, http.MethodGet, "/api/sources/absent", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("missing source = %d", recorder.Code)
	}
	if detail := decodeFailure(t, recorder); detail.Code != "NOT_FOUND" {
		t.Fatalf("envelope = %+v", detail)
	}

	// Update.
	body, _ = json.Marshal(map[string]any{"name": "VPN1 renamed"})
	recorder = env.authRequest(t, http.MethodPatch, "/api/sources/"+created.ID, body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("patch = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var updated struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	decodeJSON(t, recorder, &updated)
	if updated.Name != "VPN1 renamed" || updated.URL != "https://example.test/sub" {
		t.Fatalf("updated = %+v", updated)
	}

	// Invalid input is 422 with diagnostics.
	body, _ = json.Marshal(map[string]any{"name": "bad", "url": "ftp://nope"})
	recorder = env.authRequest(t, http.MethodPost, "/api/sources", body)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid source = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if detail := decodeFailure(t, recorder); len(detail.Details) == 0 {
		t.Fatalf("422 without details: %+v", detail)
	}

	// Delete.
	recorder = env.authRequest(t, http.MethodDelete, "/api/sources/"+created.ID, nil)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("delete = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestSourcesReferencedConflict(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	recorder := env.authRequest(t, http.MethodDelete, "/api/sources/vpn1", nil)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("delete referenced source = %d body=%s", recorder.Code, recorder.Body.String())
	}
	detail := decodeFailure(t, recorder)
	if detail.Code != "REFERENCED" {
		t.Fatalf("envelope = %+v", detail)
	}
}

func TestSourceTestAndFetchAPI(t *testing.T) {
	env := newTestServer(t)
	body, _ := json.Marshal(map[string]any{"name": "draft", "content": "proxies: []\n"})
	recorder := env.authRequest(t, http.MethodPost, "/api/sources/test", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("source test = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var testResult struct {
		OK    bool `json:"ok"`
		Nodes struct {
			Total int            `json:"total"`
			Types map[string]int `json:"types"`
		} `json:"nodes"`
		Diagnostics []any `json:"diagnostics"`
	}
	decodeJSON(t, recorder, &testResult)
	if !testResult.OK || testResult.Nodes.Total != 1 || testResult.Nodes.Types["anytls"] != 1 || testResult.Diagnostics == nil {
		t.Fatalf("source test result = %+v", testResult)
	}

	env.seedSource(t, "vpn1")
	if _, err := env.service.UpdateSource(t.Context(), "vpn1", app.SourceInput{URL: strPtr("https://example.test/sub"), Content: strPtr("")}); err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	env.fetcher.results = map[string]app.FetchResult{"https://example.test/sub": {Content: []byte("proxies: []\n"), Status: 200}}
	recorder = env.authRequest(t, http.MethodPost, "/api/sources/vpn1/fetch", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("source fetch = %d body=%s", recorder.Code, recorder.Body.String())
	}
	recorder = env.authRequest(t, http.MethodPost, "/api/sources/absent/fetch", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("fetch missing source = %d", recorder.Code)
	}
}

func TestSourceTestUnavailableSeam(t *testing.T) {
	env := newTestServer(t)
	env.service.Parser = nil
	body, _ := json.Marshal(map[string]any{"name": "draft", "content": "proxies: []\n"})
	recorder := env.authRequest(t, http.MethodPost, "/api/sources/test", body)
	if recorder.Code != http.StatusNotImplemented {
		t.Fatalf("unavailable source test = %d body=%s", recorder.Code, recorder.Body.String())
	}
	detail := decodeFailure(t, recorder)
	if detail.Code != "PARSER_UNAVAILABLE" {
		t.Fatalf("envelope = %+v", detail)
	}
}

func TestSourcesQueryTokenNeverLoggedOrReturned(t *testing.T) {
	env := newTestServer(t)
	// Query parameters on admin paths are ignored and never echoed.
	target := "/api/sources?token=" + url.QueryEscape(testSubToken)
	recorder := env.authRequest(t, http.MethodGet, target, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("list with query = %d", recorder.Code)
	}
	if strings.Contains(recorder.Body.String(), testSubToken) {
		t.Fatalf("response leaks a token")
	}
}

// TestSourcesListContentOnlyRow pins the fixed-content contract at the HTTP
// boundary: a row with no URL and no fetch metadata must list normally, expose
// its kind and body size, and never leak the body. This is the regression guard
// for the reported "content-only source breaks the source list" failure.
func TestSourcesListContentOnlyRow(t *testing.T) {
	env := newTestServer(t)
	ctx := context.Background()
	content := "# 固定内容\nproxies: []\n"
	if err := env.store.CreateSource(ctx, domain.Source{
		ID:          "fixed",
		Name:        "固定内容",
		Content:     content,
		Format:      domain.SourceFormatAuto,
		Headers:     map[string]string{},
		Prefix:      "[固定内容] ",
		HostsPolicy: domain.HostsPolicyMerge,
		Enabled:     true,
		TimeoutMS:   5000,
	}); err != nil {
		t.Fatalf("CreateSource: %v", err)
	}

	recorder := env.authRequest(t, http.MethodGet, "/api/sources", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("list = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var summaries []struct {
		ID            string  `json:"id"`
		Kind          string  `json:"kind"`
		URL           *string `json:"url"`
		ContentBytes  int     `json:"content_bytes"`
		LastFetchedAt *string `json:"last_fetched_at"`
		Content       *string `json:"content"`
		Headers       any     `json:"headers"`
	}
	decodeJSON(t, recorder, &summaries)
	if len(summaries) != 1 {
		t.Fatalf("list = %s", recorder.Body.String())
	}
	summary := summaries[0]
	if summary.Kind != string(domain.SourceKindContent) || summary.URL != nil ||
		summary.ContentBytes != len(content) || summary.LastFetchedAt != nil {
		t.Fatalf("content summary = %+v", summary)
	}
	if summary.Content != nil || summary.Headers != nil {
		t.Fatalf("list leaked detail fields: %s", recorder.Body.String())
	}

	// Refresh of a fixed-content source parses in place: success, no network,
	// refreshed=false and no cache row.
	recorder = env.authRequest(t, http.MethodPost, "/api/sources/fixed/fetch", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("fetch = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var test struct {
		OK        bool   `json:"ok"`
		Kind      string `json:"kind"`
		Refreshed bool   `json:"refreshed"`
	}
	decodeJSON(t, recorder, &test)
	if !test.OK || test.Kind != string(domain.SourceKindContent) || test.Refreshed {
		t.Fatalf("content fetch = %+v", test)
	}
	if _, err := env.store.GetFetchCache(ctx, domain.FetchKindSource, "fixed"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("content fetch wrote a fetch cache entry: %v", err)
	}
}
