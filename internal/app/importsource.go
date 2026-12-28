package app

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"subfusion/internal/domain"
)

// nonRefreshableHint is appended to every snapshot source reason so the UI and
// API clients get one stable explanation of what can be synchronized.
const nonRefreshableHint = "only a URL entry with URL layers can be refreshed"

const (
	// sourceDisplayLimit bounds one rendered import reference so a saved URL
	// cannot bloat API responses or UI layout.
	sourceDisplayLimit = 200
	// redactedQueryMarker marks that a saved URL carried query parameters
	// without exposing their names or values.
	redactedQueryMarker = "?<redacted>"
)

// importSourceMeta is the persisted import source descriptor stored in a
// routing's import_meta under "source". When Refreshable is true, Entry and URLs
// hold the fetchable references needed to re-run the import and Layers is
// empty. Otherwise Entry, URLs and Layers hold display-safe references only and
// Reason explains why the import is a snapshot. INI bodies never enter the
// metadata.
type importSourceMeta struct {
	Refreshable bool     `json:"refreshable"`
	Entry       string   `json:"entry,omitempty"`
	URLs        []string `json:"urls"`
	Layers      []string `json:"layers"`
	Reason      string   `json:"reason,omitempty"`
}

// storedImportMeta is the JSON document persisted in routings.import_meta.
// Rows written before the source descriptor existed carry only tree and report;
// importSourceForRecord infers a URL-only source from that tree.
type storedImportMeta struct {
	Tree   domain.ImportTree   `json:"tree"`
	Report domain.ImportReport `json:"report"`
	Source *importSourceMeta   `json:"source,omitempty"`
}

// importSourceInput is one effective import input after applying the documented
// URL-only entry promotion: either inline content or a reference.
type importSourceInput struct {
	ref    string
	inline bool
	label  string
}

// importSourceForRecord resolves the saved import source of one stored routing.
// The second result is false only when the routing has no import metadata at
// all, i.e. it is a native routing with no INI source to synchronize. Imported
// routings that cannot be re-fetched return imported=true with a reason.
func importSourceForRecord(record domain.RoutingRecord) (importSourceMeta, bool) {
	raw := strings.TrimSpace(record.ImportMeta)
	if raw == "" {
		return importSourceMeta{URLs: []string{}, Layers: []string{}}, false
	}
	var meta storedImportMeta
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return nonRefreshableSource("saved import metadata is unreadable; re-import the INI to enable sync"), true
	}
	if meta.Source != nil {
		return normalizeStoredImportSource(*meta.Source), true
	}
	if meta.Tree.Ref == "" && meta.Tree.Kind == "" {
		return nonRefreshableSource("routing has no saved import source; re-import the INI to enable sync"), true
	}
	return legacyImportSource(meta.Tree), true
}

// normalizeStoredImportSource validates a source descriptor read back from
// storage. A refreshable descriptor must still name fetchable HTTP(S) URLs;
// returning a snapshot with a reason keeps a corrupted row diagnosable instead
// of failing the detail read.
func normalizeStoredImportSource(src importSourceMeta) importSourceMeta {
	if !src.Refreshable {
		reason := strings.TrimSpace(src.Reason)
		if reason == "" {
			reason = "saved import source is not refreshable; re-import the INI to enable sync"
		}
		return importSourceMeta{
			Refreshable: false,
			Entry:       safeSourceReference(src.Entry),
			URLs:        safeSourceReferences(src.URLs),
			Layers:      safeSourceReferences(src.Layers),
			Reason:      reason,
		}
	}
	entry, ok := httpURL(src.Entry)
	if !ok {
		return nonRefreshableSource("saved import source has no refreshable URL entry; re-import the INI to enable sync")
	}
	if len(src.Layers) > 0 {
		return nonRefreshableSource("saved import source includes non-URL layers; re-import the INI to enable sync")
	}
	urls := make([]string, 0, len(src.URLs))
	for _, raw := range src.URLs {
		layer, ok := httpURL(raw)
		if !ok {
			return nonRefreshableSource("saved import source includes a non-URL layer; re-import the INI to enable sync")
		}
		urls = append(urls, layer)
	}
	return importSourceMeta{Refreshable: true, Entry: entry, URLs: urls, Layers: []string{}}
}

