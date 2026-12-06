// SPDX-License-Identifier: AGPL-3.0-or-later

// Package maint looks after the database from inside the server, so
// nothing needs a command line: nightly backups, the database check, and
// restoring a backup. A restore is applied when the server next starts,
// before anything has the database open.
package maint

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/backup"
	"github.com/tvjay/keepledger/internal/db"
	"github.com/tvjay/keepledger/internal/ledger"
)

// restoreFile, in the data directory, names a backup to restore on the
// next start.
const restoreFile = "restore-pending.json"

// CheckResult is the outcome of Check.
type CheckResult struct {
	OK                 bool    `json:"ok"`
	Integrity          string  `json:"integrity"` // "ok", or SQLite's report
	ForeignKeyProblems int     `json:"foreign_key_problems"`
	Unbalanced         []int64 `json:"unbalanced"` // IDs of transactions that don't sum to zero
}

// Check runs SQLite's integrity and foreign key checks and confirms that
// every transaction balances.
func Check(ctx context.Context, d *sql.DB) (CheckResult, error) {
	var r CheckResult
	if err := d.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&r.Integrity); err != nil {
		return r, err
	}
	if err := d.QueryRowContext(ctx, `SELECT count(*) FROM pragma_foreign_key_check`).Scan(&r.ForeignKeyProblems); err != nil {
		return r, err
	}
	ids, err := ledger.NewStore(d).Unbalanced(ctx)
	if err != nil {
		return r, err
	}
	r.Unbalanced = append([]int64{}, ids...)
	r.OK = r.Integrity == "ok" && r.ForeignKeyProblems == 0 && len(r.Unbalanced) == 0
	return r, nil
}

// Scheduled makes the automatic backups, following the saved Schedule,
// and prunes old backups after each, until ctx ends. A send on changed
// (after the schedule is saved) makes it reread the schedule.
func Scheduled(ctx context.Context, d *sql.DB, dir string, changed <-chan struct{}, logf func(string, ...any)) {
	var last time.Time
	if files, err := backup.List(dir); err == nil {
		for _, f := range files {
			if backup.ScopeOfReason(f.Reason) == backup.ScopeAll {
				last = f.Time
				break
			}
		}
	}
	for {
		s, err := LoadSchedule(ctx, d)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			logf("backup schedule: %v; using the default", err)
			s = DefaultSchedule
		}
		var due <-chan time.Time
		var timer *time.Timer
		if next, on := NextRun(time.Now(), last, s); on {
			timer = time.NewTimer(time.Until(next))
			due = timer.C
		}
		fired := false
		select {
		case <-ctx.Done():
		case <-changed:
		case <-due:
			fired = true
		}
		if timer != nil {
			timer.Stop()
		}
		if ctx.Err() != nil {
			return
		}
		if !fired {
			continue
		}
		now := time.Now()
		reason := "nightly"
		if s.Frequency == Weekly {
			reason = "weekly"
		}
		path, err := backup.Create(ctx, d, dir, reason, now)
		last = now // even after a failure: retry at the next slot, not in a tight loop
		if err != nil {
			if ctx.Err() == nil {
				logf("scheduled backup: %v", err)
			}
			continue
		}
		logf("scheduled backup: %s", path)
		if deleted, err := backup.Prune(dir, s.Retention(), s.MinKeep, now); err != nil {
			logf("prune backups: %v", err)
		} else if len(deleted) > 0 {
			logf("pruned %d old backups", len(deleted))
		}
	}
}

// Find returns the backup in dir with the given file name. Only names
// that backup.List recognizes are accepted, so a request can't name any
// other file.
func Find(dir, name string) (backup.File, error) {
	files, err := backup.List(dir)
	if err != nil {
		return backup.File{}, err
	}
	for _, f := range files {
		if filepath.Base(f.Path) == name {
			return f, nil
		}
	}
	return backup.File{}, ErrNoBackup
}

