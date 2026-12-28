package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"subfusion/internal/app"
	"subfusion/internal/domain"
)

// bundleFile is the strict CLI build input described by docs/design/config-files.md.
type bundleFile struct {
	Version  int             `yaml:"version"`
	Kind     string          `yaml:"kind"`
	Sources  []bundleSource  `yaml:"sources"`
	Routings []bundleRouting `yaml:"routings"`
	Profile  *bundleProfile  `yaml:"profile"`
}

type bundleSource struct {
	Version             *int              `yaml:"version"`
	ID                  string            `yaml:"id"`
	Name                string            `yaml:"name"`
	URL                 string            `yaml:"url"`
	Content             string            `yaml:"content"`
	Format              string            `yaml:"format"`
	Headers             map[string]string `yaml:"headers"`
	Prefix              string            `yaml:"prefix"`
	Include             string            `yaml:"include"`
	Exclude             string            `yaml:"exclude"`
	PseudoFilter        []string          `yaml:"pseudo_filter"`
	DisablePseudoFilter bool              `yaml:"disable_pseudo_filter"`
	Hosts               string            `yaml:"hosts"`
	Enabled             *bool             `yaml:"enabled"`
	TimeoutMS           *int              `yaml:"timeout_ms"`
}

type bundleRouting struct {
	ID    string `yaml:"id"`
	Name  string `yaml:"name"`
	Model string `yaml:"model"`
	File  string `yaml:"file"`
}

type bundleProfile struct {
	Version   *int                 `yaml:"version"`
	ID        string               `yaml:"id"`
	Name      string               `yaml:"name"`
	SourceIDs []string             `yaml:"source_ids"`
	RoutingID string               `yaml:"routing_id"`
	Base      string               `yaml:"base"`
	DNS       *domain.DNSProfile   `yaml:"dns"`
	Output    *bundleProfileOutput `yaml:"output"`
	Enabled   *bool                `yaml:"enabled"`
}

type bundleProfileOutput struct {
	Mode     string                 `yaml:"mode"`
	Provider *bundleProviderOptions `yaml:"provider"`
}

type bundleProviderOptions struct {
	Interval    int  `yaml:"interval"`
	HealthCheck bool `yaml:"health_check"`
}

// errBundleInvalid marks a bundle that violates the documented schema; the CLI
// maps it to exit code 3.
var errBundleInvalid = errors.New("bundle is invalid")

// parseBundle reads and strictly validates one bundle document.
func parseBundle(data []byte) (bundleFile, error) {
	var bundle bundleFile
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&bundle); err != nil {
		if errors.Is(err, io.EOF) {
			return bundleFile{}, fmt.Errorf("%w: document is empty", errBundleInvalid)
		}
		return bundleFile{}, fmt.Errorf("%w: %v", errBundleInvalid, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err != nil {
			return bundleFile{}, fmt.Errorf("%w: %v", errBundleInvalid, err)
		}
		return bundleFile{}, fmt.Errorf("%w: multiple YAML documents are not supported", errBundleInvalid)
	}
	if bundle.Version != 1 {
		return bundleFile{}, fmt.Errorf("%w: unsupported bundle version %d", errBundleInvalid, bundle.Version)
	}
	if bundle.Kind != "bundle" {
		return bundleFile{}, fmt.Errorf("%w: kind must be \"bundle\"", errBundleInvalid)
	}
	if len(bundle.Sources) == 0 {
		return bundleFile{}, fmt.Errorf("%w: at least one source is required", errBundleInvalid)
	}
	if len(bundle.Routings) == 0 {
		return bundleFile{}, fmt.Errorf("%w: at least one routing is required", errBundleInvalid)
	}
	if bundle.Profile == nil {
		return bundleFile{}, fmt.Errorf("%w: profile is required", errBundleInvalid)
	}
	return bundle, nil
}

