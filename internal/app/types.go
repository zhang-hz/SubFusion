// Package app is SubFusion's use-case layer: it orchestrates fetching,
// parsing, generation, validation, publishing and the admin use cases (source,
// routing and profile management, ruleset confirmation, settings and
// subscription token rotation).
//
// The expensive generation pipeline (fusion, routing compiler, validator,
// fetcher, INI importer) is defined here as narrow interfaces. When a seam is
// not wired the corresponding use case fails with an explicit
// ErrUnavailable-classified error; it never fabricates a successful result.
// HTTP framing stays in internal/server, persistence in internal/store.
package app

import (
	"encoding/json"
	"time"

	"subfusion/internal/domain"
)

// NodeSummary is the node statistics block of a source test.
type NodeSummary struct {
	Total int            `json:"total"`
	Types map[string]int `json:"types"`
}

// ResolverSummary is the resolver derivation result reported by a source test.
type ResolverSummary struct {
	Servers  []string `json:"servers"`
	Origin   string   `json:"origin"`
	Warnings []string `json:"warnings"`
}

// ParsedSource is the parsed body of one source together with the summary
// fields the source test endpoint reports. The parser adapter owns the node
// statistics and resolver derivation; generation only consumes Snapshot.
type ParsedSource struct {
	Snapshot domain.SourceSnapshot
	Nodes    NodeSummary
	Domains  []string
	Resolver ResolverSummary
	Hosts    []map[string]any
}

// SourceTest is the documented response of POST /api/sources/test and
// POST /api/sources/{id}/fetch.
type SourceTest struct {
	OK bool `json:"ok"`
	// Kind is the location kind of the tested definition: "url" revalidates
	// against the upstream, "content" parses the inline body without network.
	Kind domain.SourceKind `json:"kind"`
	// Refreshed reports whether this call attempted an upstream pull. It is
	// always false for a fixed-content source, which needs no refresh.
	Refreshed   bool               `json:"refreshed"`
	Nodes       NodeSummary        `json:"nodes"`
	Domains     []string           `json:"domains"`
	Resolver    ResolverSummary    `json:"resolver"`
	Hosts       []map[string]any   `json:"hosts"`
	Ignored     []string           `json:"ignored"`
	Diagnostics domain.Diagnostics `json:"diagnostics"`
}

// DNSMatrixEntry is one row of the preview DNS matrix.
type DNSMatrixEntry struct {
	Source    string   `json:"source"`
	Domain    string   `json:"domain"`
	Servers   []string `json:"servers"`
	Origin    string   `json:"origin"`
	Conflicts []string `json:"conflicts"`
}

// Reference is one rewritten node/DNS reference in a preview.
type Reference struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status string `json:"status"`
}

// ProviderSummary describes one provider document of a preview.
type ProviderSummary struct {
	SourceID string `json:"source_id"`
	URL      string `json:"url"`
	Bytes    int    `json:"bytes"`
	Hash     string `json:"hash"`
	Valid    bool   `json:"valid"`
}

// MihomoCheck is the observed outcome of one external `mihomo -t` run. Output
// is the captured combined output, already truncated by the validator runner.
type MihomoCheck struct {
	Version    string `json:"version"`
	ExitCode   int    `json:"exit_code"`
	TimedOut   bool   `json:"timed_out"`
	Output     string `json:"output"`
	DurationMS int64  `json:"duration_ms"`
}

// Validation is the stage-by-stage report of one candidate validation run.
// InternalOK, MihomoOK and ProviderMihomoOK mirror the validator layers. A layer
// that could not run reports a false OK and carries no result (ProviderMihomo
// is absent outside provider mode and when the synthesis check did not run), so
// clients never render a skipped stage as a pass. ProviderMihomo is present only
// when the provider synthesis check executed.
type Validation struct {
	OutputMode     domain.OutputMode  `json:"output_mode"`
	InternalOK     bool               `json:"internal_ok"`
	MihomoOK       bool               `json:"mihomo_ok"`
	Mihomo         MihomoCheck        `json:"mihomo"`
	ProviderMihomo *MihomoCheck       `json:"provider_mihomo,omitempty"`
	CheckedAt      time.Time          `json:"checked_at"`
	GenerationMS   int64              `json:"generation_ms"`
	InternalMS     int64              `json:"internal_ms"`
	Diagnostics    domain.Diagnostics `json:"diagnostics"`
}

