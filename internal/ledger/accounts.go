// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"database/sql"
	"regexp"
	"slices"

	"github.com/tvjay/keepledger/internal/audit"
)

// Account is a place money is kept or owed: a bank account, card, loan,
// asset and so on. Balances are computed from postings.
type Account struct {
	ID             int64   `json:"id"`
	Name           string  `json:"name"`
	Type           string  `json:"type"`
	Institution    string  `json:"institution"`
	NumberLast4    string  `json:"number_last4"`
	Currency       string  `json:"currency"`
	OpenedOn       *string `json:"opened_on"`
	Closed         bool    `json:"closed"`
	Notes          string  `json:"notes"`
	Balance        int64   `json:"balance"`
	ClearedBalance int64   `json:"cleared_balance"`
}

const accountSelect = `
	SELECT a.id, a.name, a.type, a.institution, a.number_last4, a.currency, a.opened_on, a.closed, a.notes,
	       coalesce(sum(p.amount), 0),
	       coalesce(sum(CASE WHEN p.status <> 'uncleared' THEN p.amount END), 0)
	FROM accounts a LEFT JOIN postings p ON p.account_id = a.id`

func scanAccounts(rows *sql.Rows) ([]Account, error) {
	defer rows.Close()
	accounts := []Account{}
	for rows.Next() {
		var a Account
		var opened sql.NullString
		if err := rows.Scan(&a.ID, &a.Name, &a.Type, &a.Institution, &a.NumberLast4, &a.Currency,
			&opened, &a.Closed, &a.Notes, &a.Balance, &a.ClearedBalance); err != nil {
			return nil, err
		}
		if opened.Valid {
			a.OpenedOn = &opened.String
		}
		accounts = append(accounts, a)
	}
	return accounts, rows.Err()
}

// Accounts returns every account with its balances, open accounts first.
func (s *Store) Accounts(ctx context.Context) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, accountSelect+` GROUP BY a.id ORDER BY a.closed, a.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	return scanAccounts(rows)
}

// Account returns one account.
func (s *Store) Account(ctx context.Context, id int64) (Account, error) {
	return getAccount(ctx, s.db, id)
}

func getAccount(ctx context.Context, q queryer, id int64) (Account, error) {
	rows, err := q.QueryContext(ctx, accountSelect+` WHERE a.id = ? GROUP BY a.id`, id)
	if err != nil {
		return Account{}, err
	}
	accounts, err := scanAccounts(rows)
	if err != nil {
		return Account{}, err
	}
	if len(accounts) == 0 {
		return Account{}, ErrNotFound
	}
	return accounts[0], nil
}

var (
	last4Pattern    = regexp.MustCompile(`^[0-9]{0,4}$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

func normalizeAccount(a *Account) error {
	var err error
	if a.Name, err = cleanText("name", a.Name, 100); err != nil {
		return err
	}
	if a.Name == "" {
		return inputErr("account name is required")
	}
	if !slices.Contains(AccountTypes, a.Type) {
		return inputErr("unknown account type %q", a.Type)
	}
	if a.Institution, err = cleanText("institution", a.Institution, 100); err != nil {
		return err
	}
	if !last4Pattern.MatchString(a.NumberLast4) {
		return inputErr("account number must be the last 4 digits only")
	}
	if a.Currency == "" {
		a.Currency = "USD"
	}
	if !currencyPattern.MatchString(a.Currency) {
		return inputErr("currency must be a 3-letter code such as USD")
	}
	if a.OpenedOn != nil && *a.OpenedOn == "" {
		a.OpenedOn = nil
	}
	if a.OpenedOn != nil && !ValidDate(*a.OpenedOn) {
		return inputErr("opened date must be YYYY-MM-DD")
	}
	if a.Notes, err = cleanText("notes", a.Notes, 2000); err != nil {
		return err
	}
	return nil
}

