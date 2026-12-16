// Package auth handles the single-password login and cookie sessions.
//
// chasm starts with one user and no email: the password is set with `chasm set-password`
// and stored as a bcrypt hash. Sessions are random tokens kept in a cookie; only their
// sha256 is stored, so a leaked database does not leak live sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	CookieName = "chasm_session"
	SessionTTL = 30 * 24 * time.Hour
	MinPassLen = 8
)

var (
	ErrNoUser      = errors.New("비밀번호가 아직 없습니다. `chasm set-password` 로 정하세요")
	ErrBadPassword = errors.New("비밀번호가 맞지 않습니다")
	ErrShortPass   = errors.New("비밀번호는 8자 이상이어야 합니다")
	ErrNoSession   = errors.New("로그인이 필요합니다")
	timeFormat     = "2006-01-02T15:04:05Z"
	bcryptCost     = bcrypt.DefaultCost
)

type Store struct {
	DB  *sql.DB
	Now func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// SetPassword sets the owner's password, creating the single user if needed.
// Changing the password signs out every session.
func (s *Store) SetPassword(ctx context.Context, password string) error {
	if len([]rune(password)) < MinPassLen {
		return ErrShortPass
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM users ORDER BY id LIMIT 1`).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, `INSERT INTO users(password_hash) VALUES (?)`, string(hash)); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, string(hash), id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// HasUser reports whether a password has been set.
func (s *Store) HasUser(ctx context.Context) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n > 0, err
}

// Login checks the password and returns a new session token for the cookie.
func (s *Store) Login(ctx context.Context, password string) (token string, expires time.Time, err error) {
	var id int64
	var hash string
	err = s.DB.QueryRowContext(ctx, `SELECT id, password_hash FROM users ORDER BY id LIMIT 1`).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, ErrNoUser
	}
	if err != nil {
		return "", time.Time{}, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return "", time.Time{}, ErrBadPassword
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	expires = s.now().Add(SessionTTL)
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, s.now().Format(timeFormat)); err != nil {
		return "", time.Time{}, err
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO sessions(user_id, token_hash, expires_at) VALUES (?, ?, ?)`,
		id, hashToken(token), expires.Format(timeFormat)); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// UserID returns the user of a live session.
func (s *Store) UserID(ctx context.Context, token string) (int64, error) {
	if token == "" {
		return 0, ErrNoSession
	}
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT user_id FROM sessions WHERE token_hash = ? AND expires_at > ?`,
		hashToken(token), s.now().Format(timeFormat)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoSession
	}
	return id, err
}

// Logout ends the session (no error if it was already gone).
func (s *Store) Logout(ctx context.Context, token string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
