package source

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
	"subfusion/internal/links"
)

const (
	// maxYAMLDepth bounds nesting so hostile documents cannot exhaust the
	// process stack while strict YAML validation walks the tree.
	maxYAMLDepth = 128
	// maxYAMLNodes bounds the total visited nodes (including anchors expanded
	// through aliases) of one source document.
	maxYAMLNodes = 200000
)

// Parser turns fetched or inline source content into a SourceSnapshot. It
// performs no I/O; Fetch is the network boundary.
type Parser struct {
	Links *links.Registry
}

// NewParser returns a parser with the default link registry.
func NewParser() *Parser { return &Parser{Links: links.NewRegistry()} }

func (p *Parser) registry() *links.Registry {
	if p.Links == nil {
		return links.NewRegistry()
	}
	return p.Links
}

// Parse auto-detects whether content is a mihomo YAML document or a
// base64/plain share-link subscription.
func (p *Parser) Parse(ctx context.Context, content []byte) (domain.SourceSnapshot, error) {
	return p.parse(ctx, content, domain.SourceFormatAuto, "")
}

// ParseFor parses content using the source definition's identity and format
// selector. An empty format behaves like "auto".
func (p *Parser) ParseFor(ctx context.Context, src domain.Source, content []byte) (domain.SourceSnapshot, error) {
	format := src.Format
	if format == "" {
		format = domain.SourceFormatAuto
	}
	return p.parse(ctx, content, format, src.ID)
}

func (p *Parser) parse(ctx context.Context, content []byte, format domain.SourceFormat, sourceID string) (domain.SourceSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return domain.SourceSnapshot{}, &ParseError{cause: err}
	}
	if !format.Valid() {
		return domain.SourceSnapshot{}, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeFormat, fmt.Sprintf("unsupported source format %q", format), "use auto, yaml or links", nil),
		}}
	}
	body := trimBOM(content)
	if len(bytes.TrimSpace(body)) == 0 {
		return domain.SourceSnapshot{}, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeEmpty, "source content is empty", "check the upstream subscription or paste the content", nil),
		}}
	}

	switch format {
	case domain.SourceFormatYAML:
		return p.parseYAML(body, sourceID)
	case domain.SourceFormatLinks:
		return p.parseLinks(body, sourceID)
	}

	// Auto: plain link lists are detected first because a link list is also a
	// syntactically valid YAML scalar.
	if lines, ok := plainLinkList(body); ok {
		return p.parseLinkLines(lines, sourceID)
	}
	yamlSnapshot, yamlErr := p.parseYAML(body, sourceID)
	if yamlErr == nil {
		return yamlSnapshot, nil
	}
	if decoded, ok := decodeSubscription(body); ok {
		if lines, ok := plainLinkList(decoded); ok {
			return p.parseLinkLines(lines, sourceID)
		}
		if candidates := linkCandidates(decoded); containsLink(candidates) {
			return p.parseLinkLines(candidates, sourceID)
		}
	}
	return domain.SourceSnapshot{}, yamlErr
}

// parseLinks parses an explicit links source, tolerating a base64 wrapper.
func (p *Parser) parseLinks(body []byte, sourceID string) (domain.SourceSnapshot, error) {
	if lines, ok := plainLinkList(body); ok {
		return p.parseLinkLines(lines, sourceID)
	}
	if decoded, ok := decodeSubscription(body); ok {
		if lines, ok := plainLinkList(decoded); ok {
			return p.parseLinkLines(lines, sourceID)
		}
		if candidates := linkCandidates(decoded); len(candidates) > 0 {
			return p.parseLinkLines(candidates, sourceID)
		}
	}
	// The format explicitly claims links, so report each non-empty line as an
	// invalid link instead of a generic structure error; this keeps per-line
	// diagnostics stable.
	candidates := linkCandidates(body)
	if len(candidates) == 0 {
		return domain.SourceSnapshot{}, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeEmpty, "link subscription contains no share links", "", nil),
		}}
	}
	return p.parseLinkLines(candidates, sourceID)
}

// linkLine is one candidate share link together with its 1-based source line.
type linkLine struct {
	number int
	text   string
}

