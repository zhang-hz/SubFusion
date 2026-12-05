package fusion

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
)

// YAML boundary: input base documents are parsed strictly (single document,
// string mapping keys, unique keys, no alias cycles, bounded depth/size) and the
// generated configuration is serialized with an explicit key order so output
// bytes never depend on Go map iteration order.
const (
	maxYAMLDepth = 128
	maxYAMLNodes = 200000
)

// orderedEntries is a mapping serialized in exactly the given key order. The
// generator uses it for sections whose order is part of the output contract
// (the top-level document and the generated DNS policy mapping).
type orderedEntries []orderedEntry

// orderedEntry is one explicit mapping entry.
type orderedEntry struct {
	key   string
	value any
}

// keyedMapping is a decoded mapping serialized with its known keys first (in
// contract order) and every remaining/unknown key after them, sorted. It keeps
// unknown/Alpha fields of nodes, groups and sections transparent while making
// field order deterministic.
type keyedMapping struct {
	value map[string]any
	keys  []string
}

// encodeDocument serializes the final configuration document.
func encodeDocument(doc orderedEntries) ([]byte, error) {
	value, err := encodeValue(doc)
	if err != nil {
		return nil, err
	}
	root := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{value}}
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(root); err != nil {
		return nil, fmt.Errorf("fusion: encode configuration YAML: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("fusion: encode configuration YAML: %w", err)
	}
	return unescapeWideRunes(buf.Bytes()), nil
}

// unescapeWideRunes turns the yaml.v3 "\U0001F1ED"-style escapes of
// supplementary-plane runes (emoji node/group names) back into literal UTF-8.
// yaml.v3's emitter does not treat four-byte UTF-8 as printable, but a YAML
// double-quoted scalar accepts raw UTF-8, so the configuration stays valid while
// node and group names remain readable. Escape sequences preceded by an escaping
// backslash are left untouched.
func unescapeWideRunes(encoded []byte) []byte {
	out := make([]byte, 0, len(encoded))
	for i := 0; i < len(encoded); {
		if encoded[i] == '\\' && i+10 <= len(encoded) && encoded[i+1] == 'U' {
			backslashes := 0
			for j := len(out) - 1; j >= 0 && out[j] == '\\'; j-- {
				backslashes++
			}
			if backslashes%2 == 0 {
				value, err := strconv.ParseUint(string(encoded[i+2:i+10]), 16, 32)
				if err == nil {
					candidate := rune(value)
					if utf8.ValidRune(candidate) && candidate >= 0x10000 {
						out = utf8.AppendRune(out, candidate)
						i += 10
						continue
					}
				}
			}
		}
		out = append(out, encoded[i])
		i++
	}
	return out
}

// encodeValue converts one decoded or generated value into a yaml.Node. Fresh
// nodes carry no comments and no anchors, so the output is always a plain block
// document.
func encodeValue(value any) (*yaml.Node, error) {
	switch typed := value.(type) {
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	case orderedEntries:
		return encodeOrderedEntries(typed)
	case keyedMapping:
		return encodeKeyedMapping(typed)
	case map[string]any:
		return encodeSortedMapping(typed)
	case []string:
		items := make([]any, len(typed))
		for i, item := range typed {
			items[i] = item
		}
		return encodeSequence(items)
	case []domain.Rule:
		items := make([]any, len(typed))
		for i, item := range typed {
			items[i] = string(item)
		}
		return encodeSequence(items)
	case []map[string]any:
		items := make([]any, len(typed))
		for i, item := range typed {
			items[i] = item
		}
		return encodeSequence(items)
	case []any:
		return encodeSequence(typed)
	default:
		var node yaml.Node
		if err := node.Encode(value); err != nil {
			return nil, fmt.Errorf("fusion: encode YAML value %T: %w", value, err)
		}
		return &node, nil
	}
}

// encodeSequence builds a block-style sequence.
func encodeSequence(items []any) (*yaml.Node, error) {
	node := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, item := range items {
		encoded, err := encodeValue(item)
		if err != nil {
			return nil, err
		}
		node.Content = append(node.Content, encoded)
	}
	return node, nil
}

// encodeOrderedEntries builds a mapping in the given entry order.
func encodeOrderedEntries(entries orderedEntries) (*yaml.Node, error) {
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, entry := range entries {
		encoded, err := encodeValue(entry.value)
		if err != nil {
			return nil, err
		}
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: entry.key}, encoded)
	}
	return node, nil
}

// encodeKeyedMapping builds a mapping with the known keys in contract order and
// every remaining key sorted after them.
func encodeKeyedMapping(mapping keyedMapping) (*yaml.Node, error) {
	keys := orderKeys(mapping.value, mapping.keys)
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, key := range keys {
		encoded, err := encodeValue(mapping.value[key])
		if err != nil {
			return nil, err
		}
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, encoded)
	}
	return node, nil
}

