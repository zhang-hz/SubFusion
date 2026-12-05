package domain

import "time"

// Admin is the single administrator account. Only the Argon2id encoded hash is
// persisted; plaintext passwords never reach storage.
type Admin struct {
	PasswordHash string    `json:"-"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Session is the persisted admin session record. The raw session token is
// never stored: only its SHA-256 hash is, while the CSRF token is returned to
// the browser and bound to the session row.
type Session struct {
	ID        string    `json:"id"`
	TokenHash string    `json:"-"`
	CSRFToken string    `json:"csrf_token"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}
