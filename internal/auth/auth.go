// SPDX-License-Identifier: AGPL-3.0-or-later

// Package auth manages users, passwords and login sessions.
//
// There are two roles: admin (full access) and viewer (read-only).
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/tvjay/keepledger/internal/audit"
)

// Roles.
const (
	RoleAdmin  = "admin"
	RoleViewer = "viewer"
)

// Session lifetimes: a session ends after SessionIdle without use, and
// after SessionMaxAge regardless.
const (
	SessionIdle   = 7 * 24 * time.Hour
	SessionMaxAge = 30 * 24 * time.Hour
)

const timeFormat = "2006-01-02T15:04:05Z"

var (
	// ErrInvalidLogin is returned for an unknown user or wrong password,
	// without saying which.
	ErrInvalidLogin = errors.New("invalid username or password")
	// ErrNoSession is returned for a missing, expired or unknown session.
	ErrNoSession = errors.New("not logged in")
	// ErrNotFound is returned for an unknown user ID or name.
	ErrNotFound = errors.New("user not found")
)

// InputError is a problem with what the caller asked for (shown to the user).
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputErr(format string, args ...any) error {
	return &InputError{Msg: fmt.Sprintf(format, args...)}
}

// User is a keepledger login.
type User struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	CreatedAt string `json:"created_at"`
	// TimeZone is an IANA name for showing timestamps; "" means the
	// browser's own.
	TimeZone string `json:"time_zone"`
	// HideInvoices leaves the Invoices page out of this user's menus.
	HideInvoices bool `json:"hide_invoices"`
}

// IsAdmin reports whether u may change data.
func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

// Actor returns u as an audit actor.
func (u User) Actor() audit.Actor { return audit.Actor{UserID: u.ID, Username: u.Username} }

// Store reads and writes users and sessions.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// NewStore returns a Store using db.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db, now: time.Now}
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidateUsername checks a new username.
func ValidateUsername(name string) error {
	if !usernamePattern.MatchString(name) {
		return inputErr("username must be 1-64 letters, digits, '.', '_' or '-', starting with a letter or digit")
	}
	return nil
}

// CountUsers returns the number of users.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

// Users returns all users, sorted by name.
func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, username, role, created_at, time_zone, hide_invoices FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &u.CreatedAt, &u.TimeZone, &u.HideInvoices); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

// UserByName looks a user up by name (case-insensitive).
func (s *Store) UserByName(ctx context.Context, name string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT id, username, role, created_at, time_zone, hide_invoices FROM users WHERE username = ?`, name).
		Scan(&u.ID, &u.Username, &u.Role, &u.CreatedAt, &u.TimeZone, &u.HideInvoices)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) userByID(ctx context.Context, tx *sql.Tx, id int64) (User, error) {
	var u User
	err := tx.QueryRowContext(ctx, `SELECT id, username, role, created_at, time_zone, hide_invoices FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.Username, &u.Role, &u.CreatedAt, &u.TimeZone, &u.HideInvoices)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// CreateUser adds a user.
func (s *Store) CreateUser(ctx context.Context, actor audit.Actor, username, password, role string) (User, error) {
	username = strings.TrimSpace(username)
	if err := ValidateUsername(username); err != nil {
		return User{}, err
	}
	if role != RoleAdmin && role != RoleViewer {
		return User{}, inputErr("role must be %q or %q", RoleAdmin, RoleViewer)
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, &InputError{Msg: err.Error()}
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE username = ?)`, username).Scan(&exists); err != nil {
		return User{}, err
	}
	if exists {
		return User{}, inputErr("user %q already exists", username)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO users (username, password_hash, role) VALUES (?, ?, ?)`, username, hash, role)
	if err != nil {
		return User{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return User{}, err
	}
	u, err := s.userByID(ctx, tx, id)
	if err != nil {
		return User{}, err
	}
	if err := audit.Record(ctx, tx, actor, "create", "user", id, nil, u); err != nil {
		return User{}, err
	}
	return u, tx.Commit()
}

// DeleteUser removes a user and their sessions. The last admin can't be
// deleted.
func (s *Store) DeleteUser(ctx context.Context, actor audit.Actor, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	u, err := s.userByID(ctx, tx, id)
	if err != nil {
		return err
	}
	if u.Role == RoleAdmin {
		var admins int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role = 'admin'`).Scan(&admins); err != nil {
			return err
		}
		if admins <= 1 {
			return inputErr("can't delete the last admin")
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, actor, "delete", "user", id, u, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// SetPassword changes a user's password and ends all of their sessions.
func (s *Store) SetPassword(ctx context.Context, actor audit.Actor, id int64, password string) error {
	if err := ValidatePassword(password); err != nil {
		return &InputError{Msg: err.Error()}
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	u, err := s.userByID(ctx, tx, id)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, hash, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
		return err
	}
	// The hash itself is never logged.
	if err := audit.Record(ctx, tx, actor, "set_password", "user", id, nil, map[string]string{"username": u.Username}); err != nil {
		return err
	}
	return tx.Commit()
}

// RenameUser changes a user's username. Sessions stay valid.
func (s *Store) RenameUser(ctx context.Context, actor audit.Actor, id int64, username string) (User, error) {
	username = strings.TrimSpace(username)
	if err := ValidateUsername(username); err != nil {
		return User{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	before, err := s.userByID(ctx, tx, id)
	if err != nil {
		return User{}, err
	}
	var taken bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE username = ? AND id <> ?)`, username, id).Scan(&taken); err != nil {
		return User{}, err
	}
	if taken {
		return User{}, inputErr("user %q already exists", username)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET username = ? WHERE id = ?`, username, id); err != nil {
		return User{}, err
	}
	after, err := s.userByID(ctx, tx, id)
	if err != nil {
		return User{}, err
	}
	if err := audit.Record(ctx, tx, actor, "rename", "user", id, before, after); err != nil {
		return User{}, err
	}
	return after, tx.Commit()
}

// SetHideInvoices shows or hides the Invoices page for a user. Invoices
// themselves are untouched.
func (s *Store) SetHideInvoices(ctx context.Context, actor audit.Actor, id int64, hide bool) (User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE users SET hide_invoices = ? WHERE id = ?`, hide, id); err != nil {
		return User{}, err
	}
	after, err := s.userByID(ctx, tx, id)
	if err != nil {
		return User{}, err
	}
	if err := audit.Record(ctx, tx, actor, "set_preference", "user", id,
		nil, map[string]bool{"hide_invoices": hide}); err != nil {
		return User{}, err
	}
	return after, tx.Commit()
}

