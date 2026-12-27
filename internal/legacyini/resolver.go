package legacyini

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
	routingpkg "subfusion/internal/routing"
)

// providerKind names where a resolved reference came from.
type providerKind string

const (
	providerRequest providerKind = "request"
	providerInline  providerKind = "inline"
	providerFiles   providerKind = "files"
	providerZip     providerKind = "zip"
	providerLocal   providerKind = "local"
	providerURL     providerKind = "url"
)

// refBase is the resolution context of the content that contains a reference.
type refBase struct {
	provider providerKind
	dir      string   // provider-relative directory for virtual references
	localDir string   // absolute directory for local references
	baseURL  *url.URL // directory URL for remote relative references
}

// readResult is one resolved and size-checked import content body.
type readResult struct {
	content  []byte
	label    string // reference label used by diagnostics and the import tree
	source   string // file/url/zip
	provider providerKind
	dir      string   // provider-relative directory of the content
	localDir string   // absolute directory of the content, local reads only
	baseURL  *url.URL // directory URL of the content, remote reads only
	key      string   // canonical cycle-detection key
	native   bool     // content is a native routing YAML document
}

// baseFor returns the resolution context of content read from rr.
func baseFor(rr readResult) refBase {
	return refBase{provider: rr.provider, dir: rr.dir, localDir: rr.localDir, baseURL: rr.baseURL}
}

// resolver resolves one ImportRequest into ordered segments.
type resolver struct {
	request      ImportRequest
	fetcher      Fetcher
	root         string
	files        map[string][]byte
	zipFiles     map[string][]byte
	totalBytes   int64
	items        int
	currentLayer int
	stack        []string
	ctx          context.Context
}

// newResolver builds a resolver for one request.
func newResolver(request ImportRequest, fetcher Fetcher) *resolver {
	r := &resolver{request: request, fetcher: fetcher, files: request.Files, ctx: context.Background()}
	if strings.TrimSpace(request.ImportRoot) != "" {
		root := filepath.Clean(request.ImportRoot)
		if absolute, err := filepath.Abs(root); err == nil {
			root = absolute
		}
		if evaluated, err := filepath.EvalSymlinks(root); err == nil {
			root = evaluated
		}
		r.root = root
	}
	return r
}

// resolve expands the whole import into ordered segments and the import tree.
func (r *resolver) resolve(ctx context.Context) (Resolved, error) {
	r.ctx = ctx
	inputs, err := r.inputs()
	if err != nil {
		return Resolved{}, err
	}
	if err := r.unpackZip(); err != nil {
		return Resolved{}, err
	}
	var (
		segments []Segment
		layers   []domain.ImportNode
		root     domain.ImportNode
	)
	for index, input := range inputs {
		if err := ctx.Err(); err != nil {
			return Resolved{}, err
		}
		inputSegments, node, err := r.processInput(input, index)
		if err != nil {
			return Resolved{}, err
		}
		if input.kind == nodeKindEntry {
			root = node
		} else {
			layers = append(layers, node)
		}
		segments = append(segments, inputSegments...)
	}
	if root.Kind == "" {
		return Resolved{}, newError(errorDiag(CodeMissingEntry,
			"import request has no entrypoint"))
	}
	root.Kind = nodeKindEntry
	root.Children = append(layers, root.Children...)
	return Resolved{Segments: segments, Tree: root}, nil
}

// importInput is one ordered request input: a layer or the entrypoint. Either
// inline content or a reference is set.
type importInput struct {
	kind    string
	label   string
	inline  bool
	content []byte
	ref     string
	baseURL string
}

// inputs orders the request inputs: remote layers, explicit layers, entry last.
// When the request has no entry and no explicit layer, the first URL is the
// entrypoint and the remaining URLs are layers merged before it; a URL is
// fetched at most once.
func (r *resolver) inputs() ([]importInput, error) {
	request := r.request
	urls := make([]string, 0, len(request.URLs))
	for _, raw := range request.URLs {
		if reference := strings.TrimSpace(raw); reference != "" {
			urls = append(urls, reference)
		}
	}
	layers := request.Layers
	entry := strings.TrimSpace(request.Entry)
	if entry == "" && len(layers) == 0 {
		if len(urls) == 0 {
			return nil, newError(errorDiag(CodeMissingEntry,
				"import request needs an entry file, URL or the first layer as entrypoint"))
		}
		entry, urls = urls[0], urls[1:]
	}
	inputs := make([]importInput, 0, len(urls)+len(layers)+1)
	for _, reference := range urls {
		inputs = append(inputs, importInput{kind: nodeKindLayer, label: reference, ref: reference})
	}
	var entryInput importInput
	if entry == "" {
		first := layers[0]
		layers = layers[1:]
		input, err := layerInput(first, 0)
		if err != nil {
			return nil, err
		}
		input.kind = nodeKindEntry
		entryInput = input
	} else {
		entryInput = importInput{kind: nodeKindEntry, label: entry, ref: entry}
	}
	for index, layer := range layers {
		input, err := layerInput(layer, index+1)
		if err != nil {
			return nil, err
		}
		input.kind = nodeKindLayer
		inputs = append(inputs, input)
	}
	inputs = append(inputs, entryInput)
	return inputs, nil
}

