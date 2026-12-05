package server

import (
	"net/http"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

func TestSubscriptionServesFreshWithHeadersAndETag(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)

	recorder := env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("subscription = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/yaml" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := recorder.Header().Get(HeaderSubFusionStatus); got != "fresh" {
		t.Fatalf("status header = %q", got)
	}
	generation := recorder.Header().Get(HeaderSubFusionGeneration)
	if generation == "" {
		t.Fatalf("generation header missing")
	}
	if recorder.Header().Get(HeaderSubFusionGeneratedAt) == "" {
		t.Fatalf("generated-at header missing")
	}
	etag := recorder.Header().Get("ETag")
	if !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag = %q", etag)
	}
	if got := recorder.Header().Get("Last-Modified"); got == "" {
		t.Fatalf("Last-Modified missing")
	}
	if !strings.Contains(recorder.Body.String(), "mixed-port: 7890") {
		t.Fatalf("subscription body = %q", recorder.Body.String())
	}

	// Conditional request: matching ETag returns 304 without a body.
	recorder = env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, map[string]string{
		"If-None-Match": etag,
	})
	if recorder.Code != http.StatusNotModified {
		t.Fatalf("conditional status = %d", recorder.Code)
	}
	if recorder.Body.Len() != 0 {
		t.Fatalf("304 body = %q", recorder.Body.String())
	}
	if recorder.Header().Get("ETag") != etag {
		t.Fatalf("304 misses ETag")
	}

	// Weak ETag and If-Modified-Since also match.
	recorder = env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, map[string]string{
		"If-None-Match": "W/" + etag,
	})
	if recorder.Code != http.StatusNotModified {
		t.Fatalf("weak etag status = %d", recorder.Code)
	}
	lastModified := env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, nil).Header().Get("Last-Modified")
	recorder = env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, map[string]string{
		"If-Modified-Since": lastModified,
	})
	if recorder.Code != http.StatusNotModified {
		t.Fatalf("if-modified-since status = %d", recorder.Code)
	}

	// HEAD returns headers and no body.
	recorder = env.request(http.MethodHead, "/sub/router.yaml?token="+testSubToken, nil, nil)
	if recorder.Code != http.StatusOK || recorder.Body.Len() != 0 {
		t.Fatalf("HEAD = %d body=%q", recorder.Code, recorder.Body.String())
	}
}

func TestSubscriptionAuthorization(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)

	for _, target := range []string{
		"/sub/router.yaml",
		"/sub/router.yaml?token=wrong",
		"/sub/absent.yaml?token=" + testSubToken,
	} {
		recorder := env.request(http.MethodGet, target, nil, nil)
		expected := http.StatusForbidden
		if strings.Contains(target, "absent.yaml") {
			expected = http.StatusNotFound
		}
		if recorder.Code != expected {
			t.Fatalf("%s = %d body=%s", target, recorder.Code, recorder.Body.String())
		}
	}

	// Invalid and missing tokens are indistinguishable regardless of profile.
	for _, target := range []string{"/sub/router.yaml?token=wrong", "/sub/absent.yaml?token=wrong"} {
		recorder := env.request(http.MethodGet, target, nil, nil)
		detail := decodeFailure(t, recorder)
		if detail.Code != "SUB_TOKEN" {
			t.Fatalf("%s envelope = %+v", target, detail)
		}
	}

	// Wrong method keeps the JSON envelope.
	recorder := env.request(http.MethodPost, "/sub/router.yaml?token="+testSubToken, nil, nil)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST subscription = %d", recorder.Code)
	}
}

func TestSubscriptionMalformedPaths(t *testing.T) {
	env := newTestServer(t)
	for _, target := range []string{
		"/sub/",
		"/sub/router",
		"/sub/router.yml?token=" + testSubToken,
		"/sub/a/b.yaml?token=" + testSubToken,
		"/sub/..yaml?token=" + testSubToken,
	} {
		recorder := env.request(http.MethodGet, target, nil, nil)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s = %d", target, recorder.Code)
		}
	}
}

func TestSubscription503WithoutCurrentConfig(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	env.validator.ok = false
	env.validator.diags = domain.Diagnostics{{Severity: domain.SeverityError, Code: "CFG_TYPE", Message: "bad"}}

	recorder := env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, nil)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("subscription without current = %d body=%s", recorder.Code, recorder.Body.String())
	}
	detail := decodeFailure(t, recorder)
	if detail.Code != "SUB_NO_CURRENT" || len(detail.Details) == 0 {
		t.Fatalf("envelope = %+v", detail)
	}
}

func TestSubscriptionStaleFallback(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	// Publish one generation.
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("initial refresh = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var refresh struct {
		Generation string `json:"generation"`
	}
	decodeJSON(t, recorder, &refresh)

	// Break generation; the stored configuration keeps being served as stale.
	env.validator.ok = false
	env.validator.diags = domain.Diagnostics{{Severity: domain.SeverityError, Code: "CFG_TYPE", Message: "bad"}}
	recorder = env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("stale subscription = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get(HeaderSubFusionStatus); got != "stale" {
		t.Fatalf("status header = %q, want stale", got)
	}
	if got := recorder.Header().Get(HeaderSubFusionGeneration); got != refresh.Generation {
		t.Fatalf("generation header = %q, want %q", got, refresh.Generation)
	}
}

