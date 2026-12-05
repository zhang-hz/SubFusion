package server

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"subfusion/internal/app"
	"subfusion/internal/domain"
)

// Headers documented for subscription responses. Values are safe to expose:
// generation ids, timestamps and freshness only.
const (
	HeaderSubFusionStatus      = "X-SubFusion-Status"
	HeaderSubFusionGeneration  = "X-SubFusion-Generation"
	HeaderSubFusionGeneratedAt = "X-SubFusion-Generated-At"
)

// subscriptionHTTP serves /sub/{profileId}.yaml. It is authenticated by the
// instance-wide query token only; the admin session is never consulted.
type subscriptionHTTP struct {
	service *app.Service
	logger  *slog.Logger
}

// ServeHTTP resolves the profile path, validates the token through app and
// serves the current configuration with freshness headers and 304 support.
func (h *subscriptionHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "method not allowed")
		return
	}
	profileID, ok := parseSubscriptionPath(r.URL.Path)
	if !ok {
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
		return
	}
	subscription, err := h.service.Subscription(r.Context(), profileID, r.URL.Query().Get("token"))
	if err != nil {
		h.writeSubscriptionFailure(w, r, err)
		return
	}
	etag := contentETag(subscription.Config)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if !subscription.GeneratedAt.IsZero() {
		w.Header().Set("Last-Modified", subscription.GeneratedAt.UTC().Format(http.TimeFormat))
	}
	w.Header().Set(HeaderSubFusionStatus, subscription.Status)
	w.Header().Set(HeaderSubFusionGeneration, string(subscription.Generation))
	if !subscription.GeneratedAt.IsZero() {
		w.Header().Set(HeaderSubFusionGeneratedAt, subscription.GeneratedAt.UTC().Format(time.RFC3339))
	}
	if notModified(r, etag, subscription.GeneratedAt) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(subscription.Config)
}

// writeSubscriptionFailure maps use-case failures to the documented
// subscription statuses. A missing current configuration or a failed generation
// without fallback is a 503; invalid tokens stay 403 and unknown profiles 404.
func (h *subscriptionHTTP) writeSubscriptionFailure(w http.ResponseWriter, r *http.Request, err error) {
	failure := app.Classify(err)
	status := statusForKind(failure.Kind)
	if failure.Kind == app.KindUnavailable || failure.Kind == app.KindTimeout {
		status = http.StatusServiceUnavailable
	}
	if failure.Kind == app.KindInternal {
		h.logger.Error("subscription request failed", "path", r.URL.Path, "code", failure.Code, "error", failure)
	}
	writeError(w, status, failure.Code, failure.Message, failure.Diagnostics...)
}

// providerHTTP serves /p/{profileId}/{generationId}/{sourceId}.yaml. It only
// reads the stored provider rows of the current generation, so URLs pointing at
// an older generation are not found.
type providerHTTP struct {
	service *app.Service
	logger  *slog.Logger
}

// ServeHTTP validates the token and serves one provider document.
func (h *providerHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "method not allowed")
		return
	}
	profileID, generation, sourceID, ok := parseProviderPath(r.URL.Path)
	if !ok {
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
		return
	}
	provider, err := h.service.Provider(r.Context(), profileID, domain.Generation(generation), sourceID, r.URL.Query().Get("token"))
	if err != nil {
		failure := app.Classify(err)
		status := statusForKind(failure.Kind)
		if failure.Kind == app.KindUnavailable || failure.Kind == app.KindTimeout {
			status = http.StatusServiceUnavailable
		}
		if failure.Kind == app.KindInternal {
			h.logger.Error("provider request failed", "path", r.URL.Path, "code", failure.Code, "error", failure)
		}
		writeError(w, status, failure.Code, failure.Message, failure.Diagnostics...)
		return
	}
	etag := contentETag(provider.YAML)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if !provider.UpdatedAt.IsZero() {
		w.Header().Set("Last-Modified", provider.UpdatedAt.UTC().Format(http.TimeFormat))
	}
	w.Header().Set(HeaderSubFusionGeneration, string(provider.Generation))
	if notModified(r, etag, provider.UpdatedAt) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(provider.YAML)
}

// parseSubscriptionPath extracts /sub/{profileId}.yaml.
func parseSubscriptionPath(rawPath string) (string, bool) {
	rest, ok := strings.CutPrefix(rawPath, "/sub/")
	if !ok || strings.Contains(rest, "/") || !strings.HasSuffix(rest, ".yaml") {
		return "", false
	}
	profileID := strings.TrimSuffix(rest, ".yaml")
	if !domain.ValidID(profileID) {
		return "", false
	}
	return profileID, true
}

// parseProviderPath extracts /p/{profileId}/{generationId}/{sourceId}.yaml.
func parseProviderPath(rawPath string) (profileID, generation, sourceID string, ok bool) {
	rest, cut := strings.CutPrefix(rawPath, "/p/")
	if !cut {
		return "", "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 || !strings.HasSuffix(parts[2], ".yaml") {
		return "", "", "", false
	}
	profileID, generation = parts[0], parts[1]
	sourceID = strings.TrimSuffix(parts[2], ".yaml")
	if !domain.ValidID(profileID) || !domain.ValidID(generation) || !domain.ValidID(sourceID) {
		return "", "", "", false
	}
	return profileID, generation, sourceID, true
}

// contentETag returns the strong ETag of one served YAML body.
func contentETag(content []byte) string {
	return `"` + domain.HashContent(content) + `"`
}

// notModified reports whether a conditional request matches the served body.
func notModified(r *http.Request, etag string, modified time.Time) bool {
	if ifNoneMatch := r.Header.Get("If-None-Match"); ifNoneMatch != "" {
		for _, candidate := range strings.Split(ifNoneMatch, ",") {
			candidate = strings.TrimSpace(candidate)
			if candidate == "*" {
				return true
			}
			candidate = strings.TrimPrefix(candidate, "W/")
			if candidate == etag {
				return true
			}
		}
		return false
	}
	if ifModifiedSince := r.Header.Get("If-Modified-Since"); ifModifiedSince != "" && !modified.IsZero() {
		since, err := http.ParseTime(ifModifiedSince)
		if err == nil && !modified.Truncate(time.Second).After(since) {
			return true
		}
	}
	return false
}
