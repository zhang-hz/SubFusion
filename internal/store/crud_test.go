package store

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"subfusion/internal/domain"
)

func seedRouting(t *testing.T, db *DB, id string) domain.RoutingRecord {
	t.Helper()
	routing := domain.RoutingRecord{
		ID:        id,
		Name:      "ACL4SSR " + id,
		ModelYAML: "version: 1\ngroups: []\nrules: []\n",
	}
	if err := db.CreateRouting(context.Background(), routing); err != nil {
		t.Fatalf("seed routing %q: %v", id, err)
	}
	return routing
}

func seedProfile(t *testing.T, db *DB) domain.Profile {
	t.Helper()
	seedRouting(t, db, "acl4ssr")
	profile := domain.Profile{
		ID:              "router",
		Name:            "路由器",
		SourceIDs:       []string{"vpn1", "vpn2"},
		RoutingID:       "acl4ssr",
		OutputMode:      domain.OutputModeInline,
		ProviderOptions: domain.DefaultProviderOptions(),
		Enabled:         true,
	}
	if err := db.CreateProfile(context.Background(), profile); err != nil {
		t.Fatalf("seed profile: %v", err)
	}
	return profile
}

func sampleSource(id string) domain.Source {
	return domain.Source{
		ID:                  id,
		Name:                "VPN " + id,
		URL:                 "https://example.com/" + id,
		Format:              domain.SourceFormatAuto,
		Headers:             map[string]string{"User-Agent": "clash-verge/v2.6.0"},
		Prefix:              "[" + id + "] ",
		PseudoFilter:        []string{"剩余流量"},
		HostsPolicy:         domain.HostsPolicyMerge,
		Enabled:             true,
		TimeoutMS:           6000,
		DisablePseudoFilter: false,
	}
}

func TestSourceCRUD(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	src := sampleSource("vpn1")
	if err := db.CreateSource(ctx, src); err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	got, err := db.GetSource(ctx, "vpn1")
	if err != nil {
		t.Fatalf("GetSource: %v", err)
	}
	if got.Name != src.Name || got.URL != src.URL || got.Prefix != src.Prefix ||
		got.Headers["User-Agent"] != "clash-verge/v2.6.0" || len(got.PseudoFilter) != 1 ||
		got.Format != domain.SourceFormatAuto || got.HostsPolicy != domain.HostsPolicyMerge ||
		!got.Enabled || got.TimeoutMS != 6000 {
		t.Fatalf("source round trip mismatch: %+v", got)
	}
	if got.LastStatus != domain.FetchStatusNever {
		t.Fatalf("LastStatus = %q, want never", got.LastStatus)
	}
	if got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Fatalf("timestamps not set: %+v", got)
	}
	if _, offset := got.CreatedAt.Zone(); offset != 0 {
		t.Fatalf("CreatedAt is not UTC: %v", got.CreatedAt)
	}

	// Duplicate IDs surface as an error, not a silent overwrite.
	if err := db.CreateSource(ctx, src); err == nil {
		t.Fatalf("duplicate source creation succeeded")
	}

	if err := db.CreateSource(ctx, sampleSource("vpn2")); err != nil {
		t.Fatalf("CreateSource vpn2: %v", err)
	}
	all, err := db.ListSourceMetadata(ctx)
	if err != nil {
		t.Fatalf("ListSourceMetadata: %v", err)
	}
	if len(all) != 2 || all[0].Source.ID != "vpn1" || all[1].Source.ID != "vpn2" {
		t.Fatalf("ListSourceMetadata ordering = %+v", all)
	}
	// The list read never loads inline bodies; content_bytes reports the size.
	contentOnly := sampleSource("vpn3")
	contentOnly.URL = ""
	contentOnly.Content = "# 固定内容\nproxies: []\n"
	if err := db.CreateSource(ctx, contentOnly); err != nil {
		t.Fatalf("CreateSource vpn3: %v", err)
	}
	all, err = db.ListSourceMetadata(ctx)
	if err != nil {
		t.Fatalf("ListSourceMetadata after content source: %v", err)
	}
	var metadata SourceMetadata
	for _, candidate := range all {
		if candidate.Source.ID == "vpn3" {
			metadata = candidate
		}
	}
	if metadata.Source.Content != "" || metadata.ContentBytes != len(contentOnly.Content) {
		t.Fatalf("content metadata = %+v, want empty body and %d bytes", metadata, len(contentOnly.Content))
	}

	got.Name = "VPN1 updated"
	got.Enabled = false
	got.LastStatus = domain.FetchStatusError
	got.LastError = "upstream timeout"
	fetched := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	got.LastFetchedAt = &fetched
	if err := db.UpdateSource(ctx, got); err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	updated, err := db.GetSource(ctx, "vpn1")
	if err != nil {
		t.Fatalf("GetSource after update: %v", err)
	}
	if updated.Name != "VPN1 updated" || updated.Enabled || updated.LastStatus != domain.FetchStatusError ||
		updated.LastError != "upstream timeout" || updated.LastFetchedAt == nil ||
		!updated.LastFetchedAt.Equal(fetched) {
		t.Fatalf("updated source mismatch: %+v", updated)
	}

	// Validation failures.
	for name, bad := range map[string]domain.Source{
		"bad id":       func() domain.Source { s := sampleSource("VPN1"); s.ID = "VPN1"; return s }(),
		"empty name":   func() domain.Source { s := sampleSource("vpn3"); s.Name = ""; return s }(),
		"no location":  func() domain.Source { s := sampleSource("vpn3"); s.URL = ""; return s }(),
		"bad format":   func() domain.Source { s := sampleSource("vpn3"); s.Format = "xml"; return s }(),
		"bad hosts":    func() domain.Source { s := sampleSource("vpn3"); s.HostsPolicy = "drop"; return s }(),
		"negative int": func() domain.Source { s := sampleSource("vpn3"); s.TimeoutMS = -1; return s }(),
	} {
		t.Run(name, func(t *testing.T) {
			if err := db.CreateSource(ctx, bad); !errors.Is(err, ErrInvalid) {
				t.Fatalf("CreateSource(%s) = %v, want ErrInvalid", name, err)
			}
		})
	}
	if err := db.UpdateSource(ctx, sampleSource("missing")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateSource(missing) = %v, want ErrNotFound", err)
	}
	if _, err := db.GetSource(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetSource(missing) = %v, want ErrNotFound", err)
	}
}

