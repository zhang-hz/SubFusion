package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

// storedBase returns the persisted raw base of one profile.
func storedBase(t *testing.T, env *testServer, id string) string {
	t.Helper()
	profile, err := env.store.GetProfile(context.Background(), id)
	if err != nil {
		t.Fatalf("GetProfile(%s): %v", id, err)
	}
	return profile.BaseYAML
}

// setStoredBase writes a raw base directly to the store, bypassing profile
// create/update validation so legacy bases can be tested.
func setStoredBase(t *testing.T, env *testServer, id, base string) {
	t.Helper()
	profile, err := env.store.GetProfile(context.Background(), id)
	if err != nil {
		t.Fatalf("GetProfile(%s): %v", id, err)
	}
	profile.BaseYAML = base
	if err := env.store.UpdateProfile(context.Background(), profile); err != nil {
		t.Fatalf("UpdateProfile(%s): %v", id, err)
	}
}

func TestProfileBaseAPIGetAndPatch(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	// Seed an unknown top-level section and unknown DNS/GeoIP subkeys.
	initial := `# user base comment
mixed-port: 7891
alpha-section:
  keep: true
dns:
  cache-max-size: 2048
  fallback-filter:
    geosite:
      - cn
geox-url:
  custom: https://geo.example.test/custom.dat
`
	setStoredBase(t, env, "router", initial)

	recorder := env.authRequest(t, http.MethodGet, "/api/profiles/router/base", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET base = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var getView struct {
		ProfileID string `json:"profile_id"`
		Base      string `json:"base"`
		DNS       struct {
			Effective map[string]any `json:"effective"`
			Overrides map[string]any `json:"overrides"`
			Defaults  map[string]any `json:"defaults"`
		} `json:"dns"`
		GeoIP struct {
			Effective map[string]any `json:"effective"`
			Overrides map[string]any `json:"overrides"`
		} `json:"geoip"`
		ManagedDNS struct {
			Keys    []string `json:"keys"`
			Ignored []string `json:"ignored"`
		} `json:"managed_dns"`
	}
	decodeJSON(t, recorder, &getView)
	if getView.ProfileID != "router" || getView.Base != initial {
		t.Fatalf("GET view header = %+v", getView)
	}
	if len(getView.DNS.Defaults) == 0 || getView.DNS.Effective["enable"] != true {
		t.Fatalf("GET dns view = %+v", getView.DNS)
	}
	for _, managed := range []string{"proxy-server-nameserver", "proxy-server-nameserver-policy"} {
		for _, part := range []map[string]any{getView.DNS.Effective, getView.DNS.Overrides, getView.DNS.Defaults} {
			if _, present := part[managed]; present {
				t.Fatalf("GET dns view exposes %s", managed)
			}
		}
	}
	if len(getView.ManagedDNS.Keys) != 2 || len(getView.ManagedDNS.Ignored) != 0 {
		t.Fatalf("GET managed_dns = %+v", getView.ManagedDNS)
	}
	geox, _ := getView.GeoIP.Effective["geox-url"].(map[string]any)
	if geox == nil {
		t.Fatalf("effective geox-url missing: %+v", getView.GeoIP.Effective)
	}
	// Unknown subkeys are not part of the editable view; they stay in raw.
	if _, exposed := geox["custom"]; exposed {
		t.Fatalf("unknown geox-url subkey exposed in effective view: %v", geox)
	}

	patchBody := []byte(`{
		"dns": {
			"nameserver": ["https://doh.base.example.test/dns-query"],
			"fallback": ["https://doh.fallback.example.test/dns-query"],
			"fake-ip-filter": ["+.lan", "*.local", "+.custom.test"],
			"respect-rules": true,
			"fallback-filter": {"geoip": false, "geoip-code": "US", "ipcidr": ["203.0.113.0/24"]},
			"nameserver-policy": {"example.test": ["https://doh.policy.example.test/dns-query"]}
		},
		"geoip": {
			"geodata-mode": true,
			"geodata-loader": "standard",
			"geo-auto-update": true,
			"geo-update-interval": 12,
			"geox-url": {"geoip": "https://geo.example.test/geoip.dat", "mmdb": "https://geo.example.test/geoip.metadb"}
		}
	}`)
	recorder = env.authRequest(t, http.MethodPatch, "/api/profiles/router/base", patchBody)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PATCH base = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var view struct {
		Base string `json:"base"`
		DNS  struct {
			Effective struct {
				Enable           bool                `json:"enable"`
				RespectRules     bool                `json:"respect-rules"`
				Nameserver       []string            `json:"nameserver"`
				Fallback         []string            `json:"fallback"`
				FakeIPFilter     []string            `json:"fake-ip-filter"`
				FallbackFilter   map[string]any      `json:"fallback-filter"`
				NameserverPolicy map[string][]string `json:"nameserver-policy"`
			} `json:"effective"`
			Overrides map[string]any `json:"overrides"`
		} `json:"dns"`
		GeoIP struct {
			Effective struct {
				GeodataMode       bool           `json:"geodata-mode"`
				GeodataLoader     string         `json:"geodata-loader"`
				GeoAutoUpdate     bool           `json:"geo-auto-update"`
				GeoUpdateInterval int            `json:"geo-update-interval"`
				GeoXURL           map[string]any `json:"geox-url"`
			} `json:"effective"`
		} `json:"geoip"`
	}
	decodeJSON(t, recorder, &view)
	if !view.DNS.Effective.RespectRules || len(view.DNS.Effective.Nameserver) != 1 ||
		len(view.DNS.Effective.Fallback) != 1 {
		t.Fatalf("patched dns effective = %+v", view.DNS.Effective)
	}
	if view.DNS.Effective.FallbackFilter["geoip"] != false || view.DNS.Effective.FallbackFilter["geoip-code"] != "US" {
		t.Fatalf("patched fallback-filter = %+v", view.DNS.Effective.FallbackFilter)
	}
	if got := view.DNS.Effective.NameserverPolicy["example.test"]; len(got) != 1 {
		t.Fatalf("patched nameserver-policy = %+v", view.DNS.Effective.NameserverPolicy)
	}
	if !view.GeoIP.Effective.GeodataMode || view.GeoIP.Effective.GeodataLoader != "standard" ||
		!view.GeoIP.Effective.GeoAutoUpdate || view.GeoIP.Effective.GeoUpdateInterval != 12 {
		t.Fatalf("patched geoip effective = %+v", view.GeoIP.Effective)
	}
	if view.GeoIP.Effective.GeoXURL["geoip"] != "https://geo.example.test/geoip.dat" {
		t.Fatalf("patched geox-url = %+v", view.GeoIP.Effective.GeoXURL)
	}

	// Unknown fields and existing sections survive; structured saves update the
	// Raw profile state.
	for _, needle := range []string{
		"# user base comment",
		"alpha-section:",
		"keep: true",
		"cache-max-size: 2048",
		"geosite:",
		"custom: https://geo.example.test/custom.dat",
		"respect-rules: true",
		"geo-auto-update: true",
	} {
		if !strings.Contains(view.Base, needle) {
			t.Fatalf("PATCH response base misses %q:\n%s", needle, view.Base)
		}
	}
	if got := storedBase(t, env, "router"); got != view.Base {
		t.Fatalf("stored base differs from PATCH response")
	}

	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/router", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET profile = %d", recorder.Code)
	}
	var profile struct {
		Base string `json:"base"`
	}
	decodeJSON(t, recorder, &profile)
	if profile.Base != view.Base {
		t.Fatalf("profile detail base out of sync with base PATCH")
	}

	// Null deletes the override and reverts to the template/default.
	recorder = env.authRequest(t, http.MethodPatch, "/api/profiles/router/base",
		[]byte(`{"dns":{"respect-rules":null},"geoip":{"geo-auto-update":null}}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("PATCH null = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var afterNull struct {
		Base string `json:"base"`
		DNS  struct {
			Effective struct {
				RespectRules bool `json:"respect-rules"`
			} `json:"effective"`
		} `json:"dns"`
		GeoIP struct {
			Effective struct {
				GeoAutoUpdate bool `json:"geo-auto-update"`
			} `json:"effective"`
		} `json:"geoip"`
	}
	decodeJSON(t, recorder, &afterNull)
	if strings.Contains(afterNull.Base, "respect-rules") || strings.Contains(afterNull.Base, "geo-auto-update") {
		t.Fatalf("null did not delete overrides:\n%s", afterNull.Base)
	}
	if afterNull.DNS.Effective.RespectRules || afterNull.GeoIP.Effective.GeoAutoUpdate {
		t.Fatalf("null did not revert effective values: %+v", afterNull)
	}
}

func TestProfileBaseAPIAllowsEmptyGeoIPCodeWhenGeoIPDisabled(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)

	recorder := env.authRequest(t, http.MethodPatch, "/api/profiles/router/base",
		[]byte(`{"dns":{"fallback-filter":{"geoip":false,"geoip-code":""}}}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("PATCH base = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var view struct {
		Base string `json:"base"`
		DNS  struct {
			Effective struct {
				FallbackFilter map[string]any `json:"fallback-filter"`
			} `json:"effective"`
			Overrides struct {
				FallbackFilter map[string]any `json:"fallback-filter"`
			} `json:"overrides"`
		} `json:"dns"`
	}
	decodeJSON(t, recorder, &view)
	if view.DNS.Effective.FallbackFilter["geoip"] != false ||
		view.DNS.Effective.FallbackFilter["geoip-code"] != "" {
		t.Fatalf("effective fallback-filter = %+v", view.DNS.Effective.FallbackFilter)
	}
	if view.DNS.Overrides.FallbackFilter["geoip-code"] != "" {
		t.Fatalf("override fallback-filter = %+v", view.DNS.Overrides.FallbackFilter)
	}
	if !strings.Contains(view.Base, `geoip-code: ""`) {
		t.Fatalf("empty geoip-code not stored in base:\n%s", view.Base)
	}

	// Enabling geoip again requires a non-empty geoip-code.
	recorder = env.authRequest(t, http.MethodPatch, "/api/profiles/router/base",
		[]byte(`{"dns":{"fallback-filter":{"geoip":true}}}`))
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH base = %d body=%s", recorder.Code, recorder.Body.String())
	}
	failure := decodeFailure(t, recorder)
	if failure.Code != "BASE_INVALID" {
		t.Fatalf("failure code = %q", failure.Code)
	}
	found := false
	for _, detail := range failure.Details {
		if detail.Location["field"] == "dns.fallback-filter.geoip-code" {
			found = true
		}
	}
	if !found {
		t.Fatalf("failure details = %+v", failure.Details)
	}
	// The rejected patch left the stored base unchanged.
	if got := storedBase(t, env, "router"); !strings.Contains(got, `geoip-code: ""`) {
		t.Fatalf("rejected patch modified base:\n%s", got)
	}
}

