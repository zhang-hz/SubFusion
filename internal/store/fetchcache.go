package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"subfusion/internal/domain"
)

// GetFetchCache returns the cached body and conditional-request validators of a
// source or ruleset.
func (db *DB) GetFetchCache(ctx context.Context, kind domain.FetchKind, cacheKey string) (domain.FetchCache, error) {
	if !validFetchKind(kind) || cacheKey == "" {
		return domain.FetchCache{}, fmt.Errorf("%w: fetch cache kind/key is invalid", ErrInvalid)
	}
	var (
		cache     domain.FetchCache
		fetchedAt string
	)
	err := db.db.QueryRowContext(ctx,
		`SELECT content, content_hash, etag, last_modified, fetched_at
		 FROM fetch_cache WHERE kind = ? AND cache_key = ?`, string(kind), cacheKey,
	).Scan(&cache.Content, &cache.ContentHash, &cache.ETag, &cache.LastModified, &fetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.FetchCache{}, notFound("fetch cache %q/%q", kind, cacheKey)
	}
	if err != nil {
		return domain.FetchCache{}, fmt.Errorf("store: read fetch cache %q/%q: %w", kind, cacheKey, err)
	}
	cache.Kind = kind
	cache.CacheKey = cacheKey
	if cache.FetchedAt, err = parseTime(fetchedAt); err != nil {
		return domain.FetchCache{}, err
	}
	return cache, nil
}

// PutFetchCache stores a successful fetch result. Failed fetches must not call
// this method, so the previous cache entry survives upstream failures.
func (db *DB) PutFetchCache(ctx context.Context, cache domain.FetchCache) error {
	if !validFetchKind(cache.Kind) {
		return fmt.Errorf("%w: fetch cache kind %q is not supported", ErrInvalid, cache.Kind)
	}
	if cache.CacheKey == "" {
		return fmt.Errorf("%w: fetch cache key is required", ErrInvalid)
	}
	if len(cache.Content) == 0 {
		return fmt.Errorf("%w: fetch cache %q/%q content is empty", ErrInvalid, cache.Kind, cache.CacheKey)
	}
	hash := domain.HashContent(cache.Content)
	if cache.ContentHash == "" {
		cache.ContentHash = hash
	} else if cache.ContentHash != hash {
		return fmt.Errorf("%w: fetch cache %q/%q content hash does not match its content", ErrInvalid, cache.Kind, cache.CacheKey)
	}
	if cache.FetchedAt.IsZero() {
		cache.FetchedAt = db.nowUTC()
	}
	unlock := db.lockWriter()
	defer unlock()
	if _, err := db.db.ExecContext(ctx,
		`INSERT INTO fetch_cache(kind, cache_key, content, content_hash, etag, last_modified, fetched_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(kind, cache_key) DO UPDATE SET
			content=excluded.content, content_hash=excluded.content_hash,
			etag=excluded.etag, last_modified=excluded.last_modified, fetched_at=excluded.fetched_at`,
		string(cache.Kind), cache.CacheKey, string(cache.Content), cache.ContentHash,
		cache.ETag, cache.LastModified, formatTime(cache.FetchedAt),
	); err != nil {
		return fmt.Errorf("store: write fetch cache %q/%q: %w", cache.Kind, cache.CacheKey, err)
	}
	return nil
}

// TouchFetchCache refreshes only fetched_at, as required when a conditional
// request returns 304 Not Modified.
func (db *DB) TouchFetchCache(ctx context.Context, kind domain.FetchKind, cacheKey string, fetchedAt time.Time) error {
	if !validFetchKind(kind) || cacheKey == "" {
		return fmt.Errorf("%w: fetch cache kind/key is invalid", ErrInvalid)
	}
	if fetchedAt.IsZero() {
		fetchedAt = db.nowUTC()
	}
	unlock := db.lockWriter()
	defer unlock()
	result, err := db.db.ExecContext(ctx,
		`UPDATE fetch_cache SET fetched_at = ? WHERE kind = ? AND cache_key = ?`,
		formatTime(fetchedAt), string(kind), cacheKey,
	)
	if err != nil {
		return fmt.Errorf("store: touch fetch cache %q/%q: %w", kind, cacheKey, err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("store: touch fetch cache %q/%q: %w", kind, cacheKey, err)
	} else if affected == 0 {
		return notFound("fetch cache %q/%q", kind, cacheKey)
	}
	return nil
}

func validFetchKind(kind domain.FetchKind) bool {
	return kind == domain.FetchKindSource || kind == domain.FetchKindRuleset
}