// parseLinkLines parses one share link per line. Every invalid link is reported;
// a source either parses completely or fails.
func (p *Parser) parseLinkLines(lines []linkLine, sourceID string) (domain.SourceSnapshot, error) {
	registry := p.registry()
	nodes := make([]domain.Node, 0, len(lines))
	var diags domain.Diagnostics
	for _, line := range lines {
		node, err := registry.Parse(line.text)
		if err != nil {
			var linkErr *links.ParseError
			if errors.As(err, &linkErr) {
				diags = append(diags, linkErr.Diagnostic(line.number))
			} else {
				diags = append(diags, errorDiag(CodeLink, err.Error(), "", domain.Location{"line": line.number}))
			}
			continue
		}
		node.SourceID = sourceID
		if len(node.Domains) == 0 {
			node.Domains = nodeDomains(node.Raw)
		}
		nodes = append(nodes, node)
	}
	if diags.HasErrors() {
		return domain.SourceSnapshot{}, &ParseError{Diagnostics: diags}
	}
	if len(nodes) == 0 {
		return domain.SourceSnapshot{}, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeEmpty, "subscription contains no share links", "", nil),
		}}
	}
	return domain.SourceSnapshot{
		SourceID: sourceID,
		Nodes:    nodes,
	}, nil
}

// parseYAML parses a strict single-document mihomo source. Only proxies, dns and
// hosts are taken; every other top-level section is recorded as ignored.
func (p *Parser) parseYAML(body []byte, sourceID string) (domain.SourceSnapshot, error) {
	root, perr := decodeStrictYAML(body)
	if perr != nil {
		return domain.SourceSnapshot{}, perr
	}

	var (
		proxiesValue   *yaml.Node
		providersValue *yaml.Node
		dnsValue       *yaml.Node
		hostsValue     *yaml.Node
		ignored        []string
		warnings       domain.Diagnostics
	)
	for i := 0; i < len(root.Content); i += 2 {
		key := root.Content[i].Value
		value := root.Content[i+1]
		switch key {
		case "proxies":
			proxiesValue = value
		case "dns":
			dnsValue = value
		case "hosts":
			hostsValue = value
		case "proxy-providers":
			providersValue = value
			ignored = append(ignored, key)
		default:
			ignored = append(ignored, key)
		}
	}

	nodes, perr := decodeProxies(proxiesValue, sourceID)
	if perr != nil {
		return domain.SourceSnapshot{}, perr
	}
	if len(nodes) == 0 {
		if providersValue != nil {
			return domain.SourceSnapshot{}, &ParseError{Diagnostics: domain.Diagnostics{
				errorDiag(CodeProviderOnly, "source has proxy-providers but no inline proxies", "provider-only airport documents are not supported; use the inline proxies document", nil),
			}}
		}
		return domain.SourceSnapshot{}, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeNoProxies, "source YAML has no inline proxies", "a source must contain a non-empty proxies sequence", nil),
		}}
	}
	if providersValue != nil {
		warnings = append(warnings, warningDiag(CodeProviderOnly, "source proxy-providers section is ignored", nil))
	}
	for _, section := range ignored {
		if section == "Proxy" || section == "Proxy Group" || section == "Rule" {
			warnings = append(warnings, warningDiag(CodeYAML, fmt.Sprintf("legacy section %q is ignored", section), domain.Location{"section": section}))
		}
	}

	dns, perr := decodeMapping(dnsValue, "dns")
	if perr != nil {
		return domain.SourceSnapshot{}, perr
	}
	hosts, perr := decodeMapping(hostsValue, "hosts")
	if perr != nil {
		return domain.SourceSnapshot{}, perr
	}
	hostsValue2 := domain.Hosts(hosts)

	return domain.SourceSnapshot{
		SourceID:        sourceID,
		Nodes:           nodes,
		DNS:             dns,
		Hosts:           hostsValue2,
		IgnoredSections: ignored,
		Diagnostics:     warnings,
	}, nil
}

// decodeProxies decodes the proxies sequence into raw node mappings.
func decodeProxies(value *yaml.Node, sourceID string) ([]domain.Node, *ParseError) {
	value = resolveAlias(value)
	if value == nil || (value.Kind == yaml.ScalarNode && value.Tag == "!!null") {
		return nil, nil
	}
	if value.Kind != yaml.SequenceNode {
		return nil, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeStruct, "source proxies must be a sequence", "", domain.Location{"section": "proxies", "line": value.Line}),
		}}
	}
	nodes := make([]domain.Node, 0, len(value.Content))
	for i, item := range value.Content {
		item = resolveAlias(item)
		if item == nil || item.Kind != yaml.MappingNode {
			line := value.Line
			if item != nil {
				line = item.Line
			}
			return nil, &ParseError{Diagnostics: domain.Diagnostics{
				errorDiag(CodeStruct, fmt.Sprintf("proxies[%d] must be a mapping", i), "", domain.Location{"section": "proxies", "index": i, "line": line}),
			}}
		}
		var raw map[string]any
		if err := item.Decode(&raw); err != nil {
			return nil, &ParseError{Diagnostics: domain.Diagnostics{
				errorDiag(CodeStruct, fmt.Sprintf("proxies[%d] mapping cannot be decoded", i), "", domain.Location{"section": "proxies", "index": i, "line": item.Line}),
			}}
		}
		nodes = append(nodes, domain.Node{
			Raw:      raw,
			SourceID: sourceID,
			Domains:  nodeDomains(raw),
		})
	}
	return nodes, nil
}

