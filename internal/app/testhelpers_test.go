package app

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"subfusion/internal/auth"
	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// testRoutingYAML is a minimal valid native routing model.
const testRoutingYAML = `version: 1
groups:
  - name: Proxy
    type: select
    members:
      - all: true
rules:
  - "MATCH,Proxy"
`

// testSource returns one inline source definition.
func testSource(id string) domain.Source {
	return domain.Source{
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
}

// openTestDB opens a migrated temporary SQLite database.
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

// testEnv bundles a service with its database and fake seams.
type testEnv struct {
	service   *Service
	store     *store.DB
	fetcher   *fakeFetcher
	parser    *fakeParser
	generator *fakeGenerator
	validator *fakeValidator
}

// newTestEnv builds a service backed by a temporary database and fakes.
func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	database := openTestDB(t)
	env := &testEnv{
		store:     database,
		fetcher:   &fakeFetcher{},
		parser:    newFakeParser(),
		generator: &fakeGenerator{},
		validator: &fakeValidator{ok: true},
	}
	service, err := New(Deps{
		Store:     database,
		Auth:      auth.New(database),
		Fetcher:   env.fetcher,
		Parser:    env.parser,
		Generator: env.generator,
		Validator: env.validator,
		Now:       func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	env.service = service
	return env
}

// seedSource stores one source row.
func (e *testEnv) seedSource(t *testing.T, src domain.Source) {
	t.Helper()
	if err := e.store.CreateSource(context.Background(), src); err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
}

// seedRouting stores one routing row and returns its model.
func (e *testEnv) seedRouting(t *testing.T, id, modelYAML string) {
	t.Helper()
	if err := e.store.CreateRouting(context.Background(), domain.RoutingRecord{ID: id, Name: id, ModelYAML: modelYAML}); err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
}

// seedProfile stores one profile referencing the given sources/routing.
func (e *testEnv) seedProfile(t *testing.T, id string, sourceIDs []string, routingID string, mode domain.OutputMode) domain.Profile {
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
	return profile
}

// seedSettings stores mutated runtime settings.
func (e *testEnv) seedSettings(t *testing.T, mutate func(*domain.Settings)) {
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

// fakeFetcher serves canned fetch results keyed by URL.
type fakeFetcher struct {
	mu      sync.Mutex
	results map[string]FetchResult
	errs    map[string]error
	calls   []FetchRequest
}

func (f *fakeFetcher) Fetch(_ context.Context, req FetchRequest) (FetchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, req)
	if f.errs != nil {
		if err, ok := f.errs[req.URL]; ok {
			return FetchResult{}, err
		}
	}
	if f.results != nil {
		if result, ok := f.results[req.URL]; ok {
			return result, nil
		}
	}
	return FetchResult{Content: []byte("proxies: []\n"), Status: 200}, nil
}

func (f *fakeFetcher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// fakeParser returns one canned parsed source.
type fakeParser struct {
	mu    sync.Mutex
	calls int
	err   error
}

func newFakeParser() *fakeParser { return &fakeParser{} }

func (p *fakeParser) Parse(_ context.Context, src domain.Source, _ []byte) (ParsedSource, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.err != nil {
		return ParsedSource{}, p.err
	}
	node := func(name string) domain.Node {
		return domain.Node{Raw: map[string]any{"name": name, "type": "anytls", "server": "node.a.test", "port": 443}}
	}
	return ParsedSource{
		Snapshot: domain.SourceSnapshot{
			SourceID:        src.ID,
			Nodes:           []domain.Node{node("a"), node("b")},
			Hosts:           domain.Hosts{"node.a.test": "127.0.0.1"},
			IgnoredSections: []string{"rules"},
		},
		Nodes:    NodeSummary{Total: 2, Types: map[string]int{"anytls": 2}},
		Domains:  []string{"node.a.test"},
		Resolver: ResolverSummary{Servers: []string{"udp://127.0.0.1:7874"}, Origin: "self-deref"},
	}, nil
}

// fakeGenerator returns one canned candidate and records the request.
type fakeGenerator struct {
	mu       sync.Mutex
	calls    int
	result   GenerateResult
	err      error
	before   func()
	requests []GenerateRequest
}

func (g *fakeGenerator) Generate(_ context.Context, req GenerateRequest) (GenerateResult, error) {
	g.mu.Lock()
	g.calls++
	g.requests = append(g.requests, req)
	before := g.before
	err := g.err
	result := g.result
	g.mu.Unlock()
	if before != nil {
		before()
	}
	if err != nil {
		return GenerateResult{}, err
	}
	if result.Config == nil {
		result.Config = []byte("mixed-port: 7890\n")
	}
	if len(result.Providers) == 0 && req.OutputMode == domain.OutputModeProviders {
		for _, snapshot := range req.Sources {
			result.Providers = append(result.Providers, domain.ProviderFile{
				SourceID: snapshot.SourceID,
				YAML:     []byte("proxies:\n  - {name: " + snapshot.SourceID + ", type: anytls}\n"),
			})
		}
	}
	result.DNSMatrix = append(result.DNSMatrix, DNSMatrixEntry{Source: "vpn1", Domain: "node.a.test", Servers: []string{"udp://127.0.0.1:7874"}, Origin: "self-deref"})
	result.References = append(result.References, Reference{From: "dialer-proxy", To: "Proxy", Status: "rewritten"})
	return result, nil
}

func (g *fakeGenerator) callCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

func (g *fakeGenerator) lastRequest() GenerateRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.requests) == 0 {
		return GenerateRequest{}
	}
	return g.requests[len(g.requests)-1]
}

// fakeValidator reports a canned validation result.
type fakeValidator struct {
	mu    sync.Mutex
	calls int
	ok    bool
	diags domain.Diagnostics
	err   error
	// validation, when set, is returned verbatim for stage-specific tests.
	validation *ValidationResult
	last       Candidate
	executed   bool
}

// cannedValidatedAt is the fixed CheckedAt of canned validation results.
var cannedValidatedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// passingValidationResult is the canned result of a fully successful run.
func passingValidationResult() ValidationResult {
	return ValidationResult{
		OK:               true,
		InternalOK:       true,
		MihomoOK:         true,
		Diags:            domain.Diagnostics{},
		Mihomo:           MihomoRun{Version: "1.19.34", ExitCode: 0, Output: "configuration file test is successful", Duration: 20 * time.Millisecond},
		MihomoRan:        true,
		CheckedAt:        cannedValidatedAt,
		InternalDuration: 5 * time.Millisecond,
	}
}

func (v *fakeValidator) Validate(_ context.Context, candidate Candidate) (ValidationResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.calls++
	v.executed = true
	v.last = candidate
	if v.err != nil {
		return ValidationResult{}, v.err
	}
	if v.validation != nil {
		return *v.validation, nil
	}
	result := ValidationResult{
		OK:        v.ok,
		Diags:     v.diags,
		CheckedAt: cannedValidatedAt,
	}
	if v.ok {
		result.InternalOK = true
		result.MihomoOK = true
		result.MihomoRan = true
		result.Mihomo = MihomoRun{Version: "1.19.34", ExitCode: 0, Output: "configuration file test is successful", Duration: 20 * time.Millisecond}
		result.InternalDuration = 5 * time.Millisecond
	}
	return result, nil
}

// fakeImporter converts a canned routing.
type fakeImporter struct {
	result ImportResult
	err    error
	calls  int
	last   ImportRequest
}

func (i *fakeImporter) Preview(_ context.Context, req ImportRequest) (ImportResult, error) {
	i.calls++
	i.last = req
	if i.err != nil {
		return ImportResult{}, i.err
	}
	return i.result, nil
}

// newImportTestRouting returns the routing produced by the fake importer.
func newImportTestRouting(t *testing.T) domain.Routing {
	t.Helper()
	routing, err := defaultRoutingParser(context.Background(), []byte(testRoutingYAML))
	if err != nil {
		t.Fatalf("defaultRoutingParser: %v", err)
	}
	return routing
}

// errorFromDiagnostics wraps diagnostics in the app diagnostic error form.
func errorFromDiagnostics(diags domain.Diagnostics) error {
	return &DiagnosticError{Diagnostics: diags, Err: errors.New("phase failed")}
}

// assertKind fails unless err classifies to kind.
func assertKind(t *testing.T, err error, kind Kind) *Failure {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want kind %d", kind)
	}
	failure := Classify(err)
	if failure.Kind != kind {
		t.Fatalf("failure kind = %d (%s), want %d (error: %v)", failure.Kind, failure.Code, kind, err)
	}
	return failure
}

// assertJSONContains is a tiny helper for JSON DTO assertions.
func assertJSONContains(t *testing.T, payload []byte, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		if !bytes.Contains(payload, []byte(fragment)) {
			t.Fatalf("payload %s does not contain %q", payload, fragment)
		}
	}
}
