package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"subfusion/internal/domain"
)

// These tests pin the lock boundary of the storage writer: writes from this
// process are serialized so a read-then-write transaction never races another
// writer's lock upgrade, while reads keep proceeding concurrently.

// replaceGeneration publishes one generation with a single provider document.
func replaceGeneration(ctx context.Context, db *DB, profileID, sourceID, generation string) error {
	return db.ReplaceCurrentConfig(ctx, domain.CurrentConfig{
		ProfileID:   profileID,
		Generation:  domain.Generation(generation),
		ConfigYAML:  []byte("# generation: " + generation + "\n"),
		Status:      domain.ConfigStatusPublished,
		Diagnostics: domain.Diagnostics{},
	}, []domain.ProviderCurrent{{
		ProfileID:    profileID,
		SourceID:     sourceID,
		Generation:   domain.Generation(generation),
		ProviderYAML: []byte("proxies: []\n"),
	}})
}

// runConcurrently starts one goroutine per index, releases them together and
// returns the per-index errors.
func runConcurrently(n int, fn func(index int) error) []error {
	errs := make([]error, n)
	var workers sync.WaitGroup
	start := make(chan struct{})
	workers.Add(n)
	for index := 0; index < n; index++ {
		index := index
		go func() {
			defer workers.Done()
			<-start
			errs[index] = fn(index)
		}()
	}
	close(start)
	workers.Wait()
	return errs
}

// seedPublishProfile creates a source and a profile selecting it.
func seedPublishProfile(t *testing.T, db *DB, profileID string) string {
	t.Helper()
	sourceID := "src-" + profileID
	if err := db.CreateSource(context.Background(), sampleSource(sourceID)); err != nil {
		t.Fatalf("CreateSource(%q): %v", sourceID, err)
	}
	if err := db.CreateProfile(context.Background(), domain.Profile{
		ID:              profileID,
		Name:            profileID,
		SourceIDs:       []string{sourceID},
		RoutingID:       "rt",
		OutputMode:      domain.OutputModeInline,
		ProviderOptions: domain.DefaultProviderOptions(),
		Enabled:         true,
	}); err != nil {
		t.Fatalf("CreateProfile(%q): %v", profileID, err)
	}
	return sourceID
}

// TestConcurrentReplaceCurrentConfig publishes to distinct profiles at the same
// instant. Before the process write lock, the deferred SELECT-then-UPSERT
// transactions failed their write upgrade with SQLITE_BUSY/SQLITE_BUSY_SNAPSHOT.
func TestConcurrentReplaceCurrentConfig(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedRouting(t, db, "rt")

	const writers = 8
	profileIDs := make([]string, writers)
	sourceIDs := make([]string, writers)
	for index := 0; index < writers; index++ {
		profileIDs[index] = fmt.Sprintf("profile%02d", index)
		sourceIDs[index] = seedPublishProfile(t, db, profileIDs[index])
	}

	errs := runConcurrently(writers, func(index int) error {
		return replaceGeneration(ctx, db, profileIDs[index], sourceIDs[index], fmt.Sprintf("gen%02d", index))
	})
	for index, err := range errs {
		if err != nil {
			t.Fatalf("concurrent ReplaceCurrentConfig[%d]: %v", index, err)
		}
	}
	for index := 0; index < writers; index++ {
		generation := domain.Generation(fmt.Sprintf("gen%02d", index))
		current, err := db.GetCurrentConfig(ctx, profileIDs[index])
		if err != nil {
			t.Fatalf("GetCurrentConfig(%q): %v", profileIDs[index], err)
		}
		if current.Generation != generation {
			t.Fatalf("current generation of %q = %q, want %q", profileIDs[index], current.Generation, generation)
		}
		provider, err := db.GetProviderCurrent(ctx, profileIDs[index], generation, sourceIDs[index])
		if err != nil {
			t.Fatalf("GetProviderCurrent(%q, %q): %v", profileIDs[index], generation, err)
		}
		if string(provider.ProviderYAML) != "proxies: []\n" {
			t.Fatalf("provider of %q = %q", profileIDs[index], provider.ProviderYAML)
		}
	}
}

