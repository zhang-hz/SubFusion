package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"subfusion/internal/auth"
	"subfusion/internal/domain"
)

func TestSettingsUpdatePartial(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	settings, err := env.service.Settings(ctx)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if settings.DefaultUserAgent != "clash-verge/v2.6.0" || settings.FetchConcurrency != 4 {
		t.Fatalf("defaults = %+v", settings)
	}
	// The deployment defaults match the runtime image contract: the pinned
	// mihomo binary and geodata live under /app.
	if settings.MihomoBinary != "/app/mihomo" || settings.GeodataDir != "/app/geodata" {
		t.Fatalf("deployment defaults = %+v", settings)
	}

	updated, err := env.service.UpdateSettings(ctx, SettingsPatch{
		PublicBaseURL: ptr("https://sub.example.test"),
		DefaultHeaders: ptr(map[string]string{
			"X-Test": "1",
		}),
	})
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if updated.PublicBaseURL != "https://sub.example.test" || updated.DefaultHeaders["X-Test"] != "1" {
		t.Fatalf("updated = %+v", updated)
	}
	if updated.DefaultUserAgent != "clash-verge/v2.6.0" {
		t.Fatalf("unrelated setting changed: %+v", updated)
	}

	if _, err := env.service.UpdateSettings(ctx, SettingsPatch{PublicBaseURL: ptr("ftp://nope")}); err == nil {
		t.Fatalf("invalid public_base_url accepted")
	} else {
		assertKind(t, err, KindInvalid)
	}
	if _, err := env.service.UpdateSettings(ctx, SettingsPatch{FetchConcurrency: ptr(0)}); err == nil {
		t.Fatalf("invalid fetch_concurrency accepted")
	}
	if _, err := env.service.UpdateSettings(ctx, SettingsPatch{MihomoBinary: ptr(filepath.Join(t.TempDir(), "missing-mihomo"))}); err == nil {
		t.Fatalf("missing mihomo binary accepted")
	}
	// A local mihomo binary can still override the image default.
	binary := filepath.Join(t.TempDir(), "mihomo")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatalf("write local mihomo: %v", err)
	}
	overridden, err := env.service.UpdateSettings(ctx, SettingsPatch{MihomoBinary: ptr(binary)})
	if err != nil {
		t.Fatalf("local mihomo override: %v", err)
	}
	if overridden.MihomoBinary != binary {
		t.Fatalf("mihomo override = %q, want %q", overridden.MihomoBinary, binary)
	}
	geodata := filepath.Join(t.TempDir(), "geodata")
	if _, err := env.service.UpdateSettings(ctx, SettingsPatch{GeodataDir: ptr(geodata)}); err != nil {
		t.Fatalf("creatable geodata dir: %v", err)
	}
	if info, err := os.Stat(geodata); err != nil || !info.IsDir() {
		t.Fatalf("geodata dir was not created: %v", err)
	}
}

func TestRotateSubscriptionToken(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSettings(t, func(settings *domain.Settings) { settings.SubscriptionToken = "old-token" })

	token, err := env.service.RotateSubscriptionToken(ctx)
	if err != nil {
		t.Fatalf("RotateSubscriptionToken: %v", err)
	}
	if token == "" || token == "old-token" {
		t.Fatalf("rotated token = %q", token)
	}
	settings, err := env.service.Settings(ctx)
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if settings.SubscriptionToken != token {
		t.Fatalf("stored token = %q, want %q", settings.SubscriptionToken, token)
	}
}

func TestAdminAuthFlow(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	const password = "correct horse battery staple"
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if err := env.store.SetAdminPasswordHash(ctx, hash); err != nil {
		t.Fatalf("SetAdminPasswordHash: %v", err)
	}

	if _, err := env.service.Login(ctx, "wrong password"); err == nil {
		t.Fatalf("wrong password accepted")
	} else {
		assertKind(t, err, KindUnauthorized)
	}
	session, err := env.service.Login(ctx, password)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if session.Token == "" || session.CSRFToken == "" {
		t.Fatalf("session = %+v", session)
	}
	if _, err := env.service.Auth.Verify(ctx, session.Token); err != nil {
		t.Fatalf("Verify: %v", err)
	}

	const newPassword = "another very long password"
	if err := env.service.ChangePassword(ctx, "wrong", newPassword); err == nil {
		t.Fatalf("wrong current password accepted")
	} else {
		assertKind(t, err, KindForbidden)
	}
	if err := env.service.ChangePassword(ctx, password, "short"); err == nil {
		t.Fatalf("weak new password accepted")
	} else {
		assertKind(t, err, KindInvalid)
	}
	if err := env.service.ChangePassword(ctx, password, newPassword); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	// All sessions are invalidated, including the current one.
	if _, err := env.service.Auth.Verify(ctx, session.Token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("old session verified after password change: %v", err)
	}
	if _, err := env.service.Login(ctx, password); err == nil {
		t.Fatalf("old password still valid")
	}
	if _, err := env.service.Login(ctx, newPassword); err != nil {
		t.Fatalf("new password login: %v", err)
	}
}

func TestLoginRateLimited(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	hash, err := auth.HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if err := env.store.SetAdminPasswordHash(ctx, hash); err != nil {
		t.Fatalf("SetAdminPasswordHash: %v", err)
	}
	for i := 0; i < auth.DefaultMaxFailures; i++ {
		if _, err := env.service.Login(ctx, "wrong"); err == nil {
			t.Fatalf("wrong password accepted on attempt %d", i)
		}
	}
	_, err = env.service.Login(ctx, "correct horse battery staple")
	failure := assertKind(t, err, KindRateLimited)
	if failure.Code != "RATE_LIMITED" {
		t.Fatalf("code = %q", failure.Code)
	}
	var rateLimited *auth.RateLimitError
	if !errors.As(failure.Err, &rateLimited) {
		t.Fatalf("rate limit error not preserved: %v", failure.Err)
	}
}

func TestLogoutInvalidatesSession(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	hash, err := auth.HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if err := env.store.SetAdminPasswordHash(ctx, hash); err != nil {
		t.Fatalf("SetAdminPasswordHash: %v", err)
	}
	session, err := env.service.Login(ctx, "correct horse battery staple")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if err := env.service.Logout(ctx, session.Token); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := env.service.Auth.Verify(ctx, session.Token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("session valid after logout: %v", err)
	}
}
