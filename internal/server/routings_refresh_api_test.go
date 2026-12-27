package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"subfusion/internal/app"
	"subfusion/internal/domain"
)

// syncINIFixture is a mutable HTTP INI origin: tests replace one path's body to
// simulate an external INI edit and read back which references were fetched.
type syncINIFixture struct {
	server     *httptest.Server
	mu         sync.Mutex
	bodies     map[string]string
	failStatus int
	paths      []string
}

// newSyncINIFixture starts one mutable INI origin seeded with bodies.
func newSyncINIFixture(t *testing.T, bodies map[string]string) *syncINIFixture {
	t.Helper()
	fixture := &syncINIFixture{bodies: bodies}
	fixture.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.mu.Lock()
		fixture.paths = append(fixture.paths, r.URL.Path)
		status := fixture.failStatus
		body, ok := fixture.bodies[r.URL.Path]
		fixture.mu.Unlock()
		if status != 0 {
			http.Error(w, "upstream failure", status)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(fixture.server.Close)
	return fixture
}

// url renders one fixture path as an absolute URL.
func (f *syncINIFixture) url(path string) string { return f.server.URL + path }

// host returns the fixture host (with port) used by safe import source display.
func (f *syncINIFixture) host(t *testing.T) string {
	t.Helper()
	parsed, err := url.Parse(f.server.URL)
	if err != nil {
		t.Fatalf("parse fixture URL: %v", err)
	}
	return parsed.Host
}

// set replaces one fixture body.
func (f *syncINIFixture) set(path, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bodies[path] = body
}

// fail makes every subsequent fixture request fail with one HTTP status.
func (f *syncINIFixture) fail(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failStatus = status
}

// recover clears a failure status.
func (f *syncINIFixture) recover() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failStatus = 0
}

// fetched returns the requested paths in order.
func (f *syncINIFixture) fetched() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

// resetFetched clears the recorded request paths.
func (f *syncINIFixture) resetFetched() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = nil
}

const (
	syncMainPath = "/imports/main.ini"
	syncBasePath = "/imports/fragments/base.ini"
	syncOverPath = "/imports/override.ini"
)

// syncInitialMainINI is the first upstream INI: one relative whole-file import,
// two groups (one uses the historical ".[]DIRECT" typo that must keep reporting
// INI015) and a FINAL rule.
const syncInitialMainINI = `[custom]
import=./fragments/base.ini
custom_proxy_group=🚀 节点选择` + "`select`.*" + `
custom_proxy_group=🐟 Default` + "`select`.[]DIRECT" + `
ruleset=🚀 节点选择,https://cfg.example.test/rules.list
ruleset=🐟 Default,[]FINAL
`

// syncUpdatedMainINI is the externally edited upstream INI: it adds a group,
// replaces the FINAL target and keeps one ".[]DIRECT" member so the refresh
// warning is still observable.
const syncUpdatedMainINI = `[custom]
import=./fragments/base.ini
custom_proxy_group=🚀 节点选择` + "`select`.*" + `
custom_proxy_group=🛑 广告拦截` + "`select`[]REJECT" + `
custom_proxy_group=🎯 直连备用` + "`select`.[]DIRECT" + `
ruleset=🚀 节点选择,https://cfg.example.test/rules.list
ruleset=🛑 广告拦截,[]FINAL
`

const syncBaseINI = `[custom]
custom_proxy_group=🎯 全球直连` + "`select`[]DIRECT" + `
`

const syncOverrideINI = `[custom]
custom_proxy_group=Extra` + "`select`[]DIRECT" + `
`

const syncUpdatedOverrideINI = `[custom]
custom_proxy_group=Extra` + "`select`[]DIRECT" + `
custom_proxy_group=Extra2` + "`select`[]REJECT" + `
`

// syncInitialBodies seeds the default mutable INI origin.
func syncInitialBodies() map[string]string {
	return map[string]string{
		syncMainPath: syncInitialMainINI,
		syncBasePath: syncBaseINI,
		syncOverPath: syncOverrideINI,
	}
}

// refreshRoutingDetail is the routing detail subset used by the refresh tests.
type refreshRoutingDetail struct {
	ID           string                   `json:"id"`
	Name         string                   `json:"name"`
	Model        string                   `json:"model"`
	Refreshable  bool                     `json:"refreshable"`
	ImportSource *app.RoutingImportSource `json:"import_source"`
	UpdatedAt    string                   `json:"updated_at"`
}

// routingSummaryResponse is the routing list subset used by the refresh tests.
type routingSummaryResponse struct {
	ID          string `json:"id"`
	Refreshable bool   `json:"refreshable"`
}

