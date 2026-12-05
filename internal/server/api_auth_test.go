package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestLoginMeLogoutFlow(t *testing.T) {
	env := newTestServer(t)
	cookie, csrf := env.login(t)

	// /auth/me returns the session and its CSRF token.
	recorder := env.request(http.MethodGet, "/api/auth/me", nil, map[string]string{
		"Cookie": cookie.Name + "=" + cookie.Value,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("me status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var me struct {
		Authenticated bool   `json:"authenticated"`
		CSRFToken     string `json:"csrf_token"`
		ExpiresAt     string `json:"expires_at"`
	}
	decodeJSON(t, recorder, &me)
	if !me.Authenticated || me.CSRFToken != csrf || me.ExpiresAt == "" {
		t.Fatalf("me = %+v", me)
	}

	// Logout requires the CSRF header and invalidates the session.
	recorder = env.request(http.MethodPost, "/api/auth/logout", nil, map[string]string{
		"Cookie":       cookie.Name + "=" + cookie.Value,
		testCSRFHeader: csrf,
	})
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	cleared := recorder.Result().Cookies()
	if len(cleared) == 0 || cleared[0].MaxAge != -1 {
		t.Fatalf("logout did not clear the cookie: %+v", cleared)
	}
	recorder = env.request(http.MethodGet, "/api/auth/me", nil, map[string]string{
		"Cookie": cookie.Name + "=" + cookie.Value,
	})
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("me after logout = %d", recorder.Code)
	}
}

func TestAdminAuthErrors(t *testing.T) {
	env := newTestServer(t)

	// Wrong password.
	body, _ := json.Marshal(map[string]string{"password": "nope"})
	recorder := env.request(http.MethodPost, "/api/auth/login", body, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if detail := decodeFailure(t, recorder); detail.Code != "AUTH_INVALID" {
		t.Fatalf("envelope = %+v", detail)
	}

	// Unknown field rejected with 400.
	body, _ = json.Marshal(map[string]any{"password": env.password, "extra": true})
	recorder = env.request(http.MethodPost, "/api/auth/login", body, nil)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d body=%s", recorder.Code, recorder.Body.String())
	}

	// Missing session.
	recorder = env.request(http.MethodGet, "/api/sources", nil, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("missing session = %d", recorder.Code)
	}

	// Missing CSRF on a mutation.
	cookie, _ := env.login(t)
	recorder = env.request(http.MethodPost, "/api/sources", []byte(`{"name":"x","content":"proxies: []"}`), map[string]string{
		"Cookie": cookie.Name + "=" + cookie.Value,
	})
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("missing csrf = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if detail := decodeFailure(t, recorder); detail.Code != "CSRF_INVALID" {
		t.Fatalf("csrf envelope = %+v", detail)
	}

	// Wrong CSRF.
	recorder = env.request(http.MethodPost, "/api/sources", []byte(`{"name":"x","content":"proxies: []"}`), map[string]string{
		"Cookie":       cookie.Name + "=" + cookie.Value,
		testCSRFHeader: "wrong",
	})
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("wrong csrf = %d", recorder.Code)
	}

	// Unknown admin path and wrong method keep the JSON envelope.
	recorder = env.request(http.MethodGet, "/api/nope", nil, nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("unknown api path = %d", recorder.Code)
	}
	if detail := decodeFailure(t, recorder); detail.Code != CodeNotFound {
		t.Fatalf("unknown path envelope = %+v", detail)
	}
	recorder = env.request(http.MethodPut, "/api/auth/me", nil, nil)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method = %d", recorder.Code)
	}
	if allow := recorder.Header().Get("Allow"); !strings.Contains(allow, "GET") {
		t.Fatalf("Allow = %q", allow)
	}
}

func TestChangePassword(t *testing.T) {
	env := newTestServer(t)
	cookie, csrf := env.login(t)
	headers := map[string]string{
		"Cookie":       cookie.Name + "=" + cookie.Value,
		testCSRFHeader: csrf,
	}

	body, _ := json.Marshal(map[string]string{"current_password": "wrong", "new_password": "a very long new password"})
	recorder := env.request(http.MethodPost, "/api/auth/password", body, headers)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("wrong current password = %d body=%s", recorder.Code, recorder.Body.String())
	}

	body, _ = json.Marshal(map[string]string{"current_password": env.password, "new_password": "short"})
	recorder = env.request(http.MethodPost, "/api/auth/password", body, headers)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("weak password = %d body=%s", recorder.Code, recorder.Body.String())
	}

	const newPassword = "a sufficiently long new password"
	body, _ = json.Marshal(map[string]string{"current_password": env.password, "new_password": newPassword})
	recorder = env.request(http.MethodPost, "/api/auth/password", body, headers)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("password change = %d body=%s", recorder.Code, recorder.Body.String())
	}
	env.password = newPassword
	env.login(t)

	// The old password no longer authenticates.
	oldBody, _ := json.Marshal(map[string]string{"password": testAdminPassword})
	recorder = env.request(http.MethodPost, "/api/auth/login", oldBody, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("old password login = %d", recorder.Code)
	}
}

func TestLoginRateLimited(t *testing.T) {
	env := newTestServer(t)
	body, _ := json.Marshal(map[string]string{"password": "wrong"})
	for i := 0; i < 5; i++ {
		recorder := env.request(http.MethodPost, "/api/auth/login", body, nil)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d body=%s", i, recorder.Code, recorder.Body.String())
		}
	}
	recorder := env.request(http.MethodPost, "/api/auth/login", body, nil)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("locked login = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Retry-After") == "" {
		t.Fatalf("Retry-After header missing")
	}
	if detail := decodeFailure(t, recorder); detail.Code != "RATE_LIMITED" {
		t.Fatalf("envelope = %+v", detail)
	}
}

func TestPayloadTooLarge(t *testing.T) {
	env := newTestServer(t)
	env.server.MaxBodyBytes = 64
	handler := env.server.Handler()
	cookie, csrf := env.loginWithHandler(t, handler)
	payload := []byte(`{"name":"` + strings.Repeat("x", 200) + `","content":"proxies: []"}`)
	request := newRequest(http.MethodPost, "/api/sources", payload, map[string]string{
		"Cookie":       cookie.Name + "=" + cookie.Value,
		testCSRFHeader: csrf,
	})
	recorder := newRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if detail := decodeFailure(t, recorder); detail.Code != CodePayloadTooLarge {
		t.Fatalf("envelope = %+v", detail)
	}
}

func TestHealthAndStaticStillServe(t *testing.T) {
	env := newTestServer(t)
	recorder := env.request(http.MethodGet, "/healthz", nil, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("healthz = %d", recorder.Code)
	}
	// Unknown non-API path falls back to the SPA directory; the temporary web
	// directory has no index.html, so it reports 404 with the envelope.
	recorder = env.request(http.MethodGet, "/profiles/router", nil, nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("static fallback = %d", recorder.Code)
	}
}

func TestRootAPIAndUnknownPathsUseEnvelope(t *testing.T) {
	env := newTestServer(t)
	for _, target := range []string{"/api", "/api/", "/api/unknown"} {
		recorder := env.request(http.MethodGet, target, nil, nil)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s = %d", target, recorder.Code)
		}
		if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
			t.Fatalf("%s Content-Type = %q", target, got)
		}
		if detail := decodeFailure(t, recorder); detail.Code != CodeNotFound {
			t.Fatalf("%s envelope = %+v", target, detail)
		}
	}
}
