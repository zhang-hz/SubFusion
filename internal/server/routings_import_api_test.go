package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"subfusion/internal/app"
	"subfusion/internal/domain"
)

// importURLFixture serves the remote INI documents used by the URL import API
// tests and records the fetched paths in request order.
type importURLFixture struct {
	server *httptest.Server
	mu     sync.Mutex
	paths  []string
}

// newImportURLFixture starts one local HTTP origin with a main document, one
// relative whole-file import and one layer document.
func newImportURLFixture(t *testing.T) *importURLFixture {
	t.Helper()
	fixture := &importURLFixture{}
	mux := http.NewServeMux()
	mux.HandleFunc("/imports/main.ini", func(w http.ResponseWriter, _ *http.Request) {
		fixture.record("/imports/main.ini")
		_, _ = w.Write([]byte("[custom]\n" +
			"import=./fragments/base.ini\n" +
			"custom_proxy_group=🚀 节点选择`select`.*\n" +
			"ruleset=🚀 节点选择,https://cfg.example.test/rules.list\n"))
	})
	mux.HandleFunc("/imports/fragments/base.ini", func(w http.ResponseWriter, _ *http.Request) {
		fixture.record("/imports/fragments/base.ini")
		_, _ = w.Write([]byte("[custom]\n" +
			"custom_proxy_group=🎯 全球直连`select`[]DIRECT\n"))
	})
	mux.HandleFunc("/imports/override.ini", func(w http.ResponseWriter, _ *http.Request) {
		fixture.record("/imports/override.ini")
		_, _ = w.Write([]byte("[custom]\n" +
			"custom_proxy_group=🚀 节点选择`url-test`.*`https://cp.example.test/204`300\n" +
			"custom_proxy_group=Extra`select`[]DIRECT\n"))
	})
	fixture.server = httptest.NewServer(mux)
	t.Cleanup(fixture.server.Close)
	return fixture
}

// record appends one fetched path.
func (f *importURLFixture) record(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, path)
}

// fetched returns the recorded paths in request order.
func (f *importURLFixture) fetched() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

// url writes one fixture URL.
func (f *importURLFixture) url(path string) string {
	return f.server.URL + path
}

// newURLImportServer wires the production INI importer (real SSRF-checked HTTP
// fetcher) over the HTTP test server and opts into loopback imports.
func newURLImportServer(t *testing.T) *testServer {
	t.Helper()
	env := newTestServer(t)
	env.service.Importer = app.NewLegacyINIImporter()
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.AllowPrivateSources = true
	})
	return env
}

// urlImportPreviewRouting is the structured routing block of an import preview.
type urlImportPreviewRouting struct {
	Model  string `json:"model"`
	Counts struct {
		Groups   int `json:"groups"`
		Rulesets int `json:"rulesets"`
		Rules    int `json:"rules"`
	} `json:"counts"`
	Groups []struct {
		Name    string `json:"name"`
		Type    string `json:"type"`
		Members []struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
		} `json:"members"`
	} `json:"groups"`
	Rulesets []struct {
		Group  string `json:"group"`
		Kind   string `json:"kind"`
		URL    string `json:"url"`
		Format string `json:"format"`
	} `json:"rulesets"`
	Rules []struct {
		Rule string `json:"rule"`
		Type string `json:"type"`
	} `json:"rules"`
}

// urlImportPreviewResponse is the decoded part of the import preview body used by
// the URL import tests.
type urlImportPreviewResponse struct {
	ImportID    *string                 `json:"import_id"`
	Routing     urlImportPreviewRouting `json:"routing"`
	Tree        *domain.ImportNode      `json:"tree"`
	Diff        map[string]any          `json:"diff"`
	Diagnostics []domain.Diagnostic     `json:"diagnostics"`
}

// postImportPreview sends one authenticated JSON import preview request.
func postImportPreview(t *testing.T, env *testServer, payload map[string]any) urlImportPreviewResponse {
	t.Helper()
	recorder := env.authRequest(t, http.MethodPost, "/api/routings/import/preview", mustJSON(t, payload))
	if recorder.Code != http.StatusOK {
		t.Fatalf("preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var response urlImportPreviewResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode preview: %v body=%s", err, recorder.Body.String())
	}
	return response
}

// requireImportFailed asserts the preview carried an import diagnostic with the
// given code and no import id.
func requireImportFailed(t *testing.T, response urlImportPreviewResponse, code domain.DiagnosticCode) {
	t.Helper()
	if response.ImportID != nil {
		t.Fatalf("import_id = %q, want a failed preview", *response.ImportID)
	}
	for _, diagnostic := range response.Diagnostics {
		if diagnostic.Code == code {
			return
		}
	}
	t.Fatalf("diagnostics = %+v, want code %s", response.Diagnostics, code)
}

