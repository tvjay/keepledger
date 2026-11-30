// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"database/sql"
	"errors"

	"github.com/tvjay/keepledger/internal/audit"
)

// Invoice is money billed to a client and expected by a due date. It is
// not a transaction: balances and reports don't include it until it is
// paid, so income counts on the day the money arrives.
type Invoice struct {
	ID       int64  `json:"id"`
	Number   string `json:"number"`
	Client   string `json:"client"`
	IssuedOn string `json:"issued_on"`
	DueOn    string `json:"due_on"`
	Amount   int64  `json:"amount"`
	// CategoryID is the income category the payment will be booked to; nil
	// leaves it uncategorized.
	CategoryID *int64 `json:"category_id"`
	Memo       string `json:"memo"`

	// The payment, all nil while the invoice is open. These are read from
	// the payment transaction, and are ignored on create and update.
	PaymentTransactionID *int64  `json:"payment_transaction_id"`
	PaidOn               *string `json:"paid_on"`
	PaidAccountID        *int64  `json:"paid_account_id"`
}

const invoiceSelect = `
	SELECT i.id, i.number, i.client, i.issued_on, i.due_on, i.amount, i.category_id, i.memo,
	       i.payment_transaction_id, t.date,
	       (SELECT p.account_id FROM postings p
	        WHERE p.transaction_id = t.id AND p.account_id IS NOT NULL ORDER BY p.id LIMIT 1)
	FROM invoices i LEFT JOIN transactions t ON t.id = i.payment_transaction_id`

func scanInvoice(row interface{ Scan(...any) error }) (Invoice, error) {
	var v Invoice
	var cat, txn, acct sql.NullInt64
	var paid sql.NullString
	if err := row.Scan(&v.ID, &v.Number, &v.Client, &v.IssuedOn, &v.DueOn, &v.Amount, &cat, &v.Memo,
		&txn, &paid, &acct); err != nil {
		return Invoice{}, err
	}
	v.CategoryID, v.PaymentTransactionID, v.PaidAccountID = ptrID(cat), ptrID(txn), ptrID(acct)
	if paid.Valid {
		v.PaidOn = &paid.String
	}
	return v, nil
}

// Invoices returns every invoice, earliest due first.
func (s *Store) Invoices(ctx context.Context) ([]Invoice, error) {
	rows, err := s.db.QueryContext(ctx, invoiceSelect+` ORDER BY i.due_on, i.issued_on, i.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invoice{}
	for rows.Next() {
		v, err := scanInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func getInvoice(ctx context.Context, q queryer, id int64) (Invoice, error) {
	v, err := scanInvoice(q.QueryRowContext(ctx, invoiceSelect+` WHERE i.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Invoice{}, ErrNotFound
	}
	return v, err
}

func incomeCategory(ctx context.Context, q queryer, id *int64) error {
	if id == nil {
		return nil
	}
	var kind string
	err := q.QueryRowContext(ctx, `SELECT kind FROM categories WHERE id = ?`, *id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return inputErr("category %d does not exist", *id)
	}
	if err != nil {
		return err
	}
	if kind != KindIncome {
		return inputErr("an invoice needs an income category")
	}
	return nil
}

func normalizeInvoice(ctx context.Context, q queryer, v *Invoice) error {
	var err error
	if v.Client, err = cleanText("client", v.Client, 200); err != nil {
		return err
	}
	if v.Client == "" {
		return inputErr("client is required")
	}
	if v.Number, err = cleanText("invoice number", v.Number, 50); err != nil {
		return err
	}
	if v.Memo, err = cleanText("memo", v.Memo, 500); err != nil {
		return err
	}
	if !ValidDate(v.IssuedOn) || !ValidDate(v.DueOn) {
		return inputErr("dates must be YYYY-MM-DD")
	}
	if v.DueOn < v.IssuedOn {
		return inputErr("the due date can't be before the invoice date")
	}
	if v.Amount <= 0 {
		return inputErr("the amount must be more than zero")
	}
	if v.Amount > maxAmount {
		return inputErr("amount is too large")
	}
	return incomeCategory(ctx, q, v.CategoryID)
}

// CreateInvoice adds an open invoice.
func (s *Store) CreateInvoice(ctx context.Context, actor audit.Actor, v Invoice) (Invoice, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Invoice{}, err
	}
	defer tx.Rollback()
	if err := normalizeInvoice(ctx, tx, &v); err != nil {
		return Invoice{}, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO invoices (number, client, issued_on, due_on, amount, category_id, memo) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		v.Number, v.Client, v.IssuedOn, v.DueOn, v.Amount, nullableID(v.CategoryID), v.Memo)
	if err != nil {
		return Invoice{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Invoice{}, err
	}
	created, err := getInvoice(ctx, tx, id)
	if err != nil {
		return Invoice{}, err
	}
	if err := audit.Record(ctx, tx, actor, "create", "invoice", id, nil, created); err != nil {
		return Invoice{}, err
	}
	return created, tx.Commit()
}