// layerInput converts one supplied layer into an input.
func layerInput(layer Layer, index int) (importInput, error) {
	name := strings.TrimSpace(layer.Name)
	if len(layer.Content) > 0 {
		label := name
		if label == "" {
			label = fmt.Sprintf("layer-%d", index+1)
		}
		return importInput{inline: true, label: label, content: layer.Content, baseURL: layer.BaseURL}, nil
	}
	if name == "" {
		return importInput{}, newError(errorDiag(CodeMissingRef,
			fmt.Sprintf("layer %d has neither a name nor content", index+1)))
	}
	return importInput{label: name, ref: name, baseURL: layer.BaseURL}, nil
}

// processInput reads one input and resolves it as a document.
func (r *resolver) processInput(input importInput, index int) ([]Segment, domain.ImportNode, error) {
	r.currentLayer = index
	var rr readResult
	if input.inline {
		if err := r.addBytes(len(input.content)); err != nil {
			return nil, domain.ImportNode{}, err
		}
		rr = readResult{
			content:  input.content,
			label:    input.label,
			source:   sourceFile,
			provider: providerInline,
			dir:      virtualParentDir(input.label),
			key:      fmt.Sprintf("inline:%d:%s", index, input.label),
			native:   hasNativeExtension(input.label),
		}
		if input.baseURL != "" {
			parsed, err := url.Parse(input.baseURL)
			if err != nil {
				return nil, domain.ImportNode{}, newError(withLocation(errorDiag(CodeFetch,
					fmt.Sprintf("layer base URL %q is invalid: %v", input.baseURL, err)), nil))
			}
			rr.baseURL = directoryURL(parsed)
			rr.source = sourceURL
		}
	} else {
		resolved, err := r.resolveReference(input.ref, refBase{provider: providerRequest})
		if err != nil {
			return nil, domain.ImportNode{}, err
		}
		rr = resolved
	}
	if rr.native {
		return r.processNative(rr, input.kind, 0)
	}
	return r.processDocument(rr, input.kind, 0)
}

// processDocument lexes and resolves one INI document. Whole-file imports become
// earlier layers, a bare !!import: directive imports a document in place and
// item-level imports splice fragment lines in place.
func (r *resolver) processDocument(rr readResult, kind string, depth int) ([]Segment, domain.ImportNode, error) {
	node := r.newNode(rr, kind)
	if depth > MaxImportDepth {
		return nil, node, depthError()
	}
	if err := r.enter(rr.key, rr.label); err != nil {
		return nil, node, err
	}
	defer r.leave()

	entries, diagnostics := lexDocument(rr.content, Origin{Ref: rr.label, Kind: rr.source})
	if diagnostics.HasErrors() {
		return nil, node, newError(diagnostics...)
	}
	var (
		imports []documentEntry
		own     []documentEntry
	)
	for _, entry := range entries {
		if isWholeFileImport(entry) {
			imports = append(imports, entry)
			continue
		}
		own = append(own, entry)
	}
	var segments []Segment
	for _, entry := range imports {
		importSegments, importNode, err := r.importReference(entry.Value, rr, depth+1, entry.Line)
		if err != nil {
			return nil, node, err
		}
		node.Children = append(node.Children, importNode)
		segments = append(segments, importSegments...)
	}
	var (
		current []Item
		direct  int
	)
	flush := func() {
		if len(current) == 0 {
			return
		}
		segments = append(segments, Segment{Kind: SegmentINI, Ref: rr.label, Source: rr.source, Items: current})
		current = nil
	}
	for _, entry := range own {
		if entry.Import {
			flush()
			importSegments, importNode, err := r.importReference(entry.Value, rr, depth+1, entry.Line)
			if err != nil {
				return nil, node, err
			}
			node.Children = append(node.Children, importNode)
			segments = append(segments, importSegments...)
			continue
		}
		if reference, isImport := importDirective(entry.Value); isImport && importableItemKey(entry.Section, entry.Key) {
			fragmentItems, fragmentNode, err := r.importFragment(reference, rr, entry.Section, entry.Key, depth+1, entry.Line)
			if err != nil {
				return nil, node, err
			}
			node.Children = append(node.Children, fragmentNode)
			if err := r.countItems(len(fragmentItems)); err != nil {
				return nil, node, err
			}
			current = append(current, fragmentItems...)
			direct += len(fragmentItems)
			continue
		}
		if err := r.countItems(1); err != nil {
			return nil, node, err
		}
		current = append(current, Item{
			Section: entry.Section,
			Key:     entry.Key,
			Value:   entry.Value,
			Origin:  Origin{Ref: rr.label, Kind: rr.source, Line: entry.Line, Layer: r.currentLayer},
			baseURL: rr.baseURL,
		})
		direct++
	}
	flush()
	node.Items = direct
	return segments, node, nil
}