// decodeMapping decodes an optional top-level mapping section (dns, hosts).
func decodeMapping(value *yaml.Node, section string) (map[string]any, *ParseError) {
	value = resolveAlias(value)
	if value == nil || (value.Kind == yaml.ScalarNode && value.Tag == "!!null") {
		return nil, nil
	}
	if value.Kind != yaml.MappingNode {
		return nil, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeStruct, fmt.Sprintf("source %s must be a mapping", section), "", domain.Location{"section": section, "line": value.Line}),
		}}
	}
	var mapping map[string]any
	if err := value.Decode(&mapping); err != nil {
		return nil, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeStruct, fmt.Sprintf("source %s mapping cannot be decoded", section), "", domain.Location{"section": section, "line": value.Line}),
		}}
	}
	return mapping, nil
}

// resolveAlias follows YAML alias indirection for a section value.
func resolveAlias(node *yaml.Node) *yaml.Node {
	for i := 0; node != nil && node.Kind == yaml.AliasNode && node.Alias != nil && i < 32; i++ {
		node = node.Alias
	}
	return node
}

// decodeStrictYAML enforces the source YAML boundary: one document, a mapping
// root, unique string mapping keys, no alias cycles and bounded complexity.
func decodeStrictYAML(body []byte) (*yaml.Node, *ParseError) {
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return nil, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeYAML, "source is not valid YAML", "", domain.Location{"line": yamlErrorLine(err)}),
		}, cause: err}
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, &ParseError{Diagnostics: domain.Diagnostics{
				errorDiag(CodeYAML, "source YAML has an invalid second document", "", domain.Location{"line": yamlErrorLine(err)}),
			}, cause: err}
		}
		return nil, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeYAML, "source YAML must contain a single document", "", nil),
		}}
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return nil, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeYAML, "source YAML document is empty", "", nil),
		}}
	}
	root := document.Content[0]
	visiting := make(map[*yaml.Node]bool)
	visited := 0
	if perr := validateYAMLTree(root, 0, &visited, visiting); perr != nil {
		return nil, perr
	}
	if root.Kind != yaml.MappingNode {
		return nil, &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeStruct, "source YAML top-level value must be a mapping", "a source is a mihomo config document or a share-link subscription", domain.Location{"line": root.Line}),
		}}
	}
	return root, nil
}

// validateYAMLTree walks the document enforcing strict YAML rules.
func validateYAMLTree(node *yaml.Node, depth int, visited *int, visiting map[*yaml.Node]bool) *ParseError {
	if node == nil {
		return nil
	}
	*visited++
	if *visited > maxYAMLNodes {
		return &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeYAML, "source YAML is too complex", "", nil),
		}}
	}
	if depth > maxYAMLDepth {
		return &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeYAML, "source YAML nesting is too deep", "", domain.Location{"line": node.Line}),
		}}
	}
	if visiting[node] {
		return &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeYAML, "source YAML contains an alias cycle", "", domain.Location{"line": node.Line}),
		}}
	}
	visiting[node] = true
	defer delete(visiting, node)

	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, child := range node.Content {
			if perr := validateYAMLTree(child, depth+1, visited, visiting); perr != nil {
				return perr
			}
		}
	case yaml.MappingNode:
		seen := make(map[string]int, len(node.Content)/2)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			value := node.Content[i+1]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return &ParseError{Diagnostics: domain.Diagnostics{
					errorDiag(CodeYAML, "source YAML mapping keys must be strings", "", domain.Location{"line": key.Line}),
				}}
			}
			if previousLine, duplicate := seen[key.Value]; duplicate {
				return &ParseError{Diagnostics: domain.Diagnostics{
					errorDiag(CodeYAML, fmt.Sprintf("duplicate mapping key %q", key.Value), "remove or merge the duplicated key", domain.Location{
						"line": key.Line, "key": key.Value, "previous_line": previousLine,
					}),
				}}
			}
			seen[key.Value] = key.Line
			if perr := validateYAMLTree(value, depth+1, visited, visiting); perr != nil {
				return perr
			}
		}
	case yaml.AliasNode:
		if node.Alias == nil {
			return &ParseError{Diagnostics: domain.Diagnostics{
				errorDiag(CodeYAML, "source YAML alias has no target", "", domain.Location{"line": node.Line}),
			}}
		}
		if perr := validateYAMLTree(node.Alias, depth+1, visited, visiting); perr != nil {
			return perr
		}
	case yaml.ScalarNode:
	default:
		return &ParseError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeYAML, "source YAML contains an unsupported node", "", domain.Location{"line": node.Line}),
		}}
	}
	return nil
}

