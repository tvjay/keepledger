// SPDX-License-Identifier: AGPL-3.0-or-later

package maint

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/backup"
	"github.com/tvjay/keepledger/internal/db"
)

func TestNextRun(t *testing.T) {
	loc := time.UTC
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 11, day, hour, minute, 0, 0, loc) }
	daily := DefaultSchedule                                         // 03:15
	weekly := Schedule{Frequency: Weekly, Time: "22:30", Weekday: 0} // Sundays
	now := at(5, 10, 0)                                              // Thursday 5 November 2026

	tests := []struct {
		name string
		s    Schedule
		now  time.Time
		last time.Time
		want time.Time
	}{
		{"daily, after today's run", daily, now, now.Add(-2 * time.Hour), at(6, 3, 15)},
		{"daily, before today's time", daily, at(5, 1, 0), at(4, 3, 15), at(5, 3, 15)},
		{"daily, missed", daily, now, now.Add(-30 * time.Hour), now.Add(time.Minute)},
		{"daily, no backups yet", daily, now, time.Time{}, now.Add(time.Minute)},
		{"weekly, this Sunday", weekly, now, at(1, 22, 30), at(8, 22, 30)},
		{"weekly, later on the day itself", weekly, at(8, 9, 0), at(1, 22, 30), at(8, 22, 30)},
		{"weekly, just after this week's", weekly, at(8, 23, 0), at(8, 22, 30), at(15, 22, 30)},
		{"weekly, missed", weekly, now, now.Add(-8 * 24 * time.Hour), now.Add(time.Minute)},
	}
	for _, tt := range tests {
		got, on := NextRun(tt.now, tt.last, tt.s)
		if !on || !got.Equal(tt.want) {
			t.Errorf("%s: %v %v, want %v", tt.name, got, on, tt.want)
		}
	}
	if _, on := NextRun(now, time.Time{}, Schedule{Frequency: Off, Time: "03:15"}); on {
		t.Error("off still schedules a backup")
	}
}