// importReference resolves one whole-file reference and returns its segments.
func (r *resolver) importReference(reference string, from readResult, depth, line int) ([]Segment, domain.ImportNode, error) {
	if depth > MaxImportDepth {
		return nil, domain.ImportNode{}, depthError()
	}
	rr, err := r.resolveReference(reference, baseFor(from))
	if err != nil {
		return nil, domain.ImportNode{}, withOriginLine(err, from, line)
	}
	if rr.native {
		return r.processNative(rr, nodeKindDocument, depth)
	}
	return r.processDocument(rr, nodeKindDocument, depth)
}

// importFragment resolves one item-level !!import: reference in fragment mode
// and returns the expanded items bound to the current section/key.
func (r *resolver) importFragment(reference string, from readResult, section, key string, depth, line int) ([]Item, domain.ImportNode, error) {
	if depth > MaxImportDepth {
		return nil, domain.ImportNode{}, depthError()
	}
	rr, err := r.resolveReference(reference, baseFor(from))
	if err != nil {
		return nil, domain.ImportNode{}, withOriginLine(err, from, line)
	}
	return r.processFragment(rr, section, key, depth)
}

// processFragment expands one fragment file into items of the importing key.
func (r *resolver) processFragment(rr readResult, section, key string, depth int) ([]Item, domain.ImportNode, error) {
	node := r.newNode(rr, nodeKindFragment)
	if depth > MaxImportDepth {
		return nil, node, depthError()
	}
	if err := r.enter(rr.key, rr.label); err != nil {
		return nil, node, err
	}
	defer r.leave()

	entries, diagnostics := lexFragment(rr.content, Origin{Ref: rr.label, Kind: rr.source})
	if diagnostics.HasErrors() {
		return nil, node, newError(diagnostics...)
	}
	items := make([]Item, 0, len(entries))
	direct := 0
	for _, entry := range entries {
		if entry.Import {
			nested, nestedNode, err := r.importFragment(entry.Value, rr, section, key, depth+1, entry.Line)
			if err != nil {
				return nil, node, err
			}
			node.Children = append(node.Children, nestedNode)
			items = append(items, nested...)
			continue
		}
		items = append(items, Item{
			Section: section,
			Key:     key,
			Value:   entry.Value,
			Origin:  Origin{Ref: rr.label, Kind: rr.source, Line: entry.Line, Layer: r.currentLayer},
			baseURL: rr.baseURL,
		})
		direct++
	}
	node.Items = direct
	return items, node, nil
}

// processNative parses one native routing YAML document, resolves its imports as
// earlier layers and returns the document itself as the last segment.
func (r *resolver) processNative(rr readResult, kind string, depth int) ([]Segment, domain.ImportNode, error) {
	node := r.newNode(rr, kind)
	if depth > MaxImportDepth {
		return nil, node, depthError()
	}
	if err := r.enter(rr.key, rr.label); err != nil {
		return nil, node, err
	}
	defer r.leave()

	model, meta, imports, diagnostics := decodeNativeRouting(rr.content)
	if diagnostics.HasErrors() {
		origin := Origin{Ref: rr.label, Kind: rr.source}
		for index := range diagnostics {
			if len(diagnostics[index].Location) == 0 {
				diagnostics[index] = withLocation(diagnostics[index], originLocation(origin, ""))
			}
		}
		return nil, node, newError(diagnostics...)
	}
	var segments []Segment
	for _, reference := range imports {
		importSegments, importNode, err := r.importReference(reference, rr, depth+1, 0)
		if err != nil {
			return nil, node, err
		}
		node.Children = append(node.Children, importNode)
		segments = append(segments, importSegments...)
	}
	count := len(model.Groups) + len(model.Rulesets) + len(model.Rules)
	if err := r.countItems(count); err != nil {
		return nil, node, err
	}
	node.Items = count
	segments = append(segments, Segment{
		Kind:   SegmentNative,
		Ref:    rr.label,
		Source: rr.source,
		Native: &model,
		meta:   meta,
	})
	return segments, node, nil
}

// newNode builds one import tree node for resolved content.
func (r *resolver) newNode(rr readResult, kind string) domain.ImportNode {
	return domain.ImportNode{
		Ref:    rr.label,
		Kind:   kind,
		Source: rr.source,
		Hash:   contentHash(rr.content),
	}
}

