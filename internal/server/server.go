// Package server is SubFusion's HTTP surface: routing priorities, the panic-safe
// error envelope, the health endpoint, the admin API, the subscription/provider
// endpoints and static SPA delivery. Business orchestration lives in internal/app;
// this package only performs protocol conversion, authentication context and
// error mapping.
package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"subfusion/internal/app"
	"subfusion/internal/auth"
	"subfusion/internal/domain"
)

// Envelope error codes used by the transport layer. Business handlers add their
// own stable codes (SRC_*, INI_*, REF_*, ...) with the same envelope shape.
const (
	CodeNotImplemented   = "NOT_IMPLEMENTED"
	CodeInternal         = "INTERNAL"
	CodeNotFound         = "NOT_FOUND"
	CodeMethodNotAllowed = "METHOD_NOT_ALLOWED"
	CodeBadRequest       = "BAD_REQUEST"
	CodeUnauthorized     = "UNAUTHORIZED"
	CodeCSRF             = "CSRF_INVALID"
	CodePayloadTooLarge  = "PAYLOAD_TOO_LARGE"
	CodeRateLimited      = "RATE_LIMITED"
)

// DefaultMaxBodyBytes bounds admin API request bodies when no explicit limit is
// configured. Larger bodies are rejected with 413 instead of being buffered.
const DefaultMaxBodyBytes int64 = 10 << 20

// Server holds the HTTP dependencies. The handler seams (API, Subscriptions,
// Providers) override the built-in handlers when set; otherwise an App-backed
// handler is used. Nil seams with no App answer with the explicit
// not-implemented envelope.
type Server struct {
	// WebDir is the built Ant Design SPA directory served with index.html
	// fallback. Empty or missing means the admin UI is unavailable while
	// /healthz, /api, /sub and /p keep working.
	WebDir string
	// Logger receives transport-level errors. Nil selects slog.Default().
	Logger *slog.Logger
	// API handles /api/*. It owns admin authentication and CSRF checks.
	API http.Handler
	// Subscriptions handles /sub/*.
	Subscriptions http.Handler
	// Providers handles /p/*.
	Providers http.Handler
	// App backs the built-in admin, subscription and provider handlers.
	App *app.Service
	// Auth is the admin authentication service used by the built-in admin API.
	Auth *auth.Auth
	// MaxBodyBytes bounds admin API request bodies. Zero selects the default.
	MaxBodyBytes int64
}

// Handler returns the fully wired HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	health := http.HandlerFunc(s.handleHealthz)
	mux.Handle("/healthz", health)
	mux.Handle("/healthz/", health)

	api := s.API
	if api == nil && s.App != nil && s.Auth != nil {
		api = newAPIHandler(s)
	}
	mux.Handle("/api", s.seam(api, "admin api"))
	mux.Handle("/api/", s.seam(api, "admin api"))

	subscriptions := s.Subscriptions
	if subscriptions == nil && s.App != nil {
		subscriptions = &subscriptionHTTP{service: s.App, logger: s.logger()}
	}
	mux.Handle("/sub", s.seam(subscriptions, "subscription"))
	mux.Handle("/sub/", s.seam(subscriptions, "subscription"))

	providers := s.Providers
	if providers == nil && s.App != nil {
		providers = &providerHTTP{service: s.App, logger: s.logger()}
	}
	mux.Handle("/p", s.seam(providers, "provider"))
	mux.Handle("/p/", s.seam(providers, "provider"))

	mux.Handle("/", http.HandlerFunc(s.serveStatic))
	return s.recoverPanics(mux)
}

// seam selects the provided handler or the explicit not-implemented envelope.
func (s *Server) seam(handler http.Handler, name string) http.Handler {
	if handler != nil {
		return handler
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotImplemented, CodeNotImplemented,
			"the "+name+" endpoint is not implemented yet")
	})
}

// handleHealthz reports liveness with the minimal documented payload: no
// configuration, token or internal path is disclosed.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// errorEnvelope is the unified API error body:
//
//	{"error": {"code": "...", "message": "...", "details": [...]}}
type errorEnvelope struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string              `json:"code"`
	Message string              `json:"message"`
	Details []domain.Diagnostic `json:"details,omitempty"`
}

func writeError(w http.ResponseWriter, status int, code, message string, details ...domain.Diagnostic) {
	writeJSON(w, status, errorEnvelope{Error: errorDetail{Code: code, Message: message, Details: details}})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		// The payloads written by this layer are fixed structs, so this only
		// guards against future misuse without leaking encoder internals.
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// responseRecorder tracks whether a response was already started so panic
// recovery never writes a second header block.
type responseRecorder struct {
	http.ResponseWriter
	wrote bool
}

func (r *responseRecorder) WriteHeader(status int) {
	if r.wrote {
		return
	}
	r.wrote = true
	r.ResponseWriter.WriteHeader(status)
}

func (r *responseRecorder) Write(body []byte) (int, error) {
	if !r.wrote {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(body)
}

func (r *responseRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// recoverPanics converts a handler panic into a sanitized 500 envelope and a
// server-side log entry. Request paths are logged; headers and bodies (which may
// contain tokens) are not.
func (s *Server) recoverPanics(next http.Handler) http.Handler {
	logger := s.logger()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder := &responseRecorder{ResponseWriter: w}
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			logger.Error("panic serving request", "method", r.Method, "path", r.URL.Path, "panic", recovered)
			if !recorder.wrote {
				writeError(recorder, http.StatusInternalServerError, CodeInternal, "internal server error")
			}
		}()
		next.ServeHTTP(recorder, r)
	})
}

func (s *Server) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// cleanURLPath normalizes a request path to an absolute slash path and rejects
// traversal and NUL bytes before it can reach the filesystem.
func cleanURLPath(rawPath string) (string, bool) {
	if strings.ContainsRune(rawPath, 0) {
		return "", false
	}
	cleaned := pathClean(rawPath)
	if cleaned == "" {
		cleaned = "/"
	}
	if !strings.HasPrefix(cleaned, "/") {
		cleaned = "/" + cleaned
	}
	return cleaned, true
}
