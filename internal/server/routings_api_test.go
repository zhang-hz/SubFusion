package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"subfusion/internal/app"
	"subfusion/internal/domain"
)

func TestRoutingsCRUDAPI(t *testing.T) {
	env := newTestServer(t)

	recorder := env.authRequest(t, http.MethodGet, "/api/routings", nil)
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != "[]" {
		t.Fatalf("list = %d %s", recorder.Code, recorder.Body.String())
	}

	body, _ := json.Marshal(map[string]any{"id": "rt", "name": "ACL", "model": testRoutingYAML})
	recorder = env.authRequest(t, http.MethodPost, "/api/routings", body)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var created struct {
		ID     string `json:"id"`
		Model  string `json:"model"`
		Counts struct {
			Groups   int `json:"groups"`
			Rulesets int `json:"rulesets"`
			Rules    int `json:"rules"`
		} `json:"counts"`
	}
	decodeJSON(t, recorder, &created)
	if created.ID != "rt" || created.Counts.Groups != 1 || created.Counts.Rules != 1 || created.Model == "" {
		t.Fatalf("created = %+v", created)
	}

	// Invalid model => 422 with a routing diagnostic.
	body, _ = json.Marshal(map[string]any{"id": "bad", "model": "version: 2\n"})
	recorder = env.authRequest(t, http.MethodPost, "/api/routings", body)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid model = %d body=%s", recorder.Code, recorder.Body.String())
	}
	detail := decodeFailure(t, recorder)
	if len(detail.Details) == 0 || detail.Details[0].Severity != domain.SeverityError {
		t.Fatalf("invalid model details = %+v", detail)
	}

	// Detail and patch.
	recorder = env.authRequest(t, http.MethodGet, "/api/routings/rt", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("get = %d", recorder.Code)
	}
	patchedModel := strings.Replace(testRoutingYAML, "MATCH,Proxy", "MATCH,DIRECT", 1)
	body, _ = json.Marshal(map[string]any{"model": patchedModel})
	recorder = env.authRequest(t, http.MethodPatch, "/api/routings/rt", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("patch = %d body=%s", recorder.Code, recorder.Body.String())
	}
	body, _ = json.Marshal(map[string]any{})
	recorder = env.authRequest(t, http.MethodPatch, "/api/routings/rt", body)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("patch without model = %d", recorder.Code)
	}

	recorder = env.authRequest(t, http.MethodDelete, "/api/routings/absent", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("delete missing = %d", recorder.Code)
	}
}

// structuredTestRoutingYAML is a native routing with complete group parameters,
// all four ruleset source kinds and explicit rules, used by the structured
// detail API contract tests.
const structuredTestRoutingYAML = `version: 1
compile_options:
  enable_rules: true
  overwrite_base_rules: false
groups:
  - name: "🚀 SubProxy"
    type: select
    members:
      - {all: true}
  - name: "🇺🇸 美国节点"
    type: url-test
    members:
      - {match: "(美国|US)"}
    url: "https://cp.example.test/generate_204"
    interval: 300
    timeout: 5000
    tolerance: 50
rulesets:
  - {group: "🚀 SubProxy", url: "https://raw.example.test/Siliconeer.list", format: auto}
  - {group: "🇺🇸 美国节点", geosite: "us"}
  - {group: "🚀 SubProxy", geoip: "cn"}
  - {group: "🚀 SubProxy", inline: ["DOMAIN-SUFFIX,inline.example.test"]}
rules:
  - "DOMAIN-SUFFIX,siliconeer.tech,🚀 SubProxy"
  - "MATCH,🚀 SubProxy"
`

