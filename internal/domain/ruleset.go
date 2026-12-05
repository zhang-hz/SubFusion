package domain

import "time"

// RulesetContent is one stored version of a ruleset body.
type RulesetContent struct {
	Content     []byte    `json:"content"`
	ContentHash string    `json:"content_hash"`
	At          time.Time `json:"at"`
}

// RulesetSnapshot holds the approved and (optionally) pending content of one
// ruleset URL. Generation reads only Approved; a differing fetch becomes
// Pending and does not block source refresh.
type RulesetSnapshot struct {
	RulesetID string          `json:"ruleset_id"`
	URL       string          `json:"url"`
	Approved  *RulesetContent `json:"approved,omitempty"`
	Pending   *RulesetContent `json:"pending,omitempty"`
}

// FetchKind distinguishes the two fetch cache families.
type FetchKind string

const (
	FetchKindSource  FetchKind = "source"
	FetchKindRuleset FetchKind = "ruleset"
)

// FetchCache is the last successfully fetched body for a source or ruleset,
// including conditional request validators. Failed fetches never overwrite it.
type FetchCache struct {
	Kind         FetchKind `json:"kind"`
	CacheKey     string    `json:"cache_key"`
	Content      []byte    `json:"content"`
	ContentHash  string    `json:"content_hash"`
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"last_modified,omitempty"`
	FetchedAt    time.Time `json:"fetched_at"`
}