// Delete removes the named backup and records it in the audit log.
func Delete(ctx context.Context, d *sql.DB, dir, name string, actor audit.Actor) error {
	f, err := Find(dir, name)
	if err != nil {
		return err
	}
	if err := os.Remove(f.Path); err != nil {
		return err
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := audit.Record(ctx, tx, actor, "delete", "backup", 0, map[string]any{
		"name": name, "time": f.Time, "reason": f.Reason, "size": f.Size,
	}, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// ErrNoBackup is returned for a backup name that doesn't exist.
var ErrNoBackup = errors.New("no such backup")

type restoreRequest struct {
	Backup string      `json:"backup"` // file name in the backup directory
	Actor  audit.Actor `json:"actor"`
}

// RequestRestore checks the named backup and arranges for it to replace
// the database on the next start. The caller then restarts the server.
func RequestRestore(ctx context.Context, dataDir, backupDir, name string, actor audit.Actor) error {
	f, err := Find(backupDir, name)
	if err != nil {
		return err
	}
	verify := backup.Verify
	if backup.ScopeOfReason(f.Reason) != backup.ScopeAll {
		verify = backup.CheckPartRestorable
	}
	if err := verify(ctx, f.Path); err != nil {
		return err
	}
	b, err := json.Marshal(restoreRequest{Backup: name, Actor: actor})
	if err != nil {
		return err
	}
	tmp := filepath.Join(dataDir, restoreFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dataDir, restoreFile))
}

// Restored describes a restore applied at startup.
type Restored struct {
	Backup string       // the backup restored
	Scope  backup.Scope // what it held: everything, or one part
	Saved  string       // the backup of the database it replaced
	Actor  audit.Actor  // who asked for it
}

// ApplyPendingRestore restores the backup named by RequestRestore, if
// any, first backing up the database it replaces. It returns nil when
// there was nothing to do. The request is removed either way, so a
// failing restore isn't retried on every start.
func ApplyPendingRestore(ctx context.Context, dataDir, backupDir string) (*Restored, error) {
	reqPath := filepath.Join(dataDir, restoreFile)
	b, err := os.ReadFile(reqPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := os.Remove(reqPath); err != nil {
		return nil, err
	}
	var req restoreRequest
	if err := json.Unmarshal(b, &req); err != nil {
		return nil, fmt.Errorf("restore request: %w", err)
	}
	f, err := Find(backupDir, req.Backup)
	if err != nil {
		return nil, fmt.Errorf("restore %s: %w", req.Backup, err)
	}
	dbPath := filepath.Join(dataDir, db.FileName)
	saved := ""
	if _, err := os.Stat(dbPath); err == nil {
		d, err := db.Open(dbPath)
		if err != nil {
			return nil, fmt.Errorf("open the current database to back it up: %w", err)
		}
		saved, err = backup.Create(ctx, d, backupDir, "pre-restore", time.Now())
		d.Close()
		if err != nil {
			return nil, err
		}
	}
	scope := backup.ScopeOfReason(f.Reason)
	if scope == backup.ScopeAll {
		if err := backup.Restore(ctx, f.Path, dbPath); err != nil {
			return nil, err
		}
	} else if err := restorePart(ctx, dbPath, f.Path, scope); err != nil {
		return nil, err
	}
	return &Restored{Backup: req.Backup, Scope: scope, Saved: saved, Actor: req.Actor}, nil
}

// RecordRestore adds a restore to the (restored) database's audit log.
func RecordRestore(ctx context.Context, d *sql.DB, r *Restored) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := audit.Record(ctx, tx, r.Actor, "restore", "backup", 0, nil, map[string]string{
		"restored": r.Backup, "scope": string(r.Scope), "saved_current_as": filepath.Base(r.Saved),
	}); err != nil {
		return err
	}
	return tx.Commit()
}

// restorePart puts one part of the database back from the backup at src.
func restorePart(ctx context.Context, dbPath, src string, scope backup.Scope) error {
	d, err := db.Open(dbPath)
	if err != nil {
		return fmt.Errorf("open the current database: %w", err)
	}
	defer d.Close()
	return backup.RestorePart(ctx, d, src, scope)
}

// TryRestore says whether the named backup could be restored now. For a
// part it rehearses the restore on a scratch copy of the live database, so
// a restore that would be refused is refused before the server restarts,
// where the person can read why. Whole backups need no rehearsal.
func TryRestore(ctx context.Context, d *sql.DB, backupDir, name string) error {
	f, err := Find(backupDir, name)
	if err != nil {
		return err
	}
	scope := backup.ScopeOfReason(f.Reason)
	if scope == backup.ScopeAll {
		return backup.Verify(ctx, f.Path)
	}
	dir, err := os.MkdirTemp(backupDir, ".try-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	scratch := filepath.Join(dir, db.FileName)
	if _, err := d.ExecContext(ctx, `VACUUM INTO ?`, scratch); err != nil {
		return err
	}
	sd, err := db.Open(scratch)
	if err != nil {
		return err
	}
	defer sd.Close()
	return backup.RestorePart(ctx, sd, f.Path, scope)
}
