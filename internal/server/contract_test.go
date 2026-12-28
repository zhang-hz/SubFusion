package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
)

// openAPISpec is the minimal shape of docs/api/openapi.yaml needed by the
// contract tests.
type openAPISpec struct {
	Paths      map[string]map[string]any `yaml:"paths"`
	Components struct {
		Schemas map[string]struct {
			Required   []string                  `yaml:"required"`
			Properties map[string]map[string]any `yaml:"properties"`
		} `yaml:"schemas"`
	} `yaml:"components"`
}

// loadOpenAPI parses the documented contract from the repository.
func loadOpenAPI(t *testing.T) openAPISpec {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatalf("read openapi.yaml: %v", err)
	}
	var spec openAPISpec
	if err := yaml.Unmarshal(data, &spec); err != nil {
		t.Fatalf("parse openapi.yaml: %v", err)
	}
	if len(spec.Paths) == 0 {
		t.Fatalf("openapi.yaml has no paths")
	}
	return spec
}

// mustJSON encodes a request payload.
func mustJSON(t *testing.T, payload any) []byte {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	return data
}

// TestAdminRoutesCoverOpenAPI verifies every documented path is registered in
// the admin router and every documented method is dispatched (not 405).
func TestAdminRoutesCoverOpenAPI(t *testing.T) {
	spec := loadOpenAPI(t)
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	api := newAPIHandler(env.server).(*apiHandler)
	cookie, csrf := env.login(t)
	headers := map[string]string{
		"Cookie":       cookie.Name + "=" + cookie.Value,
		testCSRFHeader: csrf,
	}

	replacements := strings.NewReplacer(
		"{id}", "router",
		"{rulesetId}", "sha256:missing",
	)
	for path, operations := range spec.Paths {
		target := "/api" + replacements.Replace(path)
		// Route registration check: the catch-all route answers 404 for unknown
		// paths, so a concrete documented path must match a more specific pattern.
		request := httptest.NewRequest(http.MethodGet, target, nil)
		_, pattern := api.mux.Handler(request)
		if pattern == "/api/" || pattern == "" {
			t.Errorf("%s is not registered (matched %q)", path, pattern)
			continue
		}
		for method := range operations {
			upper := strings.ToUpper(method)
			switch upper {
			case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions:
			default:
				continue
			}
			recorder := httptest.NewRecorder()
			env.handler.ServeHTTP(recorder, newRequest(upper, target, nil, headers))
			if recorder.Code == http.StatusMethodNotAllowed {
				t.Errorf("%s %s is not dispatched (405)", upper, path)
			}
		}
	}
}

// TestOpenAPIResponseShapes verifies the required JSON properties of the main
// DTOs served by the handler against the OpenAPI schema.
func TestOpenAPIResponseShapes(t *testing.T) {
	spec := loadOpenAPI(t)
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)

	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("refresh = %d", recorder.Code)
	}
	refreshBody := append([]byte(nil), recorder.Body.Bytes()...)

	recorder = env.authRequest(t, http.MethodPost, "/api/profiles/router/preview", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("preview = %d", recorder.Code)
	}
	previewBody := append([]byte(nil), recorder.Body.Bytes()...)

	recorder = env.authRequest(t, http.MethodGet, "/api/settings", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("settings = %d", recorder.Code)
	}
	settingsBody := append([]byte(nil), recorder.Body.Bytes()...)

	recorder = env.authRequest(t, http.MethodPost, "/api/routings", mustJSON(t, map[string]any{"id": "rt2", "model": testRoutingYAML}))
	if recorder.Code != http.StatusCreated {
		t.Fatalf("routing create = %d body=%s", recorder.Code, recorder.Body.String())
	}
	routingBody := append([]byte(nil), recorder.Body.Bytes()...)

	recorder = env.authRequest(t, http.MethodGet, "/api/auth/me", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("me = %d", recorder.Code)
	}
	sessionBody := append([]byte(nil), recorder.Body.Bytes()...)

	recorder = env.authRequest(t, http.MethodGet, "/api/sources", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("sources = %d", recorder.Code)
	}
	sourceListBody := append([]byte(nil), recorder.Body.Bytes()...)

	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/router/base", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("profile base = %d body=%s", recorder.Code, recorder.Body.String())
	}
	profileBaseBody := append([]byte(nil), recorder.Body.Bytes()...)

	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/router/dns", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("profile dns = %d body=%s", recorder.Code, recorder.Body.String())
	}
	profileDNSBody := append([]byte(nil), recorder.Body.Bytes()...)

	cases := []struct {
		schema string
		body   []byte
	}{
		{"RefreshResult", refreshBody},
		{"PreviewResult", previewBody},
		{"Settings", settingsBody},
		{"Routing", routingBody},
		{"AuthSession", sessionBody},
		{"ProfileBaseView", profileBaseBody},
		{"DNSView", profileDNSBody},
	}
	for _, tc := range cases {
		schema, ok := spec.Components.Schemas[tc.schema]
		if !ok {
			t.Fatalf("schema %s missing from openapi.yaml", tc.schema)
		}
		var payload map[string]any
		if err := json.Unmarshal(tc.body, &payload); err != nil {
			t.Fatalf("%s payload: %v", tc.schema, err)
		}
		for _, required := range schema.Required {
			if _, present := payload[required]; !present {
				t.Errorf("%s payload misses required property %q: %s", tc.schema, required, string(tc.body))
			}
		}
	}

	// Source list is an array of SourceSummary objects.
	var summaries []map[string]any
	if err := json.Unmarshal(sourceListBody, &summaries); err != nil {
		t.Fatalf("source list: %v", err)
	}
	if len(summaries) != 1 {
		t.Fatalf("source list = %s", string(sourceListBody))
	}
	for _, required := range spec.Components.Schemas["SourceSummary"].Required {
		if _, present := summaries[0][required]; !present {
			t.Errorf("SourceSummary misses property %q", required)
		}
	}
}