// getRoutingDetail fetches GET /api/routings/{id}.
func getRoutingDetail(t *testing.T, env *testServer, id string) refreshRoutingDetail {
	t.Helper()
	recorder := env.authRequest(t, http.MethodGet, "/api/routings/"+id, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET routing %s = %d body=%s", id, recorder.Code, recorder.Body.String())
	}
	var detail refreshRoutingDetail
	decodeJSON(t, recorder, &detail)
	return detail
}

// getRoutingList fetches GET /api/routings.
func getRoutingList(t *testing.T, env *testServer) []routingSummaryResponse {
	t.Helper()
	recorder := env.authRequest(t, http.MethodGet, "/api/routings", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET routings = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var summaries []routingSummaryResponse
	decodeJSON(t, recorder, &summaries)
	return summaries
}

// importURLOnly commits one URL-only import and returns the new routing id.
func importURLOnly(t *testing.T, env *testServer, urls []string, name string) string {
	t.Helper()
	preview := postImportPreview(t, env, map[string]any{"urls": urls})
	if preview.ImportID == nil {
		t.Fatalf("URL-only preview failed: %+v", preview.Diagnostics)
	}
	recorder := env.authRequest(t, http.MethodPost, "/api/routings", mustJSON(t, map[string]any{
		"import_id": *preview.ImportID,
		"name":      name,
	}))
	if recorder.Code != http.StatusCreated {
		t.Fatalf("commit import = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var created refreshRoutingDetail
	decodeJSON(t, recorder, &created)
	if created.ID == "" {
		t.Fatalf("commit returned no routing id: %s", recorder.Body.String())
	}
	return created.ID
}

// refreshRouting calls POST /api/routings/{id}/refresh and decodes a 200 preview.
func refreshRouting(t *testing.T, env *testServer, id string) (int, app.ImportPreview, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := env.authRequest(t, http.MethodPost, "/api/routings/"+id+"/refresh", nil)
	if recorder.Code != http.StatusOK {
		return recorder.Code, app.ImportPreview{}, recorder
	}
	var preview app.ImportPreview
	decodeJSON(t, recorder, &preview)
	return recorder.Code, preview, recorder
}

// commitRefresh commits one pending refresh preview as an in-place replacement.
func commitRefresh(t *testing.T, env *testServer, routingID, importID string) refreshRoutingDetail {
	t.Helper()
	recorder := env.authRequest(t, http.MethodPost, "/api/routings", mustJSON(t, map[string]any{
		"import_id":  importID,
		"routing_id": routingID,
	}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("commit refresh = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var detail refreshRoutingDetail
	decodeJSON(t, recorder, &detail)
	return detail
}

// hasDiagnosticCode reports whether diagnostics carry one code.
func hasDiagnosticCode(diagnostics domain.Diagnostics, code domain.DiagnosticCode) bool {
	for _, diagnostic := range diagnostics {
		if diagnostic.Code == code {
			return true
		}
	}
	return false
}

// requireRefreshUnchanged fails when a refresh/preview attempt modified the
// stored routing.
func requireRoutingUnchanged(t *testing.T, before, after domain.RoutingRecord) {
	t.Helper()
	if before.ModelYAML != after.ModelYAML || before.ImportMeta != after.ImportMeta || !before.UpdatedAt.Equal(after.UpdatedAt) {
		t.Fatalf("routing changed unexpectedly:\nbefore=%+v\nafter=%+v", before, after)
	}
}

// TestRoutingRefreshURLOnlyEndToEnd drives the reported scenario over the real
// HTTP API and a local INI origin: import a URL → edit the upstream INI →
// refresh shows a diff without writing → confirm replaces → refresh again is
// unchanged → upstream failure and invalid INI leave the routing untouched.
func TestRoutingRefreshURLOnlyEndToEnd(t *testing.T) {
	fixture := newSyncINIFixture(t, syncInitialBodies())
	env := newURLImportServer(t)
	ctx := context.Background()

	routingID := importURLOnly(t, env, []string{fixture.url(syncMainPath)}, "同步测试")
	initial := getRoutingDetail(t, env, routingID)
	if !initial.Refreshable {
		t.Fatalf("initial detail refreshable = false, want true")
	}
	if initial.ImportSource == nil || !initial.ImportSource.Refreshable ||
		initial.ImportSource.Entry != fixture.host(t) ||
		len(initial.ImportSource.URLs) != 0 || initial.ImportSource.Reason != "" {
		t.Fatalf("initial import_source = %+v", initial.ImportSource)
	}
	for _, summary := range getRoutingList(t, env) {
		if summary.ID == routingID && !summary.Refreshable {
			t.Fatalf("list summary for %s reported refreshable=false", routingID)
		}
	}

	before, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting before refresh: %v", err)
	}
	fixture.set(syncMainPath, syncUpdatedMainINI)
	fixture.resetFetched()
	status, preview, recorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK {
		t.Fatalf("refresh = %d body=%s", status, recorder.Body.String())
	}
	if preview.ImportID == nil {
		t.Fatalf("refresh returned no import id: %+v", preview.Diagnostics)
	}
	if preview.Diff == nil || !preview.Diff.Changed || preview.Diff.TargetRoutingID != routingID {
		t.Fatalf("refresh diff = %+v, want changed diff against %s", preview.Diff, routingID)
	}
	if preview.Diff.Summary.Groups.Added != 2 || preview.Diff.Summary.Groups.Removed != 1 {
		t.Fatalf("refresh diff summary = %+v, want two added and one removed group", preview.Diff.Summary)
	}
	if preview.Tree == nil || preview.Tree.Ref != fixture.url(syncMainPath) || preview.Tree.Source != "url" {
		t.Fatalf("refresh tree = %+v, want the safe entry URL", preview.Tree)
	}
	if preview.Routing == nil || !strings.Contains(preview.Routing.Model, "广告拦截") {
		t.Fatalf("refresh routing = %+v, want the updated model", preview.Routing)
	}
	if !hasDiagnosticCode(preview.Diagnostics, "INI015") {
		t.Fatalf("refresh diagnostics = %+v, want the .[]DIRECT INI015 warning preserved", preview.Diagnostics)
	}
	if got := strings.Join(fixture.fetched(), "|"); got != syncMainPath+"|"+syncBasePath {
		t.Fatalf("refresh fetched = %q, want main and its relative import", got)
	}
	afterRefresh, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting after refresh: %v", err)
	}
	requireRoutingUnchanged(t, before, afterRefresh)

	// Confirmation still uses the existing replacement endpoint.
	replaced := commitRefresh(t, env, routingID, *preview.ImportID)
	if !strings.Contains(replaced.Model, "广告拦截") {
		t.Fatalf("replacement model was not updated: %s", replaced.Model)
	}
	if replaced.ImportSource == nil || !replaced.ImportSource.Refreshable || replaced.ImportSource.Entry != fixture.host(t) {
		t.Fatalf("replacement import_source = %+v", replaced.ImportSource)
	}
	afterCommit, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting after commit: %v", err)
	}
	var storedMeta struct {
		Source *struct {
			Refreshable bool     `json:"refreshable"`
			Entry       string   `json:"entry"`
			URLs        []string `json:"urls"`
		} `json:"source"`
	}
	if err := json.Unmarshal([]byte(afterCommit.ImportMeta), &storedMeta); err != nil {
		t.Fatalf("decode import_meta: %v", err)
	}
	if storedMeta.Source == nil || !storedMeta.Source.Refreshable || storedMeta.Source.Entry != fixture.url(syncMainPath) {
		t.Fatalf("replacement did not persist the refresh source: %s", afterCommit.ImportMeta)
	}

	// A second refresh with no upstream edit is reported as unchanged.
	fixture.resetFetched()
	status, unchanged, recorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK {
		t.Fatalf("second refresh = %d body=%s", status, recorder.Body.String())
	}
	if unchanged.ImportID == nil {
		t.Fatalf("second refresh returned no import id: %+v", unchanged.Diagnostics)
	}
	if unchanged.Diff == nil || unchanged.Diff.Changed {
		t.Fatalf("second refresh diff = %+v, want changed=false", unchanged.Diff)
	}
	if !hasDiagnosticCode(unchanged.Diagnostics, "INI015") {
		t.Fatalf("second refresh diagnostics = %+v, want INI015 still reported", unchanged.Diagnostics)
	}

	// Upstream failure returns real diagnostics and creates no committable
	// preview; the stored routing stays untouched.
	beforeFailure, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting before failure: %v", err)
	}
	fixture.fail(http.StatusInternalServerError)
	status, failed, recorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK {
		t.Fatalf("failed upstream refresh = %d body=%s", status, recorder.Body.String())
	}
	if failed.ImportID != nil {
		t.Fatalf("failed upstream refresh fabricated an import id: %q", *failed.ImportID)
	}
	if failed.Routing != nil || failed.Tree != nil || failed.Report != nil || failed.Diff != nil {
		t.Fatalf("failed upstream refresh fabricated a preview: %+v", failed)
	}
	if !hasDiagnosticCode(failed.Diagnostics, "INI009") {
		t.Fatalf("failed upstream diagnostics = %+v, want INI009", failed.Diagnostics)
	}
	if len(failed.Diagnostics) == 0 || !strings.Contains(failed.Diagnostics[0].Message, "500") {
		t.Fatalf("failed upstream diagnostics lost the real status: %+v", failed.Diagnostics)
	}

	// An invalid upstream INI is a parse failure, not a partial preview.
	fixture.recover()
	fixture.set(syncMainPath, "[custom]\nthis-line-has-no-equals-sign\n")
	status, invalid, recorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK {
		t.Fatalf("invalid INI refresh = %d body=%s", status, recorder.Body.String())
	}
	if invalid.ImportID != nil {
		t.Fatalf("invalid INI refresh fabricated an import id: %q", *invalid.ImportID)
	}
	if !hasDiagnosticCode(invalid.Diagnostics, "INI007") {
		t.Fatalf("invalid INI diagnostics = %+v, want INI007", invalid.Diagnostics)
	}
	afterFailures, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting after failures: %v", err)
	}
	requireRoutingUnchanged(t, beforeFailure, afterFailures)
}

// TestRoutingRefreshURLLayers drives URL entry plus URL layers: the layer is
// re-fetched before the entry on refresh, an edit to the layer produces a diff,
// confirmation replaces the routing and a second refresh is unchanged.
func TestRoutingRefreshURLLayers(t *testing.T) {
	fixture := newSyncINIFixture(t, syncInitialBodies())
	env := newURLImportServer(t)
	ctx := context.Background()

	routingID := importURLOnly(t, env, []string{fixture.url(syncMainPath), fixture.url(syncOverPath)}, "分层同步")
	initial := getRoutingDetail(t, env, routingID)
	if initial.ImportSource == nil || !initial.ImportSource.Refreshable {
		t.Fatalf("layered import_source = %+v, want refreshable", initial.ImportSource)
	}
	if initial.ImportSource.Entry != fixture.host(t) ||
		strings.Join(initial.ImportSource.URLs, "|") != fixture.host(t) {
		t.Fatalf("layered import_source = %+v, want entry and one URL layer host", initial.ImportSource)
	}
	if strings.Contains(initial.Model, "Extra2") {
		t.Fatalf("initial model unexpectedly contains the future layer group")
	}

	before, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	fixture.set(syncOverPath, syncUpdatedOverrideINI)
	fixture.resetFetched()
	status, preview, recorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK {
		t.Fatalf("layered refresh = %d body=%s", status, recorder.Body.String())
	}
	if preview.ImportID == nil || preview.Diff == nil || !preview.Diff.Changed {
		t.Fatalf("layered refresh preview = %+v diff=%+v", preview, preview.Diff)
	}
	if preview.Routing == nil || !strings.Contains(preview.Routing.Model, "Extra2") {
		t.Fatalf("layered refresh model = %+v, want the layer override", preview.Routing)
	}
	if got := strings.Join(fixture.fetched(), "|"); got != syncOverPath+"|"+syncMainPath+"|"+syncBasePath {
		t.Fatalf("layered refresh fetched = %q, want layer before entry", got)
	}
	afterRefresh, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting after refresh: %v", err)
	}
	requireRoutingUnchanged(t, before, afterRefresh)

	replaced := commitRefresh(t, env, routingID, *preview.ImportID)
	if !strings.Contains(replaced.Model, "Extra2") {
		t.Fatalf("replacement lost the layer group: %s", replaced.Model)
	}
	status, unchanged, recorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK {
		t.Fatalf("second layered refresh = %d body=%s", status, recorder.Body.String())
	}
	if unchanged.ImportID == nil || unchanged.Diff == nil || unchanged.Diff.Changed {
		t.Fatalf("second layered refresh = %+v diff=%+v, want unchanged", unchanged, unchanged.Diff)
	}
}

