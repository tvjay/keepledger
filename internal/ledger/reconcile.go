// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/tvjay/keepledger/internal/audit"
)

// Reconciliation is one statement reconciliation of an account.
//
// While it is in progress the user marks the account's lines cleared until
// the cleared balance (reconciled + cleared lines) equals the statement's
// ending balance. Finishing turns every cleared line in the account into a
// reconciled one; those are then locked (see keepReconciled).
type Reconciliation struct {
	ID                      int64   `json:"id"`
	AccountID               int64   `json:"account_id"`
	StatementDate           string  `json:"statement_date"`
	StatementBalance        int64   `json:"statement_balance"`
	Status                  string  `json:"status"` // in_progress or finished
	AdjustmentTransactionID *int64  `json:"adjustment_transaction_id"`
	Username                string  `json:"username"`
	StartedAt               string  `json:"started_at"`
	FinishedAt              *string `json:"finished_at"`
	Lines                   int     `json:"lines"` // postings reconciled by it
}

// Reconciliation statuses.
const (
	ReconcileInProgress = "in_progress"
	ReconcileFinished   = "finished"
)

// ReconcileView is everything the reconcile screen needs.
type ReconcileView struct {
	Account Account         `json:"account"`
	Current *Reconciliation `json:"current"` // in progress, if any
	Last    *Reconciliation `json:"last"`    // most recent finished
	// ReconciledBalance is the sum of reconciled lines: where the next
	// statement starts. ClearedBalance adds the cleared lines.
	ReconciledBalance int64 `json:"reconciled_balance"`
	ClearedBalance    int64 `json:"cleared_balance"`
	// Lines are the account's lines not yet reconciled, oldest first.
	Lines []RegisterRow `json:"lines"`
}

const reconciliationSelect = `
	SELECT r.id, r.account_id, r.statement_date, r.statement_balance, r.status, r.adjustment_transaction_id,
	       r.username, r.started_at, r.finished_at,
	       (SELECT count(*) FROM postings p WHERE p.reconciliation_id = r.id)
	FROM reconciliations r`

