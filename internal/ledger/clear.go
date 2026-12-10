// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"

	"github.com/tvjay/keepledger/internal/audit"
)

// ClearAll deletes every account, category, transaction, tag, invoice,
// reconciliation, import record and bank download in one transaction (Settings >
// Preferences > Reset). Users, sessions, the bank connection and the audit
// log are kept, and the audit log records how many rows of each kind were deleted.
func (s *Store) ClearAll(ctx context.Context, actor audit.Actor) (map[string]int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	counts := map[string]int{}
	del := func(table, query string) (int, error) {
		res, err := tx.ExecContext(ctx, query)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		counts[table] += int(n)
		return int(n), nil
	}
	// Children before parents.
	for _, table := range []string{"rules", "bank_transactions", "bank_accounts", "sync_runs", "invoices", "transaction_tags", "postings", "transactions", "reconciliations", "tags", "accounts"} {
		if _, err := del(table, `DELETE FROM `+table); err != nil {
			return nil, err
		}
	}
	// A category's parent link is ON DELETE RESTRICT, checked row by row,
	// so delete leaves until none are left.
	for {
		n, err := del("categories", `DELETE FROM categories WHERE id NOT IN
			(SELECT parent_id FROM categories WHERE parent_id IS NOT NULL)`)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			break
		}
	}
	if _, err := del("settings", `DELETE FROM settings WHERE key = '`+lockKey+`'`); err != nil {
		return nil, err
	}
	if _, err := del("import_batches", `DELETE FROM import_batches`); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, tx, actor, "clear_all", "ledger", 0, counts, nil); err != nil {
		return nil, err
	}
	return counts, tx.Commit()
}
