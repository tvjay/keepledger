// SPDX-License-Identifier: AGPL-3.0-or-later

// Closing the books: a date up to which transactions can no longer be added,
// changed or deleted, so a year that has been filed stays as it was. Marking
// lines cleared or reconciling an account is still allowed.

package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/tvjay/keepledger/internal/audit"
)

const lockKey = "books_closed_through"

// lockedThrough is the last closed date, or "" when nothing is closed.
func lockedThrough(ctx context.Context, q queryer) (string, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, lockKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var d string
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return "", err
	}
	return d, nil
}

// checkOpen fails if date is in a closed period.
func checkOpen(ctx context.Context, q queryer, date string) error {
	lock, err := lockedThrough(ctx, q)
	if err != nil {
		return err
	}
	return openAfter(lock, date)
}

func openAfter(lock, date string) error {
	if lock != "" && date <= lock {
		return inputErr("the books are closed through %s, so a transaction dated %s can't be added, changed or deleted; "+
			"reopen the books under Settings → Close books first", lock, date)
	}
	return nil
}

// BooksClosedThrough returns the last closed date, "" if none.
func (s *Store) BooksClosedThrough(ctx context.Context) (string, error) {
	return lockedThrough(ctx, s.db)
}

// CloseBooks closes the books through date (inclusive), or reopens them all
// with "". Closing through an earlier date than now reopens the days between.
func (s *Store) CloseBooks(ctx context.Context, actor audit.Actor, through string) error {
	if through != "" {
		if !ValidDate(through) {
			return inputErr("the date must be YYYY-MM-DD")
		}
		if through > s.today() {
			return inputErr("the books can only be closed through a day that has passed")
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := lockedThrough(ctx, tx)
	if err != nil {
		return err
	}
	if before == through {
		return nil
	}
	if through == "" {
		_, err = tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, lockKey)
	} else {
		raw, _ := json.Marshal(through)
		_, err = tx.ExecContext(ctx, `
			INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')`,
			lockKey, string(raw))
	}
	if err != nil {
		return err
	}
	type state struct {
		ClosedThrough string `json:"closed_through"`
	}
	if err := audit.Record(ctx, tx, actor, "update", "books_lock", 0, state{before}, state{through}); err != nil {
		return err
	}
	return tx.Commit()
}

// YearCheck is what to look at before closing a year.
type YearCheck struct {
	Year     int   `json:"year"`
	Income   int64 `json:"income"`
	Expenses int64 `json:"expenses"`
	// Uncategorized counts transactions with a line that has no category and
	// is not a transfer.
	Uncategorized int `json:"uncategorized"`
	// Uncleared counts account lines not yet cleared by the bank.
	Uncleared int `json:"uncleared"`
	// Waiting counts bank downloads dated in the year not yet reviewed.
	Waiting int `json:"waiting"`
	// Transactions is how many this year has.
	Transactions int `json:"transactions"`
	// Unreconciled counts accounts that have lines this year but ones not
	// yet reconciled.
	Unreconciled []string `json:"unreconciled"`
}

// YearCheck summarizes year for closing it.
func (s *Store) YearCheck(ctx context.Context, year int) (YearCheck, error) {
	c := YearCheck{Year: year, Unreconciled: []string{}}
	if year < 1900 || year > 2200 {
		return c, inputErr("that year isn't valid")
	}
	from, to := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).Format(dateFormat), time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC).Format(dateFormat)
	totals, err := s.CategoryTotals(ctx, from, to)
	if err != nil {
		return c, err
	}
	for _, t := range totals {
		if t.Kind == KindIncome {
			c.Income += t.Amount
		} else {
			c.Expenses += t.Amount
		}
	}
	one := func(dst any, query string, args ...any) error {
		return s.db.QueryRowContext(ctx, query, args...).Scan(dst)
	}
	if err := one(&c.Transactions, `SELECT count(*) FROM transactions WHERE date BETWEEN ? AND ?`, from, to); err != nil {
		return c, err
	}
	if err := one(&c.Uncategorized, `
		SELECT count(DISTINCT t.id) FROM transactions t JOIN postings p ON p.transaction_id = t.id
		WHERE t.date BETWEEN ? AND ? AND t.kind = 'normal' AND p.account_id IS NULL AND p.category_id IS NULL`, from, to); err != nil {
		return c, err
	}
	if err := one(&c.Uncleared, `
		SELECT count(*) FROM postings p JOIN transactions t ON t.id = p.transaction_id
		WHERE t.date BETWEEN ? AND ? AND p.account_id IS NOT NULL AND p.status = 'uncleared'`, from, to); err != nil {
		return c, err
	}
	if err := one(&c.Waiting, `
		SELECT count(*) FROM bank_transactions b JOIN bank_accounts a ON a.id = b.bank_account_id
		WHERE b.date BETWEEN ? AND ? AND `+reviewable, from, to); err != nil {
		return c, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.name FROM accounts a
		WHERE EXISTS (SELECT 1 FROM postings p JOIN transactions t ON t.id = p.transaction_id
		              WHERE p.account_id = a.id AND t.date BETWEEN ?1 AND ?2 AND p.status <> 'reconciled' AND t.kind = 'normal')
		ORDER BY a.name COLLATE NOCASE`, from, to)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return c, err
		}
		c.Unreconciled = append(c.Unreconciled, name)
	}
	return c, rows.Err()
}
