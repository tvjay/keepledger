// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"

	"github.com/tvjay/keepledger/internal/audit"
)

// Posting is one line of a transaction. At most one of AccountID and
// CategoryID is set; with neither, the line is uncategorized.
type Posting struct {
	ID         int64  `json:"id"`
	AccountID  *int64 `json:"account_id"`
	CategoryID *int64 `json:"category_id"`
	Amount     int64  `json:"amount"`
	Memo       string `json:"memo"`
	Status     string `json:"status"`
	// ReconciliationID is set on reconciled account lines finished by a
	// statement reconciliation (not on ones imported as reconciled).
	ReconciliationID *int64 `json:"reconciliation_id"`
}

// Transaction is a dated set of postings that sum to zero.
type Transaction struct {
	ID          int64  `json:"id"`
	Date        string `json:"date"`
	Payee       string `json:"payee"`
	Memo        string `json:"memo"`
	CheckNumber string `json:"check_number"`
	Kind        string `json:"kind"`
	// HiddenFromReports leaves the transaction out of income and expense
	// reports (e.g. a reimbursed purchase). It still counts in balances.
	HiddenFromReports bool `json:"hidden_from_reports"`
	// TaxDeductible marks the transaction for the tax deduction report.
	TaxDeductible bool      `json:"tax_deductible"`
	Postings      []Posting `json:"postings"`
	Tags          []string  `json:"tags"`
}

// Transaction returns one transaction with its postings and tags.
func (s *Store) Transaction(ctx context.Context, id int64) (Transaction, error) {
	return getTransaction(ctx, s.db, id)
}

func getTransaction(ctx context.Context, q queryer, id int64) (Transaction, error) {
	var t Transaction
	err := q.QueryRowContext(ctx,
		`SELECT id, date, payee, memo, check_number, kind, hidden_from_reports, tax_deductible FROM transactions WHERE id = ?`, id).
		Scan(&t.ID, &t.Date, &t.Payee, &t.Memo, &t.CheckNumber, &t.Kind, &t.HiddenFromReports, &t.TaxDeductible)
	if errors.Is(err, sql.ErrNoRows) {
		return Transaction{}, ErrNotFound
	}
	if err != nil {
		return Transaction{}, err
	}

	rows, err := q.QueryContext(ctx,
		`SELECT id, account_id, category_id, amount, memo, status, reconciliation_id FROM postings WHERE transaction_id = ? ORDER BY id`, id)
	if err != nil {
		return Transaction{}, err
	}
	defer rows.Close()
	t.Postings = []Posting{}
	for rows.Next() {
		var p Posting
		var acct, cat sql.NullInt64
		var rec sql.NullInt64
		if err := rows.Scan(&p.ID, &acct, &cat, &p.Amount, &p.Memo, &p.Status, &rec); err != nil {
			return Transaction{}, err
		}
		p.AccountID, p.CategoryID, p.ReconciliationID = ptrID(acct), ptrID(cat), ptrID(rec)
		t.Postings = append(t.Postings, p)
	}
	if err := rows.Err(); err != nil {
		return Transaction{}, err
	}

	t.Tags, err = transactionTags(ctx, q, id)
	return t, err
}