// resolveReference reads one reference according to the resolution context.
func (r *resolver) resolveReference(reference string, base refBase) (readResult, error) {
	reference = strings.TrimSpace(reference)
	if reference == "" {
		return readResult{}, newError(errorDiag(CodeMissingRef, "empty import reference"))
	}
	if base.baseURL != nil {
		return r.fetchRelative(reference, base.baseURL)
	}
	if parsed, err := url.Parse(reference); err == nil && parsed.IsAbs() {
		if parsed.Scheme == "http" || parsed.Scheme == "https" {
			return r.fetchURL(parsed)
		}
		return readResult{}, newError(withHint(
			errorDiag(CodeMissingRef, fmt.Sprintf("unsupported import reference scheme %q", parsed.Scheme)),
			"only http, https and local references are supported"))
	}
	if strings.Contains(reference, "://") {
		return readResult{}, newError(errorDiag(CodeMissingRef,
			fmt.Sprintf("unsupported import reference %q", reference)))
	}
	return r.readLocalReference(reference, base)
}

// fetchRelative resolves a possibly relative reference against a URL base.
func (r *resolver) fetchRelative(reference string, base *url.URL) (readResult, error) {
	parsed, err := url.Parse(reference)
	if err != nil {
		return readResult{}, newError(errorDiag(CodeMissingRef,
			fmt.Sprintf("invalid import reference %q: %v", reference, err)))
	}
	return r.fetchURL(base.ResolveReference(parsed))
}

// fetchURL fetches one remote reference through the request fetcher.
func (r *resolver) fetchURL(parsed *url.URL) (readResult, error) {
	canonical := *parsed
	canonical.Scheme = strings.ToLower(canonical.Scheme)
	canonical.Host = strings.ToLower(canonical.Host)
	if canonical.Scheme != "http" && canonical.Scheme != "https" {
		return readResult{}, newError(errorDiag(CodeFetch,
			fmt.Sprintf("import URL scheme %q is not supported", canonical.Scheme)))
	}
	display := safeURLDisplay(&canonical)
	content, err := r.fetcher.Fetch(r.ctx, canonical.String(), r.request.AllowPrivate)
	if err != nil {
		rawURLs := []string{canonical.String()}
		if parsed != nil {
			rawURLs = append(rawURLs, parsed.String())
		}
		return readResult{}, newError(withHint(errorDiag(CodeFetch,
			fmt.Sprintf("fetch %s: %s", display, scrubImportURL(err.Error(), rawURLs...))),
			"check the import URL; private network targets require allow_private_sources"))
	}
	if len(content) > MaxImportFileBytes {
		return readResult{}, newError(errorDiag(CodeLimit,
			fmt.Sprintf("import URL %s exceeds the single file limit of %d bytes", display, MaxImportFileBytes)))
	}
	if err := r.addBytes(len(content)); err != nil {
		return readResult{}, err
	}
	return readResult{
		content:  content,
		label:    display,
		source:   sourceURL,
		provider: providerURL,
		baseURL:  directoryURL(&canonical),
		key:      "url:" + canonical.String(),
		native:   hasNativeExtension(canonical.Path),
	}, nil
}

// readLocalReference resolves a non-URL reference against the current provider.
func (r *resolver) readLocalReference(reference string, base refBase) (readResult, error) {
	dirs := []string{base.dir}
	if base.dir != "" {
		dirs = append(dirs, "")
	}
	switch base.provider {
	case providerZip:
		if rr, found, err := r.lookupVirtual(reference, dirs, providerZip); err != nil {
			return readResult{}, err
		} else if found {
			return rr, nil
		}
		return readResult{}, missingReference(reference)
	case providerFiles:
		if rr, found, err := r.lookupVirtual(reference, dirs, providerFiles); err != nil {
			return readResult{}, err
		} else if found {
			return rr, nil
		}
		return r.readLocalFallback(base, reference, false)
	case providerLocal:
		return r.readLocalFile(reference, base.localDir)
	case providerInline:
		if rr, found, err := r.lookupVirtual(reference, dirs, providerFiles, providerZip); err != nil {
			return readResult{}, err
		} else if found {
			return rr, nil
		}
		return r.readLocalFallback(base, reference, false)
	default:
		if rr, found, err := r.lookupFilesRaw(reference); err != nil {
			return readResult{}, err
		} else if found {
			return rr, nil
		}
		if rr, found, err := r.lookupVirtual(reference, dirs, providerFiles); err != nil {
			return readResult{}, err
		} else if found {
			return rr, nil
		}
		if rr, found, err := r.lookupVirtual(reference, dirs, providerZip); err != nil {
			return readResult{}, err
		} else if found {
			return rr, nil
		}
		return r.readLocalFallback(base, reference, true)
	}
}