// TestRoutingRefreshRejectsSnapshotImports pins the non-refreshable path for
// uploaded snapshots (files and zip): 409 ROUTING_NOT_REFRESHABLE with the
// stored reason and no routing write.
func TestRoutingRefreshRejectsSnapshotImports(t *testing.T) {
	env := newURLImportServer(t)
	ctx := context.Background()

	t.Run("uploaded files", func(t *testing.T) {
		preview := postImportPreview(t, env, map[string]any{
			"entry": "main.ini",
			"files": map[string]string{
				"main.ini": "[custom]\ncustom_proxy_group=Proxy`select`[]DIRECT\n",
			},
		})
		if preview.ImportID == nil {
			t.Fatalf("upload preview failed: %+v", preview.Diagnostics)
		}
		recorder := env.authRequest(t, http.MethodPost, "/api/routings", mustJSON(t, map[string]any{
			"import_id": *preview.ImportID,
			"name":      "上传快照",
		}))
		if recorder.Code != http.StatusCreated {
			t.Fatalf("commit upload = %d body=%s", recorder.Code, recorder.Body.String())
		}
		var created refreshRoutingDetail
		decodeJSON(t, recorder, &created)
		detail := getRoutingDetail(t, env, created.ID)
		if detail.Refreshable || detail.ImportSource == nil || detail.ImportSource.Refreshable {
			t.Fatalf("upload detail reported refreshable: %+v", detail)
		}
		if detail.ImportSource.Entry != "main.ini" || !strings.Contains(detail.ImportSource.Reason, "uploaded files") {
			t.Fatalf("upload import_source = %+v", detail.ImportSource)
		}
		before, err := env.store.GetRouting(ctx, created.ID)
		if err != nil {
			t.Fatalf("GetRouting: %v", err)
		}
		status, _, recorder := refreshRouting(t, env, created.ID)
		if status != http.StatusConflict {
			t.Fatalf("upload refresh = %d body=%s, want 409", status, recorder.Body.String())
		}
		failure := decodeFailure(t, recorder)
		if failure.Code != "ROUTING_NOT_REFRESHABLE" {
			t.Fatalf("upload refresh error = %+v, want ROUTING_NOT_REFRESHABLE", failure)
		}
		if !strings.Contains(failure.Message, "uploaded files") {
			t.Fatalf("upload refresh message = %q, want the stored reason", failure.Message)
		}
		after, err := env.store.GetRouting(ctx, created.ID)
		if err != nil {
			t.Fatalf("GetRouting after rejected refresh: %v", err)
		}
		requireRoutingUnchanged(t, before, after)
	})

	t.Run("zip upload", func(t *testing.T) {
		var archive bytes.Buffer
		writer := zip.NewWriter(&archive)
		entry, err := writer.Create("main.ini")
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		if _, err := entry.Write([]byte("[custom]\ncustom_proxy_group=Proxy`select`[]DIRECT\n")); err != nil {
			t.Fatalf("zip write: %v", err)
		}
		if err := writer.Close(); err != nil {
			t.Fatalf("zip close: %v", err)
		}
		preview := postMultipartZipImport(t, env, "main.ini", archive.Bytes())
		if preview.ImportID == nil {
			t.Fatalf("zip preview failed: %+v", preview.Diagnostics)
		}
		recorder := env.authRequest(t, http.MethodPost, "/api/routings", mustJSON(t, map[string]any{
			"import_id": *preview.ImportID,
			"name":      "zip 快照",
		}))
		if recorder.Code != http.StatusCreated {
			t.Fatalf("commit zip = %d body=%s", recorder.Code, recorder.Body.String())
		}
		var created refreshRoutingDetail
		decodeJSON(t, recorder, &created)
		detail := getRoutingDetail(t, env, created.ID)
		if detail.Refreshable || detail.ImportSource == nil ||
			!strings.Contains(detail.ImportSource.Reason, "zip upload") {
			t.Fatalf("zip import_source = %+v", detail.ImportSource)
		}
		status, _, recorder := refreshRouting(t, env, created.ID)
		if status != http.StatusConflict {
			t.Fatalf("zip refresh = %d body=%s, want 409", status, recorder.Body.String())
		}
		if failure := decodeFailure(t, recorder); failure.Code != "ROUTING_NOT_REFRESHABLE" {
			t.Fatalf("zip refresh error = %+v", failure)
		}
	})
}

