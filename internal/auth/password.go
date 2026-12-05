// Package auth implements the single-administrator credential model: Argon2id
// password hashing, random session tokens stored only as hashes, CSRF tokens
// bound to sessions, cookie attributes and login rate limiting.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Password hashing parameters. Argon2id with 64 MiB and three passes keeps a
// single login verification around the low hundreds of milliseconds while
// making offline guessing expensive.
const (
	DefaultMemoryKiB   uint32 = 64 * 1024
	DefaultIterations  uint32 = 3
	DefaultParallelism uint8  = 2
	DefaultSaltLength  uint32 = 16
	DefaultKeyLength   uint32 = 32
)

// MinPasswordLength is the minimum admin password length accepted by
// ChangePassword. The password never reaches argv, logs or configuration files.
const MinPasswordLength = 12

var (
	// ErrInvalidCredentials reports a wrong password.
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	// ErrWeakPassword reports a new password that violates the length policy.
	ErrWeakPassword = errors.New("auth: password does not meet the policy")
	// ErrInvalidHash reports a stored hash that cannot be parsed.
	ErrInvalidHash = errors.New("auth: invalid password hash")
)

// Params are the Argon2id parameters recorded in every encoded hash.
type Params struct {
	MemoryKiB   uint32
	Iterations  uint32
	Parallelism uint8
	SaltLength  uint32
	KeyLength   uint32
}

// DefaultParams returns the documented default password hashing parameters.
func DefaultParams() Params {
	return Params{
		MemoryKiB:   DefaultMemoryKiB,
		Iterations:  DefaultIterations,
		Parallelism: DefaultParallelism,
		SaltLength:  DefaultSaltLength,
		KeyLength:   DefaultKeyLength,
	}
}

func (p Params) validate() error {
	if p.MemoryKiB < 8*1024 {
		return fmt.Errorf("%w: Argon2id memory must be at least 8 MiB", ErrInvalidHash)
	}
	if p.Iterations == 0 || p.Parallelism == 0 {
		return fmt.Errorf("%w: Argon2id iterations and parallelism must be positive", ErrInvalidHash)
	}
	if p.SaltLength < 8 || p.KeyLength < 16 {
		return fmt.Errorf("%w: Argon2id salt/key length is too small", ErrInvalidHash)
	}
	return nil
}

// Hash derives an encoded Argon2id hash with a fresh random salt:
// "$argon2id$v=19$m=65536,t=3,p=2$<salt>$<hash>".
func (p Params) Hash(password string) (string, error) {
	if err := p.validate(); err != nil {
		return "", err
	}
	salt := make([]byte, p.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: generate password salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, p.Iterations, p.MemoryKiB, p.Parallelism, p.KeyLength)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.MemoryKiB, p.Iterations, p.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// Verify reports whether password matches the encoded Argon2id hash. The
// comparison is constant time. Malformed hashes are reported, never treated as
// an invalid password.
func Verify(encoded, password string) (bool, error) {
	params, salt, want, err := decode(encoded)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, params.Iterations, params.MemoryKiB, params.Parallelism, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// HashPassword hashes a password with the default parameters.
func HashPassword(password string) (string, error) {
	return DefaultParams().Hash(password)
}

func decode(encoded string) (Params, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	// ["", "argon2id", "v=19", "m=...,t=...,p=...", salt, hash]
	if len(parts) != 6 || parts[1] != "argon2id" {
		return Params{}, nil, nil, fmt.Errorf("%w: unsupported format", ErrInvalidHash)
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return Params{}, nil, nil, fmt.Errorf("%w: unsupported Argon2 version", ErrInvalidHash)
	}
	var params Params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &params.MemoryKiB, &params.Iterations, &params.Parallelism); err != nil {
		return Params{}, nil, nil, fmt.Errorf("%w: malformed parameters", ErrInvalidHash)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return Params{}, nil, nil, fmt.Errorf("%w: malformed salt: %v", ErrInvalidHash, err)
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return Params{}, nil, nil, fmt.Errorf("%w: malformed hash: %v", ErrInvalidHash, err)
	}
	params.SaltLength = uint32(len(salt))
	params.KeyLength = uint32(len(key))
	if err := params.validate(); err != nil {
		return Params{}, nil, nil, err
	}
	return params, salt, key, nil
}

// ValidatePasswordPolicy exposes the admin password policy to CLI and HTTP
// layers so they can reject weak passwords before hashing.
func ValidatePasswordPolicy(password string) error { return validateNewPassword(password) }

// validateNewPassword enforces the minimal admin password policy.
func validateNewPassword(password string) error {
	if len([]rune(password)) < MinPasswordLength {
		return fmt.Errorf("%w: password must be at least %d characters", ErrWeakPassword, MinPasswordLength)
	}
	return nil
}
