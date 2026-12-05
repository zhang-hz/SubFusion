package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"

	"subfusion/internal/auth"
	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// DefaultOperationTimeout bounds one preview/refresh/subscription generation
// run, as documented for long operations.
const DefaultOperationTimeout = 30 * time.Second

// validationConcurrency bounds concurrent `mihomo -t` validation runs across
// profiles. It is deliberately independent of fetch_concurrency: the fetch
// setting sizes network fan-out, while this limit caps spawned validator
// processes and their temporary files.
const validationConcurrency = 4

// Deps wires the use-case layer. Store and Auth are required for the admin and
// subscription use cases; the generation seams are optional so the HTTP surface
// can run before fusion/validation are wired. A nil seam produces an explicit
// unavailable failure, never a fabricated success.
type Deps struct {
	Store         *store.DB
	Auth          *auth.Auth
	Fetcher       Fetcher
	Parser        Parser
	Generator     Generator
	Validator     Validator
	Importer      Importer
	GroupTester   GroupTester
	RoutingParser RoutingParser
	// Now overrides the clock (tests). Nil selects time.Now.
	Now func() time.Time
	// OperationTimeout overrides DefaultOperationTimeout (tests).
	OperationTimeout time.Duration
}

// Service is the use-case layer.
type Service struct {
	Store         *store.DB
	Auth          *auth.Auth
	Fetcher       Fetcher
	Parser        Parser
	Generator     Generator
	Validator     Validator
	Importer      Importer
	GroupTester   GroupTester
	RoutingParser RoutingParser

	now     func() time.Time
	timeout time.Duration
	flights *flights
	imports *importCache

	// validateSem bounds concurrent validator runs (see validationConcurrency).
	validateSem chan struct{}
}

// New validates the dependency set and returns the service.
func New(deps Deps) (*Service, error) {
	if deps.Store == nil {
		return nil, fmt.Errorf("app: store dependency is required")
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	timeout := deps.OperationTimeout
	if timeout <= 0 {
		timeout = DefaultOperationTimeout
	}
	return &Service{
		Store:         deps.Store,
		Auth:          deps.Auth,
		Fetcher:       deps.Fetcher,
		Parser:        deps.Parser,
		Generator:     deps.Generator,
		Validator:     deps.Validator,
		Importer:      deps.Importer,
		GroupTester:   deps.GroupTester,
		RoutingParser: deps.RoutingParser,
		now:           now,
		timeout:       timeout,
		flights:       newFlights(),
		imports:       newImportCache(30*time.Minute, 32),
		validateSem:   make(chan struct{}, validationConcurrency),
	}, nil
}

// authService returns the admin auth dependency or an explicit unavailable
// failure when it was not wired (build-only usage).
func (s *Service) authService() (*auth.Auth, error) {
	if s.Auth == nil {
		return nil, unavailable("AUTH_UNAVAILABLE", "admin authentication is not wired")
	}
	return s.Auth, nil
}

// operationContext derives the bounded generation context.
func (s *Service) operationContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, s.timeout)
}

// newGeneration returns a fresh, URL-safe generation identifier. A generation
// is immutable and never derived from mutable settings.
func (s *Service) newGeneration() (domain.Generation, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("app: generate generation id: %w", err)
	}
	return domain.Generation("g" + hex.EncodeToString(buf)), nil
}

// newID returns a generated identifier for entities created without an id.
func newID(prefix string) (string, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("app: generate id: %w", err)
	}
	return prefix + "-" + hex.EncodeToString(buf), nil
}

// settingsSnapshot reads the runtime settings once per orchestration run.
func (s *Service) settingsSnapshot(ctx context.Context) (domain.Settings, error) {
	settings, err := s.Store.GetSettings(ctx)
	if err != nil {
		return domain.Settings{}, fmt.Errorf("app: read settings: %w", err)
	}
	return settings, nil
}

// publicProviderURL builds the public provider URL of one source/generation.
func publicProviderURL(publicBaseURL string, profileID string, generation domain.Generation, sourceID string, token domain.SubscriptionToken) string {
	base := strings.TrimRight(publicBaseURL, "/")
	if base == "" || generation == "" {
		return ""
	}
	value := base + "/p/" + url.PathEscape(profileID) + "/" + url.PathEscape(string(generation)) + "/" + url.PathEscape(sourceID) + ".yaml"
	if token != "" {
		value += "?token=" + url.QueryEscape(string(token))
	}
	return value
}

// subscriptionURL builds the public subscription URL of one profile, or "" when
// the public base URL is not configured yet.
func subscriptionURL(settings domain.Settings, profileID string) string {
	base := strings.TrimRight(settings.PublicBaseURL, "/")
	if base == "" {
		return ""
	}
	value := base + "/sub/" + url.PathEscape(profileID) + ".yaml"
	if settings.SubscriptionToken != "" {
		value += "?token=" + url.QueryEscape(string(settings.SubscriptionToken))
	}
	return value
}
