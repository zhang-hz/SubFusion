package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"subfusion/internal/app"
	"subfusion/internal/auth"
)

// apiHandler serves /api/*. All admin routes require a session; mutating
// methods additionally require the session-bound CSRF token.
type apiHandler struct {
	service *app.Service
	auth    *auth.Auth
	logger  *slog.Logger
	maxBody int64
	mux     *http.ServeMux
}

// newAPIHandler builds the admin API handler rooted at /api.
func newAPIHandler(s *Server) http.Handler {
	maxBody := s.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = DefaultMaxBodyBytes
	}
	handler := &apiHandler{
		service: s.App,
		auth:    s.Auth,
		logger:  s.logger(),
		maxBody: maxBody,
		mux:     http.NewServeMux(),
	}
	handler.routes()
	return handler
}

// routes registers the documented admin API surface. Method dispatching happens
// inside each path handler so 405 responses keep the JSON error envelope.
func (h *apiHandler) routes() {
	m := h.mux
	m.HandleFunc("/api/auth/login", h.handleLogin)
	m.HandleFunc("/api/auth/logout", h.handleLogout)
	m.HandleFunc("/api/auth/me", h.handleMe)
	m.HandleFunc("/api/auth/password", h.handlePassword)
	m.HandleFunc("/api/subscription-token/rotate", h.handleRotateToken)

	m.HandleFunc("/api/settings", h.handleSettings)

	m.HandleFunc("/api/sources", h.handleSources)
	m.HandleFunc("/api/sources/test", h.handleSourceTest)
	m.HandleFunc("/api/sources/{id}", h.handleSource)
	m.HandleFunc("/api/sources/{id}/fetch", h.handleSourceFetch)

	m.HandleFunc("/api/routings", h.handleRoutings)
	m.HandleFunc("/api/routings/import/preview", h.handleImportPreview)
	m.HandleFunc("/api/routings/{id}", h.handleRouting)
	m.HandleFunc("/api/routings/{id}/test-group", h.handleGroupTest)
	m.HandleFunc("/api/routings/{id}/refresh", h.handleRoutingRefresh)

	m.HandleFunc("/api/profiles", h.handleProfiles)
	m.HandleFunc("/api/profiles/{id}", h.handleProfile)
	m.HandleFunc("/api/profiles/{id}/base", h.handleProfileBase)
	m.HandleFunc("/api/profiles/{id}/dns", h.handleProfileDNS)
	m.HandleFunc("/api/profiles/{id}/preview", h.handleProfilePreview)
	m.HandleFunc("/api/profiles/{id}/refresh", h.handleProfileRefresh)

	m.HandleFunc("/api/rulesets/pending", h.handleRulesetPending)
	m.HandleFunc("/api/rulesets/{rulesetId}/diff", h.handleRulesetDiff)
	m.HandleFunc("/api/rulesets/{rulesetId}/approve", h.handleRulesetApprove)
	m.HandleFunc("/api/rulesets/{rulesetId}/reject", h.handleRulesetReject)

	m.HandleFunc("/api", h.handleUnknown)
	m.HandleFunc("/api/", h.handleUnknown)
}

// ServeHTTP bounds the request body before dispatching.
func (h *apiHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, h.maxBody)
	}
	h.mux.ServeHTTP(w, r)
}

// handleUnknown answers any unregistered /api path with the error envelope.
func (h *apiHandler) handleUnknown(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, CodeNotFound, "not found")
}

// methodNotAllowed writes the documented 405 envelope with an Allow header.
func methodNotAllowed(w http.ResponseWriter, allowed ...string) {
	w.Header().Set("Allow", joinAllow(allowed))
	writeError(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "method not allowed")
}

func joinAllow(methods []string) string {
	joined := ""
	for i, method := range methods {
		if i > 0 {
			joined += ", "
		}
		joined += method
	}
	return joined
}

// authedFunc is the handler signature after session verification.
type authedFunc func(http.ResponseWriter, *http.Request, auth.Session)

// withSession verifies the admin session cookie and injects the session.
func (h *apiHandler) withSession(next authedFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session, ok := h.verifySession(w, r)
		if !ok {
			return
		}
		next(w, r, session)
	}
}