// lookupFilesRaw matches a caller-supplied virtual file by its exact key. It
// keeps paths supplied by the caller (such as an absolute entry path) usable
// without treating them as path traversal.
func (r *resolver) lookupFilesRaw(reference string) (readResult, bool, error) {
	content, ok := r.files[reference]
	if !ok {
		return readResult{}, false, nil
	}
	key := cleanVirtualKey(reference)
	rr, err := r.virtualResult(key, content, providerFiles, reference)
	if err != nil {
		return readResult{}, false, err
	}
	return rr, true, nil
}

// lookupVirtual resolves one reference inside the given virtual file systems.
func (r *resolver) lookupVirtual(reference string, dirs []string, providers ...providerKind) (readResult, bool, error) {
	escaped := false
	for _, dir := range dirs {
		key, ok := normalizeVirtualPath(dir, reference)
		if !ok {
			escaped = true
			continue
		}
		for _, provider := range providers {
			content, found := r.virtualFile(provider, key)
			if !found {
				continue
			}
			rr, err := r.virtualResult(key, content, provider, key)
			if err != nil {
				return readResult{}, false, err
			}
			return rr, true, nil
		}
	}
	if escaped {
		return readResult{}, false, newError(withHint(errorDiag(CodeEscape,
			fmt.Sprintf("import reference %q escapes the import root", reference)),
			"references must stay inside the import root or zip bundle"))
	}
	return readResult{}, false, nil
}

// readLocalFallback resolves a reference from a virtual file system against the
// local import root when one is configured.
func (r *resolver) readLocalFallback(base refBase, reference string, requireRoot bool) (readResult, error) {
	if r.root == "" {
		if requireRoot {
			return readResult{}, newError(withHint(errorDiag(CodeEscape,
				fmt.Sprintf("local import reference %q requires import_root to be configured", reference)),
				"set import_root to the directory that contains the import"))
		}
		return readResult{}, missingReference(reference)
	}
	return r.readLocalFile(reference, base.dir)
}

// readLocalFile reads one path relative to dir (or the import root) after
// enforcing the import root, symlink and size boundaries.
func (r *resolver) readLocalFile(reference, dir string) (readResult, error) {
	if r.root == "" {
		return readResult{}, newError(withHint(errorDiag(CodeEscape,
			"local import references require import_root to be configured"),
			"set import_root to the directory that contains the import"))
	}
	if strings.ContainsRune(reference, 0) || strings.HasPrefix(reference, "/") || filepath.IsAbs(reference) {
		return readResult{}, newError(errorDiag(CodeEscape,
			fmt.Sprintf("absolute import path %q is not allowed", reference)))
	}
	baseDir := dir
	if baseDir == "" {
		baseDir = r.root
	}
	candidate := filepath.Join(baseDir, filepath.FromSlash(reference))
	rr, err := r.readLocalCandidate(candidate, reference)
	if err == nil {
		return rr, nil
	}
	if !hasDiagCode(err, CodeMissingRef) {
		return readResult{}, err
	}
	if baseDir != r.root {
		fallback := filepath.Join(r.root, filepath.FromSlash(reference))
		if fallback != candidate {
			if rr, fallbackErr := r.readLocalCandidate(fallback, reference); fallbackErr == nil {
				return rr, nil
			} else if !hasDiagCode(fallbackErr, CodeMissingRef) {
				return readResult{}, fallbackErr
			}
		}
	}
	return readResult{}, missingReference(reference)
}

// readLocalCandidate reads one absolute local candidate inside the import root.
func (r *resolver) readLocalCandidate(candidate, display string) (readResult, error) {
	absolute := candidate
	if !filepath.IsAbs(absolute) {
		absolute = filepath.Join(r.root, absolute)
	}
	if within, err := withinRoot(r.root, absolute); err != nil || !within {
		return readResult{}, newError(errorDiag(CodeEscape,
			fmt.Sprintf("import path %q escapes the import root", display)))
	}
	evaluated, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return readResult{}, missingReference(display)
		}
		return readResult{}, newError(errorDiag(CodeEscape,
			fmt.Sprintf("cannot resolve import path %q: %v", display, err)))
	}
	if within, err := withinRoot(r.root, evaluated); err != nil || !within {
		return readResult{}, newError(withHint(errorDiag(CodeEscape,
			fmt.Sprintf("import path %q resolves outside the import root through a symlink", display)),
			"keep imported files physically inside import_root"))
	}
	info, err := os.Stat(evaluated)
	if err != nil {
		return readResult{}, missingReference(display)
	}
	if info.IsDir() {
		return readResult{}, newError(withHint(errorDiag(CodeMissingRef,
			fmt.Sprintf("import reference %q is a directory", display)),
			"reference a file"))
	}
	if info.Size() > MaxImportFileBytes {
		return readResult{}, newError(errorDiag(CodeLimit,
			fmt.Sprintf("import file %q exceeds the single file limit of %d bytes", display, MaxImportFileBytes)))
	}
	content, err := os.ReadFile(evaluated)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return readResult{}, missingReference(display)
		}
		return readResult{}, newError(errorDiag(CodeMissingRef,
			fmt.Sprintf("read import file %q: %v", display, err)))
	}
	if len(content) > MaxImportFileBytes {
		return readResult{}, newError(errorDiag(CodeLimit,
			fmt.Sprintf("import file %q exceeds the single file limit of %d bytes", display, MaxImportFileBytes)))
	}
	if err := r.addBytes(len(content)); err != nil {
		return readResult{}, err
	}
	label := display
	if relative, err := filepath.Rel(r.root, evaluated); err == nil {
		label = filepath.ToSlash(relative)
	}
	return readResult{
		content:  content,
		label:    label,
		source:   sourceFile,
		provider: providerLocal,
		localDir: filepath.Dir(evaluated),
		key:      "file:" + evaluated,
		native:   hasNativeExtension(evaluated),
	}, nil
}

