// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"database/sql"
	"errors"

	"github.com/tvjay/keepledger/internal/audit"
)

// absorbTransferSide is for a transaction that has just become a transfer
// into or out of accounts it didn't touch before. Each of those accounts may
// already hold its own record of the money, typically downloaded from the
// bank and not categorized yet. That record is folded into the transfer, so
// the money isn't counted twice: its bank download now belongs to the
// transfer, its cleared mark and memo move to the transfer's line, and it is
// deleted. before holds the accounts the transaction already touched.
//
// Only an unmistakable duplicate is taken: the same amount in that account,
// dated within matchDays (nearest first), two lines of which the other is
// uncategorized, nothing reconciled and not an invoice's payment.
func absorbTransferSide(ctx context.Context, tx *sql.Tx, actor audit.Actor, id int64, before map[int64]bool) error {
	t, err := getTransaction(ctx, tx, id)
	if err != nil {
		return err
	}
	// A transfer has at least two account lines.
	accounts := 0
	for _, p := range t.Postings {
		if p.AccountID != nil {
			accounts++
		}
	}
	if accounts < 2 || t.Kind != KindNormal {
		return nil
	}
	lock, err := lockedThrough(ctx, tx)
	if err != nil {
		return err
	}
	for _, p := range t.Postings {
		if p.AccountID == nil || before[*p.AccountID] || p.Status == StatusReconciled {
			continue
		}
		var other int64
		var status, memo string
		err := tx.QueryRowContext(ctx, `
			SELECT o.id, p.status, o.memo
			FROM transactions o JOIN postings p ON p.transaction_id = o.id
			WHERE p.account_id = ?1 AND p.amount = ?2 AND o.id <> ?3 AND o.kind = 'normal'
			  AND o.date BETWEEN date(?4, ?5) AND date(?4, ?6)
			  AND p.status <> 'reconciled' AND o.date > ?7
			  AND (SELECT count(*) FROM postings x WHERE x.transaction_id = o.id) = 2
			  AND EXISTS (SELECT 1 FROM postings x WHERE x.transaction_id = o.id
			              AND x.account_id IS NULL AND x.category_id IS NULL)
			  AND NOT EXISTS (SELECT 1 FROM invoices i WHERE i.payment_transaction_id = o.id)
			ORDER BY abs(julianday(o.date) - julianday(?4)), o.id LIMIT 1`,
			*p.AccountID, p.Amount, id, t.Date, daysModifier(-matchDays), daysModifier(matchDays), lock).
			Scan(&other, &status, &memo)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		// 'matched' so that undoing the download only unlinks it, and
		// leaves the transfer.
		if _, err := tx.ExecContext(ctx,
			`UPDATE bank_transactions SET transaction_id = ?, state = 'matched', cleared_by_us = 0
			 WHERE transaction_id = ?`, id, other); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE postings SET status = CASE WHEN ?1 = 'cleared' THEN 'cleared' ELSE status END,
			        memo = CASE WHEN memo = '' THEN ?2 ELSE memo END
			 WHERE id = ?3`, status, memo, p.ID); err != nil {
			return err
		}
		if err := deleteTransaction(ctx, tx, actor, other); err != nil {
			return err
		}
	}
	return nil
}

// accountsOf is the set of accounts t touches.
func accountsOf(t Transaction) map[int64]bool {
	out := map[int64]bool{}
	for _, p := range t.Postings {
		if p.AccountID != nil {
			out[*p.AccountID] = true
		}
	}
	return out
}
