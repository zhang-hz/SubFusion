package app

import (
	"context"
	"errors"
	"strings"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// newProfile builds a profile definition from a create input.
func newProfile(in ProfileInput) (domain.Profile, error) {
	profile := domain.Profile{
		Enabled:         true,
		OutputMode:      domain.OutputModeInline,
		ProviderOptions: domain.DefaultProviderOptions(),
	}
	if in.ID != nil {
		profile.ID = strings.TrimSpace(*in.ID)
	}
	if in.Name != nil {
		profile.Name = strings.TrimSpace(*in.Name)
	}
	if in.SourceIDs != nil {
		profile.SourceIDs = append([]string{}, (*in.SourceIDs)...)
	}
	if in.RoutingID != nil {
		profile.RoutingID = strings.TrimSpace(*in.RoutingID)
	}
	if in.Base != nil {
		profile.BaseYAML = *in.Base
	}
	if in.Enabled != nil {
		profile.Enabled = *in.Enabled
	}
	if in.Output != nil {
		if in.Output.Mode != nil {
			profile.OutputMode = domain.OutputMode(*in.Output.Mode)
		}
		if in.Output.Provider != nil {
			if in.Output.Provider.Interval != nil {
				profile.ProviderOptions.Interval = *in.Output.Provider.Interval
			}
			if in.Output.Provider.HealthCheck != nil {
				profile.ProviderOptions.HealthCheck = *in.Output.Provider.HealthCheck
			}
		}
	}
	return profile, nil
}

// applyProfilePatch merges the provided fields over an existing profile.
func applyProfilePatch(profile domain.Profile, in ProfileInput) domain.Profile {
	if in.Name != nil {
		profile.Name = strings.TrimSpace(*in.Name)
	}
	if in.SourceIDs != nil {
		profile.SourceIDs = append([]string{}, (*in.SourceIDs)...)
	}
	if in.RoutingID != nil {
		profile.RoutingID = strings.TrimSpace(*in.RoutingID)
	}
	if in.Base != nil {
		profile.BaseYAML = *in.Base
	}
	if in.Enabled != nil {
		profile.Enabled = *in.Enabled
	}
	if in.Output != nil {
		if in.Output.Mode != nil {
			profile.OutputMode = domain.OutputMode(*in.Output.Mode)
		}
		if in.Output.Provider != nil {
			if in.Output.Provider.Interval != nil {
				profile.ProviderOptions.Interval = *in.Output.Provider.Interval
			}
			if in.Output.Provider.HealthCheck != nil {
				profile.ProviderOptions.HealthCheck = *in.Output.Provider.HealthCheck
			}
		}
	}
	if profile.OutputMode == domain.OutputModeProviders && profile.ProviderOptions.Interval == 0 {
		profile.ProviderOptions = domain.DefaultProviderOptions()
	}
	return profile
}

// disabledProfileFailure reports a stopped profile as the documented conflict:
// a disabled profile may be edited but must not be generated, published or
// served. It is checked on the effective (possibly draft-merged) definition so
// a preview that re-enables the profile in its draft can still validate it.
func disabledProfileFailure(profile domain.Profile) error {
	if profile.Enabled {
		return nil
	}
	message := "profile " + profile.ID + " is disabled"
	return conflict("PROFILE_DISABLED", message,
		errDiagnostic("PROFILE_DISABLED", domain.ScopeProfile, "profile is disabled; enable it before preview, refresh or subscription"))
}

// validateProfileDefinition enforces the cross-entity profile invariants: the
// referenced sources and routing must exist, the base must be valid YAML that
// does not set the system-generated proxy-server DNS, and provider mode
// requires a public base URL.
func (s *Service) validateProfileDefinition(ctx context.Context, profile domain.Profile) error {
	if err := profile.Validate(); err != nil {
		return invalid("PROFILE_INVALID", "profile definition is invalid", errDiagnostic("RTE_PROFILE", domain.ScopeProfile, err.Error()))
	}
	for _, sourceID := range profile.SourceIDs {
		if _, err := s.Store.GetSource(ctx, sourceID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return invalid("PROFILE_SOURCE", "profile references missing source "+sourceID,
					errDiagnostic("SRC_MISSING", domain.ScopeProfile, "source "+sourceID+" does not exist"))
			}
			return err
		}
	}
	if _, err := s.Store.GetRouting(ctx, profile.RoutingID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return invalid("PROFILE_ROUTING", "profile references missing routing "+profile.RoutingID,
				errDiagnostic("RTE_MISSING", domain.ScopeProfile, "routing "+profile.RoutingID+" does not exist"))
		}
		return err
	}
	doc, parseErr := parseBaseDocument(profile.BaseYAML)
	if parseErr != nil {
		return invalid("PROFILE_BASE", "profile base is not valid YAML",
			errDiagnostic("CFG_YAML", domain.ScopeProfile, parseErr.Error()))
	}
	if managed := managedBaseDNSFields(doc.mapping); len(managed) > 0 {
		return managedDNSFailure(managed)
	}
	if strings.TrimSpace(profile.DNSConfig) != "" {
		model, err := domain.DecodeDNSProfile(profile.DNSConfig)
		if err != nil {
			return invalid(CodeDNSModelInvalid, "profile DNS model is invalid",
				errDiagnostic(domain.CodeDNSModelInvalid, domain.ScopeDNS, "DNS model cannot be decoded: "+err.Error()))
		}
		if diags := model.Validate(); diags.HasErrors() {
			return invalid(CodeDNSModelInvalid, "profile DNS model is invalid", diags...)
		}
		if owned := modelOwnedBaseDNSFields(doc.mapping); len(owned) > 0 {
			return dnsModelManagedFailure(owned)
		}
	}
	if profile.OutputMode == domain.OutputModeProviders {
		settings, err := s.settingsSnapshot(ctx)
		if err != nil {
			return err
		}
		if strings.TrimSpace(settings.PublicBaseURL) == "" {
			return invalid("PUBLIC_BASE_URL", "provider output mode requires public_base_url",
				errDiagnostic("PUB_PUBLIC_BASE_URL", domain.ScopeProfile, "public_base_url setting is empty"))
		}
	}
	return nil
}

