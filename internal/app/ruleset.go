package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// rulesetLoad is one per-ruleset slot of a generation run. URL rulesets are
// pulled in bounded parallel and flattened back in routing order so the
// approved-content map and diagnostics stay deterministic.
type rulesetLoad struct {
	rulesetID string
	rawURL    string
	content   []byte
	diags     domain.Diagnostics
	err       error
}

// loadRulesets resolves the approved content of every URL ruleset referenced by
// the routing. New upstream content becomes pending and never enters the
// current generation; missing approved content is a blocking diagnostic. Pulls
// use the same fetch_concurrency bound as source pulls.
func (s *Service) loadRulesets(ctx context.Context, routing domain.Routing, settings domain.Settings) (map[string][]byte, domain.Diagnostics, error) {
	loads := make([]rulesetLoad, 0, len(routing.Rulesets))
	for _, ruleset := range routing.Rulesets {
		rawURL := strings.TrimSpace(ruleset.URL)
		if rawURL == "" {
			continue
		}
		loads = append(loads, rulesetLoad{rulesetID: domain.RulesetID(rawURL), rawURL: rawURL})
	}
	forEachBounded(ctx, len(loads), fetchConcurrency(settings.FetchConcurrency), func(index int) {
		loads[index].content, loads[index].diags, loads[index].err =
			s.rulesetContent(ctx, loads[index].rulesetID, loads[index].rawURL, settings)
	})
	contents := make(map[string][]byte, len(loads))
	diags := domain.Diagnostics{}
	for index := range loads {
		if err := loads[index].err; err != nil {
			return nil, nil, err
		}
		diags = append(diags, loads[index].diags...)
		if loads[index].content != nil {
			contents[loads[index].rulesetID] = loads[index].content
		}
	}
	return contents, diags, nil
}

// rulesetContent returns the approved body of one ruleset, fetching the current
// upstream version first when a fetcher is wired.
func (s *Service) rulesetContent(ctx context.Context, rulesetID, rawURL string, settings domain.Settings) ([]byte, domain.Diagnostics, error) {
	diags := domain.Diagnostics{}
	snapshot, snapshotErr := s.Store.GetRulesetSnapshot(ctx, rulesetID)
	hasSnapshot := snapshotErr == nil
	if snapshotErr != nil && !errors.Is(snapshotErr, store.ErrNotFound) {
		return nil, nil, snapshotErr
	}
	approved := func() []byte {
		if hasSnapshot && snapshot.Approved != nil {
			return snapshot.Approved.Content
		}
		return nil
	}
	if s.Fetcher == nil {
		if content := approved(); content != nil {
			return content, diags, nil
		}
		diags = append(diags, errDiagnostic("RULESET_FETCH", domain.ScopeRuleset,
			"ruleset "+rulesetID+" has no approved content and the fetcher is not wired"))
		return nil, diags, nil
	}
	cache, cacheErr := s.Store.GetFetchCache(ctx, domain.FetchKindRuleset, rulesetID)
	hasCache := cacheErr == nil
	if cacheErr != nil && !errors.Is(cacheErr, store.ErrNotFound) {
		return nil, nil, cacheErr
	}
	now := s.now().UTC()
	timeout := 0
	if settings.FetchTimeoutMS > 0 {
		timeout = settings.FetchTimeoutMS
	}
	result, fetchErr := s.Fetcher.Fetch(ctx, FetchRequest{
		URL:                 rawURL,
		Headers:             mergedFetchHeaders(settings, nil),
		Timeout:             durationMS(timeout),
		AllowPrivate:        settings.AllowPrivateSources,
		MaxBody:             settings.FetchMaxBodyBytes,
		ETag:                cache.ETag,
		LastModified:        cache.LastModified,
		GitHubMirrorPrefix:  settings.GitHubMirrorPrefix,
		GitHubMirrorTargets: settings.GitHubMirrorTargets,
	})
	switch {
	case fetchErr != nil:
		if content := approved(); content != nil {
			diags = append(diags, warnDiagnostic("RULESET_FETCH", domain.ScopeRuleset,
				"ruleset "+rulesetID+" fetch failed; using approved content: "+fetchErr.Error()))
			return content, diags, nil
		}
		diags = append(diags, errDiagnostic("RULESET_FETCH", domain.ScopeRuleset,
			"ruleset "+rulesetID+" fetch failed and no approved content exists: "+fetchErr.Error()))
		return nil, diags, nil
	case result.NotModified:
		if content := approved(); content != nil {
			if hasCache {
				if err := s.Store.TouchFetchCache(ctx, domain.FetchKindRuleset, rulesetID, now); err != nil {
					diags = append(diags, warnDiagnostic("RULESET_CACHE", domain.ScopeRuleset, "ruleset cache timestamp could not be updated: "+err.Error()))
				}
			}
			return content, diags, nil
		}
		if !hasCache || len(cache.Content) == 0 {
			diags = append(diags, errDiagnostic("RULESET_CACHE", domain.ScopeRuleset,
				"ruleset "+rulesetID+" reported not-modified without cached content"))
			return nil, diags, nil
		}
		return s.recordRulesetFetch(ctx, rulesetID, rawURL, cache.Content)
	default:
		if len(result.Content) == 0 {
			diags = append(diags, errDiagnostic("RULESET_EMPTY", domain.ScopeRuleset, "ruleset "+rulesetID+" returned an empty body"))
			return nil, diags, nil
		}
		if err := s.Store.PutFetchCache(ctx, domain.FetchCache{
			Kind:         domain.FetchKindRuleset,
			CacheKey:     rulesetID,
			Content:      result.Content,
			ETag:         result.ETag,
			LastModified: result.LastModified,
			FetchedAt:    now,
		}); err != nil {
			diags = append(diags, warnDiagnostic("RULESET_CACHE", domain.ScopeRuleset, "ruleset cache could not be stored: "+err.Error()))
		}
		return s.recordRulesetFetch(ctx, rulesetID, rawURL, result.Content)
	}
}