// legacyImportSource infers a URL-only source from an import tree written
// before the source descriptor existed. Only a URL entry plus URL layer children
// is refreshable: relative imports are re-resolved from the entry URL, while any
// non-URL layer (uploaded file, inline content or local path) is a snapshot that
// cannot be re-fetched. URL credentials cannot be recovered because the tree
// stores only the redacted rendering.
func legacyImportSource(tree domain.ImportTree) importSourceMeta {
	entryDisplay, urlsDisplay, layersDisplay := legacySourceDisplay(tree)
	snapshot := func(reason string) importSourceMeta {
		return importSourceMeta{
			Refreshable: false,
			Entry:       entryDisplay,
			URLs:        urlsDisplay,
			Layers:      layersDisplay,
			Reason:      reason,
		}
	}
	if tree.Kind != "entry" {
		return snapshot("saved import metadata has no entrypoint; re-import the INI to enable sync")
	}
	if tree.Source != "url" {
		return snapshot("saved import entry is not a URL; only URL imports can be refreshed")
	}
	entry, reason := legacyRefreshableURL(tree.Ref, "entry")
	if reason != "" {
		return snapshot(reason + "; re-import the INI from a URL to enable sync")
	}
	urls := make([]string, 0)
	for _, child := range tree.Children {
		// Only explicit layers are request inputs; fragment/document children are
		// relative references the refresh resolves again from the entry URL.
		if child.Kind != "layer" {
			continue
		}
		if child.Source != "url" {
			continue
		}
		layer, layerReason := legacyRefreshableURL(child.Ref, "layer")
		if layerReason != "" {
			return snapshot(layerReason + "; re-import the INI from URL layers to enable sync")
		}
		urls = append(urls, layer)
	}
	if len(layersDisplay) > 0 {
		return snapshot("saved import includes a non-URL layer; " + nonRefreshableHint)
	}
	return importSourceMeta{Refreshable: true, Entry: entry, URLs: urls, Layers: []string{}}
}

// legacySourceDisplay collects display-safe references from an old import tree
// so a non-refreshable legacy routing still explains what it was imported from.
func legacySourceDisplay(tree domain.ImportTree) (string, []string, []string) {
	urls := make([]string, 0)
	layers := make([]string, 0)
	for _, child := range tree.Children {
		if child.Kind != "layer" {
			continue
		}
		if child.Source == "url" {
			urls = append(urls, safeSourceReference(child.Ref))
		} else {
			layers = append(layers, safeSourceReference(child.Ref))
		}
	}
	return safeSourceReference(tree.Ref), safeSourceReferences(urls), safeSourceReferences(layers)
}