// profileOutput renders the profile output block with documented defaults.
func profileOutput(profile domain.Profile) ProfileOutput {
	options := profile.ProviderOptions
	if options.Interval == 0 {
		options.Interval = domain.DefaultProviderOptions().Interval
	}
	return ProfileOutput{Mode: profile.OutputMode, Provider: options}
}

// profileSummary builds the list representation of one stored profile.
func (s *Service) profileSummary(ctx context.Context, profile domain.Profile, settings domain.Settings) ProfileSummary {
	summary := ProfileSummary{
		ID:              profile.ID,
		Name:            profile.Name,
		Enabled:         profile.Enabled,
		SourceCount:     len(profile.SourceIDs),
		RoutingID:       profile.RoutingID,
		SubscriptionURL: subscriptionURL(settings, profile.ID),
	}
	current, err := s.Store.GetCurrentConfig(ctx, profile.ID)
	if err == nil {
		block := ProfileCurrent{
			Generation: current.Generation,
			Status:     string(current.Status),
			Stale:      current.Stale,
			UpdatedAt:  current.UpdatedAt,
		}
		summary.Current = &block
	} else if !errors.Is(err, store.ErrNotFound) {
		return summary
	}
	return summary
}

// profileDetail builds the detail representation of one stored profile.
func (s *Service) profileDetail(ctx context.Context, profile domain.Profile, settings domain.Settings) (ProfileDetail, error) {
	summary := s.profileSummary(ctx, profile, settings)
	detail := ProfileDetail{
		ProfileSummary: summary,
		SourceIDs:      append([]string{}, profile.SourceIDs...),
		Base:           profile.BaseYAML,
		Output:         profileOutput(profile),
	}
	if current, err := s.Store.GetCurrentConfig(ctx, profile.ID); err == nil {
		detail.Current.Diagnostics = current.Diagnostics
	} else if !errors.Is(err, store.ErrNotFound) {
		return ProfileDetail{}, err
	}
	return detail, nil
}

// Profiles returns every profile ordered by display name.
func (s *Service) Profiles(ctx context.Context) ([]ProfileSummary, error) {
	settings, err := s.settingsSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	profiles, err := s.Store.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}
	summaries := make([]ProfileSummary, 0, len(profiles))
	for _, profile := range profiles {
		summaries = append(summaries, s.profileSummary(ctx, profile, settings))
	}
	return summaries, nil
}

// Profile returns one profile including the current-generation details.
func (s *Service) Profile(ctx context.Context, id string) (ProfileDetail, error) {
	profile, err := s.Store.GetProfile(ctx, id)
	if err != nil {
		return ProfileDetail{}, err
	}
	settings, err := s.settingsSnapshot(ctx)
	if err != nil {
		return ProfileDetail{}, err
	}
	return s.profileDetail(ctx, profile, settings)
}

// CreateProfile stores a new profile.
func (s *Service) CreateProfile(ctx context.Context, in ProfileInput) (ProfileDetail, error) {
	if in.Name == nil || in.SourceIDs == nil || in.RoutingID == nil || in.Output == nil || in.Output.Mode == nil {
		return ProfileDetail{}, badRequest("PROFILE_REQUIRED", "name, source_ids, routing_id and output.mode are required")
	}
	profile, err := newProfile(in)
	if err != nil {
		return ProfileDetail{}, err
	}
	if profile.ID == "" {
		generated, err := newID("p")
		if err != nil {
			return ProfileDetail{}, err
		}
		profile.ID = generated
	}
	if err := s.validateProfileDefinition(ctx, profile); err != nil {
		return ProfileDetail{}, err
	}
	if _, err := s.Store.GetProfile(ctx, profile.ID); err == nil {
		return ProfileDetail{}, invalid("PROFILE_EXISTS", "profile "+profile.ID+" already exists")
	} else if !errors.Is(err, store.ErrNotFound) {
		return ProfileDetail{}, err
	}
	if err := s.Store.CreateProfile(ctx, profile); err != nil {
		return ProfileDetail{}, err
	}
	return s.Profile(ctx, profile.ID)
}

// UpdateProfile merges the provided fields over an existing profile.
func (s *Service) UpdateProfile(ctx context.Context, id string, in ProfileInput) (ProfileDetail, error) {
	existing, err := s.Store.GetProfile(ctx, id)
	if err != nil {
		return ProfileDetail{}, err
	}
	if in.ID != nil && strings.TrimSpace(*in.ID) != id {
		return ProfileDetail{}, invalid("PROFILE_ID_IMMUTABLE", "profile id is immutable")
	}
	updated := applyProfilePatch(existing, in)
	if err := s.validateProfileDefinition(ctx, updated); err != nil {
		return ProfileDetail{}, err
	}
	if err := s.Store.UpdateProfile(ctx, updated); err != nil {
		return ProfileDetail{}, err
	}
	return s.Profile(ctx, id)
}

// DeleteProfile deletes a profile; current config and provider rows cascade.
func (s *Service) DeleteProfile(ctx context.Context, id string) error {
	return s.Store.DeleteProfile(ctx, id)
}