func accountNameTaken(ctx context.Context, q queryer, name string, exceptID int64) error {
	var taken bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM accounts WHERE name = ? AND id <> ?)`, name, exceptID).Scan(&taken)
	if err != nil {
		return err
	}
	if taken {
		return inputErr("an account named %q already exists", name)
	}
	return nil
}

// CreateAccount adds an account. A nonzero opening balance is recorded as
// an "Opening Balance" transaction dated openingDate (default: the opened
// date, else today).
func (s *Store) CreateAccount(ctx context.Context, actor audit.Actor, a Account, opening int64, openingDate string) (Account, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()
	created, err := s.createAccount(ctx, tx, actor, a, opening, openingDate)
	if err != nil {
		return Account{}, err
	}
	return created, tx.Commit()
}

func (s *Store) createAccount(ctx context.Context, tx *sql.Tx, actor audit.Actor, a Account, opening int64, openingDate string) (Account, error) {
	if err := normalizeAccount(&a); err != nil {
		return Account{}, err
	}
	if opening > maxAmount || opening < -maxAmount {
		return Account{}, inputErr("opening balance is too large")
	}
	if openingDate == "" {
		openingDate = s.today()
		if a.OpenedOn != nil {
			openingDate = *a.OpenedOn
		}
	}
	if !ValidDate(openingDate) {
		return Account{}, inputErr("opening balance date must be YYYY-MM-DD")
	}

	if err := accountNameTaken(ctx, tx, a.Name, 0); err != nil {
		return Account{}, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO accounts (name, type, institution, number_last4, currency, opened_on, closed, notes)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		a.Name, a.Type, a.Institution, a.NumberLast4, a.Currency, a.OpenedOn, a.Closed, a.Notes)
	if err != nil {
		return Account{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Account{}, err
	}
	created, err := getAccount(ctx, tx, id)
	if err != nil {
		return Account{}, err
	}
	if err := audit.Record(ctx, tx, actor, "create", "account", id, nil, created); err != nil {
		return Account{}, err
	}

	if opening != 0 {
		t := Transaction{
			Date:  openingDate,
			Payee: "Opening Balance",
			Kind:  KindOpening,
			Postings: []Posting{
				{AccountID: &id, Amount: opening, Status: StatusCleared},
				{Amount: -opening},
			},
		}
		if _, err := s.insertTransaction(ctx, tx, actor, t); err != nil {
			return Account{}, err
		}
		if created, err = getAccount(ctx, tx, id); err != nil {
			return Account{}, err
		}
	}
	return created, nil
}

// UpdateAccount changes an account's details (not its balance).
func (s *Store) UpdateAccount(ctx context.Context, actor audit.Actor, a Account) (Account, error) {
	if err := normalizeAccount(&a); err != nil {
		return Account{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()
	before, err := getAccount(ctx, tx, a.ID)
	if err != nil {
		return Account{}, err
	}
	if err := accountNameTaken(ctx, tx, a.Name, a.ID); err != nil {
		return Account{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE accounts SET name = ?, type = ?, institution = ?, number_last4 = ?, currency = ?,
		        opened_on = ?, closed = ?, notes = ?
		 WHERE id = ?`,
		a.Name, a.Type, a.Institution, a.NumberLast4, a.Currency, a.OpenedOn, a.Closed, a.Notes, a.ID); err != nil {
		return Account{}, err
	}
	after, err := getAccount(ctx, tx, a.ID)
	if err != nil {
		return Account{}, err
	}
	if err := audit.Record(ctx, tx, actor, "update", "account", a.ID, before, after); err != nil {
		return Account{}, err
	}
	return after, tx.Commit()
}

// DeleteAccount removes an account with no transactions other than its
// opening balance. Accounts with history should be closed instead.
func (s *Store) DeleteAccount(ctx context.Context, actor audit.Actor, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := getAccount(ctx, tx, id)
	if err != nil {
		return err
	}
	var used bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM postings p JOIN transactions t ON t.id = p.transaction_id
		                WHERE p.account_id = ? AND t.kind <> 'opening')`, id).Scan(&used); err != nil {
		return err
	}
	if used {
		return inputErr("account %q has transactions; close it instead of deleting it", before.Name)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM transactions WHERE kind = 'opening' AND id IN (SELECT transaction_id FROM postings WHERE account_id = ?)`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, id); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, actor, "delete", "account", id, before, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func accountExists(ctx context.Context, q queryer, id int64) error {
	var ok bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM accounts WHERE id = ?)`, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return inputErr("account %d does not exist", id)
	}
	return nil
}
