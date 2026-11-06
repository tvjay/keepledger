// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/db"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return NewStore(d)
}

func TestPasswordHash(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(h, "correct horse battery") {
		t.Error("right password rejected")
	}
	if VerifyPassword(h, "correct horse batterY") {
		t.Error("wrong password accepted")
	}
	if VerifyPassword("garbage", "x") {
		t.Error("malformed hash accepted")
	}
	h2, _ := HashPassword("correct horse battery")
	if h == h2 {
		t.Error("hashes are not salted")
	}
}

func TestUsersAndLogin(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	if _, err := s.CreateUser(ctx, audit.System, "jay", "short", RoleAdmin); err == nil {
		t.Error("short password accepted")
	}
	if _, err := s.CreateUser(ctx, audit.System, "bad name", "long enough password", RoleAdmin); err == nil {
		t.Error("username with a space accepted")
	}
	admin, err := s.CreateUser(ctx, audit.System, "jay", "long enough password", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(ctx, audit.System, "JAY", "long enough password", RoleViewer); err == nil {
		t.Error("duplicate username (different case) accepted")
	}

	if _, err := s.Authenticate(ctx, "jay", "wrong password!!"); !errors.Is(err, ErrInvalidLogin) {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := s.Authenticate(ctx, "nobody", "long enough password"); !errors.Is(err, ErrInvalidLogin) {
		t.Errorf("unknown user: %v", err)
	}
	u, err := s.Authenticate(ctx, "Jay", "long enough password")
	if err != nil || u.ID != admin.ID || !u.IsAdmin() {
		t.Fatalf("login: %+v, %v", u, err)
	}

	if err := s.DeleteUser(ctx, audit.System, admin.ID); err == nil {
		t.Error("deleted the last admin")
	}
}

func TestSessions(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	u, err := s.CreateUser(ctx, audit.System, "viewer", "long enough password", RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := s.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.SessionUser(ctx, token); err != nil || got.ID != u.ID {
		t.Fatalf("session user %+v, %v", got, err)
	}
	if _, err := s.SessionUser(ctx, token+"x"); !errors.Is(err, ErrNoSession) {
		t.Errorf("bad token: %v", err)
	}

	// Idle too long.
	now = now.Add(SessionIdle + time.Minute)
	if _, err := s.SessionUser(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Errorf("idle session still valid: %v", err)
	}

	// Changing the password ends sessions.
	token, _, _ = s.CreateSession(ctx, u.ID)
	if err := s.SetPassword(ctx, audit.System, u.ID, "another long password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Errorf("session survived password change: %v", err)
	}
}

func TestSetup(t *testing.T) {
	dir := t.TempDir()
	// A code file left by an older version is removed.
	legacy := filepath.Join(dir, legacySetupCodeFile)
	if err := os.WriteFile(legacy, []byte("OLD-CODE\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	s, err := NewSetup(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Error("legacy setup code file not removed")
	}
	if !s.Required() {
		t.Fatal("setup not required with no users")
	}

	calls := 0
	create := func() error { calls++; return nil }
	if err := s.Complete(create); err != nil || calls != 1 {
		t.Fatalf("setup failed: %v", err)
	}
	if s.Required() {
		t.Error("setup still required")
	}
	if err := s.Complete(create); err == nil || calls != 1 {
		t.Error("setup ran twice")
	}

	done, _ := NewSetup(dir, false)
	if done.Required() {
		t.Error("setup required although users exist")
	}
}

func TestRenameUser(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	a, _ := s.CreateUser(ctx, audit.System, "jay", "long enough password", RoleAdmin)
	s.CreateUser(ctx, audit.System, "viewer", "long enough password", RoleViewer)
	token, _, _ := s.CreateSession(ctx, a.ID)

	if _, err := s.RenameUser(ctx, audit.System, a.ID, "VIEWER"); err == nil {
		t.Error("renamed onto an existing username")
	}
	if _, err := s.RenameUser(ctx, audit.System, a.ID, "bad name"); err == nil {
		t.Error("invalid username accepted")
	}
	u, err := s.RenameUser(ctx, audit.System, a.ID, "tvjay")
	if err != nil || u.Username != "tvjay" {
		t.Fatalf("rename: %+v, %v", u, err)
	}
	if _, err := s.Authenticate(ctx, "tvjay", "long enough password"); err != nil {
		t.Errorf("login with new name: %v", err)
	}
	if _, err := s.Authenticate(ctx, "jay", "long enough password"); err == nil {
		t.Error("old name still logs in")
	}
	if got, err := s.SessionUser(ctx, token); err != nil || got.Username != "tvjay" {
		t.Errorf("session after rename: %+v, %v", got, err)
	}
	// Changing only the case of your own name is allowed.
	if _, err := s.RenameUser(ctx, audit.System, a.ID, "TVJAY"); err != nil {
		t.Errorf("case-only rename: %v", err)
	}
}

func TestSetTimeZone(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, audit.System, "jay", "long enough password", RoleAdmin)
	if u.TimeZone != "" {
		t.Errorf("default time zone %q", u.TimeZone)
	}
	got, err := s.SetTimeZone(ctx, audit.System, u.ID, "America/New_York")
	if err != nil || got.TimeZone != "America/New_York" {
		t.Fatalf("set: %+v, %v", got, err)
	}
	for _, bad := range []string{"Mars/Olympus", "Local", "../etc/passwd"} {
		if _, err := s.SetTimeZone(ctx, audit.System, u.ID, bad); err == nil {
			t.Errorf("accepted time zone %q", bad)
		}
	}
	if got, _ := s.SetTimeZone(ctx, audit.System, u.ID, ""); got.TimeZone != "" {
		t.Error("couldn't go back to the browser's time zone")
	}
}