func transactionTags(ctx context.Context, q queryer, id int64) ([]string, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT g.name FROM transaction_tags tt JOIN tags g ON g.id = tt.tag_id
		 WHERE tt.transaction_id = ? ORDER BY g.name COLLATE NOCASE`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tags = append(tags, name)
	}
	return tags, rows.Err()
}

// normalizeTransaction validates t and tidies its text fields.
func normalizeTransaction(ctx context.Context, q queryer, t *Transaction) error {
	if !ValidDate(t.Date) {
		return inputErr("date must be YYYY-MM-DD")
	}
	var err error
	if t.Payee, err = cleanText("payee", t.Payee, 200); err != nil {
		return err
	}
	if t.Memo, err = cleanText("memo", t.Memo, 1000); err != nil {
		return err
	}
	if t.CheckNumber, err = cleanText("check number", t.CheckNumber, 20); err != nil {
		return err
	}

	if len(t.Postings) < 2 {
		return inputErr("a transaction needs at least two lines")
	}
	if len(t.Postings) > maxPostings {
		return inputErr("a transaction can have at most %d lines", maxPostings)
	}
	var sum int64
	hasAccount := false
	for i := range t.Postings {
		p := &t.Postings[i]
		if p.AccountID != nil && p.CategoryID != nil {
			return inputErr("line %d has both an account and a category", i+1)
		}
		if p.Amount > maxAmount || p.Amount < -maxAmount {
			return inputErr("line %d: amount is too large", i+1)
		}
		sum += p.Amount
		if p.Memo, err = cleanText("line memo", p.Memo, 1000); err != nil {
			return err
		}
		switch {
		case p.AccountID != nil:
			hasAccount = true
			if err := accountExists(ctx, q, *p.AccountID); err != nil {
				return err
			}
			if p.Status == "" {
				p.Status = StatusUncleared
			}
			if p.Status != StatusUncleared && p.Status != StatusCleared && p.Status != StatusReconciled {
				return inputErr("line %d: unknown status %q", i+1, p.Status)
			}
		case p.CategoryID != nil:
			if err := categoryExists(ctx, q, *p.CategoryID); err != nil {
				return err
			}
			p.Status = StatusUncleared
		default:
			p.Status = StatusUncleared
		}
	}
	if sum != 0 {
		return inputErr("transaction doesn't balance: lines sum to %d cents, not 0", sum)
	}
	if !hasAccount {
		return inputErr("a transaction must involve at least one account")
	}

	tags := []string{}
	seen := map[string]bool{}
	for _, tag := range t.Tags {
		tag, err := cleanText("tag", tag, 50)
		if err != nil {
			return err
		}
		if tag == "" || seen[strings.ToLower(tag)] {
			continue
		}
		seen[strings.ToLower(tag)] = true
		tags = append(tags, tag)
	}
	if len(tags) > 20 {
		return inputErr("a transaction can have at most 20 tags")
	}
	sort.Slice(tags, func(i, j int) bool { return strings.ToLower(tags[i]) < strings.ToLower(tags[j]) })
	t.Tags = tags
	return nil
}

// writeLines inserts t's postings and tags (the transaction row must exist).
func writeLines(ctx context.Context, q queryer, t Transaction) error {
	for _, p := range t.Postings {
		if _, err := q.ExecContext(ctx,
			`INSERT INTO postings (transaction_id, account_id, category_id, amount, memo, status, reconciliation_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			t.ID, nullableID(p.AccountID), nullableID(p.CategoryID), p.Amount, p.Memo, p.Status, nullableID(p.ReconciliationID)); err != nil {
			return err
		}
	}
	for _, tag := range t.Tags {
		if _, err := q.ExecContext(ctx, `INSERT INTO tags (name) VALUES (?) ON CONFLICT (name) DO NOTHING`, tag); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx,
			`INSERT INTO transaction_tags (transaction_id, tag_id) SELECT ?, id FROM tags WHERE name = ?`, t.ID, tag); err != nil {
			return err
		}
	}
	return nil
}

// insertTransaction validates and stores t inside tx, recording it in the
// audit log.
func (s *Store) insertTransaction(ctx context.Context, tx *sql.Tx, actor audit.Actor, t Transaction) (Transaction, error) {
	if t.Kind == "" {
		t.Kind = KindNormal
	}
	if err := normalizeTransaction(ctx, tx, &t); err != nil {
		return Transaction{}, err
	}
	if err := checkOpen(ctx, tx, t.Date); err != nil {
		return Transaction{}, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO transactions (date, payee, memo, check_number, kind, hidden_from_reports, tax_deductible)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.Date, t.Payee, t.Memo, t.CheckNumber, t.Kind, t.HiddenFromReports, t.TaxDeductible)
	if err != nil {
		return Transaction{}, err
	}
	if t.ID, err = res.LastInsertId(); err != nil {
		return Transaction{}, err
	}
	if err := writeLines(ctx, tx, t); err != nil {
		return Transaction{}, err
	}
	created, err := getTransaction(ctx, tx, t.ID)
	if err != nil {
		return Transaction{}, err
	}
	if err := audit.Record(ctx, tx, actor, "create", "transaction", t.ID, nil, created); err != nil {
		return Transaction{}, err
	}
	return created, nil
}

// CreateTransaction adds a transaction.
func (s *Store) CreateTransaction(ctx context.Context, actor audit.Actor, t Transaction) (Transaction, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Transaction{}, err
	}
	defer tx.Rollback()
	t.Kind = KindNormal // opening balances are only made with their account
	for i := range t.Postings {
		if t.Postings[i].Status == StatusReconciled {
			return Transaction{}, inputErr("transactions become reconciled by reconciling the account, not directly")
		}
		t.Postings[i].ReconciliationID = nil
	}
	created, err := s.insertTransaction(ctx, tx, actor, t)
	if err != nil {
		return Transaction{}, err
	}
	return created, tx.Commit()
}

