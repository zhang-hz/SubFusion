package legacyini

import (
	"context"
	"net/url"

	"subfusion/internal/domain"
	"subfusion/internal/githubmirror"
)

// Import resource limits (docs/design/ini-parser.md "资源上限" and
// docs/architecture/security-deployment.md "导入文件").
const (
	// MaxImportDepth bounds nested imports (entry counts as depth 0).
	MaxImportDepth = 8
	// MaxImportFileBytes bounds one imported file or URL body.
	MaxImportFileBytes = 5 << 20
	// MaxImportTotalBytes bounds the sum of every imported body.
	MaxImportTotalBytes = 20 << 20
	// MaxImportItems bounds resolved INI items and native routing contributions.
	MaxImportItems = 10000
	// MaxZipEntries bounds the number of files in one zip bundle.
	MaxZipEntries = 10000
)

// Source kinds reported on items, import nodes and diagnostics. They match the
// documented ImportNode source vocabulary.
const (
	sourceFile = "file"
	sourceURL  = "url"
	sourceZip  = "zip"
)

// ImportNode kinds of the documented ImportTree.
const (
	nodeKindEntry    = "entry"
	nodeKindLayer    = "layer"
	nodeKindFragment = "fragment"
	nodeKindDocument = "document"
)

// Layer is one ordered INI input layer. Files supplied as Content are used
// verbatim; otherwise Name is resolved as a local or remote reference. BaseURL
// is the remote base for relative references inside URL layers.
type Layer struct {
	Name    string
	Content []byte
	BaseURL string
}

// ImportRequest is the complete INI import input. Layers merge left to right
// before the entry (later definitions win). URLs are remote layers; when Entry
// is empty and no Layer is supplied, the first URL becomes the entrypoint and
// the remaining URLs stay layers, so a URL-only request needs no import root.
// Files is a virtual file system resolved before the local import root; Zip is
// a bundle that contributes zip members relative to the bundle root. ImportRoot
// limits every local reference.
type ImportRequest struct {
	Entry      string
	Layers     []Layer
	Files      map[string][]byte
	Zip        []byte
	URLs       []string
	ImportRoot string
	// AllowPrivate relaxes the URL fetcher SSRF policy for the documented
	// allow_private_sources setting. It never relaxes local path boundaries.
	AllowPrivate bool
	// GitHubMirrorPrefix rewrites GitHub file URLs through the configured
	// mirror prefix at the import fetch boundary. The import reference identity
	// (dedupe, tree, diagnostics) stays the original URL.
	GitHubMirrorPrefix string
	// GitHubMirrorTargets is the host scope of the mirror. A nil list means the
	// built-in defaults; an explicit empty list disables every rewrite.
	GitHubMirrorTargets []string
}

// ImportPreview is the documented result of an INI import: the converted native
// routing, the import tree, the report and every warning collected on the way.
type ImportPreview struct {
	Routing     domain.Routing
	Tree        domain.ImportTree
	Report      domain.ImportReport
	Diagnostics domain.Diagnostics
}

// Origin identifies where one resolved item came from.
type Origin struct {
	Ref   string // import reference: file path, URL or zip member
	Kind  string // file/url/zip
	Line  int    // 1-based line number
	Layer int    // resolved layer index; entry is the highest index
}

// Item is one ordered INI key/value entry after import resolution. Section and
// Key are canonical lower-case; Value keeps its original text. baseURL is the
// directory of a remote document, used to resolve relative ruleset URLs.
type Item struct {
	Section string
	Key     string
	Value   string
	Origin  Origin
	baseURL *url.URL
}

// SegmentKind distinguishes resolved INI content from a native routing
// document merged through YAML imports.
type SegmentKind string

const (
	// SegmentINI is one run of expanded INI items.
	SegmentINI SegmentKind = "ini"
	// SegmentNative is one validated native routing document.
	SegmentNative SegmentKind = "native"
)

// Segment is one ordered piece of resolved import content.
type Segment struct {
	Kind   SegmentKind
	Ref    string
	Source string
	Items  []Item
	Native *domain.Routing
	meta   nativeMeta
}

// nativeMeta records which optional native routing fields were explicitly
// present so merging can distinguish "defined as default" from "absent".
type nativeMeta struct {
	enableSet      bool
	overwriteSet   bool
	emojiAddSet    bool
	emojiRemoveSet bool
}

// Resolved is the flattened import: ordered segments that merge left to right
// and the import tree. Non-blocking warnings are produced by the converter and
// reported through ImportReport.Diagnostics.
type Resolved struct {
	Segments []Segment
	Tree     domain.ImportNode
}

// Importer converts INI import input into native routing. It performs no I/O
// beyond the request's import boundary and never mutates existing configuration.
type Importer struct {
	// Fetcher fetches remote references. Nil uses the SSRF-checked HTTP fetcher.
	Fetcher Fetcher
	// AllowPrivate is the instance default behind ImportRequest.AllowPrivate; a
	// request may opt in on its own when the setting is read per request.
	AllowPrivate bool
}

// Preview resolves, converts and validates one import without side effects.
// Import failures return an Error carrying the blocking diagnostics; successful
// imports carry warnings in ImportPreview.Diagnostics.
func (i Importer) Preview(ctx context.Context, req ImportRequest) (ImportPreview, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return ImportPreview{}, err
	}
	fetcher := i.Fetcher
	if fetcher == nil {
		fetcher = NewHTTPFetcher()
	}
	if i.AllowPrivate {
		req.AllowPrivate = true
	}
	mirrorPrefix, mirrorErr := githubmirror.Parse(req.GitHubMirrorPrefix)
	if mirrorErr != nil {
		importErr := newError(withHint(
			errorDiag(CodeFetch, githubmirror.InvalidPrefixError(mirrorErr).Error()),
			"fix github_mirror_prefix in settings"))
		return ImportPreview{Diagnostics: diagnosticsOf(importErr)}, importErr
	}
	// A request without a target list predates the configurable scope and keeps
	// the built-in default hosts; an explicit empty list disables mirroring.
	targets := req.GitHubMirrorTargets
	if targets == nil {
		targets = githubmirror.DefaultTargets()
	}
	targets, targetsErr := githubmirror.ParseTargets(targets)
	if targetsErr != nil {
		importErr := newError(withHint(
			errorDiag(CodeFetch, githubmirror.InvalidTargetsError(targetsErr).Error()),
			"fix github_mirror_targets in settings"))
		return ImportPreview{Diagnostics: diagnosticsOf(importErr)}, importErr
	}
	if mirrorPrefix.Enabled() {
		fetcher = mirrorFetcher{fetcher: fetcher, prefix: mirrorPrefix, targets: targets}
	}
	resolved, err := newResolver(req, fetcher).resolve(ctx)
	preview := ImportPreview{}
	if err != nil {
		preview.Diagnostics = diagnosticsOf(err)
		return preview, err
	}
	routing, report, convertErr := Converter{}.Convert(resolved)
	if convertErr != nil {
		preview.Report = report
		preview.Tree = resolved.Tree
		preview.Diagnostics = append(preview.Diagnostics, report.Diagnostics...)
		return preview, convertErr
	}
	return ImportPreview{
		Routing:     routing,
		Tree:        resolved.Tree,
		Report:      report,
		Diagnostics: report.Diagnostics,
	}, nil
}
