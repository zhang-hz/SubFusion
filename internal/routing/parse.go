package routing

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
)

// Parse decodes one strict native routing YAML document and validates the
// model. Unknown fields, duplicate mapping keys, multiple documents, unknown
// versions and invalid group/member/ruleset/MATCH structure are rejected.
func Parse(data []byte) (domain.Routing, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return domain.Routing{}, &ValidationError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeSchema, "routing document is empty"),
		}}
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)

	// Seed only the compile defaults: the version is required and must be
	// present explicitly in the document.
	routing := domain.Routing{CompileOptions: domain.DefaultCompileOptions()}
	if err := decoder.Decode(&routing); err != nil {
		return domain.Routing{}, parseError(fmt.Errorf("decode routing YAML: %w", err))
	}
	var extra any
	switch err := decoder.Decode(&extra); {
	case err == nil:
		return domain.Routing{}, &ValidationError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeSchema, "routing document must contain a single YAML document"),
		}}
	case !errors.Is(err, io.EOF):
		return domain.Routing{}, parseError(fmt.Errorf("decode trailing routing YAML: %w", err))
	}
	if err := routing.Validate(); err != nil {
		return domain.Routing{}, &ValidationError{Diagnostics: domain.Diagnostics{
			errorDiag(CodeSchema, err.Error()),
		}}
	}
	return routing, nil
}

func parseError(err error) error {
	return &ValidationError{Diagnostics: domain.Diagnostics{errorDiag(CodeSchema, err.Error())}}
}

// RulesetKey is the lookup key fusion uses to hand the approved ruleset content
// to the compiler. Only URL rulesets need content; other ruleset sources are
// derived from the model itself.
func RulesetKey(ruleset domain.Ruleset) string {
	if ruleset.URL == "" {
		return ""
	}
	return strings.TrimSpace(ruleset.URL)
}
