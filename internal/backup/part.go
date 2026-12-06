// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tvjay/keepledger/internal/db"
)

// Scope says how much of the database a backup holds. Everything but
// ScopeAll is a part: a copy of some of the tables, in the same file
// format, that can be put back without touching the rest.
type Scope string

const (
	ScopeAll          Scope = "all"
	ScopeTransactions Scope = "transactions"
	ScopeCategories   Scope = "categories"
	ScopeInvoices     Scope = "invoices"
	ScopeRules        Scope = "rules"
)

// partReason is the prefix a part's file name carries, e.g.
// keepledger-20261206T101500Z-part-invoices.db.
const partReason = "part-"

// partTables lists each part's tables, in an order that is safe to insert
// in (parents first); delete in reverse.
var partTables = map[Scope][]string{
	ScopeTransactions: {"import_batches", "tags", "transactions", "reconciliations", "postings", "transaction_tags"},
	ScopeCategories:   {"categories"},
	ScopeInvoices:     {"invoices"},
	ScopeRules:        {"rules"},
}

// ParseScope returns the scope named s; "" means everything.
func ParseScope(s string) (Scope, error) {
	switch sc := Scope(s); sc {
	case "", ScopeAll:
		return ScopeAll, nil
	case ScopeTransactions, ScopeCategories, ScopeInvoices, ScopeRules:
		return sc, nil
	}
	return "", fmt.Errorf("unknown backup scope %q", s)
}

// ScopeOfReason returns the scope of a backup with the given reason: a
// part for "part-<scope>", otherwise everything.
func ScopeOfReason(reason string) Scope {
	if sc, ok := strings.CutPrefix(reason, partReason); ok {
		if s, err := ParseScope(sc); err == nil {
			return s
		}
	}
	return ScopeAll
}

// CreatePart writes a backup of just scope's tables into dir and returns its
// path. For ScopeAll it is Create with reason "manual".
func CreatePart(ctx context.Context, d *sql.DB, dir string, scope Scope, now time.Time) (string, error) {
	if scope == ScopeAll {
		return Create(ctx, d, dir, "manual", now)
	}
	keep, ok := partTables[scope]
	if !ok {
		return "", fmt.Errorf("unknown backup scope %q", scope)
	}
	final, err := Create(ctx, d, dir, partReason+string(scope), now)
	if err != nil {
		return "", err
	}
	// Create made a full copy; empty everything outside the part so the
	// file holds no other data (no users or password hashes among it).
	if err := trim(ctx, final, keep); err != nil {
		os.Remove(final)
		return "", fmt.Errorf("backup %s: %w", scope, err)
	}
	return final, nil
}

// trim deletes every table's rows from the database file at path except
// those in keep (and the schema version).
func trim(ctx context.Context, path string, keep []string) error {
	d, err := db.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	d.SetMaxOpenConns(1)
	conn, err := d.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	// The audit log refuses deletes; this is a copy, not the log.
	for _, t := range []string{"audit_log_no_update", "audit_log_no_delete"} {
		if _, err := conn.ExecContext(ctx, `DROP TRIGGER IF EXISTS `+t); err != nil {
			return err
		}
	}
	rows, err := conn.QueryContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		tables = append(tables, n)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	keepSet := map[string]bool{"schema_migrations": true}
	for _, t := range keep {
		keepSet[t] = true
	}
	for _, t := range tables {
		if keepSet[t] {
			continue
		}
		if _, err := conn.ExecContext(ctx, `DELETE FROM "`+t+`"`); err != nil {
			return err
		}
	}
	// Leave a single self-contained file, with the deleted data's space
	// reclaimed.
	if _, err := conn.ExecContext(ctx, `PRAGMA journal_mode = DELETE`); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, `VACUUM`)
	return err
}

// CheckPartRestorable confirms the part at path can be put back by
// RestorePart: it is intact and made by this version's schema.
func CheckPartRestorable(ctx context.Context, path string) error {
	if err := Verify(ctx, path); err != nil {
		return err
	}
	d, err := db.OpenReadOnly(path)
	if err != nil {
		return err
	}
	defer d.Close()
	v, err := db.SchemaVersion(ctx, d)
	if err != nil {
		return err
	}
	latest, err := db.LatestVersion()
	if err != nil {
		return err
	}
	if v != latest {
		return fmt.Errorf("it was made by an older version of keepledger (schema %d, now %d); only whole backups can be restored across versions", v, latest)
	}
	return nil
}

// RestorePart replaces scope's tables in the live database d with those in
// the backup at src, leaving everything else as it is. It runs in one
// transaction and changes nothing if the result would leave a record
// pointing at one that no longer exists. The server must be stopped.
func RestorePart(ctx context.Context, d *sql.DB, src string, scope Scope) error {
	tables, ok := partTables[scope]
	if !ok {
		return fmt.Errorf("unknown backup scope %q", scope)
	}
	if err := CheckPartRestorable(ctx, src); err != nil {
		return err
	}
	conn, err := d.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// Foreign keys are off so rows can be swapped without cascades; the
	// foreign key check below replaces them.
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
	abs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS part`, "file:"+filepath.ToSlash(abs)+"?mode=ro"); err != nil {
		return fmt.Errorf("open %s: %w", src, err)
	}
	defer conn.ExecContext(context.Background(), `DETACH DATABASE part`)

	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()
	for i := len(tables) - 1; i >= 0; i-- {
		if _, err := conn.ExecContext(ctx, `DELETE FROM main."`+tables[i]+`"`); err != nil {
			return err
		}
	}
	for _, t := range tables {
		if _, err := conn.ExecContext(ctx, `INSERT INTO main."`+t+`" SELECT * FROM part."`+t+`"`); err != nil {
			return fmt.Errorf("restore %s: %w", t, err)
		}
	}
	// What a deleted row's ON DELETE SET NULL would have done.
	for _, q := range []string{
		`UPDATE main.invoices SET payment_transaction_id = NULL, payment_linked = 0
		   WHERE payment_transaction_id IS NOT NULL AND payment_transaction_id NOT IN (SELECT id FROM main.transactions)`,
		`UPDATE main.invoices SET category_id = NULL
		   WHERE category_id IS NOT NULL AND category_id NOT IN (SELECT id FROM main.categories)`,
		`UPDATE main.bank_transactions SET transaction_id = NULL
		   WHERE transaction_id IS NOT NULL AND transaction_id NOT IN (SELECT id FROM main.transactions)`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	var bad int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM pragma_foreign_key_check`).Scan(&bad); err != nil {
		return err
	}
	if bad > 0 {
		return fmt.Errorf("%d records would point at things that aren't in the %s backup (for example a transaction using an account or category added since); restore a whole backup instead", bad, scope)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return err
	}
	committed = true
	return nil
}
