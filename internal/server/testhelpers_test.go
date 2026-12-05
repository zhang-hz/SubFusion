package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"subfusion/internal/app"
	"subfusion/internal/auth"
	"subfusion/internal/domain"
	"subfusion/internal/store"
)

const (
	testAdminPassword = "test admin password 123"
	testSubToken      = "test-subscription-token"
	testCSRFHeader    = "X-CSRF-Token"
	testRoutingYAML   = `version: 1
groups:
  - name: Proxy
    type: select
    members:
      - all: true
rules:
  - "MATCH,Proxy"
`
)

// testServer bundles the HTTP handler, its service and fake seams.
type testServer struct {
	server    *Server
	handler   http.Handler
	service   *app.Service
	store     *store.DB
	auth      *auth.Auth
	fetcher   *fakeFetcher
	parser    *fakeParser
	generator *fakeGenerator
	validator *fakeValidator
	importer  *fakeImporter
	tester    *fakeGroupTester
	password  string
}

// openTestDB opens one migrated temporary database.
func openTestDB(t *testing.T) *store.DB {
	t.Helper()
	database, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	return database
}

// newTestServer wires a real app service over a temp database and fake seams.
func newTestServer(t *testing.T) *testServer {
	t.Helper()
	ctx := context.Background()
	database := openTestDB(t)
	authService := auth.New(database)
	hash, err := auth.HashPassword(testAdminPassword)
	if err != nil {
		t.Fatalf("auth.HashPassword: %v", err)
	}
	if err := database.SetAdminPasswordHash(ctx, hash); err != nil {
		t.Fatalf("SetAdminPasswordHash: %v", err)
	}
	settings, err := database.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	settings.SubscriptionToken = domain.SubscriptionToken(testSubToken)
	if err := database.PutSettings(ctx, settings); err != nil {
		t.Fatalf("PutSettings: %v", err)
	}

	env := &testServer{
		store:     database,
		auth:      authService,
		fetcher:   &fakeFetcher{},
		parser:    &fakeParser{},
		generator: &fakeGenerator{},
		validator: &fakeValidator{ok: true},
		importer:  &fakeImporter{},
		tester:    &fakeGroupTester{},
		password:  testAdminPassword,
	}
	service, err := app.New(app.Deps{
		Store:       database,
		Auth:        authService,
		Fetcher:     env.fetcher,
		Parser:      env.parser,
		Generator:   env.generator,
		Validator:   env.validator,
		Importer:    env.importer,
		GroupTester: env.tester,
		Now:         func() time.Time { return time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	env.service = service
	env.server = &Server{
		WebDir: t.TempDir(),
		App:    service,
		Auth:   authService,
	}
	env.handler = env.server.Handler()
	return env
}

// seedSettings mutates and stores runtime settings.
func (e *testServer) seedSettings(t *testing.T, mutate func(*domain.Settings)) {
	t.Helper()
	settings, err := e.store.GetSettings(context.Background())
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	mutate(&settings)
	if err := e.store.PutSettings(context.Background(), settings); err != nil {
		t.Fatalf("PutSettings: %v", err)
	}
}

// seedSource stores one inline source.
func (e *testServer) seedSource(t *testing.T, id string) {
	t.Helper()
	source := domain.Source{
		ID:          id,
		Name:        id,
		Content:     "proxies: []\n",
		Format:      domain.SourceFormatAuto,
		Headers:     map[string]string{},
		Prefix:      "[" + id + "] ",
		HostsPolicy: domain.HostsPolicyMerge,
		Enabled:     true,
		TimeoutMS:   5000,
	}
	if err := e.store.CreateSource(context.Background(), source); err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
}

// seedRouting stores one routing row.
func (e *testServer) seedRouting(t *testing.T, id string) {
	t.Helper()
	if err := e.store.CreateRouting(context.Background(), domain.RoutingRecord{ID: id, Name: id, ModelYAML: testRoutingYAML}); err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
}

// seedProfile stores one profile row.
func (e *testServer) seedProfile(t *testing.T, id string, sourceIDs []string, routingID string, mode domain.OutputMode) {
	t.Helper()
	profile := domain.Profile{
		ID:              id,
		Name:            id,
		SourceIDs:       sourceIDs,
		RoutingID:       routingID,
		OutputMode:      mode,
		ProviderOptions: domain.DefaultProviderOptions(),
		Enabled:         true,
	}
	if err := e.store.CreateProfile(context.Background(), profile); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
}

// seedBasicProfile seeds source/routing/profile for generation endpoints.
func (e *testServer) seedBasicProfile(t *testing.T, mode domain.OutputMode) {
	t.Helper()
	e.seedSource(t, "vpn1")
	e.seedRouting(t, "rt")
	if mode == domain.OutputModeProviders {
		e.seedSettings(t, func(settings *domain.Settings) {
			settings.PublicBaseURL = "https://sub.example.test"
		})
	}
	e.seedProfile(t, "router", []string{"vpn1"}, "rt", mode)
}

// request performs one HTTP request against the handler.
func (e *testServer) request(method, target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	e.handler.ServeHTTP(recorder, request)
	return recorder
}

// newRequest builds one HTTP request with optional headers.
func newRequest(method, target string, body []byte, headers map[string]string) *http.Request {
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	return request
}

// newRecorder returns a fresh response recorder.
func newRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }

// login authenticates the admin against the server handler.
func (e *testServer) login(t *testing.T) (*http.Cookie, string) {
	t.Helper()
	return e.loginWithHandler(t, e.handler)
}

// loginWithHandler authenticates against a specific handler (used when a test
// swaps handler options such as the body limit).
func (e *testServer) loginWithHandler(t *testing.T, handler http.Handler) (*http.Cookie, string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{"password": e.password})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, newRequest(http.MethodPost, "/api/auth/login", payload, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("login status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Authenticated bool   `json:"authenticated"`
		CSRFToken     string `json:"csrf_token"`
		ExpiresAt     string `json:"expires_at"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	if !response.Authenticated || response.CSRFToken == "" || response.ExpiresAt == "" {
		t.Fatalf("login response = %+v", response)
	}
	var cookie *http.Cookie
	for _, candidate := range recorder.Result().Cookies() {
		if candidate.Name == auth.SessionCookieName {
			cookie = candidate
		}
	}
	if cookie == nil {
		t.Fatalf("login did not set the session cookie")
	}
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie attributes = %+v", cookie)
	}
	return cookie, response.CSRFToken
}

// authRequest performs one authenticated admin request with CSRF.
func (e *testServer) authRequest(t *testing.T, method, target string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	cookie, csrf := e.login(t)
	return e.request(method, target, body, map[string]string{
		testCSRFHeader: csrf,
		"Cookie":       cookie.Name + "=" + cookie.Value,
	})
}

// decodeJSON decodes a recorder body into dst.
func decodeJSON(t *testing.T, recorder *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(recorder.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode %q: %v", recorder.Body.String(), err)
	}
}

// decodeFailure decodes the unified error envelope.
func decodeFailure(t *testing.T, recorder *httptest.ResponseRecorder) errorDetail {
	t.Helper()
	var envelope errorEnvelope
	decodeJSON(t, recorder, &envelope)
	return envelope.Error
}

// fakeFetcher serves canned bodies keyed by URL.
type fakeFetcher struct {
	mu      sync.Mutex
	results map[string]app.FetchResult
	errs    map[string]error
}

func (f *fakeFetcher) Fetch(_ context.Context, req app.FetchRequest) (app.FetchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.errs != nil {
		if err, ok := f.errs[req.URL]; ok {
			return app.FetchResult{}, err
		}
	}
	if f.results != nil {
		if result, ok := f.results[req.URL]; ok {
			return result, nil
		}
	}
	return app.FetchResult{Content: []byte("proxies: []\n"), Status: 200}, nil
}

// fakeParser returns a canned parsed source.
type fakeParser struct {
	mu  sync.Mutex
	err error
}

func (p *fakeParser) Parse(_ context.Context, src domain.Source, _ []byte) (app.ParsedSource, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return app.ParsedSource{}, p.err
	}
	return app.ParsedSource{
		Snapshot: domain.SourceSnapshot{SourceID: src.ID, Nodes: []domain.Node{{Raw: map[string]any{"name": "a", "type": "anytls", "server": "node.a.test"}}}},
		Nodes:    app.NodeSummary{Total: 1, Types: map[string]int{"anytls": 1}},
		Domains:  []string{"node.a.test"},
		Resolver: app.ResolverSummary{Servers: []string{"udp://127.0.0.1:7874"}, Origin: "self-deref"},
	}, nil
}

// fakeGenerator returns one canned candidate and records the request.
type fakeGenerator struct {
	mu       sync.Mutex
	calls    int
	result   app.GenerateResult
	err      error
	requests []app.GenerateRequest
}

func (g *fakeGenerator) Generate(_ context.Context, req app.GenerateRequest) (app.GenerateResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	g.requests = append(g.requests, req)
	if g.err != nil {
		return app.GenerateResult{}, g.err
	}
	result := g.result
	if result.Config == nil {
		result.Config = []byte("mixed-port: 7890\n")
	}
	if len(result.Providers) == 0 {
		for _, snapshot := range req.Sources {
			result.Providers = append(result.Providers, domain.ProviderFile{
				SourceID: snapshot.SourceID,
				YAML:     []byte("proxies:\n  - {name: " + snapshot.SourceID + ", type: anytls}\n"),
			})
		}
	}
	result.DNSMatrix = append(result.DNSMatrix, app.DNSMatrixEntry{Source: "vpn1", Domain: "node.a.test", Servers: []string{"udp://127.0.0.1:7874"}, Origin: "self-deref"})
	return result, nil
}

func (g *fakeGenerator) callCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

func (g *fakeGenerator) lastRequest() app.GenerateRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.requests) == 0 {
		return app.GenerateRequest{}
	}
	return g.requests[len(g.requests)-1]
}

// fakeValidator reports a canned validation result.
type fakeValidator struct {
	mu    sync.Mutex
	ok    bool
	diags domain.Diagnostics
	err   error
	// validation, when set, is returned verbatim for stage-specific tests.
	validation *app.ValidationResult
}

// cannedValidatedAt is the fixed CheckedAt of canned validation results.
var cannedValidatedAt = time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)

// passingValidationResult is the canned result of a fully successful run.
func passingValidationResult() app.ValidationResult {
	return app.ValidationResult{
		OK:               true,
		InternalOK:       true,
		MihomoOK:         true,
		Diags:            domain.Diagnostics{},
		Mihomo:           app.MihomoRun{Version: "1.19.34", ExitCode: 0, Output: "configuration file test is successful", Duration: 20 * time.Millisecond},
		MihomoRan:        true,
		CheckedAt:        cannedValidatedAt,
		InternalDuration: 5 * time.Millisecond,
	}
}

func (v *fakeValidator) Validate(_ context.Context, _ app.Candidate) (app.ValidationResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.err != nil {
		return app.ValidationResult{}, v.err
	}
	if v.validation != nil {
		return *v.validation, nil
	}
	result := app.ValidationResult{OK: v.ok, Diags: v.diags, CheckedAt: cannedValidatedAt}
	if v.ok {
		result.InternalOK = true
		result.MihomoOK = true
		result.MihomoRan = true
		result.Mihomo = app.MihomoRun{Version: "1.19.34", ExitCode: 0, Output: "configuration file test is successful", Duration: 20 * time.Millisecond}
		result.InternalDuration = 5 * time.Millisecond
	}
	return result, nil
}

// fakeImporter returns a canned routing conversion.
type fakeImporter struct {
	mu     sync.Mutex
	calls  int
	result app.ImportResult
	err    error
}

func (i *fakeImporter) Preview(_ context.Context, _ app.ImportRequest) (app.ImportResult, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.calls++
	if i.err != nil {
		return app.ImportResult{}, i.err
	}
	if i.result.Routing.Version == 0 {
		routing, err := parseTestRouting()
		if err != nil {
			return app.ImportResult{}, err
		}
		i.result.Routing = routing
	}
	if i.result.Tree.Ref == "" {
		i.result.Tree = domain.ImportNode{Ref: "main.ini", Kind: "entry"}
	}
	if i.result.Report.Groups == 0 && i.result.Report.Rulesets == 0 && i.result.Report.Rules == 0 {
		i.result.Report = domain.ImportReport{Groups: 1, Rulesets: 0, Rules: 1}
	}
	return i.result, nil
}

// parseTestRouting parses the shared test routing model.
func parseTestRouting() (domain.Routing, error) {
	routing := domain.NewRouting()
	if err := yaml.Unmarshal([]byte(testRoutingYAML), &routing); err != nil {
		return domain.Routing{}, err
	}
	if err := routing.Validate(); err != nil {
		return domain.Routing{}, err
	}
	return routing, nil
}

// fakeGroupTester reports a canned group expansion.
type fakeGroupTester struct {
	mu    sync.Mutex
	calls int
}

func (g *fakeGroupTester) TestGroup(_ context.Context, in app.GroupTestRequest) (app.GroupTestResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	return app.GroupTestResult{
		Group:   in.Group,
		Total:   1,
		Nodes:   []string{"[vpn1] a"},
		Members: []app.GroupTestMember{{Kind: "all", Value: "true", Count: 1, Sample: []string{"[vpn1] a"}}},
	}, nil
}

// strPtr returns a pointer to s for optional JSON input fields.
func strPtr(value string) *string { return &value }