func TestDeleteSourceRefusesProfilesAndCleansUp(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	for _, id := range []string{"vpn1", "vpn2"} {
		if err := db.CreateSource(ctx, sampleSource(id)); err != nil {
			t.Fatalf("CreateSource %q: %v", id, err)
		}
	}
	profile := seedProfile(t, db) // selects vpn1 and vpn2
	if err := db.DeleteSource(ctx, "vpn1"); !errors.Is(err, ErrReferenced) {
		t.Fatalf("DeleteSource(referenced) = %v, want ErrReferenced", err)
	}
	using, err := db.ProfilesUsingSource(ctx, "vpn1")
	if err != nil || len(using) != 1 || using[0] != "router" {
		t.Fatalf("ProfilesUsingSource = %v, %v", using, err)
	}

	// Drop vpn2 from the profile so its cleanup paths can be exercised.
	profile, err = db.GetProfile(ctx, profile.ID)
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	profile.SourceIDs = []string{"vpn1"}
	if err := db.UpdateProfile(ctx, profile); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	fetched := time.Now().UTC().Truncate(time.Second)
	if err := db.PutFetchCache(ctx, domain.FetchCache{
		Kind: domain.FetchKindSource, CacheKey: "vpn2",
		Content: []byte("proxies: []"), FetchedAt: fetched,
	}); err != nil {
		t.Fatalf("PutFetchCache: %v", err)
	}
	if _, err := db.db.ExecContext(ctx,
		`INSERT INTO provider_current(profile_id, source_id, generation, provider_yaml, content_hash) VALUES(?, ?, ?, ?, ?)`,
		"router", "vpn2", "g1", "proxies: []", domain.HashContent([]byte("proxies: []")),
	); err != nil {
		t.Fatalf("insert provider row: %v", err)
	}
	if err := db.DeleteSource(ctx, "vpn2"); err != nil {
		t.Fatalf("DeleteSource(vpn2): %v", err)
	}
	if _, err := db.GetFetchCache(ctx, domain.FetchKindSource, "vpn2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("fetch cache survived source delete: %v", err)
	}
	var providers int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM provider_current WHERE source_id = 'vpn2'`).Scan(&providers); err != nil {
		t.Fatalf("count providers: %v", err)
	}
	if providers != 0 {
		t.Fatalf("provider rows survived source delete: %d", providers)
	}
	if err := db.DeleteSource(ctx, "vpn2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second DeleteSource = %v, want ErrNotFound", err)
	}
}

func TestRoutingCRUD(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	routing := seedRouting(t, db, "acl4ssr")
	got, err := db.GetRouting(ctx, "acl4ssr")
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	if got.Name != routing.Name || got.ModelYAML != routing.ModelYAML || got.CreatedAt.IsZero() {
		t.Fatalf("routing round trip mismatch: %+v", got)
	}
	if err := db.CreateRouting(ctx, routing); err == nil {
		t.Fatalf("duplicate routing creation succeeded")
	}
	seedRouting(t, db, "custom")
	list, err := db.ListRoutings(ctx)
	if err != nil || len(list) != 2 || list[0].ID != "acl4ssr" || list[1].ID != "custom" {
		t.Fatalf("ListRoutings = %+v, %v", list, err)
	}

	got.Name = "renamed"
	got.ModelYAML = "version: 1\ngroups: []\nrules:\n  - MATCH,DIRECT\n"
	got.ImportMeta = `{"layers":[]}`
	if err := db.UpdateRouting(ctx, got); err != nil {
		t.Fatalf("UpdateRouting: %v", err)
	}
	updated, err := db.GetRouting(ctx, "acl4ssr")
	if err != nil {
		t.Fatalf("GetRouting after update: %v", err)
	}
	if updated.Name != "renamed" || updated.ModelYAML != got.ModelYAML || updated.ImportMeta != got.ImportMeta {
		t.Fatalf("updated routing mismatch: %+v", updated)
	}
	if err := db.UpdateRouting(ctx, domain.RoutingRecord{ID: "missing", Name: "x", ModelYAML: "version: 1"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateRouting(missing) = %v, want ErrNotFound", err)
	}
	for name, bad := range map[string]domain.RoutingRecord{
		"bad id":      {ID: "ACL", Name: "x", ModelYAML: "version: 1"},
		"empty name":  {ID: "x", Name: "", ModelYAML: "version: 1"},
		"empty model": {ID: "x", Name: "x", ModelYAML: ""},
		"bad import":  {ID: "x", Name: "x", ModelYAML: "version: 1", ImportMeta: "not json"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := db.CreateRouting(ctx, bad); !errors.Is(err, ErrInvalid) {
				t.Fatalf("CreateRouting(%s) = %v, want ErrInvalid", name, err)
			}
		})
	}
}

func TestDeleteRoutingWithReferencesAndImports(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedProfile(t, db) // references acl4ssr

	if err := db.DeleteRouting(ctx, "acl4ssr"); !errors.Is(err, ErrReferenced) {
		t.Fatalf("DeleteRouting(referenced) = %v, want ErrReferenced", err)
	}
	using, err := db.ProfilesUsingRouting(ctx, "acl4ssr")
	if err != nil || len(using) != 1 || using[0] != "router" {
		t.Fatalf("ProfilesUsingRouting = %v, %v", using, err)
	}

	seedRouting(t, db, "spare")
	if _, err := db.db.ExecContext(ctx,
		`INSERT INTO routing_imports(routing_id, position, name, kind, location, content_hash, report)
		 VALUES('spare', 0, 'main.ini', 'file', 'main.ini', 'hash', '{}')`); err != nil {
		t.Fatalf("insert routing import: %v", err)
	}
	if err := db.DeleteRouting(ctx, "spare"); err != nil {
		t.Fatalf("DeleteRouting(spare): %v", err)
	}
	var imports int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM routing_imports WHERE routing_id = 'spare'`).Scan(&imports); err != nil {
		t.Fatalf("count imports: %v", err)
	}
	if imports != 0 {
		t.Fatalf("routing_imports rows survived delete: %d", imports)
	}
	if err := db.DeleteRouting(ctx, "spare"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second DeleteRouting = %v, want ErrNotFound", err)
	}
}