// routingDetailResponse is the structured detail payload decoded by the tests.
type routingDetailResponse struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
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
		URL       string `json:"url"`
		Interval  int    `json:"interval"`
		Timeout   int    `json:"timeout"`
		Tolerance int    `json:"tolerance"`
		Strategy  string `json:"strategy"`
		HashKey   string `json:"hash_key"`
	} `json:"groups"`
	Rulesets []struct {
		Group    string   `json:"group"`
		Kind     string   `json:"kind"`
		URL      string   `json:"url"`
		Geosite  string   `json:"geosite"`
		Geoip    string   `json:"geoip"`
		Inline   []string `json:"inline"`
		Format   string   `json:"format"`
		Interval int      `json:"interval"`
	} `json:"rulesets"`
	Rules          []string `json:"rules"`
	CompileOptions struct {
		EnableRules        bool `json:"enable_rules"`
		OverwriteBaseRules bool `json:"overwrite_base_rules"`
	} `json:"compile_options"`
}

// TestRoutingDetailStructuredAPI pins the documented detail payload: the model
// YAML plus the parsed groups/rulesets/rules summary and compile options.
func TestRoutingDetailStructuredAPI(t *testing.T) {
	env := newTestServer(t)
	env.service.RoutingParser = app.NewRoutingParser()
	body, _ := json.Marshal(map[string]any{"id": "rt-structured", "name": "ACL4SSR", "model": structuredTestRoutingYAML})
	recorder := env.authRequest(t, http.MethodPost, "/api/routings", body)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create routing = %d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = env.authRequest(t, http.MethodGet, "/api/routings/rt-structured", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("get routing = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var detail routingDetailResponse
	decodeJSON(t, recorder, &detail)
	if detail.ID != "rt-structured" || detail.Model == "" {
		t.Fatalf("detail = %+v", detail)
	}
	if detail.Counts.Groups != 2 || detail.Counts.Rulesets != 4 || detail.Counts.Rules != 2 {
		t.Fatalf("counts = %+v", detail.Counts)
	}
	if len(detail.Groups) != 2 {
		t.Fatalf("groups = %+v", detail.Groups)
	}
	subProxy := detail.Groups[0]
	if subProxy.Name != "🚀 SubProxy" || subProxy.Type != "select" || len(subProxy.Members) != 1 || subProxy.Members[0].Kind != "all" {
		t.Fatalf("subProxy = %+v", subProxy)
	}
	us := detail.Groups[1]
	if us.Name != "🇺🇸 美国节点" || us.Type != "url-test" || us.URL != "https://cp.example.test/generate_204" ||
		us.Interval != 300 || us.Timeout != 5000 || us.Tolerance != 50 {
		t.Fatalf("us group = %+v", us)
	}
	if len(us.Members) != 1 || us.Members[0].Kind != "match" || us.Members[0].Value != "(美国|US)" {
		t.Fatalf("us members = %+v", us.Members)
	}
	if len(detail.Rulesets) != 4 {
		t.Fatalf("rulesets = %+v", detail.Rulesets)
	}
	if detail.Rulesets[0].Kind != "url" || detail.Rulesets[0].URL != "https://raw.example.test/Siliconeer.list" || detail.Rulesets[0].Format != "auto" {
		t.Fatalf("url ruleset = %+v", detail.Rulesets[0])
	}
	if detail.Rulesets[1].Kind != "geosite" || detail.Rulesets[1].Geosite != "us" {
		t.Fatalf("geosite ruleset = %+v", detail.Rulesets[1])
	}
	if detail.Rulesets[2].Kind != "geoip" || detail.Rulesets[2].Geoip != "cn" {
		t.Fatalf("geoip ruleset = %+v", detail.Rulesets[2])
	}
	if inline := detail.Rulesets[3]; inline.Kind != "inline" || len(inline.Inline) != 1 || inline.Inline[0] != "DOMAIN-SUFFIX,inline.example.test" {
		t.Fatalf("inline ruleset = %+v", inline)
	}
	if len(detail.Rules) != 2 || detail.Rules[0] != "DOMAIN-SUFFIX,siliconeer.tech,🚀 SubProxy" || detail.Rules[1] != "MATCH,🚀 SubProxy" {
		t.Fatalf("rules = %+v", detail.Rules)
	}
	if !detail.CompileOptions.EnableRules || detail.CompileOptions.OverwriteBaseRules {
		t.Fatalf("compile_options = %+v", detail.CompileOptions)
	}

	// The list endpoint stays counts-only: it must not embed the model or the
	// structured collections.
	recorder = env.authRequest(t, http.MethodGet, "/api/routings", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("list routings = %d", recorder.Code)
	}
	listBody := recorder.Body.String()
	for _, forbidden := range []string{`"model"`, `"members"`, `"rules":[`} {
		if strings.Contains(listBody, forbidden) {
			t.Fatalf("list payload is not lightweight, found %s: %s", forbidden, listBody)
		}
	}
	if !strings.Contains(listBody, `"rulesets":4`) {
		t.Fatalf("list payload misses counts: %s", listBody)
	}
}

// TestRoutingDetailInvalidModelReturnsDiagnostics pins the no-partial-summary
// rule at the HTTP boundary: a stored model that no longer parses returns 422
// with the production parser diagnostics, while the list keeps working.
func TestRoutingDetailInvalidModelReturnsDiagnostics(t *testing.T) {
	env := newTestServer(t)
	env.service.RoutingParser = app.NewRoutingParser()
	if err := env.store.CreateRouting(context.Background(), domain.RoutingRecord{
		ID: "rt-bad", Name: "bad", ModelYAML: "version: 2\n",
	}); err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}

	recorder := env.authRequest(t, http.MethodGet, "/api/routings/rt-bad", nil)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid detail = %d body=%s", recorder.Code, recorder.Body.String())
	}
	detail := decodeFailure(t, recorder)
	if detail.Code != "ROUTING_INVALID" || len(detail.Details) == 0 {
		t.Fatalf("envelope = %+v", detail)
	}
	found := false
	for _, diag := range detail.Details {
		if diag.Code == "RTE_SCHEMA" && diag.Message != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("details = %+v, want an RTE_SCHEMA diagnostic", detail.Details)
	}

	recorder = env.authRequest(t, http.MethodGet, "/api/routings", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("list with invalid stored model = %d", recorder.Code)
	}
}