// deriveImportSource builds the persisted source descriptor from the request
// that produced a successful import preview. URL-only imports (a URL entry and
// URL layers) are refreshable; uploaded files, zip bundles, inline layers, local
// references and import_root make the import a snapshot with an explicit reason.
func deriveImportSource(req ImportRequest) importSourceMeta {
	entry, layers, ok := effectiveImportInputs(req)
	if !ok {
		return nonRefreshableSource("import request has no entrypoint")
	}
	var (
		entryInline     bool
		entryNotURL     bool
		inlineLayer     bool
		nonURLLayer     bool
		urlLayers       = make([]string, 0)
		urlLayerDisplay = make([]string, 0)
		displayLayer    = make([]string, 0)
	)
	if entry.inline {
		entryInline = true
	} else if _, isURL := httpURL(entry.ref); !isURL {
		entryNotURL = true
	}
	for _, layer := range layers {
		switch {
		case layer.inline:
			inlineLayer = true
			displayLayer = append(displayLayer, safeSourceReference(layer.label))
		default:
			if raw, isURL := httpURL(layer.ref); isURL {
				urlLayers = append(urlLayers, raw)
				urlLayerDisplay = append(urlLayerDisplay, safeSourceReference(raw))
			} else {
				nonURLLayer = true
				displayLayer = append(displayLayer, safeSourceReference(layer.ref))
			}
		}
	}
	blockers := make([]string, 0, 7)
	if len(req.Zip) > 0 {
		blockers = append(blockers, "import includes a zip upload")
	}
	if len(req.Files) > 0 {
		blockers = append(blockers, fmt.Sprintf("import includes uploaded files (%d)", len(req.Files)))
	}
	if strings.TrimSpace(req.ImportRoot) != "" {
		blockers = append(blockers, "import uses a local import_root")
	}
	if entryInline {
		blockers = append(blockers, "import entry is inline content")
	}
	if entryNotURL {
		blockers = append(blockers, "import entry is not an HTTP(S) URL")
	}
	if inlineLayer {
		blockers = append(blockers, "import includes inline layer content")
	}
	if nonURLLayer {
		blockers = append(blockers, "import includes a non-URL layer reference")
	}
	if len(blockers) == 0 {
		return importSourceMeta{Refreshable: true, Entry: entry.ref, URLs: urlLayers, Layers: []string{}}
	}
	displayEntry := safeSourceReference(entry.ref)
	if entry.inline {
		displayEntry = safeSourceReference(entry.label)
	}
	reason := strings.Join(blockers, "; ") + "; " + nonRefreshableHint
	return importSourceMeta{
		Refreshable: false,
		Entry:       displayEntry,
		URLs:        urlLayerDisplay,
		Layers:      displayLayer,
		Reason:      reason,
	}
}

// effectiveImportInputs mirrors legacyini's documented input promotion: a
// request with no entry and no explicit layer takes the first non-blank URL as
// the entrypoint and keeps the remaining URLs as layers; otherwise explicit
// layers become the entrypoint when entry is empty. URLs are ordered before
// explicit layers, exactly as the resolver merges them.
func effectiveImportInputs(req ImportRequest) (importSourceInput, []importSourceInput, bool) {
	urls := make([]string, 0, len(req.URLs))
	for _, raw := range req.URLs {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			urls = append(urls, trimmed)
		}
	}
	layers := req.Layers
	entry := strings.TrimSpace(req.Entry)
	if entry == "" && len(layers) == 0 {
		if len(urls) == 0 {
			return importSourceInput{}, nil, false
		}
		entry, urls = urls[0], urls[1:]
	}
	inputs := make([]importSourceInput, 0, len(urls)+len(layers))
	for _, reference := range urls {
		inputs = append(inputs, importSourceInput{ref: reference})
	}
	var entryInput importSourceInput
	if entry == "" {
		first := layers[0]
		layers = layers[1:]
		entryInput = sourceInputFromLayer(first, 0)
	} else {
		entryInput = importSourceInput{ref: entry}
	}
	for index, layer := range layers {
		inputs = append(inputs, sourceInputFromLayer(layer, index+1))
	}
	return entryInput, inputs, true
}

// sourceInputFromLayer classifies one explicit layer: non-empty content is an
// inline snapshot, an empty body resolves its name as a reference.
func sourceInputFromLayer(layer ImportLayer, index int) importSourceInput {
	name := strings.TrimSpace(layer.Name)
	if len(layer.Content) > 0 {
		label := name
		if label == "" {
			label = fmt.Sprintf("layer-%d", index+1)
		}
		return importSourceInput{inline: true, label: label}
	}
	return importSourceInput{ref: name}
}

// nonRefreshableSource builds a snapshot source descriptor with a reason and
// explicitly empty arrays so the persisted shape stays stable.
func nonRefreshableSource(reason string) importSourceMeta {
	return importSourceMeta{
		Refreshable: false,
		URLs:        []string{},
		Layers:      []string{},
		Reason:      reason,
	}
}

// httpURL validates one saved/request reference as an absolute HTTP(S) URL and
// returns its trimmed raw form. The raw query is kept because a saved URL may
// carry a required access token; only safeSourceReference exposes references to
// clients.
func httpURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", false
	}
	return trimmed, true
}

