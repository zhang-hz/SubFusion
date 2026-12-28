package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"subfusion/internal/domain"
)

// legacyDNSModel returns one valid DNS model JSON document used by store tests.
func testDNSModel(t *testing.T) string {
	t.Helper()
	model := domain.DNSProfile{
		Version: domain.DNSModelVersion,
		Sources: []domain.DNSSource{{ID: "s1", Name: "AliDNS", Server: "https://dns.alidns.com/dns-query#h3=true"}},
		Groups:  []domain.DNSGroup{{ID: "g1", Name: "Default", Sources: []string{"s1"}}},
		Policy: domain.DNSPolicy{
			NameserverGroup: "g1",
			Rules:           []domain.DNSRule{{Kind: domain.DNSRuleKindDomain, Value: "example.test", Group: "g1"}},
		},
	}
	encoded, err := domain.EncodeDNSProfile(model)
	if err != nil {
		t.Fatalf("EncodeDNSProfile: %v", err)
	}
	return encoded
}

// TestMigrationAddsDNSConfigToLegacyDatabase upgrades a database created by the
// initial migration: legacy profile rows read an empty DNS model and can then
// store one.
func TestMigrationAddsDNSConfigToLegacyDatabase(t *testing.T) {
	database, err := Open(filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	ctx := context.Background()

	migrations, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	if len(migrations) != 2 || migrations[1].version != 2 {
		t.Fatalf("migrations = %+v, want initial schema plus dns_config migration", migrations)
	}
	// Simulate a database created before the DNS model existed: only migration
	// 0001 is recorded and applied.
	if _, err := database.db.ExecContext(ctx, `CREATE TABLE schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	if _, err := database.db.ExecContext(ctx, migrations[0].sql); err != nil {
		t.Fatalf("apply migration 0001: %v", err)
	}
	if _, err := database.db.ExecContext(ctx,
		`INSERT INTO schema_migrations(version, applied_at) VALUES(1, ?)`,
		formatTime(time.Now())); err != nil {
		t.Fatalf("record migration 0001: %v", err)
	}
	if _, err := database.db.ExecContext(ctx,
		`INSERT INTO routings(id, name, model_yaml, import_meta, created_at, updated_at)
		 VALUES('rt', 'rt', 'version: 1', '', ?, ?)`,
		formatTime(time.Now()), formatTime(time.Now())); err != nil {
		t.Fatalf("insert legacy routing: %v", err)
	}
	if _, err := database.db.ExecContext(ctx,
		`INSERT INTO profiles(id, name, source_ids, routing_id, base_yaml, output_mode,
			provider_interval, provider_health_check, enabled, created_at, updated_at)
		 VALUES('router', 'router', '["vpn1"]', 'rt', ?, 'inline', 3600, 0, 1, ?, ?)`,
		"mixed-port: 7890\n", formatTime(time.Now()), formatTime(time.Now())); err != nil {
		t.Fatalf("insert legacy profile: %v", err)
	}

	if err := database.Migrate(ctx); err != nil {
		t.Fatalf("Migrate legacy database: %v", err)
	}
	var columns []string
	rows, err := database.db.QueryContext(ctx, `PRAGMA table_info(profiles)`)
	if err != nil {
		t.Fatalf("table_info(profiles): %v", err)
	}
	for rows.Next() {
		var (
			cid       int
			name      string
			columnTyp string
			notNull   int
			defaultV  sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &columnTyp, &notNull, &defaultV, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		columns = append(columns, name)
	}
	rows.Close()
	found := false
	for _, column := range columns {
		if column == "dns_config" {
			found = true
		}
	}
	if !found {
		t.Fatalf("profiles.dns_config column missing after migration: %v", columns)
	}

	// The legacy row survives with an empty model and can later store one in a
	// single update with its base.
	profile, err := database.GetProfile(ctx, "router")
	if err != nil {
		t.Fatalf("GetProfile(legacy): %v", err)
	}
	if profile.DNSConfig != "" || profile.BaseYAML != "mixed-port: 7890\n" {
		t.Fatalf("legacy profile = %+v", profile)
	}
	profile.DNSConfig = testDNSModel(t)
	profile.BaseYAML = "dns:\n  enable: true\n"
	if err := database.UpdateProfile(ctx, profile); err != nil {
		t.Fatalf("UpdateProfile with DNS model: %v", err)
	}
	updated, err := database.GetProfile(ctx, "router")
	if err != nil {
		t.Fatalf("GetProfile after update: %v", err)
	}
	if updated.DNSConfig != profile.DNSConfig || updated.BaseYAML != profile.BaseYAML {
		t.Fatalf("updated profile mismatch: %+v", updated)
	}
}

// TestProfileDNSConfigRoundTrip verifies create/list/get/update preserve the
// DNS model JSON, rejects malformed models and keeps empty legacy rows empty.
func TestProfileDNSConfigRoundTrip(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedRouting(t, db, "acl4ssr")

	modelJSON := testDNSModel(t)
	profile := domain.Profile{
		ID:         "router",
		Name:       "router",
		SourceIDs:  []string{"vpn1"},
		RoutingID:  "acl4ssr",
		BaseYAML:   "mixed-port: 7890\n",
		DNSConfig:  modelJSON,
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
	if got.DNSConfig != modelJSON {
		t.Fatalf("DNSConfig = %q, want %q", got.DNSConfig, modelJSON)
	}
	if _, err := domain.DecodeDNSProfile(got.DNSConfig); err != nil {
		t.Fatalf("stored DNS model cannot be decoded: %v", err)
	}

	list, err := db.ListProfiles(ctx)
	if err != nil || len(list) != 1 || list[0].DNSConfig != modelJSON {
		t.Fatalf("ListProfiles = %+v, %v", list, err)
	}

	// Invalid JSON and invalid models are rejected by the storage boundary.
	for name, invalid := range map[string]string{
		"malformed JSON": `{"version":`,
		"unknown field":  `{"version":1,"sources":[],"groups":[],"policy":{},"bogus":true}`,
		"missing nameserver group": `{"version":1,"sources":[{"id":"s1","name":"A","server":"1.1.1.1"}],` +
			`"groups":[{"id":"g1","name":"G","sources":["s1"]}],"policy":{"rules":[]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			bad := profile
			bad.ID = "bad"
			bad.DNSConfig = invalid
			err := db.CreateProfile(ctx, bad)
			if err == nil {
				t.Fatalf("CreateProfile accepted invalid DNS model")
			}
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("CreateProfile error = %v, want ErrInvalid", err)
			}
		})
	}

	// A profile can return to legacy mode by clearing the model.
	got.DNSConfig = ""
	if err := db.UpdateProfile(ctx, got); err != nil {
		t.Fatalf("UpdateProfile(clear model): %v", err)
	}
	cleared, err := db.GetProfile(ctx, "router")
	if err != nil {
		t.Fatalf("GetProfile(cleared): %v", err)
	}
	if cleared.DNSConfig != "" {
		t.Fatalf("cleared DNSConfig = %q, want empty", cleared.DNSConfig)
	}
}

// TestProfileDNSConfigSizeLimit verifies the stored DNS model is bounded by the
// same definition limit as the base.
func TestProfileDNSConfigSizeLimit(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedRouting(t, db, "acl4ssr")
	hugeName := strings.Repeat("n", MaxDefinitionBytes+1024)
	oversized := `{"version":1,"sources":[{"id":"s1","name":"` + hugeName +
		`","server":"1.1.1.1"}],"groups":[{"id":"g1","name":"G","sources":["s1"]}],` +
		`"policy":{"nameserver_group":"g1","rules":[]}}`
	profile := domain.Profile{
		ID:         "router",
		Name:       "router",
		SourceIDs:  []string{"vpn1"},
		RoutingID:  "acl4ssr",
		DNSConfig:  oversized,
		OutputMode: domain.OutputModeInline,
		Enabled:    true,
	}
	if err := db.CreateProfile(ctx, profile); !errors.Is(err, ErrContentTooLarge) {
		t.Fatalf("CreateProfile oversized model = %v, want ErrContentTooLarge", err)
	}
}