func TestRoutingDeleteReferencedConflict(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	recorder := env.authRequest(t, http.MethodDelete, "/api/routings/rt", nil)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("delete referenced routing = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestImportPreviewJSONAndCommit(t *testing.T) {
	env := newTestServer(t)
	body, _ := json.Marshal(map[string]any{
		"entry": "main.ini",
		"layers": []map[string]string{
			{"name": "base", "content": "[custom]\n"},
		},
		"files": map[string]string{"snippets/groups.txt": "[]" + "\n"},
		"urls":  []string{"https://example.test/extra.ini"},
	})
	recorder := env.authRequest(t, http.MethodPost, "/api/routings/import/preview", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("import preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var preview struct {
		ImportID *string `json:"import_id"`
		Routing  struct {
			Model  string `json:"model"`
			Counts struct {
				Groups int `json:"groups"`
			} `json:"counts"`
		} `json:"routing"`
		Diagnostics []any `json:"diagnostics"`
	}
	decodeJSON(t, recorder, &preview)
	if preview.ImportID == nil || preview.Routing.Model == "" || preview.Routing.Counts.Groups != 1 || preview.Diagnostics == nil {
		t.Fatalf("preview = %+v", preview)
	}
	body, _ = json.Marshal(map[string]any{"import_id": *preview.ImportID})
	recorder = env.authRequest(t, http.MethodPost, "/api/routings", body)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("commit import = %d body=%s", recorder.Code, recorder.Body.String())
	}
	// Reusing the import id fails.
	recorder = env.authRequest(t, http.MethodPost, "/api/routings", body)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reused import id = %d", recorder.Code)
	}
}

