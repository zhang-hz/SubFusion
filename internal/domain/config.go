package domain

import "time"

// BaseConfig is the merged non-airport part of a generated mihomo
// configuration: the built-in template overridden by the profile base. It is a
// raw top-level mapping so unknown/Alpha mihomo fields pass through unchanged.
// Airport sources never contribute to it except for hosts, which fusion merges
// separately.
type BaseConfig map[string]any

// Generation identifies one published configuration together with its provider
// content. A generation is immutable: provider rows and the main document
// always carry the same value.
type Generation string

// ConfigStatus is the stored state of a current configuration.
type ConfigStatus string

const (
	// ConfigStatusPublished marks a configuration that passed internal
	// validation and "mihomo -t" and may be served.
	ConfigStatusPublished ConfigStatus = "published"
)

// CurrentConfig is the single served configuration of one profile, together
// with the validation metadata produced when it was published.
type CurrentConfig struct {
	ProfileID   string       `json:"profile_id"`
	Generation  Generation   `json:"generation"`
	ConfigYAML  []byte       `json:"config_yaml"`
	Status      ConfigStatus `json:"status"`
	Diagnostics Diagnostics  `json:"diagnostics"`
	Stale       bool         `json:"stale"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

// ProviderFile is one provider document produced by a build/validation phase.
type ProviderFile struct {
	SourceID string `json:"source_id"`
	YAML     []byte `json:"yaml"`
}

// ProviderCurrent is one stored provider document of the current generation.
// Rows of older generations are removed when a newer generation is published.
type ProviderCurrent struct {
	ProfileID    string     `json:"profile_id"`
	SourceID     string     `json:"source_id"`
	Generation   Generation `json:"generation"`
	ProviderYAML []byte     `json:"provider_yaml"`
	ContentHash  string     `json:"content_hash"`
}

// RoutingRecord is the stored form of one global routing: identity, display
// name, the native routing YAML document and optional INI import metadata.
// Parsing/validation of ModelYAML belongs to the routing package; storage only
// persists it.
type RoutingRecord struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	ModelYAML  string    `json:"model"`
	ImportMeta string    `json:"-"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}
