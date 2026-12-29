// Package auth handles the ID + password login and cookie sessions.
//
// chasm starts with one user and no email: the ID and password are set with
// `chasm set-password`; the password is stored as a bcrypt hash. Sessions are random tokens kept in a cookie; only their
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
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	CookieName = "chasm_session"
	// A session ends after SessionIdle without use, and SessionMax after login however much it is
	// used: a phone left logged in (or lost) does not stay a way in for long.
	SessionIdle = 7 * 24 * time.Hour
	SessionMax  = 30 * 24 * time.Hour
	// touchEvery limits how often using a session writes its new idle deadline.
	touchEvery = time.Hour
	MinPassLen = 8
)

var (
	ErrNoUser      = errors.New("계정이 아직 없습니다. `chasm set-password` 로 아이디와 비밀번호를 정하세요")
	ErrBadLogin    = errors.New("아이디 또는 비밀번호가 맞지 않습니다")
	ErrBadUsername = errors.New("아이디는 영문 소문자·숫자·._- 로 3~32자여야 합니다")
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

var usernameRe = regexp.MustCompile(`^[a-z0-9._-]{3,32}$`)

// NormalizeUsername lower-cases and checks a login ID.
func NormalizeUsername(u string) (string, error) {
	u = strings.ToLower(strings.TrimSpace(u))
	if !usernameRe.MatchString(u) {
		return "", ErrBadUsername
	}
	return u, nil
}

// dummyHash is compared against when the ID does not exist, so a wrong ID takes as long as a
// wrong password and the response time does not tell which IDs exist.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("chasm-no-such-user"), bcryptCost)

// SetPassword sets the password of the user with this ID. With no such user it gives the ID to
// the first user that has none (from before IDs existed), or creates the user.
// Changing the password signs out every session of that user.
func (s *Store) SetPassword(ctx context.Context, username, password string) error {
	username, err := NormalizeUsername(username)
	if err != nil {
		return err
	}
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
	err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE username IS NULL ORDER BY id LIMIT 1`).Scan(&id)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, `INSERT INTO users(username, password_hash) VALUES (?, ?)`,
			username, string(hash)); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if _, err := tx.ExecContext(ctx, `UPDATE users SET username = ?, password_hash = ? WHERE id = ?`,
			username, string(hash), id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// What SetPassword will do for an ID.
type Plan int

const (
	PlanChange Plan = iota // the account exists: its password changes and its sessions end
	PlanAdopt              // the user from before IDs existed gets this ID (and keeps their data)
	PlanCreate             // a new, empty account
)

// PlanFor tells what SetPassword(username, …) would do, and the IDs that already exist, so the
// command line can ask before creating a second account (a mistyped ID must not look like a
// password change).
func (s *Store) PlanFor(ctx context.Context, username string) (Plan, []string, error) {
	username, err := NormalizeUsername(username)
	if err != nil {
		return 0, nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT username FROM users WHERE username IS NOT NULL ORDER BY id`)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var ids []string
	plan := PlanCreate
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return 0, nil, err
		}
		ids = append(ids, u)
		if u == username {
			plan = PlanChange
		}
	}
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	if plan == PlanCreate {
		var n int
		if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE username IS NULL`).Scan(&n); err != nil {
			return 0, nil, err
		}
		if n > 0 {
			plan = PlanAdopt
		}
	}
	return plan, ids, nil
}

// HasUser reports whether an account (ID and password) has been set.
func (s *Store) HasUser(ctx context.Context) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE username IS NOT NULL`).Scan(&n)
	return n > 0, err
}

// Login checks the ID and password and returns a new session token for the cookie, and when the
// cookie should expire (SessionMax; the server also ends the session after SessionIdle unused).
// A wrong ID and a wrong password give the same error.
func (s *Store) Login(ctx context.Context, username, password string) (token string, expires time.Time, err error) {
	if has, err := s.HasUser(ctx); err != nil {
		return "", time.Time{}, err
	} else if !has {
		return "", time.Time{}, ErrNoUser
	}
	var id int64
	hash := string(dummyHash)
	found := false
	if u, err := NormalizeUsername(username); err == nil {
		err = s.DB.QueryRowContext(ctx, `SELECT id, password_hash FROM users WHERE username = ?`, u).Scan(&id, &hash)
		switch {
		case err == nil:
			found = true
		case errors.Is(err, sql.ErrNoRows):
			hash = string(dummyHash)
		default:
			return "", time.Time{}, err
		}
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil || !found {
		return "", time.Time{}, ErrBadLogin
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ? OR created_at <= ?`,
		now.Format(timeFormat), now.Add(-SessionMax).Format(timeFormat)); err != nil {
		return "", time.Time{}, err
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO sessions(user_id, token_hash, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		id, hashToken(token), now.Add(SessionIdle).Format(timeFormat), now.Format(timeFormat)); err != nil {
		return "", time.Time{}, err
	}
	return token, now.Add(SessionMax), nil
}

// UserID returns the user of a live session: used within SessionIdle and logged in within
// SessionMax. Using it pushes the idle deadline back (at most once per touchEvery).
func (s *Store) UserID(ctx context.Context, token string) (int64, error) {
	if token == "" {
		return 0, ErrNoSession
	}
	now := s.now()
	var id int64
	var expires string
	err := s.DB.QueryRowContext(ctx,
		`SELECT user_id, expires_at FROM sessions WHERE token_hash = ? AND expires_at > ? AND created_at > ?`,
		hashToken(token), now.Format(timeFormat), now.Add(-SessionMax).Format(timeFormat)).Scan(&id, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoSession
	}
	if err != nil {
		return 0, err
	}
	// Sessions from before the idle limit carry a deadline 30 days out: this also pulls them in.
	next := now.Add(SessionIdle).Format(timeFormat)
	if e, perr := time.Parse(timeFormat, expires); perr != nil || e.Sub(now.Add(SessionIdle)).Abs() >= touchEvery {
		// Best effort: the session was already found valid, and a failed write (disk full, say)
		// must not lock every page; the next request tries again.
		_, _ = s.DB.ExecContext(ctx, `UPDATE sessions SET expires_at = ? WHERE token_hash = ?`,
			next, hashToken(token))
	}
	return id, nil
}

// LogoutAll ends every session of the user, on every device.
func (s *Store) LogoutAll(ctx context.Context, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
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