func TestImportPreviewMultipart(t *testing.T) {
	env := newTestServer(t)
	env.seedRouting(t, "rt")
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	_ = writer.WriteField("entry", "main.ini")
	_ = writer.WriteField("layer", "[custom]\n")
	_ = writer.WriteField("url", "https://example.test/extra.ini")
	_ = writer.WriteField("target_routing_id", "rt")
	filePart, err := writer.CreateFormFile("file", "snippets/groups.txt")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = filePart.Write([]byte("[]\n"))
	zipPart, err := writer.CreateFormFile("zip", "bundle.zip")
	if err != nil {
		t.Fatalf("CreateFormFile zip: %v", err)
	}
	_, _ = zipPart.Write([]byte("PK\x03\x04fake"))
	if err := writer.Close(); err != nil {
		t.Fatalf("multipart close: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/routings/import/preview", &buffer)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	cookie, csrf := env.login(t)
	request.Header.Set(testCSRFHeader, csrf)
	request.AddCookie(cookie)
	recorder := newRecorder()
	env.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("multipart preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if env.importer.calls != 1 {
		t.Fatalf("importer calls = %d", env.importer.calls)
	}
	var preview importPreviewResponse
	decodeJSON(t, recorder, &preview)
	if preview.ImportID == nil || preview.Diff == nil || preview.Diff.TargetRoutingID != "rt" {
		t.Fatalf("multipart preview = %+v", preview)
	}
}

func TestImportPreviewUnavailable(t *testing.T) {
	env := newTestServer(t)
	env.service.Importer = nil
	body, _ := json.Marshal(map[string]any{"entry": "main.ini"})
	recorder := env.authRequest(t, http.MethodPost, "/api/routings/import/preview", body)
	if recorder.Code != http.StatusNotImplemented {
		t.Fatalf("unavailable import = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestGroupTestAPI(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	body, _ := json.Marshal(map[string]any{"profile_id": "router", "group": "Proxy"})
	recorder := env.authRequest(t, http.MethodPost, "/api/routings/rt/test-group", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("group test = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var result struct {
		Group   string   `json:"group"`
		Total   int      `json:"total"`
		Nodes   []string `json:"nodes"`
		Members []struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
			Count int    `json:"count"`
		} `json:"members"`
	}
	decodeJSON(t, recorder, &result)
	if result.Group != "Proxy" || result.Total != 1 || len(result.Members) != 1 || result.Members[0].Kind != "all" {
		t.Fatalf("group test = %+v", result)
	}
	if len(result.Nodes) != result.Total || result.Nodes[0] != "[vpn1] a" {
		t.Fatalf("group test nodes = %+v", result.Nodes)
	}
	body, _ = json.Marshal(map[string]any{"profile_id": "absent", "group": "Proxy"})
	recorder = env.authRequest(t, http.MethodPost, "/api/routings/rt/test-group", body)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("group test missing profile = %d", recorder.Code)
	}
}

func TestPreviewTimeoutMapsTo504(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	env.generator.err = context.DeadlineExceeded
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	if recorder.Code != http.StatusGatewayTimeout {
		t.Fatalf("refresh timeout = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if detail := decodeFailure(t, recorder); detail.Code != "UPSTREAM_TIMEOUT" {
		t.Fatalf("envelope = %+v", detail)
	}
}

// parseTestRoutingModel parses one routing YAML for import seam fixtures.
func parseTestRoutingModel(t *testing.T, modelYAML string) domain.Routing {
	t.Helper()
	routing := domain.NewRouting()
	if err := yaml.Unmarshal([]byte(modelYAML), &routing); err != nil {
		t.Fatalf("parse routing model: %v", err)
	}
	if err := routing.Validate(); err != nil {
		t.Fatalf("validate routing model: %v", err)
	}
	return routing
}

// importPreviewResponse is the subset of the import preview response used by
// the re-import API tests.
type importPreviewResponse struct {
	ImportID *string `json:"import_id"`
	Diff     *struct {
		TargetRoutingID string `json:"target_routing_id"`
		Changed         bool   `json:"changed"`
		Summary         struct {
			Rules struct {
				Added int `json:"added"`
			} `json:"rules"`
		} `json:"summary"`
	} `json:"diff"`
}

func TestImportPreviewTargetDiffAndReplaceCommit(t *testing.T) {
	env := newTestServer(t)
	env.seedRouting(t, "rt")
	importedModel := strings.Replace(testRoutingYAML, `  - "MATCH,Proxy"`, `  - "DOMAIN,new.example.test,Proxy"
  - "MATCH,Proxy"`, 1)
	env.importer.result.Routing = parseTestRoutingModel(t, importedModel)

	body, _ := json.Marshal(map[string]any{"entry": "main.ini", "target_routing_id": "rt"})
	recorder := env.authRequest(t, http.MethodPost, "/api/routings/import/preview", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("target preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var preview importPreviewResponse
	decodeJSON(t, recorder, &preview)
	if preview.ImportID == nil || preview.Diff == nil {
		t.Fatalf("preview = %+v", preview)
	}
	if preview.Diff.TargetRoutingID != "rt" || !preview.Diff.Changed || preview.Diff.Summary.Rules.Added != 1 {
		t.Fatalf("diff = %+v", preview.Diff)
	}

	// Committing with routing_id replaces the existing routing: 200, same id.
	body, _ = json.Marshal(map[string]any{"import_id": *preview.ImportID, "routing_id": "rt"})
	recorder = env.authRequest(t, http.MethodPost, "/api/routings", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("replace commit = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var replaced struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Model  string `json:"model"`
		Counts struct {
			Rules int `json:"rules"`
		} `json:"counts"`
	}
	decodeJSON(t, recorder, &replaced)
	if replaced.ID != "rt" || replaced.Name != "rt" || replaced.Counts.Rules != 2 {
		t.Fatalf("replaced routing = %+v", replaced)
	}
	if !strings.Contains(replaced.Model, "new.example.test") {
		t.Fatalf("replaced model = %q", replaced.Model)
	}

	// A missing target is an explicit 404 for preview.
	body, _ = json.Marshal(map[string]any{"entry": "main.ini", "target_routing_id": "absent"})
	recorder = env.authRequest(t, http.MethodPost, "/api/routings/import/preview", body)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("missing target preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if detail := decodeFailure(t, recorder); detail.Code != "ROUTING_NOT_FOUND" {
		t.Fatalf("missing target envelope = %+v", detail)
	}

	// A failed replacement does not modify the routing.
	body, _ = json.Marshal(map[string]any{"entry": "main.ini"})
	recorder = env.authRequest(t, http.MethodPost, "/api/routings/import/preview", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("fresh preview = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var fresh importPreviewResponse
	decodeJSON(t, recorder, &fresh)
	if fresh.ImportID == nil {
		t.Fatalf("fresh preview misses import id")
	}
	body, _ = json.Marshal(map[string]any{"import_id": *fresh.ImportID, "routing_id": "absent"})
	recorder = env.authRequest(t, http.MethodPost, "/api/routings", body)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("missing target replace = %d body=%s", recorder.Code, recorder.Body.String())
	}
	recorder = env.authRequest(t, http.MethodGet, "/api/routings/rt", nil)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "new.example.test") {
		t.Fatalf("failed replace modified routing: %d body=%s", recorder.Code, recorder.Body.String())
	}

	// A replacement must come from an import preview, not a raw model.
	body, _ = json.Marshal(map[string]any{"model": importedModel, "routing_id": "rt"})
	recorder = env.authRequest(t, http.MethodPost, "/api/routings", body)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("replace without import = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if detail := decodeFailure(t, recorder); detail.Code != "IMPORT_REQUIRED" {
		t.Fatalf("replace without import envelope = %+v", detail)
	}
}