// SetTimeZone sets the time zone a user sees timestamps in: an IANA name
// such as "America/New_York", or "" for the browser's own.
func (s *Store) SetTimeZone(ctx context.Context, actor audit.Actor, id int64, tz string) (User, error) {
	tz = strings.TrimSpace(tz)
	if tz != "" {
		if _, err := time.LoadLocation(tz); err != nil || tz == "Local" {
			return User{}, inputErr("unknown time zone %q", tz)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	before, err := s.userByID(ctx, tx, id)
	if err != nil {
		return User{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET time_zone = ? WHERE id = ?`, tz, id); err != nil {
		return User{}, err
	}
	after, err := s.userByID(ctx, tx, id)
	if err != nil {
		return User{}, err
	}
	if err := audit.Record(ctx, tx, actor, "set_time_zone", "user", id,
		map[string]string{"time_zone": before.TimeZone}, map[string]string{"time_zone": after.TimeZone}); err != nil {
		return User{}, err
	}
	return after, tx.Commit()
}

// dummyHash is checked for unknown usernames, so a login attempt takes
// the same time whether or not the user exists.
var dummyHash, _ = HashPassword("keepledger-dummy-password")

// Authenticate checks a username and password.
func (s *Store) Authenticate(ctx context.Context, username, password string) (User, error) {
	var u User
	var hash string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, role, created_at, time_zone, hide_invoices, password_hash FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.Role, &u.CreatedAt, &u.TimeZone, &u.HideInvoices, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		VerifyPassword(dummyHash, password)
		return User{}, ErrInvalidLogin
	}
	if err != nil {
		return User{}, err
	}
	if !VerifyPassword(hash, password) {
		return User{}, ErrInvalidLogin
	}
	return u, nil
}

// CheckPassword verifies the password of the user with the given ID.
func (s *Store) CheckPassword(ctx context.Context, id int64, password string) error {
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, id).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !VerifyPassword(hash, password) {
		return ErrInvalidLogin
	}
	return nil
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// CreateSession starts a session for a user and returns its token.
func (s *Store) CreateSession(ctx context.Context, userID int64) (token string, expires time.Time, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	now := s.now().UTC()
	expires = now.Add(SessionMaxAge)
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, created_at, expires_at, last_seen_at) VALUES (?, ?, ?, ?, ?)`,
		hashToken(token), userID, now.Format(timeFormat), expires.Format(timeFormat), now.Format(timeFormat))
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// SessionUser returns the user a session token belongs to.
func (s *Store) SessionUser(ctx context.Context, token string) (User, error) {
	if token == "" {
		return User{}, ErrNoSession
	}
	var u User
	var expiresAt, lastSeenAt string
	err := s.db.QueryRowContext(ctx,
		`SELECT u.id, u.username, u.role, u.created_at, u.time_zone, u.hide_invoices, s.expires_at, s.last_seen_at
		 FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ?`, hashToken(token)).
		Scan(&u.ID, &u.Username, &u.Role, &u.CreatedAt, &u.TimeZone, &u.HideInvoices, &expiresAt, &lastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNoSession
	}
	if err != nil {
		return User{}, err
	}
	now := s.now().UTC()
	expires, err1 := time.Parse(timeFormat, expiresAt)
	lastSeen, err2 := time.Parse(timeFormat, lastSeenAt)
	if err1 != nil || err2 != nil || now.After(expires) || now.Sub(lastSeen) > SessionIdle {
		_ = s.DeleteSession(ctx, token)
		return User{}, ErrNoSession
	}
	// Record activity at most once an hour, to keep reads from writing.
	if now.Sub(lastSeen) > time.Hour {
		_, _ = s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?`,
			now.Format(timeFormat), hashToken(token))
	}
	return u, nil
}

// DeleteSession ends a session (logout).
func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

// DeleteExpiredSessions removes sessions past their maximum age or idle
// limit.
func (s *Store) DeleteExpiredSessions(ctx context.Context) error {
	now := s.now().UTC()
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ? OR last_seen_at < ?`,
		now.Format(timeFormat), now.Add(-SessionIdle).Format(timeFormat))
	return err
}
