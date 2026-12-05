package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"subfusion/internal/domain"
)

const sourceColumns = `id, name, url, content, format, headers, prefix, include, exclude,
	pseudo_filter, disable_pseudo_filter, hosts_policy, enabled, timeout_ms,
	last_status, last_error, last_fetched_at, etag, last_modified, created_at, updated_at`

// sourceMetadataColumns replaces the inline content body with its byte length.
// SQLite length() counts characters for TEXT, so the body is cast to BLOB first.
// List endpoints need metadata only; selecting the body would load every stored
// source content into memory just to discard it.
const sourceMetadataColumns = `id, name, url, length(CAST(content AS BLOB)), format, headers, prefix, include, exclude,
	pseudo_filter, disable_pseudo_filter, hosts_policy, enabled, timeout_ms,
	last_status, last_error, last_fetched_at, etag, last_modified, created_at, updated_at`

// rowScanner is implemented by *sql.Row and *sql.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

// sourceRow decodes one source row. withContent selects whether the inline body
// itself or its byte length is scanned, so detail and list reads share the same
// decode logic.
type sourceRow struct {
	src          domain.Source
	headersJSON  string
	pseudoJSON   string
	enabled      int
	lastFetched  sql.NullString
	createdAt    string
	updatedAt    string
	contentBytes int64
	withContent  bool
}

func (r *sourceRow) targets() []any {
	if r.withContent {
		return []any{
			&r.src.ID, &r.src.Name, &r.src.URL, &r.src.Content, &r.src.Format, &r.headersJSON,
			&r.src.Prefix, &r.src.Include, &r.src.Exclude, &r.pseudoJSON, &r.src.DisablePseudoFilter,
			&r.src.HostsPolicy, &r.enabled, &r.src.TimeoutMS, &r.src.LastStatus, &r.src.LastError,
			&r.lastFetched, &r.src.ETag, &r.src.LastModified, &r.createdAt, &r.updatedAt,
		}
	}
	return []any{
		&r.src.ID, &r.src.Name, &r.src.URL, &r.contentBytes, &r.src.Format, &r.headersJSON,
		&r.src.Prefix, &r.src.Include, &r.src.Exclude, &r.pseudoJSON, &r.src.DisablePseudoFilter,
		&r.src.HostsPolicy, &r.enabled, &r.src.TimeoutMS, &r.src.LastStatus, &r.src.LastError,
		&r.lastFetched, &r.src.ETag, &r.src.LastModified, &r.createdAt, &r.updatedAt,
	}
}

// decode applies the shared column decoding to the scanned values.
func (r *sourceRow) decode() (domain.Source, error) {
	src := r.src
	if err := json.Unmarshal([]byte(r.headersJSON), &src.Headers); err != nil {
		return domain.Source{}, fmt.Errorf("store: decode source %q headers: %w", src.ID, err)
	}
	if err := json.Unmarshal([]byte(r.pseudoJSON), &src.PseudoFilter); err != nil {
		return domain.Source{}, fmt.Errorf("store: decode source %q pseudo_filter: %w", src.ID, err)
	}
	if src.Headers == nil {
		src.Headers = map[string]string{}
	}
	if src.PseudoFilter == nil {
		src.PseudoFilter = []string{}
	}
	src.Enabled = r.enabled != 0
	if r.lastFetched.Valid {
		t, err := parseTime(r.lastFetched.String)
		if err != nil {
			return domain.Source{}, err
		}
		src.LastFetchedAt = &t
	}
	var err error
	if src.CreatedAt, err = parseTime(r.createdAt); err != nil {
		return domain.Source{}, err
	}
	if src.UpdatedAt, err = parseTime(r.updatedAt); err != nil {
		return domain.Source{}, err
	}
	return src, nil
}

func scanSource(row rowScanner) (domain.Source, error) {
	r := sourceRow{withContent: true}
	if err := row.Scan(r.targets()...); err != nil {
		return domain.Source{}, err
	}
	return r.decode()
}

// SourceMetadata is one source definition without its inline content body:
// list and selection views need the definition and the body size, never the
// body itself.
type SourceMetadata struct {
	Source       domain.Source
	ContentBytes int
}