// TestConcurrentReplaceSameProfileKeepsGenerationConsistent publishes to one
// profile concurrently. The write lock makes the publishes sequential, so the
// last committed generation is the only provider generation left behind: no
// provider row from a superseded generation may survive.
func TestConcurrentReplaceSameProfileKeepsGenerationConsistent(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedRouting(t, db, "rt")

	const writers = 8
	profileID := "router"
	sourceIDs := make([]string, writers)
	for index := 0; index < writers; index++ {
		sourceIDs[index] = fmt.Sprintf("src%02d", index)
		if err := db.CreateSource(ctx, sampleSource(sourceIDs[index])); err != nil {
			t.Fatalf("CreateSource(%q): %v", sourceIDs[index], err)
		}
	}
	if err := db.CreateProfile(ctx, domain.Profile{
		ID:              profileID,
		Name:            profileID,
		SourceIDs:       sourceIDs,
		RoutingID:       "rt",
		OutputMode:      domain.OutputModeInline,
		ProviderOptions: domain.DefaultProviderOptions(),
		Enabled:         true,
	}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	errs := runConcurrently(writers, func(index int) error {
		generation := domain.Generation(fmt.Sprintf("gen%02d", index))
		providers := make([]domain.ProviderCurrent, 0, writers)
		for sourceIndex, sourceID := range sourceIDs {
			providers = append(providers, domain.ProviderCurrent{
				ProfileID:    profileID,
				SourceID:     sourceID,
				Generation:   generation,
				ProviderYAML: []byte(fmt.Sprintf("proxies: [] # writer %d\n", sourceIndex)),
			})
		}
		return db.ReplaceCurrentConfig(ctx, domain.CurrentConfig{
			ProfileID:   profileID,
			Generation:  generation,
			ConfigYAML:  []byte("# writer " + string(generation) + "\n"),
			Status:      domain.ConfigStatusPublished,
			Diagnostics: domain.Diagnostics{},
		}, providers)
	})
	for index, err := range errs {
		if err != nil {
			t.Fatalf("concurrent ReplaceCurrentConfig[%d]: %v", index, err)
		}
	}

	current, err := db.GetCurrentConfig(ctx, profileID)
	if err != nil {
		t.Fatalf("GetCurrentConfig: %v", err)
	}
	var rows, generations int
	if err := db.db.QueryRow(
		`SELECT COUNT(*), COUNT(DISTINCT generation) FROM provider_current WHERE profile_id = ?`, profileID,
	).Scan(&rows, &generations); err != nil {
		t.Fatalf("count provider rows: %v", err)
	}
	if rows != writers || generations != 1 {
		t.Fatalf("provider_current rows = %d (generations %d), want %d rows of one generation", rows, generations, writers)
	}
	for _, sourceID := range sourceIDs {
		provider, err := db.GetProviderCurrent(ctx, profileID, current.Generation, sourceID)
		if err != nil {
			t.Fatalf("GetProviderCurrent(%q): %v", sourceID, err)
		}
		if provider.Generation != current.Generation {
			t.Fatalf("provider %q generation = %q, current = %q", sourceID, provider.Generation, current.Generation)
		}
	}
}

// TestConcurrentRulesetWrites exercises the other read-then-write transactions:
// a concurrent fetch, approve and reject on distinct rulesets must all commit.
func TestConcurrentRulesetWrites(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	const rulesets = 8
	approved := func(index int) []byte { return []byte(fmt.Sprintf("DOMAIN,a%d.test\n", index)) }
	pending := func(index int) []byte { return []byte(fmt.Sprintf("DOMAIN,b%d.test\n", index)) }
	rulesetID := func(index int) string { return fmt.Sprintf("ruleset%02d", index) }
	rawURL := func(index int) string { return fmt.Sprintf("https://example.test/%s.list", rulesetID(index)) }

	// The first fetch of every ruleset is auto-approved; a differing second
	// fetch becomes pending, which is what approve/reject operate on.
	for index := 0; index < rulesets; index++ {
		if err := db.SaveRulesetFetch(ctx, rulesetID(index), rawURL(index), approved(index), ""); err != nil {
			t.Fatalf("first SaveRulesetFetch(%q): %v", rulesetID(index), err)
		}
	}
	for index, err := range runConcurrently(rulesets, func(index int) error {
		return db.SaveRulesetFetch(ctx, rulesetID(index), rawURL(index), pending(index), "")
	}) {
		if err != nil {
			t.Fatalf("concurrent SaveRulesetFetch[%d]: %v", index, err)
		}
	}
	for index := 0; index < rulesets; index++ {
		snapshot, err := db.GetRulesetSnapshot(ctx, rulesetID(index))
		if err != nil {
			t.Fatalf("GetRulesetSnapshot(%q): %v", rulesetID(index), err)
		}
		if snapshot.Pending == nil {
			t.Fatalf("ruleset %q has no pending content after concurrent fetch", rulesetID(index))
		}
	}

	for index, err := range runConcurrently(rulesets, func(index int) error {
		if index%2 == 0 {
			return db.ApproveRuleset(ctx, rulesetID(index))
		}
		return db.RejectRuleset(ctx, rulesetID(index))
	}) {
		if err != nil {
			t.Fatalf("concurrent approve/reject[%d]: %v", index, err)
		}
	}
	for index := 0; index < rulesets; index++ {
		snapshot, err := db.GetRulesetSnapshot(ctx, rulesetID(index))
		if err != nil {
			t.Fatalf("GetRulesetSnapshot(%q): %v", rulesetID(index), err)
		}
		if snapshot.Pending != nil {
			t.Fatalf("ruleset %q still has pending content after approve/reject", rulesetID(index))
		}
		want := approved(index)
		if index%2 == 0 {
			want = pending(index)
		}
		if string(snapshot.Approved.Content) != string(want) {
			t.Fatalf("approved content of %q = %q, want %q", rulesetID(index), snapshot.Approved.Content, want)
		}
	}
}

// TestConcurrentWritesAcrossStorePaths covers the remaining write paths: they
// share the same process write lock and must all commit when started together.
func TestConcurrentWritesAcrossStorePaths(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedRouting(t, db, "rt")
	sourceID := seedPublishProfile(t, db, "router")
	// The stale marker and the fetch-cache touch need a pre-existing row; the
	// concurrent writers below then only replace it.
	staleProfileID := "router-stale"
	staleSourceID := seedPublishProfile(t, db, staleProfileID)
	if err := replaceGeneration(ctx, db, staleProfileID, staleSourceID, "gen-stale"); err != nil {
		t.Fatalf("seed current config: %v", err)
	}
	if err := db.PutFetchCache(ctx, domain.FetchCache{
		Kind: domain.FetchKindSource, CacheKey: sourceID,
		Content: []byte("proxies: []\n"), FetchedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}); err != nil {
		t.Fatalf("seed fetch cache: %v", err)
	}
	settings, err := db.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	settings.FetchConcurrency = 6
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	writes := []func() error{
		func() error { return replaceGeneration(ctx, db, "router", sourceID, "gen-mixed") },
		func() error { return db.PutSettings(ctx, settings) },
		func() error {
			return db.PutFetchCache(ctx, domain.FetchCache{
				Kind: domain.FetchKindSource, CacheKey: sourceID,
				Content: []byte("proxies: []\n"), FetchedAt: now,
			})
		},
		func() error {
			return db.TouchFetchCache(ctx, domain.FetchKindSource, sourceID, now.Add(time.Minute))
		},
		func() error { return db.SetCurrentConfigStale(ctx, staleProfileID, true) },
		func() error {
			return db.CreateSession(ctx, domain.Session{
				ID: "session-mixed", TokenHash: "hash-mixed", CSRFToken: "csrf-mixed",
				CreatedAt: now, ExpiresAt: now.Add(time.Hour),
			})
		},
		func() error {
			return db.SaveRulesetFetch(ctx, "ruleset-mixed", "https://example.test/mixed.list",
				[]byte("DOMAIN,mixed.test\n"), "")
		},
		func() error {
			return db.CreateProfile(ctx, domain.Profile{
				ID: "profile-mixed", Name: "profile-mixed", SourceIDs: []string{sourceID},
				RoutingID: "rt", OutputMode: domain.OutputModeInline,
				ProviderOptions: domain.DefaultProviderOptions(), Enabled: true,
			})
		},
	}
	errs := runConcurrently(len(writes), func(index int) error { return writes[index]() })
	for index, err := range errs {
		if err != nil {
			t.Fatalf("concurrent write[%d]: %v", index, err)
		}
	}

	current, err := db.GetCurrentConfig(ctx, "router")
	if err != nil {
		t.Fatalf("GetCurrentConfig: %v", err)
	}
	if current.Generation != domain.Generation("gen-mixed") || current.Stale {
		t.Fatalf("current config = generation %q stale %v", current.Generation, current.Stale)
	}
	staleCurrent, err := db.GetCurrentConfig(ctx, staleProfileID)
	if err != nil {
		t.Fatalf("GetCurrentConfig(%q): %v", staleProfileID, err)
	}
	if !staleCurrent.Stale || staleCurrent.Generation != domain.Generation("gen-stale") {
		t.Fatalf("stale current config = generation %q stale %v", staleCurrent.Generation, staleCurrent.Stale)
	}
	reloaded, err := db.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings after write: %v", err)
	}
	if reloaded.FetchConcurrency != 6 {
		t.Fatalf("FetchConcurrency = %d, want 6", reloaded.FetchConcurrency)
	}
	if _, err := db.GetSessionByTokenHash(ctx, "hash-mixed"); err != nil {
		t.Fatalf("GetSessionByTokenHash: %v", err)
	}
	if _, err := db.GetProfile(ctx, "profile-mixed"); err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	if _, err := db.GetFetchCache(ctx, domain.FetchKindSource, sourceID); err != nil {
		t.Fatalf("GetFetchCache: %v", err)
	}
}

