// SPDX-License-Identifier: AGPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOpenMigratesOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	ctx := context.Background()

	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := SchemaVersion(ctx, d)
	if err != nil || v < 1 {
		t.Fatalf("schema version %d, err %v", v, err)
	}
	d.Close()

	// Reopening must not re-run migrations.
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if v2, _ := SchemaVersion(ctx, d); v2 != v {
		t.Fatalf("schema version changed on reopen: %d -> %d", v, v2)
	}

	var fk int
	if err := d.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, err %v", fk, err)
	}
}

func TestAuditLogIsAppendOnly(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`INSERT INTO audit_log (username, action, entity) VALUES ('x', 'create', 'thing')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE audit_log SET action = 'edited'`); err == nil {
		t.Error("UPDATE on audit_log succeeded")
	}
	if _, err := d.Exec(`DELETE FROM audit_log`); err == nil {
		t.Error("DELETE on audit_log succeeded")
	}
}

func TestPostingCannotHaveAccountAndCategory(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	mustExec := func(q string) {
		t.Helper()
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`INSERT INTO accounts (id, name, type) VALUES (1, 'Checking', 'checking')`)
	mustExec(`INSERT INTO categories (id, name, kind) VALUES (1, 'Food', 'expense')`)
	mustExec(`INSERT INTO transactions (id, date) VALUES (1, '2026-01-02')`)
	if _, err := d.Exec(`INSERT INTO postings (transaction_id, account_id, category_id, amount) VALUES (1, 1, 1, 5)`); err == nil {
		t.Error("posting with both account and category was accepted")
	}
	if _, err := d.Exec(`INSERT INTO transactions (date) VALUES ('11/01/2026')`); err == nil {
		t.Error("non-ISO date was accepted")
	}
}

func TestOpenBackingUpOnlyWhenMigrating(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	calls := 0
	backup := func(*sql.DB) error { calls++; return nil }
	// A new database: nothing to protect.
	d, err := OpenBackingUp(path, backup)
	if err != nil {
		t.Fatal(err)
	}
	// Pretend it is one migration behind.
	latest, _ := LatestVersion()
	if _, err := d.Exec(`DELETE FROM schema_migrations WHERE version = ?`, latest); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if calls != 0 {
		t.Fatalf("backed up a new database")
	}
	// Re-running the last migration may fail on an existing table; the
	// backup must have happened before that either way.
	d, _ = OpenBackingUp(path, backup)
	if d != nil {
		d.Close()
	}
	if calls != 1 {
		t.Errorf("backups before migrating: %d, want 1", calls)
	}
}
