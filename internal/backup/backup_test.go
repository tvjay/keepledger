// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tvjay/keepledger/internal/db"
)

func TestCreateVerifyRestore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, db.FileName)
	backups := filepath.Join(dir, "backups")
	if err := os.Mkdir(backups, 0o750); err != nil {
		t.Fatal(err)
	}

	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO accounts (name, type) VALUES ('Before', 'cash')`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 5, 1, 3, 15, 0, 0, time.UTC)
	path, err := Create(ctx, d, backups, "nightly", now)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "keepledger-20260501T031500Z-nightly.db" {
		t.Errorf("backup name %s", path)
	}
	if _, err := Create(ctx, d, backups, "Bad Reason", now.Add(time.Second)); err == nil {
		t.Error("invalid reason accepted")
	}
	if err := Verify(ctx, path); err != nil {
		t.Fatal(err)
	}

	// Change the live database, then restore the backup over it.
	if _, err := d.Exec(`INSERT INTO accounts (name, type) VALUES ('After', 'cash')`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if err := Restore(ctx, path, dbPath); err != nil {
		t.Fatal(err)
	}
	d, err = db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	d.QueryRow(`SELECT count(*) FROM accounts`).Scan(&n)
	if n != 1 {
		t.Errorf("after restore: %d accounts, want 1", n)
	}

	// A file that isn't a database is refused.
	junk := filepath.Join(dir, "junk.db")
	os.WriteFile(junk, []byte("not a database"), 0o600)
	if err := Restore(ctx, junk, dbPath); err == nil {
		t.Error("restored a non-database")
	}
}

func TestPrune(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 5, 31, 0, 0, 0, 0, time.UTC)
	for days := 0; days < 40; days += 5 {
		name := "keepledger-" + now.AddDate(0, 0, -days).Format(stampFormat) + ".db"
		os.WriteFile(filepath.Join(dir, name), nil, 0o600)
	}
	os.WriteFile(filepath.Join(dir, "unrelated.txt"), nil, 0o600)

	deleted, err := Prune(dir, 30*24*time.Hour, 3, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 { // only the 35-day-old one
		t.Errorf("deleted %v", deleted)
	}
	left, _ := List(dir)
	if len(left) != 7 {
		t.Errorf("%d backups left", len(left))
	}
	if _, err := os.Stat(filepath.Join(dir, "unrelated.txt")); err != nil {
		t.Error("prune touched an unrelated file")
	}

	// minKeep wins over age.
	deleted, _ = Prune(dir, time.Hour, 3, now.AddDate(1, 0, 0))
	if left, _ := List(dir); len(left) != 3 || len(deleted) != 4 {
		t.Errorf("kept %d, deleted %d", len(left), len(deleted))
	}
}
