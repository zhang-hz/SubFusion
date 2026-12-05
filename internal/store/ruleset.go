package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"subfusion/internal/domain"
)

// GetRulesetSnapshot returns the approved and pending content of a ruleset.
func (db *DB) GetRulesetSnapshot(ctx context.Context, rulesetID string) (domain.RulesetSnapshot, error) {
	snapshot := domain.RulesetSnapshot{RulesetID: rulesetID}

	var (
		approvedURL, approvedContent, approvedHash, approvedAt string
	)
	err := db.db.QueryRowContext(ctx,
		`SELECT url, content, content_hash, approved_at FROM ruleset_approved WHERE ruleset_id = ?`, rulesetID,
	).Scan(&approvedURL, &approvedContent, &approvedHash, &approvedAt)
	switch {
	case err == nil:
		at, err := parseTime(approvedAt)
		if err != nil {
			return domain.RulesetSnapshot{}, err
		}
		snapshot.URL = approvedURL
		snapshot.Approved = &domain.RulesetContent{Content: []byte(approvedContent), ContentHash: approvedHash, At: at}
	case errors.Is(err, sql.ErrNoRows):
	default:
		return domain.RulesetSnapshot{}, fmt.Errorf("store: read approved ruleset %q: %w", rulesetID, err)
	}

	var (
		pendingURL, pendingContent, pendingHash, fetchedAt string
	)
	err = db.db.QueryRowContext(ctx,
		`SELECT url, content, content_hash, fetched_at FROM ruleset_pending WHERE ruleset_id = ?`, rulesetID,
	).Scan(&pendingURL, &pendingContent, &pendingHash, &fetchedAt)
	switch {
	case err == nil:
		at, err := parseTime(fetchedAt)
		if err != nil {
			return domain.RulesetSnapshot{}, err
		}
		if snapshot.URL == "" {
			snapshot.URL = pendingURL
		}
		snapshot.Pending = &domain.RulesetContent{Content: []byte(pendingContent), ContentHash: pendingHash, At: at}
	case errors.Is(err, sql.ErrNoRows):
	default:
		return domain.RulesetSnapshot{}, fmt.Errorf("store: read pending ruleset %q: %w", rulesetID, err)
	}

	if snapshot.Approved == nil && snapshot.Pending == nil {
		return domain.RulesetSnapshot{}, notFound("ruleset %q", rulesetID)
	}
	return snapshot, nil
}

// SaveRulesetFetch records one successful ruleset fetch. The first fetch is
// approved automatically. A fetch whose hash equals the approved content only
// clears any pending row; a differing hash becomes pending without replacing
// the approved content used by generation.
func (db *DB) SaveRulesetFetch(ctx context.Context, rulesetID, rawURL string, content []byte, contentHash string) error {
	if rulesetID == "" || rawURL == "" {
		return fmt.Errorf("%w: ruleset id and url are required", ErrInvalid)
	}
	if len(content) == 0 {
		return fmt.Errorf("%w: ruleset %q content is empty", ErrInvalid, rulesetID)
	}
	if err := maxBytes(fmt.Sprintf("ruleset %q", rulesetID), content, MaxRulesetBytes); err != nil {
		return err
	}
	hash := domain.HashContent(content)
	if contentHash == "" {
		contentHash = hash
	} else if contentHash != hash {
		return fmt.Errorf("%w: ruleset %q content hash does not match its content", ErrInvalid, rulesetID)
	}

	// The approved-hash read and the write below form one transaction; the
	// process write lock keeps another writer from invalidating the read
	// snapshot before this transaction writes.
	unlock := db.lockWriter()
	defer unlock()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin ruleset fetch: %w", err)
	}
	defer tx.Rollback()

	now := formatTime(db.nowUTC())
	var approvedHash string
	err = tx.QueryRowContext(ctx, `SELECT content_hash FROM ruleset_approved WHERE ruleset_id = ?`, rulesetID).Scan(&approvedHash)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// First successful fetch is approved immediately; no pending row exists.
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO ruleset_approved(ruleset_id, url, content, content_hash, approved_at) VALUES(?, ?, ?, ?, ?)`,
			rulesetID, rawURL, string(content), contentHash, now,
		); err != nil {
			return fmt.Errorf("store: approve first fetch of ruleset %q: %w", rulesetID, err)
		}
	case err != nil:
		return fmt.Errorf("store: read approved ruleset %q: %w", rulesetID, err)
	case approvedHash == contentHash:
		if _, err := tx.ExecContext(ctx, `DELETE FROM ruleset_pending WHERE ruleset_id = ?`, rulesetID); err != nil {
			return fmt.Errorf("store: clear pending ruleset %q: %w", rulesetID, err)
		}
	default:
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO ruleset_pending(ruleset_id, url, content, content_hash, fetched_at) VALUES(?, ?, ?, ?, ?)
			 ON CONFLICT(ruleset_id) DO UPDATE SET
				url=excluded.url, content=excluded.content,
				content_hash=excluded.content_hash, fetched_at=excluded.fetched_at`,
			rulesetID, rawURL, string(content), contentHash, now,
		); err != nil {
			return fmt.Errorf("store: store pending ruleset %q: %w", rulesetID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit ruleset fetch %q: %w", rulesetID, err)
	}
	return nil
}