func scanSourceMetadata(row rowScanner) (SourceMetadata, error) {
	r := sourceRow{}
	if err := row.Scan(r.targets()...); err != nil {
		return SourceMetadata{}, err
	}
	src, err := r.decode()
	if err != nil {
		return SourceMetadata{}, err
	}
	return SourceMetadata{Source: src, ContentBytes: int(r.contentBytes)}, nil
}

func validSource(src domain.Source) error {
	if !domain.ValidID(src.ID) {
		return fmt.Errorf("%w: source id %q does not match the identifier format", ErrInvalid, src.ID)
	}
	if strings.TrimSpace(src.Name) == "" {
		return fmt.Errorf("%w: source %q name must not be empty", ErrInvalid, src.ID)
	}
	if !src.Format.Valid() {
		return fmt.Errorf("%w: source %q has unsupported format %q", ErrInvalid, src.ID, src.Format)
	}
	if !src.HostsPolicy.Valid() {
		return fmt.Errorf("%w: source %q has unsupported hosts policy %q", ErrInvalid, src.ID, src.HostsPolicy)
	}
	if src.URL == "" && src.Content == "" {
		return fmt.Errorf("%w: source %q must define url or content", ErrInvalid, src.ID)
	}
	if src.TimeoutMS < 0 {
		return fmt.Errorf("%w: source %q has a negative timeout", ErrInvalid, src.ID)
	}
	if src.LastStatus != "" && !src.LastStatus.Valid() {
		return fmt.Errorf("%w: source %q has unsupported fetch status %q", ErrInvalid, src.ID, src.LastStatus)
	}
	return nil
}

// CreateSource inserts a source definition together with its fetch metadata.
// Sources are definitions, not fetched bodies: Content is the inline source
// body, while fetched material lives in fetch_cache.
func (db *DB) CreateSource(ctx context.Context, src domain.Source) error {
	if err := validSource(src); err != nil {
		return err
	}
	if src.Headers == nil {
		src.Headers = map[string]string{}
	}
	if src.PseudoFilter == nil {
		src.PseudoFilter = []string{}
	}
	if src.LastStatus == "" {
		src.LastStatus = domain.FetchStatusNever
	}
	headersJSON, err := json.Marshal(src.Headers)
	if err != nil {
		return fmt.Errorf("store: encode source %q headers: %w", src.ID, err)
	}
	pseudoJSON, err := json.Marshal(src.PseudoFilter)
	if err != nil {
		return fmt.Errorf("store: encode source %q pseudo_filter: %w", src.ID, err)
	}
	now := db.nowUTC()
	if src.CreatedAt.IsZero() {
		src.CreatedAt = now
	}
	src.UpdatedAt = now
	unlock := db.lockWriter()
	defer unlock()
	_, err = db.db.ExecContext(ctx,
		`INSERT INTO sources(id, name, url, content, format, headers, prefix, include, exclude,
			pseudo_filter, disable_pseudo_filter, hosts_policy, enabled, timeout_ms,
			last_status, last_error, last_fetched_at, etag, last_modified, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		src.ID, src.Name, src.URL, src.Content, src.Format, string(headersJSON), src.Prefix,
		src.Include, src.Exclude, string(pseudoJSON), boolInt(src.DisablePseudoFilter),
		src.HostsPolicy, boolInt(src.Enabled), src.TimeoutMS, src.LastStatus, src.LastError,
		nullTime(src.LastFetchedAt), src.ETag, src.LastModified, formatTime(src.CreatedAt), formatTime(src.UpdatedAt),
	)
	if err != nil {
		return fmt.Errorf("store: create source %q: %w", src.ID, err)
	}
	return nil
}

// GetSource returns one source definition including content and headers.
func (db *DB) GetSource(ctx context.Context, id string) (domain.Source, error) {
	src, err := scanSource(db.db.QueryRowContext(ctx,
		`SELECT `+sourceColumns+` FROM sources WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Source{}, notFound("source %q", id)
	}
	if err != nil {
		return domain.Source{}, fmt.Errorf("store: read source %q: %w", id, err)
	}
	return src, nil
}