// postMultipartZipImport uploads one zip bundle with an entrypoint and decodes
// the import preview.
func postMultipartZipImport(t *testing.T, env *testServer, entry string, archive []byte) urlImportPreviewResponse {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("entry", entry); err != nil {
		t.Fatalf("write entry: %v", err)
	}
	part, err := writer.CreateFormFile("zip", "bundle.zip")
	if err != nil {
		t.Fatalf("create zip part: %v", err)
	}
	if _, err := part.Write(archive); err != nil {
		t.Fatalf("write zip part: %v", err)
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
		t.Fatalf("zip preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var response urlImportPreviewResponse
	decodeJSON(t, recorder, &response)
	return response
}

// TestRoutingRefreshLegacyTreeInference pins the compatibility path over HTTP:
// a routing stored with only a URL tree is refreshable, commits a new source
// descriptor, and a legacy file-tree routing is rejected with its reason.
func TestRoutingRefreshLegacyTreeInference(t *testing.T) {
	fixture := newSyncINIFixture(t, syncInitialBodies())
	env := newURLImportServer(t)
	ctx := context.Background()

	legacyMeta, err := json.Marshal(map[string]any{
		"tree": domain.ImportTree{
			Ref: fixture.url(syncMainPath), Kind: "entry", Source: "url",
			Children: []domain.ImportNode{
				{Ref: fixture.url(syncOverPath), Kind: "layer", Source: "url"},
				{Ref: fixture.url(syncBasePath), Kind: "document", Source: "url"},
			},
		},
		"report": domain.ImportReport{},
	})
	if err != nil {
		t.Fatalf("marshal legacy meta: %v", err)
	}
	if err := env.store.CreateRouting(ctx, domain.RoutingRecord{
		ID: "legacy-url", Name: "legacy-url", ModelYAML: testRoutingYAML, ImportMeta: string(legacyMeta),
	}); err != nil {
		t.Fatalf("CreateRouting legacy-url: %v", err)
	}
	detail := getRoutingDetail(t, env, "legacy-url")
	if !detail.Refreshable || detail.ImportSource == nil || !detail.ImportSource.Refreshable {
		t.Fatalf("legacy URL detail = %+v, want refreshable", detail)
	}
	if detail.ImportSource.Entry != fixture.host(t) ||
		strings.Join(detail.ImportSource.URLs, "|") != fixture.host(t) {
		t.Fatalf("legacy URL import_source = %+v, want the URL layer recovered", detail.ImportSource)
	}

	status, preview, recorder := refreshRouting(t, env, "legacy-url")
	if status != http.StatusOK {
		t.Fatalf("legacy refresh = %d body=%s", status, recorder.Body.String())
	}
	if preview.ImportID == nil || preview.Diff == nil || !preview.Diff.Changed {
		t.Fatalf("legacy refresh = %+v diff=%+v", preview, preview.Diff)
	}
	if got := strings.Join(fixture.fetched(), "|"); got != syncOverPath+"|"+syncMainPath+"|"+syncBasePath {
		t.Fatalf("legacy refresh fetched = %q, want the recovered layer before the entry", got)
	}
	commitRefresh(t, env, "legacy-url", *preview.ImportID)
	record, err := env.store.GetRouting(ctx, "legacy-url")
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	if !strings.Contains(record.ImportMeta, `"source"`) || !strings.Contains(record.ImportMeta, `"refreshable":true`) {
		t.Fatalf("legacy refresh did not persist a source: %s", record.ImportMeta)
	}

	fileMeta, err := json.Marshal(map[string]any{
		"tree":   domain.ImportTree{Ref: "main.ini", Kind: "entry", Source: "file"},
		"report": domain.ImportReport{},
	})
	if err != nil {
		t.Fatalf("marshal file meta: %v", err)
	}
	if err := env.store.CreateRouting(ctx, domain.RoutingRecord{
		ID: "legacy-file", Name: "legacy-file", ModelYAML: testRoutingYAML, ImportMeta: string(fileMeta),
	}); err != nil {
		t.Fatalf("CreateRouting legacy-file: %v", err)
	}
	fileDetail := getRoutingDetail(t, env, "legacy-file")
	if fileDetail.Refreshable || fileDetail.ImportSource == nil || fileDetail.ImportSource.Refreshable ||
		!strings.Contains(fileDetail.ImportSource.Reason, "not a URL") {
		t.Fatalf("legacy file detail = %+v", fileDetail.ImportSource)
	}
	status, _, recorder = refreshRouting(t, env, "legacy-file")
	if status != http.StatusConflict {
		t.Fatalf("legacy file refresh = %d body=%s, want 409", status, recorder.Body.String())
	}
	if failure := decodeFailure(t, recorder); failure.Code != "ROUTING_NOT_REFRESHABLE" {
		t.Fatalf("legacy file refresh error = %+v", failure)
	}
}

// TestRoutingRefreshUsesCurrentGitHubMirror pins that refresh re-fetches through
// the GitHub mirror configured at refresh time (not at import time), and that a
// failing mirror surfaces INI009 without changing the routing.
func TestRoutingRefreshUsesCurrentGitHubMirror(t *testing.T) {
	fixture := newSyncINIFixture(t, syncInitialBodies())
	env := newURLImportServer(t)
	ctx := context.Background()

	// Import directly from the origin with mirroring disabled.
	routingID := importURLOnly(t, env, []string{fixture.url(syncMainPath)}, "镜像同步")

	var (
		mirrorMu     sync.Mutex
		mirrorPaths  []string
		mirrorStatus = http.StatusOK
	)
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mirrorMu.Lock()
		mirrorPaths = append(mirrorPaths, r.URL.Path)
		status := mirrorStatus
		mirrorMu.Unlock()
		if status != http.StatusOK {
			http.Error(w, "mirror failure", status)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, syncMainPath):
			_, _ = w.Write([]byte(syncUpdatedMainINI))
		case strings.HasSuffix(r.URL.Path, syncBasePath):
			_, _ = w.Write([]byte(syncBaseINI))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mirror.Close()

	recorder := env.authRequest(t, http.MethodPut, "/api/settings", mustJSON(t, map[string]any{
		"github_mirror_prefix":  mirror.URL + "/",
		"github_mirror_targets": []string{"127.0.0.1"},
	}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("settings update = %d body=%s", recorder.Code, recorder.Body.String())
	}

	fixture.resetFetched()
	status, preview, recorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK {
		t.Fatalf("mirror refresh = %d body=%s", status, recorder.Body.String())
	}
	if preview.ImportID == nil || preview.Diff == nil || !preview.Diff.Changed {
		t.Fatalf("mirror refresh = %+v diff=%+v", preview, preview.Diff)
	}
	wantMirrorPath := "/" + fixture.url(syncMainPath)
	mirrorMu.Lock()
	gotPaths := append([]string(nil), mirrorPaths...)
	mirrorMu.Unlock()
	if len(gotPaths) == 0 || gotPaths[0] != wantMirrorPath {
		t.Fatalf("mirror paths = %v, want %q (prefix + original URL)", gotPaths, wantMirrorPath)
	}
	if got := fixture.fetched(); len(got) != 0 {
		t.Fatalf("refresh bypassed the mirror and fetched the origin: %v", got)
	}

	// A failing mirror is reported as a real fetch diagnostic and leaves the
	// routing untouched; there is no silent direct fallback.
	before, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	mirrorMu.Lock()
	mirrorStatus = http.StatusInternalServerError
	mirrorMu.Unlock()
	status, failed, recorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK {
		t.Fatalf("failing mirror refresh = %d body=%s", status, recorder.Body.String())
	}
	if failed.ImportID != nil || !hasDiagnosticCode(failed.Diagnostics, "INI009") {
		t.Fatalf("failing mirror refresh = %+v, want INI009 without an import id", failed)
	}
	after, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting after mirror failure: %v", err)
	}
	requireRoutingUnchanged(t, before, after)
}

// TestRoutingRefreshUsesCurrentAllowPrivateSetting pins that refresh re-checks
// the SSRF setting at refresh time: turning allow_private_sources off blocks
// the saved loopback URL with INI009 and does not touch the routing.
func TestRoutingRefreshUsesCurrentAllowPrivateSetting(t *testing.T) {
	fixture := newSyncINIFixture(t, syncInitialBodies())
	env := newURLImportServer(t)
	ctx := context.Background()

	routingID := importURLOnly(t, env, []string{fixture.url(syncMainPath)}, "私网同步")
	before, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.AllowPrivateSources = false
	})
	fixture.resetFetched()
	status, preview, recorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK {
		t.Fatalf("blocked refresh = %d body=%s", status, recorder.Body.String())
	}
	if preview.ImportID != nil || !hasDiagnosticCode(preview.Diagnostics, "INI009") {
		t.Fatalf("blocked refresh = %+v, want INI009 without an import id", preview)
	}
	if got := fixture.fetched(); len(got) != 0 {
		t.Fatalf("blocked refresh still reached the private origin: %v", got)
	}
	after, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting after blocked refresh: %v", err)
	}
	requireRoutingUnchanged(t, before, after)
}