// virtualFile returns one virtual file from the requested provider.
func (r *resolver) virtualFile(provider providerKind, key string) ([]byte, bool) {
	switch provider {
	case providerFiles:
		content, ok := r.files[key]
		return content, ok
	case providerZip:
		content, ok := r.zipFiles[key]
		return content, ok
	}
	return nil, false
}

// virtualResult builds one size-checked readResult for a virtual file.
func (r *resolver) virtualResult(key string, content []byte, provider providerKind, label string) (readResult, error) {
	if len(content) > MaxImportFileBytes {
		return readResult{}, newError(errorDiag(CodeLimit,
			fmt.Sprintf("import file %q exceeds the single file limit of %d bytes", label, MaxImportFileBytes)))
	}
	if err := r.addBytes(len(content)); err != nil {
		return readResult{}, err
	}
	source := sourceFile
	if provider == providerZip {
		source = sourceZip
	}
	return readResult{
		content:  content,
		label:    label,
		source:   source,
		provider: provider,
		dir:      path.Dir(key),
		key:      string(provider) + ":" + key,
		native:   hasNativeExtension(key),
	}, nil
}

// unpackZip validates and unpacks the optional zip bundle into a virtual root.
func (r *resolver) unpackZip() error {
	if len(r.request.Zip) == 0 {
		return nil
	}
	reader, err := zip.NewReader(bytes.NewReader(r.request.Zip), int64(len(r.request.Zip)))
	if err != nil {
		return newError(errorDiag(CodeZipPath, fmt.Sprintf("zip bundle is not readable: %v", err)))
	}
	if len(reader.File) > MaxZipEntries {
		return newError(errorDiag(CodeLimit,
			fmt.Sprintf("zip bundle has %d entries, more than the %d limit", len(reader.File), MaxZipEntries)))
	}
	files := make(map[string][]byte, len(reader.File))
	var total int64
	for _, file := range reader.File {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if file.FileInfo().IsDir() {
			continue
		}
		if file.Mode()&os.ModeSymlink != 0 {
			return newError(errorDiag(CodeZipPath,
				fmt.Sprintf("zip bundle contains a symlink entry %q", file.Name)))
		}
		if file.Flags&0x1 != 0 {
			return newError(errorDiag(CodeZipPath,
				fmt.Sprintf("zip bundle contains an encrypted entry %q", file.Name)))
		}
		name := strings.ReplaceAll(file.Name, "\\", "/")
		key, ok := normalizeVirtualPath("", name)
		if !ok {
			return newError(withHint(errorDiag(CodeZipPath,
				fmt.Sprintf("zip bundle contains an illegal member path %q", file.Name)),
				"zip members must be relative paths without '..' segments"))
		}
		if _, duplicate := files[key]; duplicate {
			return newError(errorDiag(CodeZipPath,
				fmt.Sprintf("zip bundle contains duplicate member %q", key)))
		}
		if file.UncompressedSize64 > MaxImportFileBytes {
			return newError(errorDiag(CodeLimit,
				fmt.Sprintf("zip member %q exceeds the single file limit of %d bytes", file.Name, MaxImportFileBytes)))
		}
		handle, err := file.Open()
		if err != nil {
			return newError(errorDiag(CodeZipPath, fmt.Sprintf("open zip member %q: %v", file.Name, err)))
		}
		content, err := io.ReadAll(io.LimitReader(handle, MaxImportFileBytes+1))
		closeErr := handle.Close()
		if err != nil {
			return newError(errorDiag(CodeZipPath, fmt.Sprintf("read zip member %q: %v", file.Name, err)))
		}
		if closeErr != nil {
			return newError(errorDiag(CodeZipPath, fmt.Sprintf("close zip member %q: %v", file.Name, closeErr)))
		}
		if int64(len(content)) > MaxImportFileBytes {
			return newError(errorDiag(CodeLimit,
				fmt.Sprintf("zip member %q exceeds the single file limit of %d bytes", file.Name, MaxImportFileBytes)))
		}
		total += int64(len(content))
		if total > MaxImportTotalBytes {
			return newError(errorDiag(CodeLimit,
				fmt.Sprintf("zip bundle exceeds the total size limit of %d bytes", MaxImportTotalBytes)))
		}
		files[key] = content
	}
	r.zipFiles = files
	return nil
}