// ApproveRuleset promotes the pending content to approved and clears pending.
func (db *DB) ApproveRuleset(ctx context.Context, rulesetID string) error {
	// The pending read and the promotion below are one transaction, held under
	// the process write lock so a concurrent write cannot invalidate the read
	// snapshot before the promote.
	unlock := db.lockWriter()
	defer unlock()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin ruleset approve: %w", err)
	}
	defer tx.Rollback()

	var url, content, contentHash string
	err = tx.QueryRowContext(ctx,
		`SELECT url, content, content_hash FROM ruleset_pending WHERE ruleset_id = ?`, rulesetID,
	).Scan(&url, &content, &contentHash)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound("pending ruleset %q", rulesetID)
	}
	if err != nil {
		return fmt.Errorf("store: read pending ruleset %q: %w", rulesetID, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO ruleset_approved(ruleset_id, url, content, content_hash, approved_at) VALUES(?, ?, ?, ?, ?)
		 ON CONFLICT(ruleset_id) DO UPDATE SET
			url=excluded.url, content=excluded.content,
			content_hash=excluded.content_hash, approved_at=excluded.approved_at`,
		rulesetID, url, content, contentHash, formatTime(db.nowUTC()),
	); err != nil {
		return fmt.Errorf("store: approve ruleset %q: %w", rulesetID, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ruleset_pending WHERE ruleset_id = ?`, rulesetID); err != nil {
		return fmt.Errorf("store: clear pending ruleset %q: %w", rulesetID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit ruleset approve %q: %w", rulesetID, err)
	}
	return nil
}

// RejectRuleset discards pending content; approved content is unchanged.
func (db *DB) RejectRuleset(ctx context.Context, rulesetID string) error {
	unlock := db.lockWriter()
	defer unlock()
	result, err := db.db.ExecContext(ctx, `DELETE FROM ruleset_pending WHERE ruleset_id = ?`, rulesetID)
	if err != nil {
		return fmt.Errorf("store: reject pending ruleset %q: %w", rulesetID, err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("store: reject pending ruleset %q: %w", rulesetID, err)
	} else if affected == 0 {
		return notFound("pending ruleset %q", rulesetID)
	}
	return nil
}

// ListRulesetPending returns every ruleset that has pending content, with its
// approved content for diffing. Rows are ordered by URL for stable display.
func (db *DB) ListRulesetPending(ctx context.Context) ([]domain.RulesetSnapshot, error) {
	rows, err := db.db.QueryContext(ctx,
		`SELECT p.ruleset_id, p.url, p.content, p.content_hash, p.fetched_at,
		        a.url, a.content, a.content_hash, a.approved_at
		 FROM ruleset_pending p
		 LEFT JOIN ruleset_approved a ON a.ruleset_id = p.ruleset_id
		 ORDER BY p.url, p.ruleset_id`)
	if err != nil {
		return nil, fmt.Errorf("store: list pending rulesets: %w", err)
	}
	defer rows.Close()

	snapshots := []domain.RulesetSnapshot{}
	for rows.Next() {
		var (
			snapshot     domain.RulesetSnapshot
			pendingURL   string
			pendingBody  string
			pendingHash  string
			fetchedAt    string
			approvedURL  sql.NullString
			approvedBody sql.NullString
			approvedHash sql.NullString
			approvedAt   sql.NullString
		)
		if err := rows.Scan(&snapshot.RulesetID, &pendingURL, &pendingBody, &pendingHash, &fetchedAt,
			&approvedURL, &approvedBody, &approvedHash, &approvedAt); err != nil {
			return nil, fmt.Errorf("store: scan pending ruleset: %w", err)
		}
		pendingTime, err := parseTime(fetchedAt)
		if err != nil {
			return nil, err
		}
		snapshot.URL = pendingURL
		snapshot.Pending = &domain.RulesetContent{Content: []byte(pendingBody), ContentHash: pendingHash, At: pendingTime}
		if approvedBody.Valid {
			approvedTime, err := parseTime(approvedAt.String)
			if err != nil {
				return nil, err
			}
			if approvedURL.Valid {
				snapshot.URL = approvedURL.String
			}
			snapshot.Approved = &domain.RulesetContent{Content: []byte(approvedBody.String), ContentHash: approvedHash.String, At: approvedTime}
		}
		snapshots = append(snapshots, snapshot)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list pending rulesets: %w", err)
	}
	return snapshots, nil
}