// TestRoutingRefreshRedactsSavedURLToken pins that a saved URL query token helps
// the fetch but never reaches the detail summary, the refresh tree/diagnostics
// or the error envelope.
func TestRoutingRefreshRedactsSavedURLToken(t *testing.T) {
	fixture := newSyncINIFixture(t, syncInitialBodies())
	env := newURLImportServer(t)
	ctx := context.Background()

	const token = "refresh-token-secret"
	secretURL := fixture.url(syncMainPath) + "?token=" + token
	routingID := importURLOnly(t, env, []string{secretURL}, "脱敏同步")

	detail := getRoutingDetail(t, env, routingID)
	if detail.ImportSource == nil || detail.ImportSource.Entry != fixture.host(t) {
		t.Fatalf("detail import_source = %+v, want host-only entry", detail.ImportSource)
	}
	detailBody, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("marshal detail: %v", err)
	}
	if strings.Contains(string(detailBody), token) || strings.Contains(string(detailBody), "?token=") {
		t.Fatalf("detail leaked the saved URL token: %s", detailBody)
	}
	// The raw saved URL (including the token) is what refresh re-fetches.
	stored, err := env.store.GetRouting(ctx, routingID)
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	if !strings.Contains(stored.ImportMeta, token) {
		t.Fatalf("import_meta did not keep the fetchable URL: %s", stored.ImportMeta)
	}

	fixture.set(syncMainPath, syncUpdatedMainINI)
	status, preview, recorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK {
		t.Fatalf("token refresh = %d body=%s", status, recorder.Body.String())
	}
	if preview.ImportID == nil || preview.Tree == nil || preview.Tree.Ref != fixture.url(syncMainPath) {
		t.Fatalf("token refresh tree = %+v, want the safe URL", preview.Tree)
	}
	if strings.Contains(recorder.Body.String(), token) {
		t.Fatalf("refresh response leaked the saved URL token: %s", recorder.Body.String())
	}

	// Upstream failure diagnostics must not echo the token through transport
	// errors either.
	fixture.fail(http.StatusInternalServerError)
	status, failed, failedRecorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK || failed.ImportID != nil {
		t.Fatalf("token failure refresh = %d body=%s", status, failedRecorder.Body.String())
	}
	if strings.Contains(failedRecorder.Body.String(), token) {
		t.Fatalf("refresh failure leaked the saved URL token: %s", failedRecorder.Body.String())
	}
	if !hasDiagnosticCode(failed.Diagnostics, "INI009") {
		t.Fatalf("token failure diagnostics = %+v, want INI009", failed.Diagnostics)
	}
}