func TestProfileCRUD(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	profile := domain.Profile{
		ID:         "router",
		Name:       "路由器",
		SourceIDs:  []string{"vpn1", "vpn2"},
		RoutingID:  "acl4ssr",
		BaseYAML:   "mixed-port: 7890\n",
		OutputMode: domain.OutputModeProviders, // interval 0 normalizes to default
		Enabled:    true,
	}
	if err := db.CreateProfile(ctx, profile); !errors.Is(err, ErrNotFound) {
		t.Fatalf("CreateProfile without routing = %v, want ErrNotFound", err)
	}
	seedRouting(t, db, "acl4ssr")
	if err := db.CreateProfile(ctx, profile); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	got, err := db.GetProfile(ctx, "router")
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	if got.Name != profile.Name || got.RoutingID != "acl4ssr" || got.OutputMode != domain.OutputModeProviders ||
		len(got.SourceIDs) != 2 || got.BaseYAML != profile.BaseYAML || !got.Enabled {
		t.Fatalf("profile round trip mismatch: %+v", got)
	}
	if got.ProviderOptions.Interval != 3600 || got.ProviderOptions.HealthCheck {
		t.Fatalf("provider defaults not applied: %+v", got.ProviderOptions)
	}
	if err := db.CreateProfile(ctx, profile); err == nil {
		t.Fatalf("duplicate profile creation succeeded")
	}

	got.Name = "renamed"
	got.SourceIDs = []string{"vpn2"}
	got.OutputMode = domain.OutputModeInline
	got.ProviderOptions = domain.DefaultProviderOptions()
	got.Enabled = false
	if err := db.UpdateProfile(ctx, got); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	updated, err := db.GetProfile(ctx, "router")
	if err != nil {
		t.Fatalf("GetProfile after update: %v", err)
	}
	if updated.Name != "renamed" || len(updated.SourceIDs) != 1 || updated.SourceIDs[0] != "vpn2" ||
		updated.OutputMode != domain.OutputModeInline || updated.Enabled {
		t.Fatalf("updated profile mismatch: %+v", updated)
	}
	if err := db.UpdateProfile(ctx, domain.Profile{ID: "missing", Name: "x", SourceIDs: []string{"vpn1"}, RoutingID: "acl4ssr", OutputMode: domain.OutputModeInline}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateProfile(missing) = %v, want ErrNotFound", err)
	}

	list, err := db.ListProfiles(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListProfiles = %+v, %v", list, err)
	}

	// Deleting a profile cascades current config and provider rows.
	provider := domain.ProviderCurrent{
		ProfileID:    "router",
		SourceID:     "vpn2",
		Generation:   "gen-1",
		ProviderYAML: []byte("proxies: []\n"),
	}
	if err := db.ReplaceCurrentConfig(ctx, domain.CurrentConfig{
		ProfileID:  "router",
		Generation: "gen-1",
		ConfigYAML: []byte("mixed-port: 7890\n"),
		Status:     domain.ConfigStatusPublished,
	}, []domain.ProviderCurrent{provider}); err != nil {
		t.Fatalf("ReplaceCurrentConfig: %v", err)
	}
	if err := db.DeleteProfile(ctx, "router"); err != nil {
		t.Fatalf("DeleteProfile: %v", err)
	}
	if _, err := db.GetCurrentConfig(ctx, "router"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("current config survived profile delete: %v", err)
	}
	var providers int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM provider_current WHERE profile_id = 'router'`).Scan(&providers); err != nil {
		t.Fatalf("count providers: %v", err)
	}
	if providers != 0 {
		t.Fatalf("provider rows survived profile delete: %d", providers)
	}
	if err := db.DeleteProfile(ctx, "router"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second DeleteProfile = %v, want ErrNotFound", err)
	}
}

// TestProfileBaseYAMLStoredVerbatim verifies the raw base override survives
// create/update byte-for-byte, including comments, unknown sections and managed
// DNS entries stored by an older version (validation belongs to the app layer).
func TestProfileBaseYAMLStoredVerbatim(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedRouting(t, db, "acl4ssr")

	base := `# user comment
mixed-port: 7890
alpha-section:
  keep: true
dns:
  cache-max-size: 2048
  nameserver:
    - https://doh.example.test/dns-query
  proxy-server-nameserver:
    - 1.1.1.1
`
	profile := domain.Profile{
		ID:         "router",
		Name:       "路由器",
		SourceIDs:  []string{"vpn1"},
		RoutingID:  "acl4ssr",
		BaseYAML:   base,
		OutputMode: domain.OutputModeInline,
		Enabled:    true,
	}
	if err := db.CreateProfile(ctx, profile); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	got, err := db.GetProfile(ctx, "router")
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	if got.BaseYAML != base {
		t.Fatalf("CreateProfile base mismatch:\ngot:\n%q\nwant:\n%q", got.BaseYAML, base)
	}

	next := base + "geox-url:\n  geoip: https://geo.example.test/geoip.dat\n"
	got.BaseYAML = next
	if err := db.UpdateProfile(ctx, got); err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	updated, err := db.GetProfile(ctx, "router")
	if err != nil {
		t.Fatalf("GetProfile after update: %v", err)
	}
	if updated.BaseYAML != next {
		t.Fatalf("UpdateProfile base mismatch:\ngot:\n%q\nwant:\n%q", updated.BaseYAML, next)
	}
}

func TestReplaceCurrentConfigAtomicity(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	profile := seedProfile(t, db)

	diagnostics := domain.Diagnostics{
		{Severity: domain.SeverityWarning, Code: "SRC_FETCH", Scope: domain.ScopeSource,
			Message: "using cache", Hint: "check upstream"},
	}
	gen1 := domain.CurrentConfig{
		ProfileID:   profile.ID,
		Generation:  "gen-1",
		ConfigYAML:  []byte("mixed-port: 7890\nproxies: []\n"),
		Status:      domain.ConfigStatusPublished,
		Diagnostics: diagnostics,
	}
	providers := []domain.ProviderCurrent{
		{ProfileID: profile.ID, SourceID: "vpn1", Generation: "gen-1", ProviderYAML: []byte("proxies: []\n")},
		{ProfileID: profile.ID, SourceID: "vpn2", Generation: "gen-1", ProviderYAML: []byte("proxies:\n  - name: n2\n")},
	}
	if err := db.ReplaceCurrentConfig(ctx, gen1, providers); err != nil {
		t.Fatalf("ReplaceCurrentConfig gen-1: %v", err)
	}
	current, err := db.GetCurrentConfig(ctx, profile.ID)
	if err != nil {
		t.Fatalf("GetCurrentConfig: %v", err)
	}
	if current.Generation != "gen-1" || !bytes.Equal(current.ConfigYAML, gen1.ConfigYAML) ||
		current.Status != domain.ConfigStatusPublished || current.Stale {
		t.Fatalf("current config mismatch: %+v", current)
	}
	if len(current.Diagnostics) != 1 || current.Diagnostics[0].Code != "SRC_FETCH" ||
		current.Diagnostics[0].Message != "using cache" {
		t.Fatalf("diagnostics round trip mismatch: %+v", current.Diagnostics)
	}
	provider, err := db.GetProviderCurrent(ctx, profile.ID, "gen-1", "vpn2")
	if err != nil {
		t.Fatalf("GetProviderCurrent: %v", err)
	}
	if want := domain.HashContent(providers[1].ProviderYAML); provider.ContentHash != want {
		t.Fatalf("provider content hash = %q, want %q", provider.ContentHash, want)
	}

	// Replace generation: the old provider rows disappear atomically.
	if err := db.ReplaceCurrentConfig(ctx, domain.CurrentConfig{
		ProfileID:  profile.ID,
		Generation: "gen-2",
		ConfigYAML: []byte("mixed-port: 7890\nstale: true\n"),
		Status:     domain.ConfigStatusPublished,
		Stale:      true,
	}, []domain.ProviderCurrent{
		{ProfileID: profile.ID, SourceID: "vpn1", Generation: "gen-2", ProviderYAML: []byte("proxies: []\n")},
	}); err != nil {
		t.Fatalf("ReplaceCurrentConfig gen-2: %v", err)
	}
	current, err = db.GetCurrentConfig(ctx, profile.ID)
	if err != nil || current.Generation != "gen-2" || !current.Stale {
		t.Fatalf("current config after replace = %+v, %v", current, err)
	}
	if _, err := db.GetProviderCurrent(ctx, profile.ID, "gen-1", "vpn2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old provider generation still readable: %v", err)
	}
	if _, err := db.GetProviderCurrent(ctx, profile.ID, "gen-2", "vpn1"); err != nil {
		t.Fatalf("new provider row missing: %v", err)
	}

	// A failed replacement keeps the served configuration untouched.
	badProvider := []domain.ProviderCurrent{{
		ProfileID: profile.ID, SourceID: "vpn1", Generation: "gen-3",
		ProviderYAML: []byte("proxies: []\n"), ContentHash: "mismatched",
	}}
	err = db.ReplaceCurrentConfig(ctx, domain.CurrentConfig{
		ProfileID:  profile.ID,
		Generation: "gen-3",
		ConfigYAML: []byte("mixed-port: 7890\n"),
		Status:     domain.ConfigStatusPublished,
	}, badProvider)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("ReplaceCurrentConfig(bad hash) = %v, want ErrInvalid", err)
	}
	if current, err := db.GetCurrentConfig(ctx, profile.ID); err != nil || current.Generation != "gen-2" {
		t.Fatalf("current config changed by failed replace: %+v, %v", current, err)
	}
}

func TestReplaceCurrentConfigValidation(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedProfile(t, db)

	valid := domain.CurrentConfig{
		ProfileID:  "router",
		Generation: "gen-1",
		ConfigYAML: []byte("mixed-port: 7890\n"),
		Status:     domain.ConfigStatusPublished,
	}
	cases := []struct {
		name     string
		current  domain.CurrentConfig
		provider []domain.ProviderCurrent
		want     error
	}{
		{
			name:    "missing profile",
			current: domain.CurrentConfig{ProfileID: "ghost", Generation: "g", ConfigYAML: []byte("x"), Status: domain.ConfigStatusPublished},
			want:    ErrNotFound,
		},
		{
			name:    "missing generation",
			current: domain.CurrentConfig{ProfileID: "router", ConfigYAML: []byte("x"), Status: domain.ConfigStatusPublished},
			want:    ErrInvalid,
		},
		{
			name:    "unpublishable status",
			current: domain.CurrentConfig{ProfileID: "router", Generation: "g", ConfigYAML: []byte("x"), Status: "draft"},
			want:    ErrInvalid,
		},
		{
			name:    "generation mismatch",
			current: domain.CurrentConfig{ProfileID: "router", Generation: "g1", ConfigYAML: []byte("x"), Status: domain.ConfigStatusPublished},
			provider: []domain.ProviderCurrent{
				{ProfileID: "router", SourceID: "vpn1", Generation: "g2", ProviderYAML: []byte("x")},
			},
			want: ErrInvalid,
		},
		{
			name:    "duplicate provider source",
			current: domain.CurrentConfig{ProfileID: "router", Generation: "g1", ConfigYAML: []byte("x"), Status: domain.ConfigStatusPublished},
			provider: []domain.ProviderCurrent{
				{ProfileID: "router", SourceID: "vpn1", Generation: "g1", ProviderYAML: []byte("x")},
				{ProfileID: "router", SourceID: "vpn1", Generation: "g1", ProviderYAML: []byte("y")},
			},
			want: ErrInvalid,
		},
		{
			name:    "oversized config",
			current: domain.CurrentConfig{ProfileID: "router", Generation: "g1", ConfigYAML: make([]byte, MaxConfigBytes+1), Status: domain.ConfigStatusPublished},
			want:    ErrContentTooLarge,
		},
		{
			name:    "oversized provider",
			current: domain.CurrentConfig{ProfileID: "router", Generation: "g1", ConfigYAML: []byte("x"), Status: domain.ConfigStatusPublished},
			provider: []domain.ProviderCurrent{
				{ProfileID: "router", SourceID: "vpn1", Generation: "g1", ProviderYAML: make([]byte, MaxProviderBytes+1)},
			},
			want: ErrContentTooLarge,
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if err := db.ReplaceCurrentConfig(ctx, tt.current, tt.provider); !errors.Is(err, tt.want) {
				t.Fatalf("ReplaceCurrentConfig = %v, want %v", err, tt.want)
			}
		})
	}
	if err := db.ReplaceCurrentConfig(ctx, valid, nil); err != nil {
		t.Fatalf("valid replace failed: %v", err)
	}
}

func TestRulesetSnapshots(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	const rawURL = "https://example.com/direct.list"
	rulesetID := domain.RulesetID(rawURL)
	first := []byte("DOMAIN-SUFFIX,example.com\n")
	second := []byte("DOMAIN-SUFFIX,example.com\nDOMAIN,example.org\n")

	if _, err := db.GetRulesetSnapshot(ctx, rulesetID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetRulesetSnapshot(absent) = %v, want ErrNotFound", err)
	}
	// First successful fetch becomes approved without pending.
	if err := db.SaveRulesetFetch(ctx, rulesetID, rawURL, first, ""); err != nil {
		t.Fatalf("SaveRulesetFetch(first): %v", err)
	}
	snapshot, err := db.GetRulesetSnapshot(ctx, rulesetID)
	if err != nil {
		t.Fatalf("GetRulesetSnapshot: %v", err)
	}
	if snapshot.Approved == nil || snapshot.Pending != nil || snapshot.URL != rawURL {
		t.Fatalf("unexpected first snapshot: %+v", snapshot)
	}
	if snapshot.Approved.ContentHash != domain.HashContent(first) {
		t.Fatalf("approved hash = %q", snapshot.Approved.ContentHash)
	}
	// Refetching the same content keeps no pending row.
	if err := db.SaveRulesetFetch(ctx, rulesetID, rawURL, first, domain.HashContent(first)); err != nil {
		t.Fatalf("SaveRulesetFetch(same): %v", err)
	}
	if snapshot, _ := db.GetRulesetSnapshot(ctx, rulesetID); snapshot.Pending != nil {
		t.Fatalf("pending created for unchanged content: %+v", snapshot.Pending)
	}
	// Changed content becomes pending; approved stays.
	if err := db.SaveRulesetFetch(ctx, rulesetID, rawURL, second, ""); err != nil {
		t.Fatalf("SaveRulesetFetch(changed): %v", err)
	}
	snapshot, err = db.GetRulesetSnapshot(ctx, rulesetID)
	if err != nil {
		t.Fatalf("GetRulesetSnapshot: %v", err)
	}
	if snapshot.Pending == nil || string(snapshot.Pending.Content) != string(second) ||
		snapshot.Approved.ContentHash != domain.HashContent(first) {
		t.Fatalf("unexpected pending snapshot: %+v", snapshot)
	}

	pending, err := db.ListRulesetPending(ctx)
	if err != nil || len(pending) != 1 || pending[0].RulesetID != rulesetID || pending[0].Approved == nil {
		t.Fatalf("ListRulesetPending = %+v, %v", pending, err)
	}

	// Approval promotes pending and clears it.
	if err := db.ApproveRuleset(ctx, rulesetID); err != nil {
		t.Fatalf("ApproveRuleset: %v", err)
	}
	snapshot, err = db.GetRulesetSnapshot(ctx, rulesetID)
	if err != nil {
		t.Fatalf("GetRulesetSnapshot after approve: %v", err)
	}
	if snapshot.Pending != nil || string(snapshot.Approved.Content) != string(second) {
		t.Fatalf("approve did not promote pending: %+v", snapshot)
	}

	// Rejection discards pending and keeps approved.
	if err := db.SaveRulesetFetch(ctx, rulesetID, rawURL, first, ""); err != nil {
		t.Fatalf("SaveRulesetFetch(pending again): %v", err)
	}
	if err := db.RejectRuleset(ctx, rulesetID); err != nil {
		t.Fatalf("RejectRuleset: %v", err)
	}
	snapshot, err = db.GetRulesetSnapshot(ctx, rulesetID)
	if err != nil {
		t.Fatalf("GetRulesetSnapshot after reject: %v", err)
	}
	if snapshot.Pending != nil || string(snapshot.Approved.Content) != string(second) {
		t.Fatalf("reject changed approved content: %+v", snapshot)
	}

	if err := db.ApproveRuleset(ctx, rulesetID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ApproveRuleset(no pending) = %v, want ErrNotFound", err)
	}
	if err := db.RejectRuleset(ctx, rulesetID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RejectRuleset(no pending) = %v, want ErrNotFound", err)
	}

	other := domain.RulesetID("https://example.com/other.list")
	if err := db.SaveRulesetFetch(ctx, other, "https://example.com/other.list", make([]byte, MaxRulesetBytes+1), ""); !errors.Is(err, ErrContentTooLarge) {
		t.Fatalf("oversized ruleset = %v, want ErrContentTooLarge", err)
	}
	if err := db.SaveRulesetFetch(ctx, other, "https://example.com/other.list", first, "wrong-hash"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hash mismatch = %v, want ErrInvalid", err)
	}
	if err := db.SaveRulesetFetch(ctx, other, "https://example.com/other.list", nil, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty ruleset = %v, want ErrInvalid", err)
	}
}

func TestFetchCache(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	if _, err := db.GetFetchCache(ctx, domain.FetchKindSource, "vpn1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetFetchCache(absent) = %v, want ErrNotFound", err)
	}
	cache := domain.FetchCache{
		Kind:         domain.FetchKindSource,
		CacheKey:     "vpn1",
		Content:      []byte("proxies: []\n"),
		ETag:         `"abc"`,
		LastModified: "Wed, 21 Oct 2015 07:28:00 GMT",
		FetchedAt:    now,
	}
	if err := db.PutFetchCache(ctx, cache); err != nil {
		t.Fatalf("PutFetchCache: %v", err)
	}
	got, err := db.GetFetchCache(ctx, domain.FetchKindSource, "vpn1")
	if err != nil {
		t.Fatalf("GetFetchCache: %v", err)
	}
	if string(got.Content) != string(cache.Content) || got.ETag != cache.ETag ||
		got.LastModified != cache.LastModified || !got.FetchedAt.Equal(now) ||
		got.ContentHash != domain.HashContent(cache.Content) {
		t.Fatalf("fetch cache round trip mismatch: %+v", got)
	}

	// 304 handling only updates fetched_at.
	later := now.Add(time.Hour)
	if err := db.TouchFetchCache(ctx, domain.FetchKindSource, "vpn1", later); err != nil {
		t.Fatalf("TouchFetchCache: %v", err)
	}
	touched, err := db.GetFetchCache(ctx, domain.FetchKindSource, "vpn1")
	if err != nil {
		t.Fatalf("GetFetchCache after touch: %v", err)
	}
	if !touched.FetchedAt.Equal(later) || string(touched.Content) != string(cache.Content) {
		t.Fatalf("touch changed content: %+v", touched)
	}
	if err := db.TouchFetchCache(ctx, domain.FetchKindSource, "missing", later); !errors.Is(err, ErrNotFound) {
		t.Fatalf("TouchFetchCache(absent) = %v, want ErrNotFound", err)
	}
	if err := db.PutFetchCache(ctx, domain.FetchCache{Kind: "other", CacheKey: "x", Content: []byte("y")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("PutFetchCache(bad kind) = %v, want ErrInvalid", err)
	}
	if err := db.PutFetchCache(ctx, domain.FetchCache{
		Kind: domain.FetchKindRuleset, CacheKey: "r", Content: []byte("x"), ContentHash: "wrong",
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("PutFetchCache(hash mismatch) = %v, want ErrInvalid", err)
	}
	if err := db.PutFetchCache(ctx, domain.FetchCache{Kind: domain.FetchKindRuleset, CacheKey: "r"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("PutFetchCache(empty content) = %v, want ErrInvalid", err)
	}
}

func TestReplaceRoutingModel(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedRouting(t, db, "acl4ssr")
	original, err := db.GetRouting(ctx, "acl4ssr")
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}

	const replacementModel = "version: 1\ngroups: []\nrules:\n  - MATCH,DIRECT\n"
	const replacementMeta = `{"tree":{"ref":"main.ini"}}`
	if err := db.ReplaceRoutingModel(ctx, "acl4ssr", replacementModel, replacementMeta); err != nil {
		t.Fatalf("ReplaceRoutingModel: %v", err)
	}
	replaced, err := db.GetRouting(ctx, "acl4ssr")
	if err != nil {
		t.Fatalf("GetRouting after replace: %v", err)
	}
	if replaced.ID != original.ID || replaced.Name != original.Name {
		t.Fatalf("replacement changed identity: %+v", replaced)
	}
	if !replaced.CreatedAt.Equal(original.CreatedAt) {
		t.Fatalf("replacement changed created_at: %+v", replaced)
	}
	if replaced.ModelYAML != replacementModel || replaced.ImportMeta != replacementMeta {
		t.Fatalf("replacement did not store model/import_meta: %+v", replaced)
	}
	if replaced.UpdatedAt.Before(original.UpdatedAt) {
		t.Fatalf("replacement moved updated_at backwards: %+v", replaced)
	}

	if err := db.ReplaceRoutingModel(ctx, "missing", replacementModel, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ReplaceRoutingModel(missing) = %v, want ErrNotFound", err)
	}
	invalid := map[string]struct {
		id, model, meta string
	}{
		"bad id":      {id: "ACL", model: replacementModel},
		"empty model": {id: "acl4ssr", model: " "},
		"bad import":  {id: "acl4ssr", model: replacementModel, meta: "not json"},
	}
	for name, input := range invalid {
		t.Run(name, func(t *testing.T) {
			if err := db.ReplaceRoutingModel(ctx, input.id, input.model, input.meta); !errors.Is(err, ErrInvalid) {
				t.Fatalf("ReplaceRoutingModel(%s) = %v, want ErrInvalid", name, err)
			}
		})
	}
	afterFailures, err := db.GetRouting(ctx, "acl4ssr")
	if err != nil {
		t.Fatalf("GetRouting after failures: %v", err)
	}
	if afterFailures.ModelYAML != replacementModel || afterFailures.ImportMeta != replacementMeta {
		t.Fatalf("failed replacements modified the routing: %+v", afterFailures)
	}
}