// buildRequestFromBundle converts the bundle into the shared generation input.
// Routing models given as file references are read relative to the bundle.
func buildRequestFromBundle(bundle bundleFile, bundleDir, publicBaseURL string, validate bool) (app.BuildRequest, error) {
	sources := make([]domain.Source, 0, len(bundle.Sources))
	for index, source := range bundle.Sources {
		version := 1
		if source.Version != nil {
			version = *source.Version
		}
		if version != 1 {
			return app.BuildRequest{}, fmt.Errorf("%w: sources[%d] has unsupported version %d", errBundleInvalid, index, version)
		}
		converted := domain.Source{
			ID:           strings.TrimSpace(source.ID),
			Name:         strings.TrimSpace(source.Name),
			URL:          strings.TrimSpace(source.URL),
			Content:      source.Content,
			Format:       domain.SourceFormatAuto,
			Headers:      source.Headers,
			Prefix:       source.Prefix,
			Include:      source.Include,
			Exclude:      source.Exclude,
			PseudoFilter: source.PseudoFilter,
			HostsPolicy:  domain.HostsPolicyMerge,
			Enabled:      true,
			TimeoutMS:    20000,
		}
		if converted.ID == "" {
			converted.ID = fmt.Sprintf("bundle-src-%d", index+1)
		}
		if source.Format != "" {
			converted.Format = domain.SourceFormat(source.Format)
		}
		if source.Hosts != "" {
			converted.HostsPolicy = domain.HostsPolicy(source.Hosts)
		}
		if source.Enabled != nil {
			converted.Enabled = *source.Enabled
		}
		if source.TimeoutMS != nil {
			converted.TimeoutMS = *source.TimeoutMS
		}
		if converted.Prefix == "" {
			converted.Prefix = "[" + converted.Name + "] "
		}
		if converted.Headers == nil {
			converted.Headers = map[string]string{}
		}
		sources = append(sources, converted)
	}

	routingModels := make(map[string]string, len(bundle.Routings))
	for index, routing := range bundle.Routings {
		id := strings.TrimSpace(routing.ID)
		if id == "" {
			return app.BuildRequest{}, fmt.Errorf("%w: routings[%d] id is required", errBundleInvalid, index)
		}
		model := routing.Model
		if strings.TrimSpace(model) == "" && routing.File != "" {
			path := routing.File
			if !filepath.IsAbs(path) {
				path = filepath.Join(bundleDir, path)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return app.BuildRequest{}, fmt.Errorf("%w: read routing file %q: %v", errBundleInvalid, path, err)
			}
			model = string(data)
		}
		if strings.TrimSpace(model) == "" {
			return app.BuildRequest{}, fmt.Errorf("%w: routing %q needs model or file", errBundleInvalid, id)
		}
		routingModels[id] = model
	}

	routingID := strings.TrimSpace(bundle.Profile.RoutingID)
	routingModel, ok := routingModels[routingID]
	if !ok {
		return app.BuildRequest{}, fmt.Errorf("%w: profile references unknown routing %q", errBundleInvalid, routingID)
	}
	profile := domain.Profile{
		ID:              strings.TrimSpace(bundle.Profile.ID),
		Name:            strings.TrimSpace(bundle.Profile.Name),
		SourceIDs:       append([]string{}, bundle.Profile.SourceIDs...),
		RoutingID:       routingID,
		BaseYAML:        bundle.Profile.Base,
		OutputMode:      domain.OutputModeInline,
		ProviderOptions: domain.DefaultProviderOptions(),
		Enabled:         true,
	}
	if profile.ID == "" {
		profile.ID = "build"
	}
	if bundle.Profile.Enabled != nil {
		profile.Enabled = *bundle.Profile.Enabled
	}
	if bundle.Profile.Output != nil {
		if bundle.Profile.Output.Mode != "" {
			profile.OutputMode = domain.OutputMode(bundle.Profile.Output.Mode)
		}
		if bundle.Profile.Output.Provider != nil {
			if bundle.Profile.Output.Provider.Interval > 0 {
				profile.ProviderOptions.Interval = bundle.Profile.Output.Provider.Interval
			}
			profile.ProviderOptions.HealthCheck = bundle.Profile.Output.Provider.HealthCheck
		}
	}
	if bundle.Profile.DNS != nil {
		model := domain.NormalizeDNSProfile(*bundle.Profile.DNS)
		if diags := model.Validate(); diags.HasErrors() {
			return app.BuildRequest{}, fmt.Errorf("%w: profile.dns is invalid: %s", errBundleInvalid, diags[0].Message)
		}
		owned, err := app.BaseModelOwnedDNSFields(profile.BaseYAML)
		if err != nil {
			return app.BuildRequest{}, fmt.Errorf("%w: profile.base is not valid YAML: %v", errBundleInvalid, err)
		}
		if len(owned) > 0 {
			return app.BuildRequest{}, fmt.Errorf("%w: profile.base must not configure DNS model-owned fields (%s) when profile.dns is set", errBundleInvalid, strings.Join(owned, ", "))
		}
		encoded, err := domain.EncodeDNSProfile(model)
		if err != nil {
			return app.BuildRequest{}, fmt.Errorf("%w: encode profile.dns: %v", errBundleInvalid, err)
		}
		profile.DNSConfig = encoded
	}
	if err := profile.Validate(); err != nil {
		return app.BuildRequest{}, fmt.Errorf("%w: profile: %v", errBundleInvalid, err)
	}
	declared := make(map[string]struct{}, len(sources))
	for _, source := range sources {
		declared[source.ID] = struct{}{}
	}
	for _, sourceID := range profile.SourceIDs {
		if _, ok := declared[sourceID]; !ok {
			return app.BuildRequest{}, fmt.Errorf("%w: profile references unknown source %q", errBundleInvalid, sourceID)
		}
	}
	return app.BuildRequest{
		Profile:       profile,
		Sources:       sources,
		RoutingYAML:   routingModel,
		PublicBaseURL: publicBaseURL,
		Validate:      validate,
	}, nil
}