func TestSubscriptionWithoutGenerationWiring(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	env.service.Generator = nil
	recorder := env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, nil)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("unwired subscription = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestSubscriptionTokenRotationInvalidatesOldURL(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	if recorder := env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, nil); recorder.Code != http.StatusOK {
		t.Fatalf("initial subscription = %d", recorder.Code)
	}
	recorder := env.authRequest(t, http.MethodPost, "/api/subscription-token/rotate", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("rotate = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var rotated struct {
		SubscriptionToken string `json:"subscription_token"`
	}
	decodeJSON(t, recorder, &rotated)
	if rotated.SubscriptionToken == "" || rotated.SubscriptionToken == testSubToken {
		t.Fatalf("rotated token = %q", rotated.SubscriptionToken)
	}
	if recorder := env.request(http.MethodGet, "/sub/router.yaml?token="+testSubToken, nil, nil); recorder.Code != http.StatusForbidden {
		t.Fatalf("old token subscription = %d", recorder.Code)
	}
	if recorder := env.request(http.MethodGet, "/sub/router.yaml?token="+rotated.SubscriptionToken, nil, nil); recorder.Code != http.StatusOK {
		t.Fatalf("new token subscription = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestProviderEndpoint(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeProviders)
	recorder := env.authRequest(t, http.MethodPost, "/api/profiles/router/refresh", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("refresh = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var refresh struct {
		Generation string `json:"generation"`
	}
	decodeJSON(t, recorder, &refresh)

	target := "/p/router/" + refresh.Generation + "/vpn1.yaml?token=" + testSubToken
	recorder = env.request(http.MethodGet, target, nil, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("provider = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/yaml" {
		t.Fatalf("provider Content-Type = %q", got)
	}
	if recorder.Header().Get("ETag") == "" {
		t.Fatalf("provider ETag missing")
	}
	if !strings.Contains(recorder.Body.String(), "proxies:") {
		t.Fatalf("provider body = %q", recorder.Body.String())
	}
	// Conditional provider request.
	etag := recorder.Header().Get("ETag")
	if recorder := env.request(http.MethodGet, target, nil, map[string]string{"If-None-Match": etag}); recorder.Code != http.StatusNotModified {
		t.Fatalf("provider conditional = %d", recorder.Code)
	}

	// Old generation and unknown source are not found.
	oldGeneration := "/p/router/g0123456789abcdef/vpn1.yaml?token=" + testSubToken
	if recorder := env.request(http.MethodGet, oldGeneration, nil, nil); recorder.Code != http.StatusNotFound {
		t.Fatalf("old generation provider = %d", recorder.Code)
	}
	unknownSource := "/p/router/" + refresh.Generation + "/absent.yaml?token=" + testSubToken
	if recorder := env.request(http.MethodGet, unknownSource, nil, nil); recorder.Code != http.StatusNotFound {
		t.Fatalf("unknown source provider = %d", recorder.Code)
	}
	// Invalid token is forbidden before any existence disclosure.
	badToken := "/p/router/" + refresh.Generation + "/vpn1.yaml?token=wrong"
	if recorder := env.request(http.MethodGet, badToken, nil, nil); recorder.Code != http.StatusForbidden {
		t.Fatalf("bad token provider = %d", recorder.Code)
	}
	// Malformed provider paths are 404.
	for _, malformed := range []string{
		"/p/router/" + refresh.Generation + "/vpn1.yml?token=" + testSubToken,
		"/p/router/" + refresh.Generation + "/vpn1.yaml/extra?token=" + testSubToken,
		"/p/router/vpn1.yaml?token=" + testSubToken,
	} {
		if recorder := env.request(http.MethodGet, malformed, nil, nil); recorder.Code != http.StatusNotFound {
			t.Fatalf("%s = %d", malformed, recorder.Code)
		}
	}
}

func TestProviderEndpointWithoutWiring(t *testing.T) {
	env := newTestServer(t)
	// A provider request for an unknown profile resolves to 404 even without
	// generation wiring because the token is valid.
	recorder := env.request(http.MethodGet, "/p/absent/g0123456789abcdef/vpn1.yaml?token="+testSubToken, nil, nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("unwired provider = %d", recorder.Code)
	}
}

func TestSubscriptionURLsUseConfiguredPublicBaseURL(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.PublicBaseURL = "https://sub.example.test"
	})
	recorder := env.authRequest(t, http.MethodGet, "/api/profiles/router", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("profile = %d", recorder.Code)
	}
	want := "https://sub.example.test/sub/router.yaml?token=" + testSubToken
	if !strings.Contains(recorder.Body.String(), want) {
		t.Fatalf("profile body misses subscription url %q: %s", want, recorder.Body.String())
	}
}