// legacyRefreshableURL validates a URL recovered from an old import tree. The
// tree stored URL userinfo in redacted form, so a credential-bearing URL cannot
// be re-fetched faithfully and is rejected with an explicit reason.
func legacyRefreshableURL(raw, what string) (string, string) {
	trimmed, ok := httpURL(raw)
	if !ok {
		return "", "saved import " + what + " is not an HTTP(S) URL"
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", "saved import " + what + " URL is invalid"
	}
	if parsed.User != nil {
		return "", "saved import " + what + " URL credentials were redacted"
	}
	return trimmed, ""
}

// routingImportSourceForRecord returns the detail summary of one routing's
// saved import source, or nil for a native routing with no import metadata.
func routingImportSourceForRecord(record domain.RoutingRecord) *RoutingImportSource {
	source, imported := importSourceForRecord(record)
	if !imported {
		return nil
	}
	return &RoutingImportSource{
		Refreshable: source.Refreshable,
		Entry:       safeSourceReference(source.Entry),
		URLs:        safeSourceReferences(source.URLs),
		Layers:      safeSourceReferences(source.Layers),
		Reason:      source.Reason,
	}
}

// routingRefreshable reports whether the list summary of one routing should
// advertise an available INI sync. It never fails on malformed metadata.
func routingRefreshable(record domain.RoutingRecord) bool {
	source, imported := importSourceForRecord(record)
	return imported && source.Refreshable
}

// safeSourceReference renders one import reference for API/UI display. An
// HTTP(S) URL keeps scheme, host and path so the imported INI file stays
// recognizable; userinfo, query and fragment are dropped, and a URL that
// carried a query is marked with "?<redacted>" so the UI can still say that
// parameters exist. Every other reference is reduced to its base name (dropping
// local directories). An HTTP(S)-shaped reference that cannot be parsed renders
// empty instead of falling back to a base name, because that fallback could
// expose userinfo text.
func safeSourceReference(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if parsed, err := url.Parse(trimmed); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
		if parsed.Host == "" {
			return ""
		}
		return sanitizeSourceURL(parsed)
	}
	if hasHTTPSchemePrefix(trimmed) {
		return ""
	}
	cleaned := strings.ReplaceAll(trimmed, `\`, "/")
	base := path.Base(cleaned)
	if base == "." || base == "/" {
		return ""
	}
	return sanitizeDisplay(base)
}

// hasHTTPSchemePrefix reports whether a malformed reference still looks like an
// HTTP(S) URL, so parse failures do not fall through to the base-name path.
func hasHTTPSchemePrefix(value string) bool {
	lower := strings.ToLower(value)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// sanitizeSourceURL renders a parsed HTTP(S) URL as scheme://host/path, keeping
// the path so the imported INI file is identifiable while hiding userinfo,
// query and fragment. A query is represented only by the redacted marker, whose
// room is reserved inside the display bound so truncation cannot hide it.
func sanitizeSourceURL(parsed *url.URL) string {
	display := (&url.URL{
		Scheme: strings.ToLower(parsed.Scheme),
		Host:   strings.ToLower(parsed.Host),
		Path:   parsed.Path,
	}).String()
	if parsed.RawQuery == "" {
		return sanitizeDisplay(display)
	}
	return sanitizeDisplayLimit(display, sourceDisplayLimit-len(redactedQueryMarker)) + redactedQueryMarker
}

// safeSourceReferences maps safeSourceReference over a reference list and
// always returns a non-nil slice so JSON consumers see [] rather than null.
func safeSourceReferences(values []string) []string {
	safe := make([]string, 0, len(values))
	for _, value := range values {
		if rendered := safeSourceReference(value); rendered != "" {
			safe = append(safe, rendered)
		}
	}
	return safe
}

// sanitizeDisplay strips control characters and bounds the display length of
// one imported reference.
func sanitizeDisplay(value string) string {
	return sanitizeDisplayLimit(value, sourceDisplayLimit)
}

// sanitizeDisplayLimit strips control characters and bounds the display to
// limit bytes without splitting a UTF-8 rune.
func sanitizeDisplayLimit(value string, limit int) string {
	var builder strings.Builder
	for _, r := range value {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			continue
		}
		if builder.Len()+utf8.RuneLen(r) > limit {
			break
		}
		builder.WriteRune(r)
	}
	return strings.TrimSpace(builder.String())
}
