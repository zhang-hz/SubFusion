package domain

import (
	"fmt"
	"strings"
	"time"
)

// OutputMode selects how a profile publishes nodes.
type OutputMode string

const (
	// OutputModeInline writes nodes into the main configuration document.
	OutputModeInline OutputMode = "inline"
	// OutputModeProviders writes one provider document per source and references
	// them from the main configuration.
	OutputModeProviders OutputMode = "providers"
)

// Valid reports whether the output mode is one of the documented values.
func (m OutputMode) Valid() bool {
	return m == OutputModeInline || m == OutputModeProviders
}

// ProviderOptions carries provider-mode publishing parameters.
type ProviderOptions struct {
	Interval    int  `json:"interval" yaml:"interval"`
	HealthCheck bool `json:"health_check" yaml:"health_check"`
}

// DefaultProviderOptions returns the documented provider defaults.
func DefaultProviderOptions() ProviderOptions {
	return ProviderOptions{Interval: 3600, HealthCheck: false}
}

// Profile defines one complete output configuration: an ordered source subset,
// a routing reference, a base override, output mode and provider options.
// Profiles reference global entities; they never copy source or routing data.
type Profile struct {
	ID        string   `json:"id" yaml:"id"`
	Name      string   `json:"name" yaml:"name"`
	SourceIDs []string `json:"source_ids" yaml:"source_ids"`
	RoutingID string   `json:"routing_id" yaml:"routing_id"`
	BaseYAML  string   `json:"base,omitempty" yaml:"base,omitempty"`
	// DNSConfig is the stored JSON DNS model of the profile. It is empty for a
	// legacy profile whose regular DNS fields still live in BaseYAML.
	DNSConfig       string          `json:"dns_config,omitempty" yaml:"-"`
	OutputMode      OutputMode      `json:"-" yaml:"-"`
	ProviderOptions ProviderOptions `json:"-" yaml:"-"`
	Enabled         bool            `json:"enabled" yaml:"enabled"`

	CreatedAt time.Time `json:"created_at" yaml:"-"`
	UpdatedAt time.Time `json:"updated_at" yaml:"-"`
}

// Validate enforces the profile invariants that do not depend on other stored
// entities: identifier forms, a non-empty unique source subset, a routing
// reference and a supported output mode. Referenced entity existence is
// checked by the persistence layer.
func (p Profile) Validate() error {
	if !ValidID(p.ID) {
		return fmt.Errorf("%w: profile id %q does not match the identifier format", ErrInvalid, p.ID)
	}
	if p.Name == "" {
		return fmt.Errorf("%w: profile %q name must not be empty", ErrInvalid, p.ID)
	}
	if len(p.SourceIDs) == 0 {
		return fmt.Errorf("%w: profile %q must select at least one source", ErrInvalid, p.ID)
	}
	seen := make(map[string]struct{}, len(p.SourceIDs))
	for _, id := range p.SourceIDs {
		if !ValidID(id) {
			return fmt.Errorf("%w: profile %q references invalid source id %q", ErrInvalid, p.ID, id)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("%w: profile %q references source %q more than once", ErrInvalid, p.ID, id)
		}
		seen[id] = struct{}{}
	}
	if !ValidID(p.RoutingID) {
		return fmt.Errorf("%w: profile %q references invalid routing id %q", ErrInvalid, p.ID, p.RoutingID)
	}
	if !p.OutputMode.Valid() {
		return fmt.Errorf("%w: profile %q has unsupported output mode %q", ErrInvalid, p.ID, p.OutputMode)
	}
	if p.ProviderOptions.Interval < 0 {
		return fmt.Errorf("%w: profile %q has negative provider interval", ErrInvalid, p.ID)
	}
	if strings.TrimSpace(p.DNSConfig) != "" {
		model, err := DecodeDNSProfile(p.DNSConfig)
		if err != nil {
			return fmt.Errorf("%w: profile %q DNS model cannot be decoded: %v", ErrInvalid, p.ID, err)
		}
		if diags := model.Validate(); diags.HasErrors() {
			return fmt.Errorf("%w: profile %q DNS model is invalid: %s", ErrInvalid, p.ID, diags[0].Message)
		}
	}
	return nil
}