// TestRoutingRefreshDoesNotRefreshPublishedConfig pins that replacing a routing
// through sync does not publish or regenerate a profile's current config: the
// next preview/subscription remains responsible for regenerating it.
func TestRoutingRefreshDoesNotRefreshPublishedConfig(t *testing.T) {
	fixture := newSyncINIFixture(t, syncInitialBodies())
	env := newURLImportServer(t)
	ctx := context.Background()

	routingID := importURLOnly(t, env, []string{fixture.url(syncMainPath)}, "同步不发布")
	env.seedSource(t, "vpn1")
	env.seedProfile(t, "router", []string{"vpn1"}, routingID, domain.OutputModeInline)
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("profile refresh = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var published struct {
		Status     string `json:"status"`
		Generation string `json:"generation"`
	}
	decodeJSON(t, recorder, &published)
	if published.Status != "published" || published.Generation == "" {
		t.Fatalf("profile refresh = %+v, want a published generation", published)
	}
	currentBefore, err := env.store.GetCurrentConfig(ctx, "router")
	if err != nil {
		t.Fatalf("GetCurrentConfig: %v", err)
	}

	fixture.set(syncMainPath, syncUpdatedMainINI)
	status, preview, recorder := refreshRouting(t, env, routingID)
	if status != http.StatusOK || preview.ImportID == nil {
		t.Fatalf("routing refresh = %d body=%s", status, recorder.Body.String())
	}
	commitRefresh(t, env, routingID, *preview.ImportID)

	currentAfter, err := env.store.GetCurrentConfig(ctx, "router")
	if err != nil {
		t.Fatalf("GetCurrentConfig after routing replace: %v", err)
	}
	if string(currentAfter.ConfigYAML) != string(currentBefore.ConfigYAML) ||
		currentAfter.Generation != currentBefore.Generation ||
		!currentAfter.UpdatedAt.Equal(currentBefore.UpdatedAt) {
		t.Fatalf("routing sync modified the profile's published config:\nbefore=%+v\nafter=%+v", currentBefore, currentAfter)
	}
}