// enter pushes one canonical key on the import stack, rejecting cycles.
func (r *resolver) enter(key, label string) error {
	for _, active := range r.stack {
		if active != key {
			continue
		}
		return newError(withHint(errorDiag(CodeCycle,
			fmt.Sprintf("import cycle detected at %q", label)),
			"remove the recursive import reference"))
	}
	r.stack = append(r.stack, key)
	return nil
}

// leave pops the current import key.
func (r *resolver) leave() {
	if len(r.stack) == 0 {
		return
	}
	r.stack = r.stack[:len(r.stack)-1]
}

// addBytes accounts one resolved body against the total size limit.
func (r *resolver) addBytes(count int) error {
	r.totalBytes += int64(count)
	if r.totalBytes > MaxImportTotalBytes {
		return newError(errorDiag(CodeLimit,
			fmt.Sprintf("import exceeds the total size limit of %d bytes", MaxImportTotalBytes)))
	}
	return nil
}

// countItems accounts resolved items against the item limit.
func (r *resolver) countItems(count int) error {
	r.items += count
	if r.items > MaxImportItems {
		return newError(errorDiag(CodeLimit,
			fmt.Sprintf("import has more than %d items", MaxImportItems)))
	}
	return nil
}

// decodeNativeRouting parses one native routing YAML document, removes its
// imports list and validates the remaining document with the routing schema.
func decodeNativeRouting(content []byte) (domain.Routing, nativeMeta, []string, domain.Diagnostics) {
	fail := func(message string) (domain.Routing, nativeMeta, []string, domain.Diagnostics) {
		return domain.Routing{}, nativeMeta{}, nil, domain.Diagnostics{errorDiag(CodeSyntax, message)}
	}
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return fail("native routing YAML is invalid: " + err.Error())
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fail("native routing document must contain a single YAML document")
		}
		return fail("native routing YAML is invalid: " + err.Error())
	}
	if len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return fail("native routing document must be a mapping with a version field")
	}
	root := document.Content[0]
	var (
		imports     []string
		meta        nativeMeta
		importsSeen int
		kept        = make([]*yaml.Node, 0, len(root.Content))
	)
	for index := 0; index+1 < len(root.Content); index += 2 {
		key, value := root.Content[index], root.Content[index+1]
		switch key.Value {
		case "imports":
			importsSeen++
			if importsSeen > 1 {
				return fail("native routing document defines imports more than once")
			}
			if value.Kind != yaml.SequenceNode {
				return fail("native routing imports must be a list of references")
			}
			for _, item := range value.Content {
				if item.Kind != yaml.ScalarNode {
					return fail("native routing imports must be a list of references")
				}
				imports = append(imports, item.Value)
			}
			continue
		case "compile_options":
			if value.Kind == yaml.MappingNode {
				for pair := 0; pair+1 < len(value.Content); pair += 2 {
					switch value.Content[pair].Value {
					case "enable_rules":
						meta.enableSet = true
					case "overwrite_base_rules":
						meta.overwriteSet = true
					}
				}
			}
		case "node_ops":
			if value.Kind == yaml.MappingNode {
				for pair := 0; pair+1 < len(value.Content); pair += 2 {
					if value.Content[pair].Value != "emoji" || value.Content[pair+1].Kind != yaml.MappingNode {
						continue
					}
					emoji := value.Content[pair+1]
					for field := 0; field+1 < len(emoji.Content); field += 2 {
						switch emoji.Content[field].Value {
						case "add":
							meta.emojiAddSet = true
						case "remove_old":
							meta.emojiRemoveSet = true
						}
					}
				}
			}
		}
		kept = append(kept, key, value)
	}
	root.Content = kept
	encoded, err := yaml.Marshal(root)
	if err != nil {
		return fail("encode native routing YAML: " + err.Error())
	}
	model, err := routingpkg.Parse(encoded)
	if err != nil {
		return fail("native routing document is invalid: " + err.Error())
	}
	return model, meta, imports, nil
}

