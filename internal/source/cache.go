package source

import (
	"context"
	"fmt"
	"time"

	"subfusion/internal/domain"
)

// Cache is the conditional-request state of sources and rulesets. Its methods
// match the persistence layer contract; found=false reports an empty cache so
// the caller never treats a cache miss as a storage failure.
type Cache interface {
	Get(ctx context.Context, kind domain.FetchKind, cacheKey string) (cache domain.FetchCache, found bool, err error)
	Put(ctx context.Context, cache domain.FetchCache) error
	Touch(ctx context.Context, kind domain.FetchKind, cacheKey string, fetchedAt time.Time) error
}

// FetchThroughCache pulls req with conditional-request validators from the
// configured cache.
//
// Semantics from docs/architecture/fusion-pipeline.md:
//   - a 304 returns the cached body and refreshes only the cache timestamp;
//   - a successful 200 replaces the cache entry;
//   - a failed pull never overwrites the cache entry; when a cache entry exists
//     the cached body is returned with Stale=true and a warning diagnostic.
func (f *HTTPFetcher) FetchThroughCache(ctx context.Context, req FetchRequest, kind domain.FetchKind, cacheKey string) (FetchResult, error) {
	if f.cache == nil {
		return FetchResult{}, &FetchError{Code: CodeCache, Message: "fetch cache is not configured"}
	}
	if kind != domain.FetchKindSource && kind != domain.FetchKindRuleset {
		return FetchResult{}, &FetchError{Code: CodeCache, Message: fmt.Sprintf("unsupported fetch cache kind %q", kind)}
	}
	if cacheKey == "" {
		return FetchResult{}, &FetchError{Code: CodeCache, Message: "fetch cache key is empty"}
	}

	cached, found, err := f.cache.Get(ctx, kind, cacheKey)
	if err != nil {
		return FetchResult{}, &FetchError{Code: CodeCache, Message: "cannot read fetch cache", Err: err}
	}
	if found {
		if req.ETag == "" {
			req.ETag = cached.ETag
		}
		if req.LastModified == "" {
			req.LastModified = cached.LastModified
		}
	}

	result, fetchErr := f.Fetch(ctx, req)
	if fetchErr != nil {
		if !found || len(cached.Content) == 0 {
			return FetchResult{}, fetchErr
		}
		warning := warningDiag(CodeFetch, "upstream fetch failed; using cached source content", nil)
		if target := errorTarget(fetchErr); target != "" {
			warning.Location = domain.Location{"url": target}
		}
		return FetchResult{
			Content:      cached.Content,
			ETag:         cached.ETag,
			LastModified: cached.LastModified,
			FromCache:    true,
			Stale:        true,
			Warnings:     domain.Diagnostics{warning},
		}, nil
	}

	if result.NotModified && found {
		if err := f.cache.Touch(ctx, kind, cacheKey, f.now()); err != nil {
			result.Warnings = append(result.Warnings, warningDiag(CodeCache, "cannot refresh fetch cache timestamp", nil))
		}
		result.Content = cached.Content
		result.FromCache = true
		return result, nil
	}

	if result.Status >= 200 && result.Status < 300 && len(result.Content) > 0 {
		entry := domain.FetchCache{
			Kind:         kind,
			CacheKey:     cacheKey,
			Content:      result.Content,
			ContentHash:  domain.HashContent(result.Content),
			ETag:         result.ETag,
			LastModified: result.LastModified,
			FetchedAt:    f.now(),
		}
		if err := f.cache.Put(ctx, entry); err != nil {
			result.Warnings = append(result.Warnings, warningDiag(CodeCache, "cannot store fetch cache entry", nil))
		}
	}
	return result, nil
}

// errorTarget returns the redacted target of a FetchError, if any.
func errorTarget(err error) string {
	if fe, ok := err.(*FetchError); ok {
		return fe.Target
	}
	return ""
}