// TestImportPreviewURLOnlyJSON covers the reported INI011 case end to end over
// the admin API: JSON with only a URL list and no entry, layer or import_root.
func TestImportPreviewURLOnlyJSON(t *testing.T) {
	fixture := newImportURLFixture(t)
	env := newURLImportServer(t)

	response := postImportPreview(t, env, map[string]any{
		"urls": []string{fixture.url("/imports/main.ini")},
	})
	if response.ImportID == nil {
		t.Fatalf("URL-only JSON import did not produce an import id: %+v", response.Diagnostics)
	}
	if len(response.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", response.Diagnostics)
	}
	if response.Tree == nil || response.Tree.Ref != fixture.url("/imports/main.ini") ||
		response.Tree.Kind != "entry" || response.Tree.Source != "url" {
		t.Fatalf("tree = %+v, want the URL as the entry node", response.Tree)
	}
	// The relative whole-file import resolves against the URL directory.
	if len(response.Tree.Children) != 1 || response.Tree.Children[0].Ref != fixture.url("/imports/fragments/base.ini") {
		t.Fatalf("tree children = %+v, want the relative URL import", response.Tree.Children)
	}
	if got := strings.Join(fixture.fetched(), "|"); got != "/imports/main.ini|/imports/fragments/base.ini" {
		t.Fatalf("fetched paths = %s", got)
	}

	// The routing block is a structured intermediate model: group, ruleset and
	// rule summaries are served as typed arrays instead of raw JSON.
	routing := response.Routing
	if routing.Model == "" {
		t.Fatal("preview routing block has no model")
	}
	if routing.Counts.Groups != len(routing.Groups) || routing.Counts.Rulesets != len(routing.Rulesets) ||
		routing.Counts.Rules != len(routing.Rules) {
		t.Fatalf("routing counts %+v do not match the structured arrays", routing.Counts)
	}
	if routing.Counts.Groups < 2 || routing.Counts.Rulesets != 1 {
		t.Fatalf("routing counts = %+v, want the fixture groups and ruleset", routing.Counts)
	}
	var hasProxyGroup bool
	for _, group := range routing.Groups {
		if group.Name == "🚀 节点选择" && group.Type == "select" && len(group.Members) > 0 {
			hasProxyGroup = true
		}
	}
	if !hasProxyGroup {
		t.Fatalf("routing groups = %+v, want the fixture select group", routing.Groups)
	}
	var hasURLRuleset bool
	for _, ruleset := range routing.Rulesets {
		if ruleset.URL != "https://cfg.example.test/rules.list" {
			continue
		}
		if ruleset.Group != "🚀 节点选择" || ruleset.Kind != "url" || ruleset.Format != "auto" {
			t.Fatalf("ruleset = %+v, want the fixture URL ruleset", ruleset)
		}
		hasURLRuleset = true
	}
	if !hasURLRuleset {
		t.Fatalf("routing rulesets = %+v, want the fixture URL ruleset", routing.Rulesets)
	}
	for _, rule := range routing.Rules {
		if rule.Rule == "" || rule.Type == "" {
			t.Fatalf("rule summary = %+v, want rule text and type", rule)
		}
	}
}