// encodeSortedMapping builds a mapping with keys sorted lexicographically. It is
// the fallback for decoded unknown/Alpha sections: values survive unchanged, only
// their order is normalized.
func encodeSortedMapping(mapping map[string]any) (*yaml.Node, error) {
	return encodeKeyedMapping(keyedMapping{value: mapping})
}

// orderKeys returns the present mapping keys: first the ones named in known, in
// that order, then every remaining key sorted.
func orderKeys(mapping map[string]any, known []string) []string {
	keys := make([]string, 0, len(mapping))
	seen := make(map[string]struct{}, len(mapping))
	for _, key := range known {
		if _, present := mapping[key]; !present {
			continue
		}
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	rest := make([]string, 0, len(mapping)-len(keys))
	for key := range mapping {
		if _, present := seen[key]; present {
			continue
		}
		rest = append(rest, key)
	}
	sort.Strings(rest)
	return append(keys, rest...)
}

// yamlError carries one strict-YAML violation as a diagnostic.
type yamlError struct {
	code    domain.DiagnosticCode
	message string
	line    int
	hint    string
}

// Error implements error for internal wrapping.
func (e *yamlError) Error() string { return e.message }

// decodeStrictYAML parses one base document into a string-keyed mapping. It
// rejects multiple documents, duplicate keys, non-string keys, alias cycles and
// unbounded nesting. Comments and anchors are resolved; callers only see values.
func decodeStrictYAML(body []byte) (map[string]any, *yamlError) {
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return nil, &yamlError{code: codeYAML, message: "base YAML is not valid", line: yamlErrorLine(err), hint: err.Error()}
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, &yamlError{code: codeYAML, message: "base YAML has an invalid second document", line: yamlErrorLine(err), hint: err.Error()}
		}
		return nil, &yamlError{code: codeYAML, message: "base must contain a single YAML document"}
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return nil, &yamlError{code: codeYAML, message: "base YAML document is empty"}
	}
	root := document.Content[0]
	visited := 0
	if perr := validateYAMLTree(root, 0, &visited, make(map[*yaml.Node]bool)); perr != nil {
		return nil, perr
	}
	if root.Kind != yaml.MappingNode {
		return nil, &yamlError{code: codeType, message: "base must be a YAML mapping", line: root.Line}
	}
	var mapping map[string]any
	if err := root.Decode(&mapping); err != nil {
		return nil, &yamlError{code: codeYAML, message: "base mapping cannot be decoded", line: root.Line, hint: err.Error()}
	}
	if mapping == nil {
		mapping = map[string]any{}
	}
	return mapping, nil
}

// validateYAMLTree walks one document enforcing the strict YAML boundary.
func validateYAMLTree(node *yaml.Node, depth int, visited *int, visiting map[*yaml.Node]bool) *yamlError {
	if node == nil {
		return nil
	}
	*visited++
	if *visited > maxYAMLNodes {
		return &yamlError{code: codeYAML, message: "base YAML is too complex"}
	}
	if depth > maxYAMLDepth {
		return &yamlError{code: codeYAML, message: "base YAML nesting is too deep", line: node.Line}
	}
	if visiting[node] {
		return &yamlError{code: codeYAML, message: "base YAML contains an alias cycle", line: node.Line}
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
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return &yamlError{code: codeType, message: "base YAML mapping keys must be strings", line: key.Line}
			}
			if previousLine, duplicate := seen[key.Value]; duplicate {
				return &yamlError{
					code:    codeDupKey,
					message: fmt.Sprintf("duplicate mapping key %q", key.Value),
					line:    key.Line,
					hint:    fmt.Sprintf("the key is already defined at line %d", previousLine),
				}
			}
			seen[key.Value] = key.Line
			if perr := validateYAMLTree(node.Content[i+1], depth+1, visited, visiting); perr != nil {
				return perr
			}
		}
	case yaml.AliasNode:
		if node.Alias == nil {
			return &yamlError{code: codeYAML, message: "base YAML alias has no target", line: node.Line}
		}
		if perr := validateYAMLTree(node.Alias, depth+1, visited, visiting); perr != nil {
			return perr
		}
	case yaml.ScalarNode:
	default:
		return &yamlError{code: codeYAML, message: "base YAML contains an unsupported node", line: node.Line}
	}
	return nil
}

// yamlErrorLine extracts the first "line N" from a yaml.v3 error message.
func yamlErrorLine(err error) int {
	text := err.Error()
	index := bytes.Index([]byte(text), []byte("line "))
	if index < 0 {
		return 0
	}
	line := 0
	for _, r := range text[index+len("line "):] {
		if r < '0' || r > '9' {
			break
		}
		line = line*10 + int(r-'0')
	}
	return line
}
