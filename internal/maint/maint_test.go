// SPDX-License-Identifier: AGPL-3.0-or-later

package maint

import (
	"context"
	"errors"
	"path/filepath"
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