// TestImportPreviewURLOnlyMultipart covers the multipart transport with only
// url fields: the same URL-only entry semantics apply.
func TestImportPreviewURLOnlyMultipart(t *testing.T) {
	fixture := newImportURLFixture(t)
	env := newURLImportServer(t)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("url", fixture.url("/imports/main.ini")); err != nil {
		t.Fatalf("write url field: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	cookie, csrf := env.login(t)
	recorder := env.request(http.MethodPost, "/api/routings/import/preview", body.Bytes(), map[string]string{
		"Content-Type": writer.FormDataContentType(),
		testCSRFHeader: csrf,
		"Cookie":       cookie.Name + "=" + cookie.Value,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var response urlImportPreviewResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if response.ImportID == nil {
		t.Fatalf("multipart URL-only import failed: %+v", response.Diagnostics)
	}
	if response.Tree == nil || response.Tree.Ref != fixture.url("/imports/main.ini") {
		t.Fatalf("tree = %+v, want the URL as the entry node", response.Tree)
	}
}

// TestImportPreviewURLOnlyMultipleURLs covers the documented order of a URL
// list without an entry: the first URL is the entry and the remaining URLs are
// layers merged before it, each fetched once.
func TestImportPreviewURLOnlyMultipleURLs(t *testing.T) {
	fixture := newImportURLFixture(t)
	env := newURLImportServer(t)

	response := postImportPreview(t, env, map[string]any{
		"urls": []string{
			fixture.url("/imports/main.ini"),
			fixture.url("/imports/override.ini"),
		},
	})
	if response.ImportID == nil {
		t.Fatalf("URL-only import did not produce an import id: %+v", response.Diagnostics)
	}
	if response.Tree == nil || response.Tree.Ref != fixture.url("/imports/main.ini") {
		t.Fatalf("tree root = %+v, want the first URL as entry", response.Tree)
	}
	if len(response.Tree.Children) != 2 ||
		response.Tree.Children[0].Ref != fixture.url("/imports/override.ini") ||
		response.Tree.Children[1].Ref != fixture.url("/imports/fragments/base.ini") {
		t.Fatalf("tree children = %+v, want the layer then the relative import", response.Tree.Children)
	}
	want := "/imports/override.ini|/imports/main.ini|/imports/fragments/base.ini"
	if got := strings.Join(fixture.fetched(), "|"); got != want {
		t.Fatalf("fetched paths = %s, want %s", got, want)
	}
}

// TestImportPreviewEntryWithURL covers an explicit entry plus URL layers: the
// layers merge before the entry.
func TestImportPreviewEntryWithURL(t *testing.T) {
	fixture := newImportURLFixture(t)
	env := newURLImportServer(t)

	response := postImportPreview(t, env, map[string]any{
		"entry": fixture.url("/imports/main.ini"),
		"urls":  []string{fixture.url("/imports/override.ini")},
	})
	if response.ImportID == nil {
		t.Fatalf("entry+URL import did not produce an import id: %+v", response.Diagnostics)
	}
	if response.Tree == nil || response.Tree.Ref != fixture.url("/imports/main.ini") {
		t.Fatalf("tree root = %+v, want the explicit entry", response.Tree)
	}
	if len(response.Tree.Children) != 2 || response.Tree.Children[0].Ref != fixture.url("/imports/override.ini") {
		t.Fatalf("tree children = %+v, want the URL layer first", response.Tree.Children)
	}
	want := "/imports/override.ini|/imports/main.ini|/imports/fragments/base.ini"
	if got := strings.Join(fixture.fetched(), "|"); got != want {
		t.Fatalf("fetched paths = %s, want %s", got, want)
	}
}

// TestImportPreviewURLOnlyKeepsSSRFGuard confirms the URL-only path still goes
// through the documented SSRF boundary: loopback imports fail unless the
// allow_private_sources setting is enabled.
func TestImportPreviewURLOnlyKeepsSSRFGuard(t *testing.T) {
	fixture := newImportURLFixture(t)
	env := newTestServer(t)
	env.service.Importer = app.NewLegacyINIImporter()

	response := postImportPreview(t, env, map[string]any{
		"urls": []string{fixture.url("/imports/main.ini")},
	})
	requireImportFailed(t, response, "INI009")
	if fetched := fixture.fetched(); len(fetched) != 0 {
		t.Fatalf("blocked URL was fetched: %v", fetched)
	}
}

// TestImportPreviewWithoutEntryOrURLStillFails confirms the API still reports
// INI011 when neither an entrypoint nor a URL is supplied.
func TestImportPreviewWithoutEntryOrURLStillFails(t *testing.T) {
	env := newURLImportServer(t)
	response := postImportPreview(t, env, map[string]any{})
	requireImportFailed(t, response, "INI011")
}

// TestImportPreviewURLOnlyDiff covers re-import diffing driven by a URL-only
// request: the preview carries the model diff against the target routing.
func TestImportPreviewURLOnlyDiff(t *testing.T) {
	fixture := newImportURLFixture(t)
	env := newURLImportServer(t)
	env.seedRouting(t, "rt")

	response := postImportPreview(t, env, map[string]any{
		"urls":              []string{fixture.url("/imports/main.ini")},
		"target_routing_id": "rt",
	})
	if response.ImportID == nil {
		t.Fatalf("URL-only diff preview failed: %+v", response.Diagnostics)
	}
	if response.Diff == nil {
		t.Fatalf("URL-only re-import returned no diff")
	}
	changed, _ := response.Diff["changed"].(bool)
	if !changed {
		t.Fatalf("diff = %+v, want a changed model", response.Diff)
	}
	if response.Diff["target_routing_id"] != "rt" {
		t.Fatalf("diff target = %+v", response.Diff["target_routing_id"])
	}
}

// TestImportPreviewURLOnlyCommit covers the confirm step: a URL-only preview
// import id can replace an existing routing.
func TestImportPreviewURLOnlyCommit(t *testing.T) {
	fixture := newImportURLFixture(t)
	env := newURLImportServer(t)
	env.seedRouting(t, "rt")

	preview := postImportPreview(t, env, map[string]any{
		"urls":              []string{fixture.url("/imports/main.ini")},
		"target_routing_id": "rt",
	})
	if preview.ImportID == nil {
		t.Fatalf("URL-only preview failed: %+v", preview.Diagnostics)
	}
	recorder := env.authRequest(t, http.MethodPost, "/api/routings", mustJSON(t, map[string]any{
		"import_id":  *preview.ImportID,
		"routing_id": "rt",
	}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("commit = %d body=%s", recorder.Code, recorder.Body.String())
	}
	recorder = env.authRequest(t, http.MethodGet, "/api/routings/rt", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("routing = %d body=%s", recorder.Code, recorder.Body.String())
	}
	record, err := env.store.GetRouting(context.Background(), "rt")
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	if !strings.Contains(record.ModelYAML, "cfg.example.test/rules.list") {
		t.Fatalf("committed model was not replaced by the URL import:\n%s", record.ModelYAML)
	}
}