func scanReconciliations(rows *sql.Rows) ([]Reconciliation, error) {
	defer rows.Close()
	out := []Reconciliation{}
	for rows.Next() {
		var r Reconciliation
		var adj sql.NullInt64
		var finished sql.NullString
		if err := rows.Scan(&r.ID, &r.AccountID, &r.StatementDate, &r.StatementBalance, &r.Status, &adj,
			&r.Username, &r.StartedAt, &finished, &r.Lines); err != nil {
			return nil, err
		}
		r.AdjustmentTransactionID = ptrID(adj)
		if finished.Valid {
			r.FinishedAt = &finished.String
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func oneReconciliation(ctx context.Context, q queryer, where string, args ...any) (*Reconciliation, error) {
	rows, err := q.QueryContext(ctx, reconciliationSelect+" WHERE "+where+" LIMIT 1", args...)
	if err != nil {
		return nil, err
	}
	list, err := scanReconciliations(rows)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// Reconciliations returns an account's finished reconciliations, newest
// first.
func (s *Store) Reconciliations(ctx context.Context, accountID int64) ([]Reconciliation, error) {
	rows, err := s.db.QueryContext(ctx, reconciliationSelect+
		` WHERE r.account_id = ? AND r.status = 'finished' ORDER BY r.statement_date DESC, r.id DESC`, accountID)
	if err != nil {
		return nil, err
	}
	return scanReconciliations(rows)
}

func balances(ctx context.Context, q queryer, accountID int64) (reconciled, cleared int64, err error) {
	err = q.QueryRowContext(ctx, `
		SELECT coalesce(sum(CASE WHEN status = 'reconciled' THEN amount END), 0),
		       coalesce(sum(CASE WHEN status <> 'uncleared' THEN amount END), 0)
		FROM postings WHERE account_id = ?`, accountID).Scan(&reconciled, &cleared)
	return
}

// Reconcile returns the reconcile screen for an account.
func (s *Store) Reconcile(ctx context.Context, accountID int64) (ReconcileView, error) {
	reg, err := s.Register(ctx, accountID)
	if err != nil {
		return ReconcileView{}, err
	}
	v := ReconcileView{Account: reg.Account, Lines: []RegisterRow{}}
	if v.Current, err = oneReconciliation(ctx, s.db, `r.account_id = ? AND r.status = 'in_progress'`, accountID); err != nil {
		return ReconcileView{}, err
	}
	if v.Last, err = oneReconciliation(ctx, s.db,
		`r.account_id = ? AND r.status = 'finished' ORDER BY r.statement_date DESC, r.id DESC`, accountID); err != nil {
		return ReconcileView{}, err
	}
	if v.ReconciledBalance, v.ClearedBalance, err = balances(ctx, s.db, accountID); err != nil {
		return ReconcileView{}, err
	}
	for _, r := range reg.Rows {
		if r.Status != StatusReconciled {
			v.Lines = append(v.Lines, r)
		}
	}
	return v, nil
}

// StartReconciliation begins reconciling an account against a statement,
// or updates the statement date and balance of the one in progress.
func (s *Store) StartReconciliation(ctx context.Context, actor audit.Actor, accountID int64, date string, balance int64) (*Reconciliation, error) {
	if !ValidDate(date) {
		return nil, inputErr("statement date must be YYYY-MM-DD")
	}
	if balance > maxAmount || balance < -maxAmount {
		return nil, inputErr("statement balance is too large")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := getAccount(ctx, tx, accountID); err != nil {
		return nil, err
	}
	last, err := oneReconciliation(ctx, tx,
		`r.account_id = ? AND r.status = 'finished' ORDER BY r.statement_date DESC, r.id DESC`, accountID)
	if err != nil {
		return nil, err
	}
	if last != nil && date < last.StatementDate {
		return nil, inputErr("the last reconciled statement was dated %s; this one must not be earlier", last.StatementDate)
	}
	cur, err := oneReconciliation(ctx, tx, `r.account_id = ? AND r.status = 'in_progress'`, accountID)
	if err != nil {
		return nil, err
	}
	var id int64
	action := "start"
	if cur != nil {
		id, action = cur.ID, "update"
		if _, err := tx.ExecContext(ctx,
			`UPDATE reconciliations SET statement_date = ?, statement_balance = ? WHERE id = ?`, date, balance, id); err != nil {
			return nil, err
		}
	} else {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO reconciliations (account_id, statement_date, statement_balance, status, username) VALUES (?, ?, ?, 'in_progress', ?)`,
			accountID, date, balance, actor.Username)
		if err != nil {
			return nil, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return nil, err
		}
	}
	after, err := oneReconciliation(ctx, tx, `r.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, tx, actor, action, "reconciliation", id, cur, after); err != nil {
		return nil, err
	}
	return after, tx.Commit()
}

// SetLinesCleared marks several of an account's lines cleared or uncleared
// at once ("mark all"). Reconciled lines are left alone.
func (s *Store) SetLinesCleared(ctx context.Context, actor audit.Actor, accountID int64, postingIDs []int64, cleared bool) (int, error) {
	status := StatusUncleared
	if cleared {
		status = StatusCleared
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	changed := 0
	for _, id := range postingIDs {
		res, err := tx.ExecContext(ctx,
			`UPDATE postings SET status = ? WHERE id = ? AND account_id = ? AND status <> 'reconciled' AND status <> ?`,
			status, id, accountID, status)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		changed += int(n)
	}
	if changed > 0 {
		if err := audit.Record(ctx, tx, actor, "set_status", "account", accountID, nil,
			map[string]any{"status": status, "lines": changed}); err != nil {
			return 0, err
		}
	}
	return changed, tx.Commit()
}

// FinishReconciliation reconciles every cleared line in the account. The
// cleared balance must equal the statement balance, unless adjust is set:
// then a "Reconciliation adjustment" transaction makes up the difference.
func (s *Store) FinishReconciliation(ctx context.Context, actor audit.Actor, id int64, adjust bool) (*Reconciliation, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	cur, err := oneReconciliation(ctx, tx, `r.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if cur == nil {
		return nil, ErrNotFound
	}
	if cur.Status != ReconcileInProgress {
		return nil, inputErr("this reconciliation is already finished")
	}
	_, cleared, err := balances(ctx, tx, cur.AccountID)
	if err != nil {
		return nil, err
	}
	diff := cur.StatementBalance - cleared
	var adjustment any
	if diff != 0 {
		if !adjust {
			return nil, inputErr("the cleared balance is %s away from the statement balance", centsText(diff))
		}
		acct := cur.AccountID
		adj, err := s.insertTransaction(ctx, tx, actor, Transaction{
			Date:  cur.StatementDate,
			Payee: "Reconciliation adjustment",
			Memo:  "Statement of " + cur.StatementDate,
			Kind:  KindNormal,
			Postings: []Posting{
				{AccountID: &acct, Amount: diff, Status: StatusCleared},
				{Amount: -diff},
			},
		})
		if err != nil {
			return nil, err
		}
		adjustment = adj.ID
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE postings SET status = 'reconciled', reconciliation_id = ? WHERE account_id = ? AND status = 'cleared'`,
		id, cur.AccountID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE reconciliations SET status = 'finished', adjustment_transaction_id = ?,
		       finished_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ?`, adjustment, id); err != nil {
		return nil, err
	}
	after, err := oneReconciliation(ctx, tx, `r.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, tx, actor, "finish", "reconciliation", id, cur, after); err != nil {
		return nil, err
	}
	return after, tx.Commit()
}

// CancelReconciliation stops an in-progress reconciliation. Lines marked
// cleared stay cleared.
func (s *Store) CancelReconciliation(ctx context.Context, actor audit.Actor, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cur, err := oneReconciliation(ctx, tx, `r.id = ?`, id)
	if err != nil {
		return err
	}
	if cur == nil {
		return ErrNotFound
	}
	if cur.Status != ReconcileInProgress {
		return inputErr("only a reconciliation in progress can be cancelled; use undo for a finished one")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM reconciliations WHERE id = ?`, id); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, actor, "cancel", "reconciliation", id, cur, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// UndoReconciliation reverses the account's most recent finished
// reconciliation: its lines go back to cleared (and are unlocked) and any
// adjustment transaction is deleted.
func (s *Store) UndoReconciliation(ctx context.Context, actor audit.Actor, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cur, err := oneReconciliation(ctx, tx, `r.id = ?`, id)
	if err != nil {
		return err
	}
	if cur == nil {
		return ErrNotFound
	}
	if cur.Status != ReconcileFinished {
		return inputErr("this reconciliation isn't finished; cancel it instead")
	}
	last, err := oneReconciliation(ctx, tx,
		`r.account_id = ? AND r.status = 'finished' ORDER BY r.statement_date DESC, r.id DESC`, cur.AccountID)
	if err != nil {
		return err
	}
	if last == nil || last.ID != id {
		return inputErr("only the most recent reconciliation can be undone")
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE postings SET status = 'cleared', reconciliation_id = NULL WHERE reconciliation_id = ?`, id); err != nil {
		return err
	}
	if cur.AdjustmentTransactionID != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM transactions WHERE id = ?`, *cur.AdjustmentTransactionID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM reconciliations WHERE id = ?`, id); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, actor, "undo", "reconciliation", id, cur, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// ReconciliationAccount returns the account a reconciliation belongs to.
func (s *Store) ReconciliationAccount(ctx context.Context, id int64) (int64, error) {
	var acct int64
	err := s.db.QueryRowContext(ctx, `SELECT account_id FROM reconciliations WHERE id = ?`, id).Scan(&acct)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return acct, err
}

// centsText formats cents for messages: -123456 -> "-$1,234.56".
func centsText(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	whole := strconv.FormatInt(c/100, 10)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	return fmt.Sprintf("%s$%s.%02d", sign, whole, c%100)
}