// ListSourceMetadata returns every source ordered by display name. The inline
// content body is never read: only the metadata and the body byte length are
// selected, so a large fixed-content source cannot slow down or bloat listing.
func (db *DB) ListSourceMetadata(ctx context.Context) ([]SourceMetadata, error) {
	rows, err := db.db.QueryContext(ctx, `SELECT `+sourceMetadataColumns+` FROM sources ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("store: list sources: %w", err)
	}
	defer rows.Close()
	sources := []SourceMetadata{}
	for rows.Next() {
		src, err := scanSourceMetadata(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan source: %w", err)
		}
		sources = append(sources, src)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list sources: %w", err)
	}
	return sources, nil
}

// UpdateSource replaces the mutable source definition and fetch metadata.
// CreatedAt and ID are immutable. Unreferenced rows expect a read-modify-write
// within one admin operation; no background writer touches sources.
func (db *DB) UpdateSource(ctx context.Context, src domain.Source) error {
	if err := validSource(src); err != nil {
		return err
	}
	if src.Headers == nil {
		src.Headers = map[string]string{}
	}
	if src.PseudoFilter == nil {
		src.PseudoFilter = []string{}
	}
	if src.LastStatus == "" {
		src.LastStatus = domain.FetchStatusNever
	}
	headersJSON, err := json.Marshal(src.Headers)
	if err != nil {
		return fmt.Errorf("store: encode source %q headers: %w", src.ID, err)
	}
	pseudoJSON, err := json.Marshal(src.PseudoFilter)
	if err != nil {
		return fmt.Errorf("store: encode source %q pseudo_filter: %w", src.ID, err)
	}
	unlock := db.lockWriter()
	defer unlock()
	result, err := db.db.ExecContext(ctx,
		`UPDATE sources SET name=?, url=?, content=?, format=?, headers=?, prefix=?, include=?, exclude=?,
			pseudo_filter=?, disable_pseudo_filter=?, hosts_policy=?, enabled=?, timeout_ms=?,
			last_status=?, last_error=?, last_fetched_at=?, etag=?, last_modified=?, updated_at=?
		 WHERE id=?`,
		src.Name, src.URL, src.Content, src.Format, string(headersJSON), src.Prefix, src.Include, src.Exclude,
		string(pseudoJSON), boolInt(src.DisablePseudoFilter), src.HostsPolicy, boolInt(src.Enabled), src.TimeoutMS,
		src.LastStatus, src.LastError, nullTime(src.LastFetchedAt), src.ETag, src.LastModified, formatTime(db.nowUTC()),
		src.ID,
	)
	if err != nil {
		return fmt.Errorf("store: update source %q: %w", src.ID, err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("store: update source %q: %w", src.ID, err)
	} else if affected == 0 {
		return notFound("source %q", src.ID)
	}
	return nil
}

// DeleteSource deletes a source plus its fetch cache entries and provider rows.
// Profiles referencing the source cannot be silently broken, so deletion is
// refused while any profile selects it.
func (db *DB) DeleteSource(ctx context.Context, id string) error {
	// The reference check and the delete form one write decision: the process
	// write lock keeps a concurrent profile write from adding a reference between
	// the check and the transaction below.
	unlock := db.lockWriter()
	defer unlock()
	using, err := db.ProfilesUsingSource(ctx, id)
	if err != nil {
		return err
	}
	if len(using) > 0 {
		return fmt.Errorf("%w: source %q is selected by profile(s) %s", ErrReferenced, id, strings.Join(using, ", "))
	}
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin source delete: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `DELETE FROM sources WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete source %q: %w", id, err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("store: delete source %q: %w", id, err)
	} else if affected == 0 {
		return notFound("source %q", id)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fetch_cache WHERE kind = ? AND cache_key = ?`, domain.FetchKindSource, id); err != nil {
		return fmt.Errorf("store: delete fetch cache of source %q: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM provider_current WHERE source_id = ?`, id); err != nil {
		return fmt.Errorf("store: delete provider rows of source %q: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit source %q delete: %w", id, err)
	}
	return nil
}

// ProfilesUsingSource lists profiles that select the source in their ordered
// source subset; the admin API turns a non-empty result into 409.
func (db *DB) ProfilesUsingSource(ctx context.Context, sourceID string) ([]string, error) {
	rows, err := db.db.QueryContext(ctx,
		`SELECT id FROM profiles
		 WHERE EXISTS (SELECT 1 FROM json_each(profiles.source_ids) WHERE json_each.value = ?)
		 ORDER BY id`, sourceID)
	if err != nil {
		return nil, fmt.Errorf("store: profiles using source %q: %w", sourceID, err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("store: scan profile id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: profiles using source %q: %w", sourceID, err)
	}
	return ids, nil
}

func nullTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return formatTime(*t)
}