// TestWriteLockBoundary pins the lock boundary: reads never take the process
// write lock, and writes do. A read must finish while the lock is held; a write
// must stay blocked until it is released.
func TestWriteLockBoundary(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedRouting(t, db, "rt")
	sourceID := seedPublishProfile(t, db, "router")
	if err := replaceGeneration(ctx, db, "router", sourceID, "gen-1"); err != nil {
		t.Fatalf("seed current config: %v", err)
	}

	unlock := db.lockWriter()
	readDone := make(chan error, 1)
	go func() {
		_, err := db.GetCurrentConfig(ctx, "router")
		readDone <- err
	}()
	var readErr error
	readBlocked := false
	select {
	case readErr = <-readDone:
	case <-time.After(2 * time.Second):
		readBlocked = true
	}

	writeDone := make(chan error, 1)
	go func() {
		writeDone <- db.SetCurrentConfigStale(ctx, "router", true)
	}()
	writeProceeded := false
	select {
	case <-writeDone:
		writeProceeded = true
	case <-time.After(50 * time.Millisecond):
	}
	unlock()

	if readBlocked {
		t.Fatal("read blocked while the write lock was held")
	}
	if readErr != nil {
		t.Fatalf("GetCurrentConfig while write lock held: %v", readErr)
	}
	if writeProceeded {
		t.Fatal("write proceeded while the write lock was held")
	}
	if err := <-writeDone; err != nil {
		t.Fatalf("SetCurrentConfigStale after unlock: %v", err)
	}
	current, err := db.GetCurrentConfig(ctx, "router")
	if err != nil {
		t.Fatalf("GetCurrentConfig after write: %v", err)
	}
	if !current.Stale {
		t.Fatal("write that waited for the lock did not take effect")
	}
}

// TestWriteLockReleasedOnError proves the lock is released on a failed write, so
// one rejected transaction cannot stall every later writer.
func TestWriteLockReleasedOnError(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedRouting(t, db, "rt")
	sourceID := seedPublishProfile(t, db, "router")

	// Publishing to a missing profile fails after taking the write lock.
	if err := replaceGeneration(ctx, db, "missing", sourceID, "gen-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ReplaceCurrentConfig(missing) = %v, want ErrNotFound", err)
	}
	done := make(chan error, 1)
	go func() { done <- replaceGeneration(ctx, db, "router", sourceID, "gen-2") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ReplaceCurrentConfig after failed write: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write lock was not released by the failed transaction")
	}
}