// recordRulesetFetch stores a successful fetch (first fetch auto-approved, a
// changed hash becomes pending) and returns the approved content generation uses.
func (s *Service) recordRulesetFetch(ctx context.Context, rulesetID, rawURL string, content []byte) ([]byte, domain.Diagnostics, error) {
	diags := domain.Diagnostics{}
	if err := retrySQLiteBusy(ctx, func() error {
		return s.Store.SaveRulesetFetch(ctx, rulesetID, rawURL, content, domain.HashContent(content))
	}); err != nil {
		return nil, nil, err
	}
	snapshot, err := s.Store.GetRulesetSnapshot(ctx, rulesetID)
	if err != nil {
		return nil, nil, err
	}
	if snapshot.Approved == nil {
		diags = append(diags, errDiagnostic("RULESET_PENDING", domain.ScopeRuleset, "ruleset "+rulesetID+" has pending content but no approved content"))
		return nil, diags, nil
	}
	return snapshot.Approved.Content, diags, nil
}

// durationMS converts a millisecond setting to a duration without pulling time
// into every call site.
func durationMS(ms int) time.Duration { return time.Duration(ms) * time.Millisecond }

// PendingRulesets returns every ruleset with pending content.
func (s *Service) PendingRulesets(ctx context.Context) ([]RulesetPendingItem, error) {
	snapshots, err := s.Store.ListRulesetPending(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]RulesetPendingItem, 0, len(snapshots))
	for _, snapshot := range snapshots {
		item := RulesetPendingItem{RulesetID: snapshot.RulesetID, URL: snapshot.URL}
		if snapshot.Approved != nil {
			item.ApprovedHash = snapshot.Approved.ContentHash
			item.ApprovedBytes = len(snapshot.Approved.Content)
		}
		if snapshot.Pending != nil {
			item.PendingHash = snapshot.Pending.ContentHash
			item.PendingBytes = len(snapshot.Pending.Content)
			item.FetchedAt = snapshot.Pending.At
		}
		items = append(items, item)
	}
	return items, nil
}

// RulesetDiff renders the approved/pending difference of one ruleset.
func (s *Service) RulesetDiff(ctx context.Context, rulesetID string) (RulesetDiff, error) {
	snapshot, err := s.Store.GetRulesetSnapshot(ctx, rulesetID)
	if err != nil {
		return RulesetDiff{}, err
	}
	if snapshot.Pending == nil {
		return RulesetDiff{}, notFound("RULESET_PENDING", "ruleset has no pending content")
	}
	approved := []byte{}
	if snapshot.Approved != nil {
		approved = snapshot.Approved.Content
	}
	return RulesetDiff{
		RulesetID:   rulesetID,
		URL:         snapshot.URL,
		UnifiedDiff: unifiedDiff(approved, snapshot.Pending.Content),
	}, nil
}

// ApproveRuleset promotes pending content to approved in one transaction.
func (s *Service) ApproveRuleset(ctx context.Context, rulesetID string) error {
	return s.Store.ApproveRuleset(ctx, rulesetID)
}

// RejectRuleset discards pending content; approved content is unchanged.
func (s *Service) RejectRuleset(ctx context.Context, rulesetID string) error {
	return s.Store.RejectRuleset(ctx, rulesetID)
}

// maxDiffLines bounds the rendered diff; larger rulesets get a summary instead
// of a multi-megabyte payload.
const maxDiffLines = 2000

// unifiedDiff renders a line diff between the approved and pending bodies. It
// emits a complete unified header and one hunk; bodies above maxDiffLines are
// summarized by line counts instead of being expanded.
func unifiedDiff(approved, pending []byte) string {
	approvedLines := splitLines(approved)
	pendingLines := splitLines(pending)
	var builder strings.Builder
	builder.WriteString("--- approved\n+++ pending\n")
	if len(approvedLines)+len(pendingLines) > maxDiffLines*2 {
		fmt.Fprintf(&builder, "@@ summary: approved %d lines, pending %d lines (diff omitted: content too large)\n",
			len(approvedLines), len(pendingLines))
		return builder.String()
	}
	fmt.Fprintf(&builder, "@@ -1,%d +1,%d @@\n", len(approvedLines), len(pendingLines))
	prefix := func(lines []string, marker string) {
		for _, line := range lines {
			builder.WriteString(marker)
			builder.WriteString(line)
			builder.WriteString("\n")
		}
	}
	prefix(approvedLines, "-")
	prefix(pendingLines, "+")
	return builder.String()
}

// splitLines splits content into lines without the trailing empty element.
func splitLines(content []byte) []string {
	if len(content) == 0 {
		return nil
	}
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	return strings.Split(text, "\n")
}
