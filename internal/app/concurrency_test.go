package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"subfusion/internal/domain"
)

// trackingFetcher serves per-URL bodies with a simulated upstream latency and
// records how many fetches run concurrently.
type trackingFetcher struct {
	mu        sync.Mutex
	active    int
	maxActive int
	calls     int
	perURL    map[string]int
	delays    map[string]time.Duration
	bodies    map[string]string
	errs      map[string]error
}

func newTrackingFetcher() *trackingFetcher {
	return &trackingFetcher{
		perURL: map[string]int{},
		delays: map[string]time.Duration{},
		bodies: map[string]string{},
		errs:   map[string]error{},
	}
}

// Fetch implements Fetcher.
func (f *trackingFetcher) Fetch(ctx context.Context, req FetchRequest) (FetchResult, error) {
	f.mu.Lock()
	f.calls++
	f.perURL[req.URL]++
	f.active++
	if f.active > f.maxActive {
		f.maxActive = f.active
	}
	delay := f.delays[req.URL]
	f.mu.Unlock()

	defer func() {
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
	}()
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return FetchResult{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err, ok := f.errs[req.URL]; ok {
		return FetchResult{}, err
	}
	if body, ok := f.bodies[req.URL]; ok {
		return FetchResult{Content: []byte(body), Status: 200}, nil
	}
	return FetchResult{Content: []byte("proxies: []\n"), Status: 200}, nil
}

// maxConcurrency returns the observed maximum number of simultaneous fetches.
func (f *trackingFetcher) maxConcurrency() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.maxActive
}