// withCSRF verifies the admin session cookie and the X-CSRF-Token header.
func (h *apiHandler) withCSRF(next authedFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := auth.SessionToken(r)
		if !ok {
			h.writeFailure(w, r, &app.Failure{Kind: app.KindUnauthorized, Code: CodeUnauthorized, Message: "session is not valid"})
			return
		}
		session, err := h.auth.VerifyCSRF(r.Context(), token, r.Header.Get("X-CSRF-Token"))
		if err != nil {
			h.writeFailure(w, r, app.Classify(err))
			return
		}
		next(w, r, session)
	}
}

// verifySession resolves the session cookie for read-only admin requests.
func (h *apiHandler) verifySession(w http.ResponseWriter, r *http.Request) (auth.Session, bool) {
	if h.auth == nil {
		h.writeFailure(w, r, &app.Failure{Kind: app.KindUnavailable, Code: "AUTH_UNAVAILABLE", Message: "admin authentication is not wired"})
		return auth.Session{}, false
	}
	token, ok := auth.SessionToken(r)
	if !ok {
		h.writeFailure(w, r, &app.Failure{Kind: app.KindUnauthorized, Code: CodeUnauthorized, Message: "session is not valid"})
		return auth.Session{}, false
	}
	session, err := h.auth.Verify(r.Context(), token)
	if err != nil {
		h.writeFailure(w, r, app.Classify(err))
		return auth.Session{}, false
	}
	return session, true
}

// decodeJSON decodes one strict JSON body. Unknown fields, trailing data,
// malformed JSON and oversized bodies are rejected with the documented status.
// An absent body is an error when required is true.
func (h *apiHandler) decodeJSON(w http.ResponseWriter, r *http.Request, dst any, required bool) bool {
	if r.Body == nil {
		if required {
			writeError(w, http.StatusBadRequest, CodeBadRequest, "request body is required")
			return false
		}
		return true
	}
	decoder := newStrictDecoder(r.Body)
	if err := decoder.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			if required {
				writeError(w, http.StatusBadRequest, CodeBadRequest, "request body is required")
				return false
			}
			return true
		}
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "request body is too large")
			return false
		}
		writeError(w, http.StatusBadRequest, CodeBadRequest, "invalid request body: "+err.Error())
		return false
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "request body is too large")
				return false
			}
			writeError(w, http.StatusBadRequest, CodeBadRequest, "invalid request body: "+err.Error())
			return false
		}
		writeError(w, http.StatusBadRequest, CodeBadRequest, "request body must be a single JSON value")
		return false
	}
	return true
}

// writeFailure maps a classified use-case failure to the HTTP status and the
// unified error envelope. Internal failures are logged without request headers
// or bodies.
func (h *apiHandler) writeFailure(w http.ResponseWriter, r *http.Request, err error) {
	failure := app.Classify(err)
	status := statusForKind(failure.Kind)
	if failure.Kind == app.KindInternal {
		h.logger.Error("admin api request failed", "method", r.Method, "path", r.URL.Path, "code", failure.Code, "error", failure)
	}
	var rateLimited *auth.RateLimitError
	if errors.As(err, &rateLimited) {
		seconds := int(rateLimited.RetryAfter.Seconds())
		if seconds < 1 {
			seconds = 1
		}
		w.Header().Set("Retry-After", itoa(seconds))
	}
	writeError(w, status, failure.Code, failure.Message, failure.Diagnostics...)
}

// statusForKind maps a use-case failure kind to one HTTP status.
func statusForKind(kind app.Kind) int {
	switch kind {
	case app.KindBadRequest:
		return http.StatusBadRequest
	case app.KindInvalid:
		return http.StatusUnprocessableEntity
	case app.KindNotFound:
		return http.StatusNotFound
	case app.KindConflict:
		return http.StatusConflict
	case app.KindUnauthorized:
		return http.StatusUnauthorized
	case app.KindForbidden:
		return http.StatusForbidden
	case app.KindUnavailable:
		return http.StatusNotImplemented
	case app.KindTimeout:
		return http.StatusGatewayTimeout
	case app.KindRateLimited:
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// newStrictDecoder returns a JSON decoder that rejects unknown fields, as the
// API contract requires.
func newStrictDecoder(r io.Reader) *json.Decoder {
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	return decoder
}

// itoa renders a small integer header value.
func itoa(value int) string { return strconv.Itoa(value) }
