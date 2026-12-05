package app

import (
	"context"
	"fmt"
	"os"
	"strings"

	"subfusion/internal/auth"
	"subfusion/internal/domain"
)

// Settings returns the current runtime settings.
func (s *Service) Settings(ctx context.Context) (domain.Settings, error) {
	return s.settingsSnapshot(ctx)
}

// applySettingsPatch merges a partial settings update over the current values.
func applySettingsPatch(settings domain.Settings, patch SettingsPatch) domain.Settings {
	if patch.PublicBaseURL != nil {
		settings.PublicBaseURL = strings.TrimSpace(*patch.PublicBaseURL)
	}
	if patch.DefaultUserAgent != nil {
		settings.DefaultUserAgent = *patch.DefaultUserAgent
	}
	if patch.DefaultHeaders != nil {
		settings.DefaultHeaders = *patch.DefaultHeaders
	}
	if patch.FetchTimeoutMS != nil {
		settings.FetchTimeoutMS = *patch.FetchTimeoutMS
	}
	if patch.FetchMaxBodyBytes != nil {
		settings.FetchMaxBodyBytes = *patch.FetchMaxBodyBytes
	}
	if patch.FetchConcurrency != nil {
		settings.FetchConcurrency = *patch.FetchConcurrency
	}
	if patch.AllowPrivateSources != nil {
		settings.AllowPrivateSources = *patch.AllowPrivateSources
	}
	if patch.GitHubMirrorPrefix != nil {
		settings.GitHubMirrorPrefix = strings.TrimSpace(*patch.GitHubMirrorPrefix)
	}
	// A present patch always replaces the whole scope: a nil element list is an
	// explicit empty list ("mirror nothing") and never falls back to defaults.
	if patch.GitHubMirrorTargets != nil {
		settings.GitHubMirrorTargets = append([]string{}, *patch.GitHubMirrorTargets...)
	}
	if patch.MihomoBinary != nil {
		settings.MihomoBinary = strings.TrimSpace(*patch.MihomoBinary)
	}
	if patch.MihomoTimeoutMS != nil {
		settings.MihomoTimeoutMS = *patch.MihomoTimeoutMS
	}
	if patch.GeodataDir != nil {
		settings.GeodataDir = strings.TrimSpace(*patch.GeodataDir)
	}
	if patch.SessionTTLSeconds != nil {
		settings.SessionTTLSeconds = *patch.SessionTTLSeconds
	}
	return settings
}

// validateSettingsPaths checks the filesystem constraints of changed settings:
// the mihomo binary must exist and the geodata directory must exist or be
// creatable. Only fields present in the patch are checked so unrelated updates
// are not blocked by defaults that are deployed separately.
func validateSettingsPaths(patch SettingsPatch, settings domain.Settings) error {
	if patch.MihomoBinary != nil && settings.MihomoBinary != "" {
		info, err := os.Stat(settings.MihomoBinary)
		if err != nil || info.IsDir() {
			return invalid("MIHOMO_BINARY", "mihomo_binary does not point to an existing file")
		}
	}
	if patch.GeodataDir != nil && settings.GeodataDir != "" {
		info, err := os.Stat(settings.GeodataDir)
		if err != nil {
			if mkErr := os.MkdirAll(settings.GeodataDir, 0o750); mkErr != nil {
				return invalid("GEODATA_DIR", "geodata_dir does not exist and cannot be created")
			}
		} else if !info.IsDir() {
			return invalid("GEODATA_DIR", "geodata_dir is not a directory")
		}
	}
	return nil
}

// UpdateSettings applies a partial settings update and returns the merged view.
func (s *Service) UpdateSettings(ctx context.Context, patch SettingsPatch) (domain.Settings, error) {
	current, err := s.settingsSnapshot(ctx)
	if err != nil {
		return domain.Settings{}, err
	}
	merged := applySettingsPatch(current, patch)
	if err := merged.Normalize(); err != nil {
		return domain.Settings{}, invalid("SETTINGS_INVALID", "settings are invalid",
			errDiagnostic("CFG_SETTINGS", domain.ScopeRender, err.Error()))
	}
	if err := merged.Validate(); err != nil {
		return domain.Settings{}, invalid("SETTINGS_INVALID", "settings are invalid",
			errDiagnostic("CFG_SETTINGS", domain.ScopeRender, err.Error()))
	}
	if err := validateSettingsPaths(patch, merged); err != nil {
		return domain.Settings{}, err
	}
	if err := s.Store.PutSettings(ctx, merged); err != nil {
		return domain.Settings{}, err
	}
	return merged, nil
}

// RotateSubscriptionToken replaces the instance-wide token. Every old
// subscription/provider URL stops working immediately; no grace period exists.
func (s *Service) RotateSubscriptionToken(ctx context.Context) (domain.SubscriptionToken, error) {
	settings, err := s.settingsSnapshot(ctx)
	if err != nil {
		return "", err
	}
	token, err := auth.NewToken()
	if err != nil {
		return "", fmt.Errorf("app: generate subscription token: %w", err)
	}
	settings.SubscriptionToken = domain.SubscriptionToken(token)
	if err := s.Store.PutSettings(ctx, settings); err != nil {
		return "", err
	}
	return settings.SubscriptionToken, nil
}