func TestProfileBaseAPIManagedDNSRejected(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)

	// Base PATCH carrying either managed key is rejected with BASE_MANAGED_DNS.
	for name, body := range map[string]string{
		"nameserver": `{"dns":{"proxy-server-nameserver":["1.1.1.1"]}}`,
		"policy":     `{"dns":{"proxy-server-nameserver-policy":{"node.example.test":["6.6.6.6"]}}}`,
		"null":       `{"dns":{"proxy-server-nameserver":null}}`,
	} {
		t.Run("base patch "+name, func(t *testing.T) {
			recorder := env.authRequest(t, http.MethodPatch, "/api/profiles/router/base", []byte(body))
			if recorder.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
			}
			failure := decodeFailure(t, recorder)
			if failure.Code != "BASE_MANAGED_DNS" {
				t.Fatalf("code = %q, want BASE_MANAGED_DNS", failure.Code)
			}
			if len(failure.Details) == 0 || failure.Details[0].Code != "BASE_MANAGED_DNS" {
				t.Fatalf("details = %+v", failure.Details)
			}
			if !strings.Contains(failure.Details[0].Message, "generated from sources") {
				t.Fatalf("detail message = %q", failure.Details[0].Message)
			}
		})
	}
	if got := storedBase(t, env, "router"); got != "" {
		t.Fatalf("rejected base PATCH modified storage: %q", got)
	}

	// Raw save on profile update.
	rawBody, _ := json.Marshal(map[string]any{
		"base": "dns:\n  proxy-server-nameserver: [1.1.1.1]\n",
	})
	recorder := env.authRequest(t, http.MethodPatch, "/api/profiles/router", rawBody)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("raw save = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if failure := decodeFailure(t, recorder); failure.Code != "BASE_MANAGED_DNS" {
		t.Fatalf("raw save code = %q", failure.Code)
	}
	if got := storedBase(t, env, "router"); got != "" {
		t.Fatalf("rejected raw save modified storage: %q", got)
	}

	// Profile create carrying either managed key.
	createBody, _ := json.Marshal(map[string]any{
		"id":         "router2",
		"name":       "Router2",
		"source_ids": []string{"vpn1"},
		"routing_id": "rt",
		"output":     map[string]any{"mode": "inline"},
		"base":       "dns:\n  proxy-server-nameserver-policy:\n    node.example.test: [6.6.6.6]\n",
	})
	recorder = env.authRequest(t, http.MethodPost, "/api/profiles", createBody)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if failure := decodeFailure(t, recorder); failure.Code != "BASE_MANAGED_DNS" {
		t.Fatalf("create code = %q", failure.Code)
	}

	// A legacy stored base is reported as ignored on GET and blocks a
	// structured PATCH instead of silently dropping the managed fields.
	legacy := "dns:\n  nameserver: [https://doh.base.example.test/dns-query]\n  proxy-server-nameserver: [1.1.1.1]\n  proxy-server-nameserver-policy:\n    node.example.test: [6.6.6.6]\n"
	setStoredBase(t, env, "router", legacy)
	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/router/base", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("legacy GET base = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var view struct {
		Base       string `json:"base"`
		ManagedDNS struct {
			Ignored []string `json:"ignored"`
		} `json:"managed_dns"`
	}
	decodeJSON(t, recorder, &view)
	if len(view.ManagedDNS.Ignored) != 2 || view.Base != legacy {
		t.Fatalf("legacy view = %+v", view)
	}
	recorder = env.authRequest(t, http.MethodPatch, "/api/profiles/router/base", []byte(`{"dns":{"respect-rules":true}}`))
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("legacy PATCH = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if failure := decodeFailure(t, recorder); failure.Code != "BASE_MANAGED_DNS" {
		t.Fatalf("legacy PATCH code = %q", failure.Code)
	}
	if got := storedBase(t, env, "router"); got != legacy {
		t.Fatalf("legacy base modified by rejected patch")
	}
}