// TestErrorEnvelopeShape verifies the documented error envelope for
// representative statuses: 400, 401, 403, 404, 409, 422, 503 and 504.
func TestErrorEnvelopeShape(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)

	// 401: no session.
	recorder := env.request(http.MethodGet, "/api/sources", nil, nil)
	assertErrorEnvelope(t, recorder, http.StatusUnauthorized)

	// 403: missing CSRF.
	cookie, _ := env.login(t)
	recorder = env.request(http.MethodPost, "/api/sources", mustJSON(t, map[string]any{"name": "x", "content": "proxies: []"}),
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	assertErrorEnvelope(t, recorder, http.StatusForbidden)

	// 400: malformed JSON.
	recorder = env.authRequest(t, http.MethodPost, "/api/sources", []byte("{"))
	assertErrorEnvelope(t, recorder, http.StatusBadRequest)

	// 404: missing resource.
	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/absent", nil)
	assertErrorEnvelope(t, recorder, http.StatusNotFound)

	// 409: referenced source.
	recorder = env.authRequest(t, http.MethodDelete, "/api/sources/vpn1", nil)
	assertErrorEnvelope(t, recorder, http.StatusConflict)

	// 422: invalid source.
	recorder = env.authRequest(t, http.MethodPost, "/api/sources", mustJSON(t, map[string]any{"name": "bad", "url": "ftp://x"}))
	assertErrorEnvelope(t, recorder, http.StatusUnprocessableEntity)

	// 503: subscription without current config.
	env.validator.ok = false
	env.validator.diags = nil
	recorder = env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, nil)
	assertErrorEnvelope(t, recorder, http.StatusServiceUnavailable)

	// 504: generation timeout.
	env.generator.err = context.DeadlineExceeded
	recorder = env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	assertErrorEnvelope(t, recorder, http.StatusGatewayTimeout)
}

// assertErrorEnvelope validates the documented envelope shape and status.
func assertErrorEnvelope(t *testing.T, recorder *httptest.ResponseRecorder, status int) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d body=%s", recorder.Code, status, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("Content-Type = %q", got)
	}
	var payload map[string]map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	errObject, ok := payload["error"]
	if !ok {
		t.Fatalf("missing error object: %s", recorder.Body.String())
	}
	if code, _ := errObject["code"].(string); code == "" {
		t.Fatalf("missing error.code: %s", recorder.Body.String())
	}
	if message, _ := errObject["message"].(string); message == "" {
		t.Fatalf("missing error.message: %s", recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "goroutine") || strings.Contains(recorder.Body.String(), "/home/") {
		t.Fatalf("envelope leaks internals: %s", recorder.Body.String())
	}
}
