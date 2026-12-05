package app

import (
	"context"
	"time"

	"subfusion/internal/domain"
)

// Fetcher is the HTTP boundary used for sources and rulesets. The adapter owns
// conditional requests, redirects, gzip, size limits, timeouts and SSRF
// protection; app only consumes its result.
type Fetcher interface {
	Fetch(ctx context.Context, req FetchRequest) (FetchResult, error)
}

// FetchRequest is one fetch operation. Content carries an inline body when the
// caller already has it (source.content); conditional fields carry the cached
// validators for ETag/Last-Modified revalidation.
type FetchRequest struct {
	URL          string
	Content      []byte
	Headers      map[string]string
	Timeout      time.Duration
	AllowPrivate bool
	MaxBody      int64
	ETag         string
	LastModified string
}

// FetchResult is one fetch response. NotModified is set when a conditional
// request matched; Content is then empty and the caller reuses its cache.
type FetchResult struct {
	Content      []byte
	ETag         string
	LastModified string
	NotModified  bool
	Status       int
	// Warnings carries non-blocking fetch diagnostics from the adapter (for
	// example HTTP fallback details). They travel with the generation
	// diagnostics and never block publication.
	Warnings domain.Diagnostics
}

// Parser parses one source body into a source snapshot plus the source-test
// summary. It never touches storage or the network.
type Parser interface {
	Parse(ctx context.Context, content []byte) (ParsedSource, error)
}

// GenerateRequest is the complete, read-only input of one fusion run. app
// resolves profile, sources, routing, base and approved ruleset content;
// generation itself stays a pure function of this request.
type GenerateRequest struct {
	Generation      domain.Generation
	Profile         domain.Profile
	Sources         []domain.SourceSnapshot
	Routing         domain.Routing
	BaseYAML        string
	OutputMode      domain.OutputMode
	ProviderOptions domain.ProviderOptions
	Rulesets        map[string][]byte
	PublicBaseURL   string
	// ProviderURL builds the public provider URL of one source for this
	// generation. It is empty in inline mode.
	ProviderURL func(sourceID string) string
}

// GenerateResult is one generated candidate plus its diagnostics.
type GenerateResult struct {
	Config      []byte
	Providers   []domain.ProviderFile
	DNSMatrix   []DNSMatrixEntry
	References  []Reference
	Diagnostics domain.Diagnostics
}

// Generator is the fusion seam: it runs the node pipeline, DNS scoping, routing
// compilation and base merge, and serializes the candidate configuration. It
// does not validate or publish.
type Generator interface {
	Generate(ctx context.Context, req GenerateRequest) (GenerateResult, error)
}

// Candidate is one generated configuration handed to the validator.
type Candidate struct {
	Config     []byte
	Providers  []domain.ProviderFile
	OutputMode domain.OutputMode
}

// ValidationResult is the validator output. Warnings do not block publication;
// OK=false always does.
type ValidationResult struct {
	OK    bool
	Diags domain.Diagnostics
}

// Validator runs both the internal semantic checks and the mihomo binary
// validation. Both layers must pass for OK to be true.
type Validator interface {
	Validate(ctx context.Context, candidate Candidate) (ValidationResult, error)
}

// ImportLayer is one supplied INI layer body.
type ImportLayer struct {
	Name    string
	Content []byte
}

// ImportRequest is the complete INI import input: the entry document, ordered
// layers, referenced files and zip content resolved by the caller.
type ImportRequest struct {
	Entry      string
	Layers     []ImportLayer
	Files      map[string][]byte
	Zip        []byte
	URLs       []string
	ImportRoot string
}

// ImportResult is the converted native routing plus import metadata. Tree and
// Report are the documented ImportTree/ImportReport values; they are kept
// opaque here so app does not duplicate their schema.
type ImportResult struct {
	Routing     domain.Routing
	Tree        any
	Report      any
	Diagnostics domain.Diagnostics
}

// Importer converts INI input into the native routing model. It does not write
// storage; committing the converted routing is app's responsibility.
type Importer interface {
	Preview(ctx context.Context, req ImportRequest) (ImportResult, error)
}

// GroupTestRequest is the input of the group-match trial.
type GroupTestRequest struct {
	Profile domain.Profile
	Routing domain.Routing
	Sources []domain.SourceSnapshot
	Group   string
}

// GroupTester expands one routing group against a profile's node pool without
// generating the whole configuration.
type GroupTester interface {
	TestGroup(ctx context.Context, in GroupTestRequest) (GroupTestResult, error)
}

// RoutingParser parses and validates a native routing YAML document. When it is
// not wired, app falls back to its built-in strict decoder so routing CRUD still
// validates models offline.
type RoutingParser interface {
	Parse(ctx context.Context, modelYAML []byte) (domain.Routing, error)
}