// withinRoot reports whether absolute stays inside root after cleaning.
func withinRoot(root, absolute string) (bool, error) {
	relative, err := filepath.Rel(root, absolute)
	if err != nil {
		return false, err
	}
	if relative == "." {
		return true, nil
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return false, nil
	}
	return true, nil
}

// normalizeVirtualPath joins dir and reference into a normalized virtual path.
// ok is false when the reference is absolute or escapes the virtual root.
func normalizeVirtualPath(dir, reference string) (string, bool) {
	reference = strings.ReplaceAll(reference, "\\", "/")
	if reference == "" || strings.ContainsRune(reference, 0) {
		return "", false
	}
	if path.IsAbs(reference) || filepath.IsAbs(reference) {
		return "", false
	}
	joined := path.Clean(path.Join(dir, reference))
	if joined == "." || joined == ".." || strings.HasPrefix(joined, "../") {
		return "", false
	}
	return joined, true
}

// cleanVirtualKey cleans a caller-supplied virtual path for tree bookkeeping.
func cleanVirtualKey(key string) string {
	normalized := path.Clean(strings.ReplaceAll(key, "\\", "/"))
	if normalized == "." {
		return ""
	}
	return normalized
}

// virtualParentDir returns the directory part of a virtual path.
func virtualParentDir(key string) string {
	directory := path.Dir(strings.ReplaceAll(key, "\\", "/"))
	if directory == "." {
		return ""
	}
	return directory
}

// hasNativeExtension reports whether a path or URL path ends in .yaml/.yml.
func hasNativeExtension(reference string) bool {
	extension := strings.ToLower(path.Ext(reference))
	return extension == ".yaml" || extension == ".yml"
}

// directoryURL returns the base URL used to resolve references relative to a
// remote document.
func directoryURL(parsed *url.URL) *url.URL {
	base := *parsed
	base.Fragment = ""
	base.RawQuery = ""
	base.ForceQuery = false
	dirPath := base.Path
	if dirPath == "" {
		dirPath = "/"
	} else if !strings.HasSuffix(dirPath, "/") {
		if separator := strings.LastIndexByte(dirPath, '/'); separator >= 0 {
			dirPath = dirPath[:separator+1]
		} else {
			dirPath = "/"
		}
	}
	base.Path = dirPath
	base.RawPath = ""
	return &base
}

// contentHash renders the SHA-256 of one resolved body.
func contentHash(content []byte) string {
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:])
}

// isWholeFileImport reports whether one document entry is a whole-file import
// directive. Whole-file imports are only allowed in [custom].
func isWholeFileImport(entry documentEntry) bool {
	if entry.Import || entry.Section != "custom" {
		return false
	}
	switch entry.Key {
	case "import", "include", "imports":
		return true
	}
	return false
}

// importableItemKey reports whether item-level !!import: is supported for one
// section/key pair.
func importableItemKey(section, key string) bool {
	switch section {
	case "custom":
		switch key {
		case "custom_proxy_group", "ruleset", "surge_ruleset", "rename", "emoji",
			"include_remarks", "exclude_remarks":
			return true
		}
	case "proxy_groups":
		return key == "custom_proxy_group"
	case "rulesets":
		return key == "ruleset"
	case "node_pref":
		return key == "rename_node"
	case "emojis":
		return key == "rule"
	}
	return false
}

// depthError reports the nesting limit violation.
func depthError() error {
	return newError(errorDiag(CodeLimit,
		fmt.Sprintf("import nesting exceeds the depth limit of %d", MaxImportDepth)))
}

// missingReference builds the missing-reference diagnostic.
func missingReference(reference string) error {
	return newError(errorDiag(CodeMissingRef,
		fmt.Sprintf("import reference %q does not exist", reference)))
}

// hasDiagCode reports whether err carries a diagnostic with the given code.
func hasDiagCode(err error, code domain.DiagnosticCode) bool {
	for _, diag := range diagnosticsOf(err) {
		if diag.Code == code {
			return true
		}
	}
	return false
}

// withOriginLine attaches the containing document and line to the diagnostics
// of err when they are not already located.
func withOriginLine(err error, origin readResult, line int) error {
	diagnostics := diagnosticsOf(err)
	if len(diagnostics) == 0 {
		return err
	}
	location := originLocation(Origin{Ref: origin.label, Kind: origin.source}, "")
	updated := make(domain.Diagnostics, 0, len(diagnostics))
	for _, diag := range diagnostics {
		if diag.Location == nil {
			diag.Location = domain.Location{}
		}
		for key, value := range location {
			if _, exists := diag.Location[key]; !exists {
				diag.Location[key] = value
			}
		}
		if line > 0 {
			if _, exists := diag.Location["line"]; !exists {
				diag.Location["line"] = line
			}
		}
		updated = append(updated, diag)
	}
	return &Error{Diagnostics: updated}
}