func TestProfileBaseAPIValidation(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)

	cases := []struct {
		name   string
		method string
		body   string
		status int
		code   string
	}{
		{
			name:   "invalid enhanced mode",
			method: http.MethodPatch,
			body:   `{"dns":{"enhanced-mode":"bogus"}}`,
			status: http.StatusUnprocessableEntity,
			code:   "BASE_INVALID",
		},
		{
			name:   "invalid geoip url",
			method: http.MethodPatch,
			body:   `{"geoip":{"geox-url":{"geoip":"ftp://geo.example.test/geoip.dat"}}}`,
			status: http.StatusUnprocessableEntity,
			code:   "BASE_INVALID",
		},
		{
			name:   "dns null section",
			method: http.MethodPatch,
			body:   `{"dns":null}`,
			status: http.StatusUnprocessableEntity,
			code:   "BASE_INVALID",
		},
		{
			name:   "unknown dns field",
			method: http.MethodPatch,
			body:   `{"dns":{"bogus":true}}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "missing body",
			method: http.MethodPatch,
			body:   ``,
			status: http.StatusBadRequest,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var body []byte
			if test.body != "" {
				body = []byte(test.body)
			}
			recorder := env.authRequest(t, test.method, "/api/profiles/router/base", body)
			if recorder.Code != test.status {
				t.Fatalf("status = %d, want %d body=%s", recorder.Code, test.status, recorder.Body.String())
			}
			if test.code != "" {
				if failure := decodeFailure(t, recorder); failure.Code != test.code {
					t.Fatalf("code = %q, want %q", failure.Code, test.code)
				}
			}
		})
	}
	if got := storedBase(t, env, "router"); got != "" {
		t.Fatalf("invalid patches modified storage: %q", got)
	}

	// Missing profile returns 404; GET requires a session.
	recorder := env.authRequest(t, http.MethodGet, "/api/profiles/absent/base", nil)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("missing profile GET = %d", recorder.Code)
	}
	cookie, _ := env.login(t)
	recorder = env.request(http.MethodGet, "/api/profiles/router/base", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if recorder.Code != http.StatusOK {
		t.Fatalf("authenticated GET = %d", recorder.Code)
	}
	recorder = env.request(http.MethodGet, "/api/profiles/router/base", nil, nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET = %d", recorder.Code)
	}
	recorder = env.request(http.MethodPatch, "/api/profiles/router/base", []byte(`{}`), map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("PATCH without CSRF = %d", recorder.Code)
	}
}

// TestProfileBaseAPIStoredInvalidBase ensures a legacy malformed base fails the
// Base API with a truthful diagnostic instead of returning fabricated defaults.
func TestProfileBaseAPIStoredInvalidBase(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	setStoredBase(t, env, "router", "dns:\n  enable: [broken\n")

	recorder := env.authRequest(t, http.MethodGet, "/api/profiles/router/base", nil)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("GET invalid base = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if failure := decodeFailure(t, recorder); failure.Code != "BASE_INVALID" {
		t.Fatalf("code = %q, want BASE_INVALID", failure.Code)
	}
	// Raw profile reads still work so the user can repair it.
	recorder = env.authRequest(t, http.MethodGet, "/api/profiles/router", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET profile = %d", recorder.Code)
	}
}

// TestProfileBaseMethodNotAllowed ensures the base path keeps the JSON envelope
// and Allow header for unsupported methods.
func TestProfileBaseMethodNotAllowed(t *testing.T) {
	env := newTestServer(t)
	env.seedBasicProfile(t, domain.OutputModeInline)
	cookie, _ := env.login(t)
	recorder := env.request(http.MethodDelete, "/api/profiles/router/base", nil, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE base = %d", recorder.Code)
	}
	if allow := recorder.Header().Get("Allow"); !strings.Contains(allow, "PATCH") || !strings.Contains(allow, "GET") {
		t.Fatalf("Allow = %q", allow)
	}
}
