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
		Group   string `json:"group"`
		Total   int    `json:"total"`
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
