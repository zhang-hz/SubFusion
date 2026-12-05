package legacyini

import (
	"regexp"
	"strings"

	"subfusion/internal/domain"
)

// pcreOnlyConstructs lists the PCRE/Perl constructs that Go's RE2 engine does
// not support. They are reported as unsupported member syntax rather than as
// plain invalid regexps so the diagnostic explains the incompatibility.
var pcreOnlyConstructs = []string{
	"(?<=", // lookbehind
	"(?<!", // negative lookbehind
	"(?>",  // atomic group
	"(?P=", // named backreference
	"(?R",  // recursion
	"(*",
	`\K`,
	`\R`,
	`\Z`,
	"(?|",
	"(?C",
}

// validateRE2 validates one routing regular expression. PCRE-only constructs
// report INI006; other compile failures report INI010.
func validateRE2(pattern string, origin Origin, what string) domain.Diagnostics {
	if pattern == "" {
		return domain.Diagnostics{withLocation(errorDiag(CodeRegex,
			what+" must not be empty"), originLocation(origin, ""))}
	}
	if construct, ok := pcreOnlyConstruct(pattern); ok {
		diag := errorDiag(CodeMember,
			what+" uses the PCRE-only construct "+construct+", which is not supported")
		return domain.Diagnostics{withLocation(withHint(diag,
			"rewrite the expression with RE2 constructs"), originLocation(origin, ""))}
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return domain.Diagnostics{withLocation(errorDiag(CodeRegex,
			what+" is not a valid RE2 expression: "+err.Error()), originLocation(origin, ""))}
	}
	return nil
}

// pcreOnlyConstruct reports the first PCRE-only construct found in pattern.
func pcreOnlyConstruct(pattern string) (string, bool) {
	for _, construct := range pcreOnlyConstructs {
		if strings.Contains(pattern, construct) {
			return construct, true
		}
	}
	// PCRE named groups "(?<name>" are not supported by RE2; lookbehind and
	// negative lookbehind were matched above.
	if index := strings.Index(pattern, "(?<"); index >= 0 {
		rest := pattern[index+3:]
		if rest == "" || (rest[0] != '=' && rest[0] != '!') {
			return "(?<name>", true
		}
	}
	if possessiveQuantifier(pattern) {
		return "possessive quantifier", true
	}
	return "", false
}

// possessiveQuantifier reports whether pattern applies "+" to a quantifier, e.g.
// "a*+" or "a{2,3}+". Escaped characters are skipped so `\++` is not flagged.
func possessiveQuantifier(pattern string) bool {
	escaped := false
	for index := 0; index < len(pattern); index++ {
		character := pattern[index]
		if escaped {
			escaped = false
			continue
		}
		if character == '\\' {
			escaped = true
			continue
		}
		quantifier := character == '*' || character == '+' || character == '?' || character == '}'
		if quantifier && index+1 < len(pattern) && pattern[index+1] == '+' {
			return true
		}
	}
	return false
}