// yamlErrorLine extracts the first "line N" from a yaml.v3 error message.
func yamlErrorLine(err error) int {
	text := err.Error()
	index := strings.Index(text, "line ")
	if index < 0 {
		return 0
	}
	digits := text[index+len("line "):]
	line := 0
	for _, r := range digits {
		if r < '0' || r > '9' {
			break
		}
		line = line*10 + int(r-'0')
	}
	return line
}

// trimBOM removes a leading UTF-8 byte order mark.
func trimBOM(content []byte) []byte {
	return bytes.TrimPrefix(content, []byte{0xEF, 0xBB, 0xBF})
}

// linkCandidates returns the non-empty, non-comment lines with their 1-based
// source line numbers.
func linkCandidates(content []byte) []linkLine {
	lines := strings.Split(string(content), "\n")
	candidates := make([]linkLine, 0, len(lines))
	for index, line := range lines {
		trimmed := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		candidates = append(candidates, linkLine{number: index + 1, text: trimmed})
	}
	return candidates
}

// containsLink reports whether at least one candidate line is a share link.
func containsLink(lines []linkLine) bool {
	for _, line := range lines {
		if looksLikeLink(line.text) {
			return true
		}
	}
	return false
}

// plainLinkList reports whether every non-empty, non-comment line is a share
// link. It returns the trimmed links in source order with their line numbers.
func plainLinkList(content []byte) ([]linkLine, bool) {
	candidates := linkCandidates(content)
	if len(candidates) == 0 {
		return nil, false
	}
	for _, line := range candidates {
		if !looksLikeLink(line.text) {
			return nil, false
		}
	}
	return candidates, true
}

// looksLikeLink reports whether line starts with a link scheme.
func looksLikeLink(line string) bool {
	index := strings.Index(line, "://")
	if index <= 0 {
		return false
	}
	for i, r := range line[:index] {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9' && i > 0:
		case (r == '+' || r == '.' || r == '-') && i > 0:
		default:
			return false
		}
	}
	return true
}

// decodeSubscription decodes a whole base64 subscription body.
func decodeSubscription(content []byte) ([]byte, bool) {
	compact := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, string(content))
	if len(compact) < 8 || strings.Contains(compact, "://") {
		return nil, false
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, encoding := range encodings {
		decoded, err := encoding.DecodeString(compact)
		if err != nil || !utf8.Valid(decoded) {
			continue
		}
		if bytes.Contains(decoded, []byte("://")) {
			return decoded, true
		}
	}
	return nil, false
}

// nodeDomains returns the DNS names a node needs resolved: its server when it
// is not an IP literal and the ECH query server name.
func nodeDomains(raw map[string]any) []string {
	domains := make([]string, 0, 2)
	seen := make(map[string]struct{}, 2)
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || net.ParseIP(value) != nil {
			return
		}
		if _, duplicate := seen[value]; duplicate {
			return
		}
		seen[value] = struct{}{}
		domains = append(domains, value)
	}
	if server, ok := raw["server"].(string); ok {
		add(server)
	}
	if ech, ok := raw["ech-opts"].(map[string]any); ok {
		if queryServerName, ok := ech["query-server-name"].(string); ok {
			add(queryServerName)
		}
	}
	return domains
}

// Stats is the deterministic source-test summary of one parsed snapshot.
type Stats struct {
	NodeCount int            `json:"node_count"`
	NodeTypes map[string]int `json:"node_types"`
	Domains   []string       `json:"domains"`
	Hosts     int            `json:"hosts"`
	Ignored   []string       `json:"ignored,omitempty"`
}

// SnapshotStats computes the source-test statistics of a snapshot.
func SnapshotStats(snapshot domain.SourceSnapshot) Stats {
	stats := Stats{
		NodeCount: len(snapshot.Nodes),
		NodeTypes: make(map[string]int),
		Domains:   []string{},
		Hosts:     len(snapshot.Hosts),
		Ignored:   append([]string(nil), snapshot.IgnoredSections...),
	}
	seenDomains := make(map[string]struct{})
	for _, node := range snapshot.Nodes {
		nodeType, _ := node.Raw["type"].(string)
		if nodeType == "" {
			nodeType = "unknown"
		}
		stats.NodeTypes[nodeType]++
		for _, domainName := range node.Domains {
			if _, duplicate := seenDomains[domainName]; duplicate {
				continue
			}
			seenDomains[domainName] = struct{}{}
			stats.Domains = append(stats.Domains, domainName)
		}
	}
	return stats
}