// Preview is the documented response of POST /api/profiles/{id}/preview.
type Preview struct {
	OK          bool               `json:"ok"`
	Generation  domain.Generation  `json:"generation,omitempty"`
	Config      string             `json:"config,omitempty"`
	Diagnostics domain.Diagnostics `json:"diagnostics"`
	DNSMatrix   []DNSMatrixEntry   `json:"dns_matrix"`
	References  []Reference        `json:"references"`
	Providers   []ProviderSummary  `json:"providers"`
	Stale       bool               `json:"stale"`
	// Validation is nil when generation failed before the validator ran.
	Validation *Validation `json:"validation,omitempty"`
}

// RefreshResult is the documented response of POST /api/profiles/{id}/refresh.
type RefreshResult struct {
	Status            string             `json:"status"`
	Generation        domain.Generation  `json:"generation,omitempty"`
	CurrentGeneration domain.Generation  `json:"current_generation,omitempty"`
	Stale             bool               `json:"stale"`
	Diagnostics       domain.Diagnostics `json:"diagnostics"`
	// Validation is nil when generation failed before the validator ran.
	Validation *Validation `json:"validation,omitempty"`
}

// Subscription is one served subscription document.
type Subscription struct {
	Config      []byte
	Generation  domain.Generation
	Status      string // fresh or stale
	GeneratedAt time.Time
	Stale       bool
}

// ProviderContent is one served provider document.
type ProviderContent struct {
	YAML       []byte
	Generation domain.Generation
	SourceID   string
	UpdatedAt  time.Time
}

// SourceSummary is the list representation of a source: it never includes
// content or header values.
type SourceSummary struct {
	ID   string            `json:"id"`
	Name string            `json:"name"`
	Kind domain.SourceKind `json:"kind"`
	// URL is set for URL sources only; a fixed-content source has no URL.
	URL string `json:"url,omitempty"`
	// ContentBytes is the inline body size of a fixed-content source. The body
	// itself stays out of the list response.
	ContentBytes  int                 `json:"content_bytes,omitempty"`
	Format        domain.SourceFormat `json:"format"`
	Prefix        string              `json:"prefix"`
	Enabled       bool                `json:"enabled"`
	LastStatus    domain.FetchStatus  `json:"last_status"`
	LastError     string              `json:"last_error,omitempty"`
	LastFetchedAt *time.Time          `json:"last_fetched_at,omitempty"`
}

// SourceDetail is the detail representation of a source.
type SourceDetail struct {
	SourceSummary
	Content             string             `json:"content,omitempty"`
	Headers             map[string]string  `json:"headers"`
	Include             string             `json:"include"`
	Exclude             string             `json:"exclude"`
	PseudoFilter        []string           `json:"pseudo_filter"`
	DisablePseudoFilter bool               `json:"disable_pseudo_filter"`
	Hosts               domain.HostsPolicy `json:"hosts"`
	TimeoutMS           int                `json:"timeout_ms"`
}

// SourceInput is the JSON input of source create/update/test operations. All
// fields are optional at the transport layer; required fields depend on the
// operation and are enforced by the use cases.
type SourceInput struct {
	ID                  *string           `json:"id"`
	Name                *string           `json:"name"`
	URL                 *string           `json:"url"`
	Content             *string           `json:"content"`
	Format              *string           `json:"format"`
	Headers             map[string]string `json:"headers"`
	Prefix              *string           `json:"prefix"`
	Include             *string           `json:"include"`
	Exclude             *string           `json:"exclude"`
	PseudoFilter        *[]string         `json:"pseudo_filter"`
	DisablePseudoFilter *bool             `json:"disable_pseudo_filter"`
	Hosts               *string           `json:"hosts"`
	Enabled             *bool             `json:"enabled"`
	TimeoutMS           *int              `json:"timeout_ms"`
}

// RoutingCounts summarizes a routing model.
type RoutingCounts struct {
	Groups   int `json:"groups"`
	Rulesets int `json:"rulesets"`
	Rules    int `json:"rules"`
}