// TestRoutingRefreshAuthMethodAndNotFound pins the route boundary: session and
// CSRF are required, GET is not allowed and an unknown routing is a 404.
func TestRoutingRefreshAuthMethodAndNotFound(t *testing.T) {
	env := newURLImportServer(t)
	env.seedRouting(t, "rt")

	// No session.
	recorder := env.request(http.MethodPost, "/api/routings/rt/refresh", nil, nil)
	assertErrorEnvelope(t, recorder, http.StatusUnauthorized)

	// Session without CSRF.
	cookie, _ := env.login(t)
	recorder = env.request(http.MethodPost, "/api/routings/rt/refresh", nil, map[string]string{
		"Cookie": cookie.Name + "=" + cookie.Value,
	})
	assertErrorEnvelope(t, recorder, http.StatusForbidden)

	// Wrong method.
	recorder = env.authRequest(t, http.MethodGet, "/api/routings/rt/refresh", nil)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET refresh = %d body=%s, want 405", recorder.Code, recorder.Body.String())
	}
	if allow := recorder.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("Allow = %q, want POST", allow)
	}

	// Unknown routing.
	recorder = env.authRequest(t, http.MethodPost, "/api/routings/absent/refresh", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("missing routing refresh = %d body=%s, want 404", recorder.Code, recorder.Body.String())
	}
	if failure := decodeFailure(t, recorder); failure.Code != "ROUTING_NOT_FOUND" {
		t.Fatalf("missing routing error = %+v, want ROUTING_NOT_FOUND", failure)
	}
}
