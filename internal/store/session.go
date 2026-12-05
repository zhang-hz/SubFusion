package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"subfusion/internal/domain"
)

// CreateSession persists a new admin session row. The caller supplies the
// hashed session token and the CSRF token; raw session tokens never reach this
// layer.
func (db *DB) CreateSession(ctx context.Context, session domain.Session) error {
	if session.ID == "" || session.TokenHash == "" || session.CSRFToken == "" {
		return fmt.Errorf("%w: session id, token hash and csrf token are required", ErrInvalid)
	}
	if session.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: session expiry is required", ErrInvalid)
	}
	if session.CreatedAt.IsZero() {
		session.CreatedAt = db.nowUTC()
	}
	unlock := db.lockWriter()
	defer unlock()
	if _, err := db.db.ExecContext(ctx,
		`INSERT INTO sessions(id, token_hash, csrf_token, created_at, expires_at) VALUES(?, ?, ?, ?, ?)`,
		session.ID, session.TokenHash, session.CSRFToken,
		formatTime(session.CreatedAt), formatTime(session.ExpiresAt),
	); err != nil {
		return fmt.Errorf("store: create session %q: %w", session.ID, err)
	}
	return nil
}

// GetSessionByTokenHash looks up a session by the hash of its cookie token.
// Expired rows are returned as-is; callers decide whether to reject and delete.
func (db *DB) GetSessionByTokenHash(ctx context.Context, tokenHash string) (domain.Session, error) {
	var (
		session   domain.Session
		createdAt string
		expiresAt string
	)
	err := db.db.QueryRowContext(ctx,
		`SELECT id, token_hash, csrf_token, created_at, expires_at FROM sessions WHERE token_hash = ?`,
		tokenHash,
	).Scan(&session.ID, &session.TokenHash, &session.CSRFToken, &createdAt, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Session{}, notFound("session")
	}
	if err != nil {
		return domain.Session{}, fmt.Errorf("store: read session: %w", err)
	}
	if session.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.Session{}, err
	}
	if session.ExpiresAt, err = parseTime(expiresAt); err != nil {
		return domain.Session{}, err
	}
	return session, nil
}

// DeleteSession removes one session by public ID. Deleting an absent session is
// not an error: logout is idempotent.
func (db *DB) DeleteSession(ctx context.Context, id string) error {
	unlock := db.lockWriter()
	defer unlock()
	if _, err := db.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id); err != nil {
		return fmt.Errorf("store: delete session %q: %w", id, err)
	}
	return nil
}

// DeleteSessionByTokenHash removes the session owning tokenHash.
func (db *DB) DeleteSessionByTokenHash(ctx context.Context, tokenHash string) error {
	unlock := db.lockWriter()
	defer unlock()
	if _, err := db.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash); err != nil {
		return fmt.Errorf("store: delete session by token: %w", err)
	}
	return nil
}

// DeleteAllSessions invalidates every session, as required after a password
// change.
func (db *DB) DeleteAllSessions(ctx context.Context) error {
	unlock := db.lockWriter()
	defer unlock()
	if _, err := db.db.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return fmt.Errorf("store: delete all sessions: %w", err)
	}
	return nil
}

// DeleteExpiredSessions removes sessions whose expiry is before now. Expired
// rows are cleaned during login and session verification; no background task
// runs.
func (db *DB) DeleteExpiredSessions(ctx context.Context, now time.Time) error {
	unlock := db.lockWriter()
	defer unlock()
	if _, err := db.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, formatTime(now)); err != nil {
		return fmt.Errorf("store: delete expired sessions: %w", err)
	}
	return nil
}