var errInvoicePaid = &InputError{Msg: "this invoice is paid; reopen it to change it"}

// UpdateInvoice changes an open invoice.
func (s *Store) UpdateInvoice(ctx context.Context, actor audit.Actor, v Invoice) (Invoice, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Invoice{}, err
	}
	defer tx.Rollback()
	before, err := getInvoice(ctx, tx, v.ID)
	if err != nil {
		return Invoice{}, err
	}
	if before.PaymentTransactionID != nil {
		return Invoice{}, errInvoicePaid
	}
	if err := normalizeInvoice(ctx, tx, &v); err != nil {
		return Invoice{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE invoices SET number = ?, client = ?, issued_on = ?, due_on = ?, amount = ?, category_id = ?, memo = ?,
		        updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		 WHERE id = ?`,
		v.Number, v.Client, v.IssuedOn, v.DueOn, v.Amount, nullableID(v.CategoryID), v.Memo, v.ID); err != nil {
		return Invoice{}, err
	}
	after, err := getInvoice(ctx, tx, v.ID)
	if err != nil {
		return Invoice{}, err
	}
	if err := audit.Record(ctx, tx, actor, "update", "invoice", v.ID, before, after); err != nil {
		return Invoice{}, err
	}
	return after, tx.Commit()
}

// DeleteInvoice removes an invoice. A paid invoice's payment stays in the
// register.
func (s *Store) DeleteInvoice(ctx context.Context, actor audit.Actor, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := getInvoice(ctx, tx, id)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM invoices WHERE id = ?`, id); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, actor, "delete", "invoice", id, before, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// PayInvoice marks an open invoice paid in full: it records a deposit of
// the invoice's amount into the account on date, booked to the invoice's
// category.
func (s *Store) PayInvoice(ctx context.Context, actor audit.Actor, id int64, date string, accountID int64) (Invoice, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Invoice{}, err
	}
	defer tx.Rollback()
	before, err := getInvoice(ctx, tx, id)
	if err != nil {
		return Invoice{}, err
	}
	if before.PaymentTransactionID != nil {
		return Invoice{}, inputErr("this invoice is already paid")
	}
	memo := before.Memo
	if before.Number != "" {
		memo = "Invoice " + before.Number
		if before.Memo != "" {
			memo += ": " + before.Memo
		}
	}
	payment, err := s.insertTransaction(ctx, tx, actor, Transaction{
		Date:  date,
		Payee: before.Client,
		Memo:  memo,
		Postings: []Posting{
			{AccountID: &accountID, Amount: before.Amount},
			{CategoryID: before.CategoryID, Amount: -before.Amount},
		},
	})
	if err != nil {
		return Invoice{}, err
	}
	return finishInvoiceChange(ctx, tx, actor, "pay", before, &payment.ID)
}

// ReopenInvoice undoes a payment: it deletes the payment transaction (not
// allowed once that is reconciled) and leaves the invoice open.
func (s *Store) ReopenInvoice(ctx context.Context, actor audit.Actor, id int64) (Invoice, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Invoice{}, err
	}
	defer tx.Rollback()
	before, err := getInvoice(ctx, tx, id)
	if err != nil {
		return Invoice{}, err
	}
	if before.PaymentTransactionID == nil {
		return Invoice{}, inputErr("this invoice isn't paid")
	}
	// Deleting the transaction clears the invoice's link to it.
	if err := deleteTransaction(ctx, tx, actor, *before.PaymentTransactionID); err != nil {
		return Invoice{}, err
	}
	return finishInvoiceChange(ctx, tx, actor, "reopen", before, nil)
}

// finishInvoiceChange links the invoice to payment (nil: open), records
// the change and commits.
func finishInvoiceChange(ctx context.Context, tx *sql.Tx, actor audit.Actor, action string, before Invoice, payment *int64) (Invoice, error) {
	if _, err := tx.ExecContext(ctx,
		`UPDATE invoices SET payment_transaction_id = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ?`,
		nullableID(payment), before.ID); err != nil {
		return Invoice{}, err
	}
	after, err := getInvoice(ctx, tx, before.ID)
	if err != nil {
		return Invoice{}, err
	}
	if err := audit.Record(ctx, tx, actor, action, "invoice", before.ID, before, after); err != nil {
		return Invoice{}, err
	}
	return after, tx.Commit()
}
