// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"

	"github.com/tvjay/keepledger/internal/audit"
)

// SetCategory puts several transactions in one category, all or none. Each
// must be one account line and one other line that isn't an account: splits,
// transfers and opening balances are changed one at a time. Amounts, dates
// and cleared status stay, so reconciled transactions are allowed. As when
// editing one, a tax deductible category marks the transaction deductible.
func (s *Store) SetCategory(ctx context.Context, actor audit.Actor, ids []int64, categoryID int64) error {
	if len(ids) == 0 {
		return inputErr("choose at least one transaction")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := categoryExists(ctx, tx, categoryID); err != nil {
		return err
	}
	var deductible bool
	if err := tx.QueryRowContext(ctx, `SELECT tax_deductible FROM categories WHERE id = ?`, categoryID).Scan(&deductible); err != nil {
		return err
	}
	for _, id := range ids {
		before, err := getTransaction(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := checkOpen(ctx, tx, before.Date); err != nil {
			return err
		}
		var other *Posting
		accounts := 0
		for i := range before.Postings {
			if before.Postings[i].AccountID != nil {
				accounts++
			} else {
				other = &before.Postings[i]
			}
		}
		if before.Kind != KindNormal || len(before.Postings) != 2 || accounts != 1 {
			return inputErr("the %s transaction %q is a split, transfer or opening balance; change it on its own", before.Date, before.Payee)
		}
		if other.CategoryID != nil && *other.CategoryID == categoryID {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE postings SET category_id = ? WHERE id = ?`, categoryID, other.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE transactions SET tax_deductible = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ?`,
			before.TaxDeductible || deductible, id); err != nil {
			return err
		}
		after, err := getTransaction(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, actor, "update", "transaction", id, before, after); err != nil {
			return err
		}
	}
	return tx.Commit()
}