// RoutingSummary is the list representation of a routing. Refreshable reports
// whether the routing can be re-fetched from a saved INI URL source; native
// routings and snapshot imports are false.
type RoutingSummary struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Counts      RoutingCounts `json:"counts"`
	Refreshable bool          `json:"refreshable"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
}

// RoutingDetail is the detail representation of a routing: the native model
// YAML plus its structured summary. The structured collections are parsed from
// Model on every detail read; a stored model that no longer parses fails the
// read with its real diagnostics instead of returning a partial summary. The
// list endpoint stays counts-only.
type RoutingDetail struct {
	RoutingSummary
	Model          string                  `json:"model"`
	Groups         []RoutingGroupSummary   `json:"groups"`
	Rulesets       []RoutingRulesetSummary `json:"rulesets"`
	Rules          []string                `json:"rules"`
	CompileOptions domain.CompileOptions   `json:"compile_options"`
	// ImportSource summarizes the saved INI import source. It is absent for a
	// native routing that was not created from an INI import.
	ImportSource *RoutingImportSource `json:"import_source,omitempty"`
}

// RoutingImportSource is the detail summary of a routing's saved INI import
// source. Entry, URLs and Layers are display-safe references: URL entries are
// reduced to scheme://host/path with a redacted query marker when parameters
// were present, local paths to their base name, and credentials, query strings
// and fragments never reach the client. Reason is set when the routing cannot be
// re-fetched from the saved source.
type RoutingImportSource struct {
	Refreshable bool     `json:"refreshable"`
	Entry       string   `json:"entry,omitempty"`
	URLs        []string `json:"urls"`
	Layers      []string `json:"layers"`
	Reason      string   `json:"reason,omitempty"`
}

// RoutingGroupSummary is one policy group of the native routing model. Members
// are the declared selectors, not the expanded node list; expansion against a
// profile node pool is the group-test endpoint.
type RoutingGroupSummary struct {
	Name      string               `json:"name"`
	Type      domain.GroupType     `json:"type"`
	Members   []RoutingGroupMember `json:"members"`
	URL       string               `json:"url,omitempty"`
	Interval  int                  `json:"interval,omitempty"`
	Timeout   int                  `json:"timeout,omitempty"`
	Tolerance int                  `json:"tolerance,omitempty"`
	Strategy  string               `json:"strategy,omitempty"`
	HashKey   string               `json:"hash_key,omitempty"`
}

// RoutingGroupMember is one group member selector as a kind/value pair. Kind is
// the single member key (all/match/ref/...); value is its declared text.
type RoutingGroupMember struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// RoutingRulesetSummary is one ruleset reference of the native routing model.
// Kind names the single source (url/geosite/geoip/inline); Inline carries the
// inline rule lines and is empty for the other kinds. Content is inlined into
// final rules only when a profile is generated, never here.
type RoutingRulesetSummary struct {
	Group    string               `json:"group"`
	Kind     string               `json:"kind"`
	URL      string               `json:"url,omitempty"`
	Geosite  string               `json:"geosite,omitempty"`
	Geoip    string               `json:"geoip,omitempty"`
	Inline   []string             `json:"inline,omitempty"`
	Format   domain.RulesetFormat `json:"format,omitempty"`
	Interval int                  `json:"interval,omitempty"`
}

// RoutingCreateInput is the JSON input of POST /api/routings. A non-empty
// RoutingID commits the import by replacing that routing's model and import
// metadata instead of creating a new routing.
type RoutingCreateInput struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Model     string `json:"model"`
	ImportID  string `json:"import_id"`
	RoutingID string `json:"routing_id"`
}

// RoutingPatchInput is the JSON input of PATCH /api/routings/{id}.
type RoutingPatchInput struct {
	Model *string `json:"model"`
}

// GroupTestInput is the JSON input of POST /api/routings/{id}/test-group.
type GroupTestInput struct {
	ProfileID string `json:"profile_id"`
	Group     string `json:"group"`
}

// GroupTestMember is one member match count of a group test.
type GroupTestMember struct {
	Kind   string   `json:"kind"`
	Value  string   `json:"value"`
	Count  int      `json:"count"`
	Sample []string `json:"sample,omitempty"`
}

// GroupTestResult is the documented response of the group test endpoint. Nodes
// is the complete matched node list of the group in expansion order; Members
// carries the per-selector counts and a bounded sample. Total is the effective
// matched-node count (an empty expansion is reported as 0, not as its DIRECT
// fallback).
type GroupTestResult struct {
	Group   string            `json:"group"`
	Total   int               `json:"total"`
	Nodes   []string          `json:"nodes"`
	Members []GroupTestMember `json:"members"`
}

// ImportPreview is the documented response of the INI import preview endpoint.
// Tree and Report carry the typed import hierarchy and report; Diff is set only
// for a re-import with target_routing_id. A failed preview omits all of them and
// returns diagnostics only, so nothing here is ever fabricated.
type ImportPreview struct {
	ImportID    *string               `json:"import_id"`
	Routing     *ImportPreviewRouting `json:"routing,omitempty"`
	Tree        *domain.ImportTree    `json:"tree,omitempty"`
	Report      *domain.ImportReport  `json:"report,omitempty"`
	Diff        *ImportDiff           `json:"diff,omitempty"`
	Diagnostics domain.Diagnostics    `json:"diagnostics"`
}

// ImportPreviewRouting is the routing block of an import preview. Model is the
// intermediate native routing YAML; Groups, Rulesets and Rules summarize that
// same model for structured previews. They describe the routing model, not the
// final configuration: ruleset contents are inlined into final rules only when
// a profile is generated.
type ImportPreviewRouting struct {
	Model    string                 `json:"model"`
	Counts   RoutingCounts          `json:"counts"`
	Groups   []ImportPreviewGroup   `json:"groups"`
	Rulesets []ImportPreviewRuleset `json:"rulesets"`
	Rules    []ImportPreviewRule    `json:"rules"`
}

// ImportPreviewGroup is one converted policy group.
type ImportPreviewGroup struct {
	Name    string                `json:"name"`
	Type    domain.GroupType      `json:"type"`
	Members []ImportPreviewMember `json:"members"`
}

// ImportPreviewMember is one group member selector as a kind/value pair. It is
// the same structured member the routing detail reports.
type ImportPreviewMember = RoutingGroupMember

// ImportPreviewRuleset is one converted ruleset reference. Kind is url, geosite,
// geoip or inline; URL/Geosite/Geoip carry the corresponding source and Items is
// the inline item count.
type ImportPreviewRuleset struct {
	Group    string               `json:"group"`
	Kind     string               `json:"kind"`
	URL      string               `json:"url,omitempty"`
	Geosite  string               `json:"geosite,omitempty"`
	Geoip    string               `json:"geoip,omitempty"`
	Format   domain.RulesetFormat `json:"format,omitempty"`
	Interval int                  `json:"interval,omitempty"`
	Items    int                  `json:"items"`
}

// ImportPreviewRule is one explicit rule of the intermediate routing model.
type ImportPreviewRule struct {
	Rule string `json:"rule"`
	Type string `json:"type"`
}

// ProfileOutput is the output block of a profile.
type ProfileOutput struct {
	Mode     domain.OutputMode      `json:"mode"`
	Provider domain.ProviderOptions `json:"provider"`
}

// ProfileCurrent is the current-configuration block of a profile.
type ProfileCurrent struct {
	Generation  domain.Generation  `json:"generation"`
	Status      string             `json:"status"`
	Stale       bool               `json:"stale"`
	UpdatedAt   time.Time          `json:"updated_at"`
	Diagnostics domain.Diagnostics `json:"diagnostics,omitempty"`
}

// ProfileSummary is the list representation of a profile.
type ProfileSummary struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Enabled         bool            `json:"enabled"`
	SourceCount     int             `json:"source_count"`
	RoutingID       string          `json:"routing_id"`
	SubscriptionURL string          `json:"subscription_url,omitempty"`
	Current         *ProfileCurrent `json:"current,omitempty"`
}

// ProfileDetail is the detail representation of a profile.
type ProfileDetail struct {
	ProfileSummary
	SourceIDs []string      `json:"source_ids"`
	Base      string        `json:"base"`
	Output    ProfileOutput `json:"output"`
}

// ProfileOutputInput is the output block of a profile input.
type ProfileOutputInput struct {
	Mode     *string               `json:"mode"`
	Provider *ProviderOptionsInput `json:"provider"`
}

// ProviderOptionsInput is the provider block of a profile input.
type ProviderOptionsInput struct {
	Interval    *int  `json:"interval"`
	HealthCheck *bool `json:"health_check"`
}

// ProfileInput is the JSON input of profile create/update/preview.
type ProfileInput struct {
	ID        *string             `json:"id"`
	Name      *string             `json:"name"`
	SourceIDs *[]string           `json:"source_ids"`
	RoutingID *string             `json:"routing_id"`
	Base      *string             `json:"base"`
	Output    *ProfileOutputInput `json:"output"`
	Enabled   *bool               `json:"enabled"`
}

// DNSManaged reports the system-generated proxy-server DNS keys that are never
// editable through the profile DNS model. Ignored lists legacy entries present
// in the raw Base (read-only; the planner always wins).
type DNSManaged struct {
	Keys    []string `json:"keys"`
	Ignored []string `json:"ignored"`
}

// DNSView is the documented response of GET and PUT /api/profiles/{id}/dns.
// Source is "model" when the stored model is authoritative and "legacy" when
// the model was derived from the effective Base DNS (Derived=true). Advanced
// carries the effective non-model-owned DNS fields (known fields materialized
// with defaults plus preserved unknown Base fields). Warnings never block the
// read; they explain legacy derivation, ignored Base fields and compile risks.
type DNSView struct {
	ProfileID string             `json:"profile_id"`
	Source    string             `json:"source"`
	Model     domain.DNSProfile  `json:"model"`
	Derived   bool               `json:"derived"`
	Advanced  map[string]any     `json:"advanced"`
	Managed   DNSManaged         `json:"managed"`
	Warnings  domain.Diagnostics `json:"warnings"`
}

// ProfileDNSUpdate is the JSON input of PUT /api/profiles/{id}/dns. Model is
// the complete DNS model. Advanced is optional: known advanced DNS fields and
// unknown DNS fields merge into the Base (JSON null deletes one field);
// omitted fields stay untouched. The model-owned and proxy-server DNS keys are
// rejected when they appear in Advanced.
type ProfileDNSUpdate struct {
	Model    json.RawMessage `json:"model"`
	Advanced json.RawMessage `json:"advanced"`
}

// PreviewRequest is the JSON body of POST /api/profiles/{id}/preview.
type PreviewRequest struct {
	Profile *ProfileInput `json:"profile"`
}

// RulesetPendingItem is one row of GET /api/rulesets/pending.
type RulesetPendingItem struct {
	RulesetID     string    `json:"ruleset_id"`
	URL           string    `json:"url"`
	ApprovedHash  string    `json:"approved_hash,omitempty"`
	PendingHash   string    `json:"pending_hash,omitempty"`
	ApprovedBytes int       `json:"approved_bytes,omitempty"`
	PendingBytes  int       `json:"pending_bytes,omitempty"`
	FetchedAt     time.Time `json:"fetched_at"`
}

// RulesetDiff is the documented response of GET /api/rulesets/{rulesetId}/diff.
type RulesetDiff struct {
	RulesetID   string `json:"ruleset_id"`
	URL         string `json:"url"`
	UnifiedDiff string `json:"unified_diff"`
}

// SettingsPatch is the partial settings update body. Plain string fields of
// the control endpoint are read by the server; this type is the use-case form.
type SettingsPatch struct {
	PublicBaseURL       *string            `json:"public_base_url"`
	DefaultUserAgent    *string            `json:"default_user_agent"`
	DefaultHeaders      *map[string]string `json:"default_headers"`
	FetchTimeoutMS      *int               `json:"fetch_timeout_ms"`
	FetchMaxBodyBytes   *int64             `json:"fetch_max_body_bytes"`
	FetchConcurrency    *int               `json:"fetch_concurrency"`
	AllowPrivateSources *bool              `json:"allow_private_sources"`
	GitHubMirrorPrefix  *string            `json:"github_mirror_prefix"`
	GitHubMirrorTargets *[]string          `json:"github_mirror_targets"`
	MihomoBinary        *string            `json:"mihomo_binary"`
	MihomoTimeoutMS     *int               `json:"mihomo_timeout_ms"`
	GeodataDir          *string            `json:"geodata_dir"`
	SessionTTLSeconds   *int               `json:"session_ttl_seconds"`
}

// BuildRequest is the CLI build input. It is independent of the service
// database: build never reads or writes SQLite.
type BuildRequest struct {
	Profile       domain.Profile
	Sources       []domain.Source
	RoutingYAML   string
	PublicBaseURL string
	Token         string
	Validate      bool
}

// BuildResult is the CLI build output.
type BuildResult struct {
	Config      []byte
	Providers   []domain.ProviderFile
	Diagnostics domain.Diagnostics
}