// callCount returns the total number of fetches.
func (f *trackingFetcher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// useFetcher installs the tracking fetcher on a test service.
func (e *testEnv) useFetcher(fetcher Fetcher) { e.service.Fetcher = fetcher }

// seedURLSource stores one URL-backed source.
func (e *testEnv) seedURLSource(t *testing.T, id, rawURL string) {
	t.Helper()
	source := testSource(id)
	source.Content = ""
	source.URL = rawURL
	e.seedSource(t, source)
}

// seedSourceOrder seeds count URL sources vpn01..vpnNN and returns their ids.
func (e *testEnv) seedSourceOrder(t *testing.T, count int) []string {
	t.Helper()
	ids := make([]string, 0, count)
	for index := 0; index < count; index++ {
		id := fmt.Sprintf("vpn%02d", index+1)
		e.seedURLSource(t, id, "https://example.test/"+id)
		ids = append(ids, id)
	}
	return ids
}

func TestSourceFetchConcurrencyBounded(t *testing.T) {
	const sources = 6
	const limit = 2

	env := newTestEnv(t)
	ids := env.seedSourceOrder(t, sources)
	env.seedRouting(t, "rt", testRoutingYAML)
	env.seedProfile(t, "router", ids, "rt", domain.OutputModeInline)
	env.seedSettings(t, func(settings *domain.Settings) { settings.FetchConcurrency = limit })
	fetcher := newTrackingFetcher()
	for _, id := range ids {
		fetcher.delays["https://example.test/"+id] = 5 * time.Millisecond
	}
	env.useFetcher(fetcher)

	preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if !preview.OK {
		t.Fatalf("preview = %+v", preview)
	}
	if got := fetcher.callCount(); got != sources {
		t.Fatalf("fetch calls = %d, want %d", got, sources)
	}
	if got := fetcher.maxConcurrency(); got > limit {
		t.Fatalf("max concurrent fetches = %d, want <= %d", got, limit)
	}
}

func TestSourceFetchRunsConcurrently(t *testing.T) {
	const sources = 4
	const limit = 4

	env := newTestEnv(t)
	ids := env.seedSourceOrder(t, sources)
	env.seedRouting(t, "rt", testRoutingYAML)
	env.seedProfile(t, "router", ids, "rt", domain.OutputModeInline)
	env.seedSettings(t, func(settings *domain.Settings) { settings.FetchConcurrency = limit })
	fetcher := newTrackingFetcher()
	for _, id := range ids {
		fetcher.delays["https://example.test/"+id] = 10 * time.Millisecond
	}
	env.useFetcher(fetcher)

	if _, err := env.service.PreviewProfile(context.Background(), "router", nil); err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if got := fetcher.maxConcurrency(); got < 2 {
		t.Fatalf("max concurrent fetches = %d, want real parallelism", got)
	}
}

func TestSourceFetchOrderIsStable(t *testing.T) {
	const sources = 4

	env := newTestEnv(t)
	ids := env.seedSourceOrder(t, sources)
	env.seedRouting(t, "rt", testRoutingYAML)
	env.seedProfile(t, "router", ids, "rt", domain.OutputModeInline)
	env.seedSettings(t, func(settings *domain.Settings) { settings.FetchConcurrency = sources })
	fetcher := newTrackingFetcher()
	// Completion order is the reverse of profile order: the earliest source is
	// the slowest, so a completion-ordered collector would reorder snapshots.
	for index, id := range ids {
		fetcher.delays["https://example.test/"+id] = time.Duration(sources-index) * 8 * time.Millisecond
	}
	env.useFetcher(fetcher)

	if _, err := env.service.PreviewProfile(context.Background(), "router", nil); err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	request := env.generator.lastRequest()
	if len(request.Sources) != sources {
		t.Fatalf("generator sources = %d, want %d", len(request.Sources), sources)
	}
	for index, snapshot := range request.Sources {
		if snapshot.SourceID != ids[index] {
			t.Fatalf("source order[%d] = %q, want %q", index, snapshot.SourceID, ids[index])
		}
	}
}

func TestSourceFetchDiagnosticOrderIsStable(t *testing.T) {
	env := newTestEnv(t)
	ids := env.seedSourceOrder(t, 3)
	env.seedRouting(t, "rt", testRoutingYAML)
	env.seedProfile(t, "router", ids, "rt", domain.OutputModeInline)
	env.seedSettings(t, func(settings *domain.Settings) { settings.FetchConcurrency = 3 })
	fetcher := newTrackingFetcher()
	// The failure order is the reverse of profile order (fast failures first).
	fetcher.errs["https://example.test/"+ids[0]] = fmt.Errorf("upstream down")
	fetcher.errs["https://example.test/"+ids[1]] = fmt.Errorf("upstream down")
	env.useFetcher(fetcher)

	preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if preview.OK || len(preview.Diagnostics) < 2 {
		t.Fatalf("preview = %+v", preview)
	}
	first, second := preview.Diagnostics[0], preview.Diagnostics[1]
	if first.Code != "SRC_FETCH" || !strings.Contains(first.Message, ids[0]) {
		t.Fatalf("first diagnostic = %+v, want source %s", first, ids[0])
	}
	if second.Code != "SRC_FETCH" || !strings.Contains(second.Message, ids[1]) {
		t.Fatalf("second diagnostic = %+v, want source %s", second, ids[1])
	}
	if env.generator.callCount() != 0 {
		t.Fatalf("generator ran despite blocking source diagnostics")
	}
}

func TestSourceFetchCacheAndStaleSemanticsWithConcurrency(t *testing.T) {
	env := newTestEnv(t)
	ids := env.seedSourceOrder(t, 2)
	env.seedRouting(t, "rt", testRoutingYAML)
	env.seedProfile(t, "router", ids, "rt", domain.OutputModeInline)
	env.seedSettings(t, func(settings *domain.Settings) { settings.FetchConcurrency = 2 })
	// The second source has cached content; its upstream fetch fails, so the
	// cached body is used and the generation input is marked stale.
	if err := env.store.PutFetchCache(context.Background(), domain.FetchCache{
		Kind:      domain.FetchKindSource,
		CacheKey:  ids[1],
		Content:   []byte("proxies: []\n"),
		FetchedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("PutFetchCache: %v", err)
	}
	fetcher := newTrackingFetcher()
	fetcher.errs["https://example.test/"+ids[1]] = fmt.Errorf("upstream down")
	env.useFetcher(fetcher)

	preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if !preview.OK || !preview.Stale {
		t.Fatalf("preview = %+v, want ok with stale cached inputs", preview)
	}
	found := false
	for _, diag := range preview.Diagnostics {
		if diag.Code == "SRC_FETCH_CACHE" && diag.Severity == domain.SeverityWarning {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing cache-fallback warning: %+v", preview.Diagnostics)
	}
	request := env.generator.lastRequest()
	if len(request.Sources) != 2 || request.Sources[1].SourceID != ids[1] {
		t.Fatalf("generation sources = %+v", request.Sources)
	}
}

// multiRulesetRoutingYAML references three URL rulesets.
const multiRulesetRoutingYAML = `version: 1
groups:
  - name: Proxy
    type: select
    members:
      - all: true
rulesets:
  - {group: Proxy, url: "https://example.test/rs1.list"}
  - {group: Proxy, url: "https://example.test/rs2.list"}
  - {group: Proxy, url: "https://example.test/rs3.list"}
rules:
  - "MATCH,Proxy"
`

func TestRulesetFetchConcurrencyBounded(t *testing.T) {
	env := newTestEnv(t)
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", multiRulesetRoutingYAML)
	env.seedProfile(t, "router", []string{"vpn1"}, "rt", domain.OutputModeInline)
	env.seedSettings(t, func(settings *domain.Settings) { settings.FetchConcurrency = 2 })
	fetcher := newTrackingFetcher()
	urls := []string{
		"https://example.test/rs1.list",
		"https://example.test/rs2.list",
		"https://example.test/rs3.list",
	}
	for index, rawURL := range urls {
		fetcher.delays[rawURL] = 5 * time.Millisecond
		fetcher.bodies[rawURL] = fmt.Sprintf("DOMAIN,rs%d.test\n", index+1)
	}
	env.useFetcher(fetcher)

	preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if !preview.OK {
		t.Fatalf("preview = %+v", preview)
	}
	if got := fetcher.callCount(); got != len(urls) {
		t.Fatalf("ruleset fetch calls = %d, want %d", got, len(urls))
	}
	if got := fetcher.maxConcurrency(); got > 2 {
		t.Fatalf("max concurrent ruleset fetches = %d, want <= 2", got)
	}
	request := env.generator.lastRequest()
	for index, rawURL := range urls {
		content, ok := request.Rulesets[domain.RulesetID(rawURL)]
		if !ok {
			t.Fatalf("generation misses ruleset %s", rawURL)
		}
		want := fmt.Sprintf("DOMAIN,rs%d.test\n", index+1)
		if string(content) != want {
			t.Fatalf("ruleset %s content = %q, want %q", rawURL, content, want)
		}
	}
}

func TestRulesetFetchDiagnosticOrderIsStable(t *testing.T) {
	env := newTestEnv(t)
	env.seedSource(t, testSource("vpn1"))
	env.seedRouting(t, "rt", multiRulesetRoutingYAML)
	env.seedProfile(t, "router", []string{"vpn1"}, "rt", domain.OutputModeInline)
	env.seedSettings(t, func(settings *domain.Settings) { settings.FetchConcurrency = 3 })
	fetcher := newTrackingFetcher()
	fetcher.errs["https://example.test/rs1.list"] = fmt.Errorf("upstream down")
	fetcher.errs["https://example.test/rs3.list"] = fmt.Errorf("upstream down")
	fetcher.bodies["https://example.test/rs2.list"] = "DOMAIN,rs2.test\n"
	env.useFetcher(fetcher)

	preview, err := env.service.PreviewProfile(context.Background(), "router", nil)
	if err != nil {
		t.Fatalf("PreviewProfile: %v", err)
	}
	if preview.OK {
		t.Fatalf("preview succeeded despite failing rulesets")
	}
	var failed []domain.Diagnostic
	for _, diag := range preview.Diagnostics {
		if diag.Code == "RULESET_FETCH" && diag.Severity == domain.SeverityError {
			failed = append(failed, diag)
		}
	}
	if len(failed) != 2 {
		t.Fatalf("ruleset fetch diagnostics = %+v", preview.Diagnostics)
	}
	if !strings.Contains(failed[0].Message, domain.RulesetID("https://example.test/rs1.list")) ||
		!strings.Contains(failed[1].Message, domain.RulesetID("https://example.test/rs3.list")) {
		t.Fatalf("ruleset diagnostic order = %+v", failed)
	}
}

// trackingValidator records concurrent validator runs.
type trackingValidator struct {
	mu        sync.Mutex
	active    int
	maxActive int
	calls     int
	delay     time.Duration
}

// Validate implements Validator.
func (v *trackingValidator) Validate(ctx context.Context, _ Candidate) (ValidationResult, error) {
	v.mu.Lock()
	v.calls++
	v.active++
	if v.active > v.maxActive {
		v.maxActive = v.active
	}
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		v.active--
		v.mu.Unlock()
	}()
	if v.delay > 0 {
		select {
		case <-time.After(v.delay):
		case <-ctx.Done():
			return ValidationResult{}, ctx.Err()
		}
	}
	return ValidationResult{OK: true}, nil
}

func (v *trackingValidator) stats() (calls, maxActive int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.calls, v.maxActive
}

func TestValidationConcurrencyBounded(t *testing.T) {
	const profiles = validationConcurrency + 4

	env := newTestEnv(t)
	env.seedRouting(t, "rt", testRoutingYAML)
	profileIDs := make([]string, 0, profiles)
	for index := 0; index < profiles; index++ {
		id := fmt.Sprintf("profile%02d", index+1)
		env.seedSource(t, testSource(id))
		env.seedProfile(t, id, []string{id}, "rt", domain.OutputModeInline)
		profileIDs = append(profileIDs, id)
	}
	validator := &trackingValidator{delay: 5 * time.Millisecond}
	env.service.Validator = validator

	// Hold every generation at the generator seam until all of them reached it,
	// so the validation stage really sees profiles concurrent generations.
	var gateMu sync.Mutex
	inFlight := 0
	started := make(chan struct{})
	env.generator.before = func() {
		gateMu.Lock()
		inFlight++
		if inFlight == profiles {
			close(started)
		}
		gateMu.Unlock()
		<-started
	}

	var wg sync.WaitGroup
	errs := make([]error, profiles)
	for index, id := range profileIDs {
		index, id := index, id
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[index] = env.service.RefreshProfile(context.Background(), id)
		}()
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		gateMu.Lock()
		reached := inFlight
		gateMu.Unlock()
		t.Fatalf("only %d of %d generations reached the generator", reached, profiles)
	}
	wg.Wait()
	for index, err := range errs {
		if err != nil {
			t.Fatalf("RefreshProfile[%d]: %v", index, err)
		}
	}
	calls, maxActive := validator.stats()
	if calls != profiles {
		t.Fatalf("validator calls = %d, want %d", calls, profiles)
	}
	if maxActive > validationConcurrency {
		t.Fatalf("max concurrent validations = %d, want <= %d", maxActive, validationConcurrency)
	}
}