// UpdateTransaction replaces a transaction's details, lines and tags.
func (s *Store) UpdateTransaction(ctx context.Context, actor audit.Actor, t Transaction) (Transaction, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Transaction{}, err
	}
	defer tx.Rollback()
	before, err := getTransaction(ctx, tx, t.ID)
	if err != nil {
		return Transaction{}, err
	}
	t.Kind = before.Kind
	if err := normalizeTransaction(ctx, tx, &t); err != nil {
		return Transaction{}, err
	}
	if err := checkOpen(ctx, tx, before.Date); err != nil {
		return Transaction{}, err
	}
	if err := checkOpen(ctx, tx, t.Date); err != nil {
		return Transaction{}, err
	}
	if err := keepReconciled(before, &t); err != nil {
		return Transaction{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE transactions SET date = ?, payee = ?, memo = ?, check_number = ?, hidden_from_reports = ?, tax_deductible = ?,
		        updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		 WHERE id = ?`,
		t.Date, t.Payee, t.Memo, t.CheckNumber, t.HiddenFromReports, t.TaxDeductible, t.ID); err != nil {
		return Transaction{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM postings WHERE transaction_id = ?`, t.ID); err != nil {
		return Transaction{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM transaction_tags WHERE transaction_id = ?`, t.ID); err != nil {
		return Transaction{}, err
	}
	if err := writeLines(ctx, tx, t); err != nil {
		return Transaction{}, err
	}
	if err := absorbTransferSide(ctx, tx, actor, t.ID, accountsOf(before)); err != nil {
		return Transaction{}, err
	}
	after, err := getTransaction(ctx, tx, t.ID)
	if err != nil {
		return Transaction{}, err
	}
	if err := audit.Record(ctx, tx, actor, "update", "transaction", t.ID, before, after); err != nil {
		return Transaction{}, err
	}
	return after, tx.Commit()
}

// DeleteTransaction removes a transaction, including an opening balance.
func (s *Store) DeleteTransaction(ctx context.Context, actor audit.Actor, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := deleteTransaction(ctx, tx, actor, id); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteTransaction removes a transaction inside tx, recording it in the
// audit log.
func deleteTransaction(ctx context.Context, tx *sql.Tx, actor audit.Actor, id int64) error {
	before, err := getTransaction(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := checkOpen(ctx, tx, before.Date); err != nil {
		return err
	}
	for _, p := range before.Postings {
		if p.Status == StatusReconciled {
			return errReconciledLocked
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM transactions WHERE id = ?`, id); err != nil {
		return err
	}
	return audit.Record(ctx, tx, actor, "delete", "transaction", id, before, nil)
}

var errReconciledLocked = &InputError{Msg: "this transaction is reconciled, so it can't be deleted and its amount, " +
	"date and accounts can't change; undo the account's last reconciliation first if you need to"}

// keepReconciled enforces the reconciliation lock on an update: the date
// can't change, and every reconciled line must still be there with the
// same account and amount (payee, memo, categories and tags may change).
// Matching lines keep their reconciled status; no other line can become
// reconciled this way.
func keepReconciled(before Transaction, t *Transaction) error {
	used := make([]bool, len(t.Postings))
	locked := false
	for _, old := range before.Postings {
		if old.Status != StatusReconciled {
			continue
		}
		locked = true
		found := false
		for i := range t.Postings {
			p := &t.Postings[i]
			if used[i] || p.AccountID == nil || *p.AccountID != *old.AccountID || p.Amount != old.Amount {
				continue
			}
			used[i], found = true, true
			p.Status = StatusReconciled
			p.ReconciliationID = old.ReconciliationID
			break
		}
		if !found {
			return errReconciledLocked
		}
	}
	if locked && t.Date != before.Date {
		return errReconciledLocked
	}
	for i := range t.Postings {
		if used[i] {
			continue
		}
		if t.Postings[i].Status == StatusReconciled {
			return inputErr("transactions become reconciled by reconciling the account, not directly")
		}
		t.Postings[i].ReconciliationID = nil
	}
	return nil
}

// SetPostingStatus marks an account posting uncleared or cleared.
// Reconciled lines are set by reconciling the account, and stay reconciled
// until that reconciliation is undone.
func (s *Store) SetPostingStatus(ctx context.Context, actor audit.Actor, postingID int64, status string) error {
	if status == StatusReconciled {
		return inputErr("transactions become reconciled by reconciling the account, not directly")
	}
	if status != StatusUncleared && status != StatusCleared {
		return inputErr("unknown status %q", status)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var acct sql.NullInt64
	var old string
	var txnID int64
	err = tx.QueryRowContext(ctx, `SELECT account_id, status, transaction_id FROM postings WHERE id = ?`, postingID).
		Scan(&acct, &old, &txnID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !acct.Valid {
		return inputErr("only account lines have a cleared status")
	}
	if old == status {
		return nil
	}
	if old == StatusReconciled {
		return errReconciledLocked
	}
	if _, err := tx.ExecContext(ctx, `UPDATE postings SET status = ? WHERE id = ?`, status, postingID); err != nil {
		return err
	}
	type change struct {
		TransactionID int64  `json:"transaction_id"`
		Status        string `json:"status"`
	}
	if err := audit.Record(ctx, tx, actor, "set_status", "posting", postingID,
		change{txnID, old}, change{txnID, status}); err != nil {
		return err
	}
	return tx.Commit()
}

// Tags returns every tag name in use.
func (s *Store) Tags(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT name FROM tags WHERE id IN (SELECT tag_id FROM transaction_tags) ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tags = append(tags, name)
	}
	return tags, rows.Err()
}

// Unbalanced returns the IDs of transactions whose postings don't sum to
// zero or that have fewer than two postings. It should always be empty;
// Settings > Backups > Check database reports it.
func (s *Store) Unbalanced(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id FROM transactions t LEFT JOIN postings p ON p.transaction_id = t.id
		GROUP BY t.id HAVING coalesce(sum(p.amount), 0) <> 0 OR count(p.id) < 2
		ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
