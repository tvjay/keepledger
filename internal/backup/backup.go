// SPDX-License-Identifier: AGPL-3.0-or-later

// Package backup makes and restores copies of the keepledger database.
//
// Backups are consistent snapshots made with SQLite's VACUUM INTO while the
// server keeps running. They are named keepledger-<UTC time>[-<reason>].db.
package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/tvjay/keepledger/internal/db"
)

const stampFormat = "20060102T150405Z"

var namePattern = regexp.MustCompile(`^keepledger-([0-9]{8}T[0-9]{6}Z)(-[a-z0-9-]+)?\.db$`)

var reasonPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// File is a backup on disk.
type File struct {
	Path   string
	Time   time.Time
	Reason string
	Size   int64
}

// Create writes a snapshot of database d into dir and returns its path.
// reason (letters, digits, '-') is added to the name, e.g. "pre-upgrade".
func Create(ctx context.Context, d *sql.DB, dir, reason string, now time.Time) (string, error) {
	name := "keepledger-" + now.UTC().Format(stampFormat)
	if reason != "" {
		if !reasonPattern.MatchString(reason) {
			return "", fmt.Errorf("invalid backup reason %q", reason)
		}
		name += "-" + reason
	}
	path := filepath.Join(dir, name+".db")
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("%s already exists", path)
	}
	if _, err := d.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		os.Remove(path)
		return "", fmt.Errorf("backup to %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		return "", err
	}
	return path, nil
}

// List returns the backups in dir, newest first.
func List(dir string) ([]File, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []File
	for _, e := range entries {
		m := namePattern.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		t, err := time.Parse(stampFormat, m[1])
		if err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		files = append(files, File{
			Path:   filepath.Join(dir, e.Name()),
			Time:   t,
			Reason: strings.TrimPrefix(m[2], "-"),
			Size:   info.Size(),
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Time.After(files[j].Time) })
	return files, nil
}

// Prune deletes backups older than keep, but always leaves the newest
// minKeep whole backups. It returns the deleted paths.
func Prune(dir string, keep time.Duration, minKeep int, now time.Time) ([]string, error) {
	files, err := List(dir)
	if err != nil {
		return nil, err
	}
	var deleted []string
	whole := 0 // whole backups seen so far; parts don't count toward minKeep
	for _, f := range files {
		if ScopeOfReason(f.Reason) == ScopeAll {
			whole++
			if whole <= minKeep {
				continue
			}
		}
		if now.Sub(f.Time) <= keep {
			continue
		}
		if err := os.Remove(f.Path); err != nil {
			return deleted, err
		}
		deleted = append(deleted, f.Path)
	}
	return deleted, nil
}

// Verify checks that path is an intact keepledger database: it passes
// SQLite's integrity check and its schema is one this version knows.
func Verify(ctx context.Context, path string) error {
	d, err := db.OpenReadOnly(path)
	if err != nil {
		return err
	}
	defer d.Close()
	var result string
	if err := d.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&result); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if result != "ok" {
		return fmt.Errorf("%s failed the integrity check: %s", path, result)
	}
	version, err := db.SchemaVersion(ctx, d)
	if err != nil {
		return fmt.Errorf("%s is not a keepledger database: %w", path, err)
	}
	if version < 1 {
		return fmt.Errorf("%s is not a keepledger database", path)
	}
	latest, err := db.LatestVersion()
	if err != nil {
		return err
	}
	if version > latest {
		return fmt.Errorf("%s is from a newer keepledger (schema %d; this version knows up to %d)", path, version, latest)
	}
	return nil
}

// Restore replaces the database at dbPath with the backup at src. The
// server must be stopped. The copy is written next to dbPath and renamed
// into place, so a failure leaves the old database untouched.
func Restore(ctx context.Context, src, dbPath string) error {
	if err := Verify(ctx, src); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dbPath + ".restore"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	// The old database's write-ahead log must not be replayed onto the
	// restored file.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			os.Remove(tmp)
			return err
		}
	}
	return os.Rename(tmp, dbPath)
}
