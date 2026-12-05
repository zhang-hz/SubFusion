package domain

import (
	"strings"
	"time"
)

// SourceFormat selects how upstream content is interpreted. "auto" lets the
// parser decide between a mihomo YAML document and a list of share links.
type SourceFormat string

const (
	SourceFormatAuto  SourceFormat = "auto"
	SourceFormatYAML  SourceFormat = "yaml"
	SourceFormatLinks SourceFormat = "links"
)

// Valid reports whether the format is one of the documented values.
func (f SourceFormat) Valid() bool {
	switch f {
	case SourceFormatAuto, SourceFormatYAML, SourceFormatLinks:
		return true
	}
	return false
}

// HostsPolicy selects whether a source contributes hosts entries to the merged
// output. Base hosts always win; sources marked ignore contribute nothing.
type HostsPolicy string

const (
	HostsPolicyMerge  HostsPolicy = "merge"
	HostsPolicyIgnore HostsPolicy = "ignore"
)

// Valid reports whether the hosts policy is one of the documented values.
func (p HostsPolicy) Valid() bool {
	switch p {
	case HostsPolicyMerge, HostsPolicyIgnore:
		return true
	}
	return false
}

// SourceKind identifies where a source definition's body comes from. The two
// locations are mutually exclusive: a URL source revalidates against its
// upstream, an inline source parses the stored content directly.
type SourceKind string

const (
	SourceKindURL     SourceKind = "url"
	SourceKindContent SourceKind = "content"
)

// Valid reports whether the kind is one of the documented values.
func (k SourceKind) Valid() bool {
	switch k {
	case SourceKindURL, SourceKindContent:
		return true
	}
	return false
}

// Kind is the effective location kind of a source definition. A stored
// definition always sets exactly one of URL/content; an empty URL therefore
// means inline content, including for rows written by older definitions.
func (s Source) Kind() SourceKind {
	if strings.TrimSpace(s.URL) != "" {
		return SourceKindURL
	}
	return SourceKindContent
}

// FetchStatus is the last observed pull state of a source.
type FetchStatus string

const (
	FetchStatusNever FetchStatus = "never"
	FetchStatusOK    FetchStatus = "ok"
	FetchStatusStale FetchStatus = "stale"
	FetchStatusError FetchStatus = "error"
)

// Valid reports whether the fetch status is one of the documented values.
func (s FetchStatus) Valid() bool {
	switch s {
	case FetchStatusNever, FetchStatusOK, FetchStatusStale, FetchStatusError:
		return true
	}
	return false
}

// Source is one airport configuration or share-link subscription. It owns the
// upstream location, request headers, per-source node filtering, the hosts
// policy and the source-level DNS context used to derive node resolvers.
//
// Runtime fetch metadata (LastStatus through UpdatedAt) is stored next to the
// definition in the same row but is not part of a source definition document.
type Source struct {
	ID                  string            `json:"id" yaml:"id"`
	Name                string            `json:"name" yaml:"name"`
	URL                 string            `json:"url,omitempty" yaml:"url,omitempty"`
	Content             string            `json:"content,omitempty" yaml:"content,omitempty"`
	Format              SourceFormat      `json:"format" yaml:"format"`
	Headers             map[string]string `json:"headers" yaml:"headers"`
	Prefix              string            `json:"prefix" yaml:"prefix"`
	Include             string            `json:"include" yaml:"include"`
	Exclude             string            `json:"exclude" yaml:"exclude"`
	PseudoFilter        []string          `json:"pseudo_filter" yaml:"pseudo_filter"`
	DisablePseudoFilter bool              `json:"disable_pseudo_filter" yaml:"disable_pseudo_filter"`
	HostsPolicy         HostsPolicy       `json:"hosts" yaml:"hosts"`
	Enabled             bool              `json:"enabled" yaml:"enabled"`
	TimeoutMS           int               `json:"timeout_ms" yaml:"timeout_ms"`

	LastStatus    FetchStatus `json:"last_status" yaml:"-"`
	LastError     string      `json:"last_error" yaml:"-"`
	LastFetchedAt *time.Time  `json:"last_fetched_at,omitempty" yaml:"-"`
	ETag          string      `json:"-" yaml:"-"`
	LastModified  string      `json:"-" yaml:"-"`

	CreatedAt time.Time `json:"created_at" yaml:"-"`
	UpdatedAt time.Time `json:"updated_at" yaml:"-"`
}

// SourceSnapshot is the parsed view of one source: raw node mappings plus the
// contribution sections and ignored top-level sections. Generation phases read
// it; no phase writes it back to storage.
type SourceSnapshot struct {
	SourceID        string         `json:"source_id"`
	Nodes           []Node         `json:"nodes"`
	DNS             map[string]any `json:"dns,omitempty"`
	Hosts           Hosts          `json:"hosts,omitempty"`
	IgnoredSections []string       `json:"ignored,omitempty"`
	Diagnostics     Diagnostics    `json:"diagnostics,omitempty"`
}
