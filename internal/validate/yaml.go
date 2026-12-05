package validate

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
)

// Strict YAML boundary of the validator: the generated candidate and every
// provider document must be one document with string mapping keys, unique keys,
// no alias cycles and bounded nesting. This is the internal phase-1 check that
// runs before the mihomo binary.
const (
	maxYAMLDepth = 128
	maxYAMLNodes = 200000
)

// yamlError carries one strict-YAML violation as a diagnostic.
type yamlError struct {
	code    domain.DiagnosticCode
	message string
	line    int
	hint    string
}

// Error implements error.
func (e *yamlError) Error() string { return e.message }

// diag converts the violation into a diagnostic.
func (e *yamlError) diag() domain.Diagnostic {
	diag := domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     e.code,
		Scope:    domain.ScopeRender,
		Message:  e.message,
		Hint:     e.hint,
	}
	if e.line > 0 {
		diag.Location = domain.Location{"line": e.line}
	}
	return diag
}

// decodeStrictYAML parses one document into a string-keyed mapping.
func decodeStrictYAML(body []byte) (map[string]any, *yamlError) {
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return nil, &yamlError{code: codeYAML, message: "configuration is not valid YAML", line: yamlErrorLine(err), hint: err.Error()}
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, &yamlError{code: codeYAML, message: "configuration has an invalid second YAML document", line: yamlErrorLine(err), hint: err.Error()}
		}
		return nil, &yamlError{code: codeYAML, message: "configuration must contain a single YAML document"}
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 {
		return nil, &yamlError{code: codeYAML, message: "configuration YAML document is empty"}
	}
	root := document.Content[0]
	visited := 0
	if perr := validateYAMLTree(root, 0, &visited, make(map[*yaml.Node]bool)); perr != nil {
		return nil, perr
	}
	if root.Kind != yaml.MappingNode {
		return nil, &yamlError{code: codeStruct, message: "configuration top-level value must be a mapping", line: root.Line}
	}
	var mapping map[string]any
	if err := root.Decode(&mapping); err != nil {
		return nil, &yamlError{code: codeYAML, message: "configuration mapping cannot be decoded", line: root.Line, hint: err.Error()}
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
		return &yamlError{code: codeYAML, message: "configuration YAML is too complex"}
	}
	if depth > maxYAMLDepth {
		return &yamlError{code: codeYAML, message: "configuration YAML nesting is too deep", line: node.Line}
	}
	if visiting[node] {
		return &yamlError{code: codeYAML, message: "configuration YAML contains an alias cycle", line: node.Line}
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
				return &yamlError{code: codeStruct, message: "configuration mapping keys must be strings", line: key.Line}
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
			return &yamlError{code: codeYAML, message: "configuration YAML alias has no target", line: node.Line}
		}
		if perr := validateYAMLTree(node.Alias, depth+1, visited, visiting); perr != nil {
			return perr
		}
	case yaml.ScalarNode:
	default:
		return &yamlError{code: codeYAML, message: "configuration YAML contains an unsupported node", line: node.Line}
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

// encodeSynthesis serializes the synthesized provider-check configuration.
func encodeSynthesis(doc map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode synthesized configuration: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("encode synthesized configuration: %w", err)
	}
	return buf.Bytes(), nil
}