func TestSchedule(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(filepath.Join(t.TempDir(), db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if s, err := LoadSchedule(ctx, d); err != nil || s != DefaultSchedule {
		t.Fatalf("before saving: %+v %v", s, err)
	}
	want := Schedule{Frequency: Weekly, Time: "22:30", Weekday: 6, RetentionDays: 90, MinKeep: 4}
	if err := SaveSchedule(ctx, d, audit.System, want); err != nil {
		t.Fatal(err)
	}
	if s, err := LoadSchedule(ctx, d); err != nil || s != want {
		t.Errorf("after saving: %+v %v", s, err)
	}
	for _, bad := range []Schedule{
		{Frequency: "hourly", Time: "03:15", RetentionDays: 30, MinKeep: 7},
		{Frequency: Daily, Time: "25:00", RetentionDays: 30, MinKeep: 7},
		{Frequency: Daily, Time: "3:15", RetentionDays: 30, MinKeep: 7},
		{Frequency: Weekly, Time: "03:15", Weekday: 7, RetentionDays: 30, MinKeep: 7},
		{Frequency: Daily, Time: "03:15", RetentionDays: 0, MinKeep: 7},
		{Frequency: Daily, Time: "03:15", RetentionDays: 30, MinKeep: 0},
	} {
		var ie *InputError
		if err := SaveSchedule(ctx, d, audit.System, bad); !errors.As(err, &ie) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if s, _ := LoadSchedule(ctx, d); s != want {
		t.Errorf("a refused save changed the schedule: %+v", s)
	}
}

func TestRestoreOnStart(t *testing.T) {
	ctx := context.Background()
	dataDir, backupDir := t.TempDir(), t.TempDir()
	dbPath := filepath.Join(dataDir, db.FileName)
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO accounts (name, type) VALUES ('Old', 'checking')`)
	saved, err := backup.Create(ctx, d, backupDir, "manual", time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO accounts (name, type) VALUES ('New', 'checking')`)

	if err := RequestRestore(ctx, dataDir, backupDir, "../"+filepath.Base(saved), audit.System); err == nil {
		t.Error("a path outside the backup list was accepted")
	}
	actor := audit.Actor{UserID: 1, Username: "jay"}
	if err := RequestRestore(ctx, dataDir, backupDir, filepath.Base(saved), actor); err != nil {
		t.Fatal(err)
	}
	d.Close()

	r, err := ApplyPendingRestore(ctx, dataDir, backupDir)
	if err != nil || r == nil {
		t.Fatalf("apply: %v %v", r, err)
	}
	if r.Actor != actor || r.Saved == "" {
		t.Errorf("restored %+v", r)
	}
	d, err = db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	d.QueryRowContext(ctx, `SELECT count(*) FROM accounts`).Scan(&n)
	if n != 1 {
		t.Errorf("%d accounts after restore, want 1", n)
	}
	if err := RecordRestore(ctx, d, r); err != nil {
		t.Fatal(err)
	}
	// The pre-restore copy holds what was replaced.
	pre, _ := db.OpenReadOnly(r.Saved)
	defer pre.Close()
	pre.QueryRowContext(ctx, `SELECT count(*) FROM accounts`).Scan(&n)
	if n != 2 {
		t.Errorf("%d accounts in the pre-restore backup, want 2", n)
	}
	// Nothing pending now.
	if r, err := ApplyPendingRestore(ctx, dataDir, backupDir); r != nil || err != nil {
		t.Errorf("second apply: %v %v", r, err)
	}
	if res, err := Check(ctx, d); err != nil || !res.OK {
		t.Errorf("check: %+v %v", res, err)
	}
}

func TestPartBackupAndRestore(t *testing.T) {
	ctx := context.Background()
	dataDir, backupDir := t.TempDir(), t.TempDir()
	dbPath := filepath.Join(dataDir, db.FileName)
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	count := func(q string) (n int) {
		t.Helper()
		if err := d.QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec(`INSERT INTO users (username, password_hash, role) VALUES ('jay', 'secret-hash', 'admin')`)
	exec(`INSERT INTO categories (name, kind) VALUES ('Consulting', 'income')`)
	exec(`INSERT INTO invoices (number, client, issued_on, due_on, amount, category_id)
		VALUES ('1', 'Acme', '2026-01-01', '2026-02-01', 10000, 1)`)

	path, err := backup.CreatePart(ctx, d, backupDir, backup.ScopeInvoices, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filepath.Base(path), "-part-invoices.db") {
		t.Errorf("name %s", path)
	}
	// The part holds the invoices and nothing else.
	pd, err := db.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	var inv, users, cats int
	pd.QueryRowContext(ctx, `SELECT count(*) FROM invoices`).Scan(&inv)
	pd.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&users)
	pd.QueryRowContext(ctx, `SELECT count(*) FROM categories`).Scan(&cats)
	pd.Close()
	if inv != 1 || users != 0 || cats != 0 {
		t.Errorf("part holds %d invoices, %d users, %d categories", inv, users, cats)
	}
	if files, _ := backup.List(backupDir); len(files) != 1 || backup.ScopeOfReason(files[0].Reason) != backup.ScopeInvoices {
		t.Errorf("list %+v", files)
	}

	// Change the invoices and the categories; restoring the invoices part
	// brings back only the invoices.
	exec(`UPDATE invoices SET client = 'Changed'`)
	exec(`INSERT INTO invoices (number, client, issued_on, due_on, amount) VALUES ('2', 'New', '2026-03-01', '2026-04-01', 500)`)
	exec(`INSERT INTO categories (name, kind) VALUES ('Extra', 'income')`)
	name := filepath.Base(path)
	if err := TryRestore(ctx, d, backupDir, name); err != nil {
		t.Fatalf("rehearsal: %v", err)
	}
	if count(`SELECT count(*) FROM invoices`) != 2 {
		t.Fatal("the rehearsal changed the live database")
	}
	if err := RequestRestore(ctx, dataDir, backupDir, name, audit.System); err != nil {
		t.Fatal(err)
	}
	d.Close()
	r, err := ApplyPendingRestore(ctx, dataDir, backupDir)
	if err != nil || r == nil || r.Scope != backup.ScopeInvoices {
		t.Fatalf("apply: %+v %v", r, err)
	}
	d, err = db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if n := count(`SELECT count(*) FROM invoices WHERE client = 'Acme'`); n != 1 || count(`SELECT count(*) FROM invoices`) != 1 {
		t.Errorf("invoices not restored")
	}
	if count(`SELECT count(*) FROM categories`) != 2 || count(`SELECT count(*) FROM users`) != 1 {
		t.Errorf("restoring a part changed other data")
	}
	if res, err := Check(ctx, d); err != nil || !res.OK {
		t.Errorf("check: %+v %v", res, err)
	}

	// A part that would leave a dangling reference is refused before the
	// restart: the categories part lacks "Later", which a posting uses. An
	// invoice using it would only lose its category.
	cat, err := backup.CreatePart(ctx, d, backupDir, backup.ScopeCategories, time.Now().Add(-30*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO categories (name, kind) VALUES ('Later', 'income')`)
	exec(`INSERT INTO invoices (number, client, issued_on, due_on, amount, category_id) VALUES ('3', 'X', '2026-05-01', '2026-06-01', 100, 3)`)
	if err := TryRestore(ctx, d, backupDir, filepath.Base(cat)); err != nil {
		t.Errorf("an invoice losing its category was refused: %v", err)
	}
	exec(`INSERT INTO transactions (date) VALUES ('2026-05-02')`)
	exec(`INSERT INTO postings (transaction_id, category_id, amount) VALUES (1, 3, 100)`)
	if err := TryRestore(ctx, d, backupDir, filepath.Base(cat)); err == nil {
		t.Error("a restore that orphans a posting was allowed")
	}
	if count(`SELECT count(*) FROM categories`) != 3 {
		t.Error("a refused rehearsal changed the live database")
	}
}
