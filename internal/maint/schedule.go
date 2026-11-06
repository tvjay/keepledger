// SPDX-License-Identifier: AGPL-3.0-or-later

package maint

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/tvjay/keepledger/internal/audit"
)

// Schedule is the automatic backup schedule and retention policy, set in
// Settings > Backups. Times are the server's local time.
type Schedule struct {
	Frequency     string `json:"frequency"` // daily, weekly or off
	Time          string `json:"time"`      // HH:MM, 24-hour
	Weekday       int    `json:"weekday"`   // 0 = Sunday ... 6, for weekly
	RetentionDays int    `json:"retention_days"`
	MinKeep       int    `json:"min_keep"` // the newest this many are never deleted
}

// Frequencies.
const (
	Daily  = "daily"
	Weekly = "weekly"
	Off    = "off"
)

// DefaultSchedule is used until an admin changes it.
var DefaultSchedule = Schedule{Frequency: Daily, Time: "03:15", Weekday: 0, RetentionDays: 30, MinKeep: 7}

const scheduleKey = "backup_schedule"

var timePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// InputError is a schedule the web UI should show as a message.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// Validate checks a schedule.
func (s Schedule) Validate() error {
	switch s.Frequency {
	case Daily, Weekly, Off:
	default:
		return &InputError{"how often must be daily, weekly or off"}
	}
	if !timePattern.MatchString(s.Time) {
		return &InputError{"time must be HH:MM, such as 03:15"}
	}
	if s.Weekday < 0 || s.Weekday > 6 {
		return &InputError{"day must be Sunday to Saturday"}
	}
	if s.RetentionDays < 1 || s.RetentionDays > 3650 {
		return &InputError{"keep backups for 1 to 3650 days"}
	}
	if s.MinKeep < 1 || s.MinKeep > 1000 {
		return &InputError{"always keep at least 1 to 1000 backups"}
	}
	return nil
}

// Retention is the schedule's retention period.
func (s Schedule) Retention() time.Duration {
	return time.Duration(s.RetentionDays) * 24 * time.Hour
}

// LoadSchedule returns the saved schedule, or DefaultSchedule.
func LoadSchedule(ctx context.Context, d *sql.DB) (Schedule, error) {
	var raw string
	err := d.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, scheduleKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSchedule, nil
	}
	if err != nil {
		return Schedule{}, err
	}
	s := DefaultSchedule
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return Schedule{}, fmt.Errorf("backup schedule setting: %w", err)
	}
	return s, nil
}

// SaveSchedule validates and stores s, recording the change in the audit
// log.
func SaveSchedule(ctx context.Context, d *sql.DB, actor audit.Actor, s Schedule) error {
	if err := s.Validate(); err != nil {
		return err
	}
	before, err := LoadSchedule(ctx, d)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value,
			updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')`, scheduleKey, string(raw)); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, actor, "update", "backup_schedule", 0, before, s); err != nil {
		return err
	}
	return tx.Commit()
}

// NextRun is when the next automatic backup is due, given the newest
// backup's time (zero if none). It reports false when backups are off.
// A backup that was missed (the server was off when it was due) runs a
// minute from now.
func NextRun(now, last time.Time, s Schedule) (time.Time, bool) {
	if s.Frequency == Off {
		return time.Time{}, false
	}
	var hour, minute int
	fmt.Sscanf(s.Time, "%d:%d", &hour, &minute)
	period := 24 * time.Hour
	if s.Frequency == Weekly {
		period = 7 * 24 * time.Hour
	}
	if now.Sub(last) > period {
		return now.Add(time.Minute), true
	}
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	if s.Frequency == Weekly {
		next = next.AddDate(0, 0, (s.Weekday-int(next.Weekday())+7)%7)
	}
	for !next.After(now) {
		if s.Frequency == Weekly {
			next = next.AddDate(0, 0, 7)
		} else {
			next = next.AddDate(0, 0, 1)
		}
	}
	return next, true
}
