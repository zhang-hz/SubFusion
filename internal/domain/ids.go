package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

// idPattern is the identifier form shared by sources, routings and profiles:
// a lowercase alphanumeric start followed by at most 31 lowercase alphanumeric
// or dash characters. IDs are immutable once created.
var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// ValidID reports whether id matches the shared identifier format.
func ValidID(id string) bool {
	return idPattern.MatchString(id)
}

// HashContent returns the lowercase hex SHA-256 digest used wherever storage
// and API contracts call for a content hash (content_hash, approved_hash,
// pending_hash, node fingerprints).
func HashContent(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// RulesetID derives the stable internal identifier of a ruleset URL. Rulesets
// are deduplicated and confirmed by content but addressed by this ID, which
// avoids URL path encoding in the API. The "sha256:" prefix matches the API
// representation.
func RulesetID(rawURL string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(rawURL)))
	return "sha256:" + hex.EncodeToString(sum[:])
}
