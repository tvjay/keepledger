// SPDX-License-Identifier: AGPL-3.0-or-later

// Bank sync: what was downloaded, and the review that turns it into ledger
// transactions. Nothing downloaded changes the ledger until it is reviewed.

package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/simplefin"
)

// matchDays is how far apart a download and a recorded transaction may be
// dated and still be offered as the same money.
const matchDays = 5

// keepSyncRuns is how many sync log entries are kept.
const keepSyncRuns = 100

// Download states.
const (
	BankNew       = "new"
	BankAdded     = "added"
	BankMatched   = "matched"
	BankDismissed = "dismissed"
)

// waiting is the SQL for "needs review", on bank_transactions b.
const waiting = `(b.state = 'new' OR (b.state IN ('added', 'matched') AND b.transaction_id IS NULL))`

// reviewable adds: its bank account (a) feeds a ledger account and it is
// not older than the chosen start date.
const reviewable = waiting + ` AND a.ignored = 0 AND a.account_id IS NOT NULL
	AND (a.import_from IS NULL OR b.date >= a.import_from)`

// BankAccount is an account found at the bank.
type BankAccount struct {
	ID          int64  `json:"id"`
	Org         string `json:"org"`
	Name        string `json:"name"`
	Currency    string `json:"currency"`
	Balance     int64  `json:"balance"`
	BalanceDate string `json:"balance_date"`
	// BalanceAt is when SimpleFIN last got this account from the bank (UTC,
	// RFC 3339), "" until the next download.
	BalanceAt  string  `json:"balance_at"`
	AccountID  *int64  `json:"account_id"`
	Ignored    bool    `json:"ignored"`
	ImportFrom *string `json:"import_from"`
	// LedgerBalance is the mapped account's balance.
	LedgerBalance *int64 `json:"ledger_balance"`
	// OpeningBalance and OpeningDate suggest how to start a new account for
	// it: what it held before the downloads, so that recording them all
	// arrives at the bank's balance.
	OpeningBalance int64  `json:"opening_balance"`
	OpeningDate    string `json:"opening_date"`
	// FirstDate is the earliest date downloaded, "" with nothing downloaded.
	FirstDate string `json:"first_date"`
	ToReview  int    `json:"to_review"`
}

// SyncRun is one entry of the sync log.
type SyncRun struct {
	At         string   `json:"at"`
	Username   string   `json:"username"`
	OK         bool     `json:"ok"`
	Downloaded int      `json:"downloaded"`
	Messages   []string `json:"messages"`
}

// BankAccounts lists the accounts found at the bank.
func (s *Store) BankAccounts(ctx context.Context) ([]BankAccount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, a.org, a.name, a.currency, a.balance, a.balance_date, a.account_id, a.ignored, a.import_from,
		       (SELECT coalesce(sum(p.amount), 0) FROM postings p WHERE p.account_id = a.account_id),
		       (SELECT count(*) FROM bank_transactions b WHERE b.bank_account_id = a.id AND `+reviewable+`),
		       a.balance - (SELECT coalesce(sum(b.amount), 0) FROM bank_transactions b
		                    WHERE b.bank_account_id = a.id AND (a.import_from IS NULL OR b.date >= a.import_from)),
		       coalesce((SELECT min(b.date) FROM bank_transactions b
		                 WHERE b.bank_account_id = a.id AND (a.import_from IS NULL OR b.date >= a.import_from)),
		                a.balance_date),
		       coalesce((SELECT min(b.date) FROM bank_transactions b WHERE b.bank_account_id = a.id), ''),
		       a.balance_at
		FROM bank_accounts a WHERE a.remote_conn <> 'file' ORDER BY a.org COLLATE NOCASE, a.name COLLATE NOCASE, a.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BankAccount{}
	for rows.Next() {
		var a BankAccount
		var acct sql.NullInt64
		var from sql.NullString
		var ledger int64
		if err := rows.Scan(&a.ID, &a.Org, &a.Name, &a.Currency, &a.Balance, &a.BalanceDate, &acct, &a.Ignored,
			&from, &ledger, &a.ToReview, &a.OpeningBalance, &a.OpeningDate, &a.FirstDate, &a.BalanceAt); err != nil {
			return nil, err
		}
		if a.AccountID = ptrID(acct); a.AccountID != nil {
			a.LedgerBalance = &ledger
		}
		if from.Valid {
			a.ImportFrom = &from.String
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetBankAccount chooses which ledger account a bank account feeds, or
// ignores it.
func (s *Store) SetBankAccount(ctx context.Context, actor audit.Actor, id int64, accountID *int64, ignored bool, importFrom *string) error {
	if importFrom != nil && *importFrom == "" {
		importFrom = nil
	}
	if importFrom != nil && !ValidDate(*importFrom) {
		return inputErr("the start date must be YYYY-MM-DD")
	}
	if ignored {
		accountID = nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	type setting struct {
		Name       string  `json:"name"`
		AccountID  *int64  `json:"account_id"`
		Ignored    bool    `json:"ignored"`
		ImportFrom *string `json:"import_from"`
	}
	var before setting
	var currency string
	var acct sql.NullInt64
	var from sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT name, currency, account_id, ignored, import_from FROM bank_accounts WHERE id = ?`, id).
		Scan(&before.Name, &currency, &acct, &before.Ignored, &from)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	before.AccountID = ptrID(acct)
	if from.Valid {
		before.ImportFrom = &from.String
	}
	if accountID != nil {
		a, err := getAccount(ctx, tx, *accountID)
		if errors.Is(err, ErrNotFound) {
			return inputErr("account %d does not exist", *accountID)
		}
		if err != nil {
			return err
		}
		if a.Currency != currency {
			return inputErr("%q is in %s but the bank account is in %s", a.Name, a.Currency, currency)
		}
		var taken bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM bank_accounts WHERE account_id = ? AND id <> ?)`, *accountID, id).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return inputErr("another bank account already feeds %q", a.Name)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE bank_accounts SET account_id = ?, ignored = ?, import_from = ? WHERE id = ?`,
		nullableID(accountID), ignored, importFrom, id); err != nil {
		return err
	}
	after := setting{before.Name, accountID, ignored, importFrom}
	if err := audit.Record(ctx, tx, actor, "update", "bank_account", id, before, after); err != nil {
		return err
	}
	return tx.Commit()
}

// CreateBankAccount makes a new ledger account for a bank account that has
// none, and has the bank account feed it.
func (s *Store) CreateBankAccount(ctx context.Context, actor audit.Actor, id int64, name, accountType string,
	opening int64, openingDate string) (Account, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()
	var org, currency, bankName string
	var acct sql.NullInt64
	var from sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT org, name, currency, account_id, import_from FROM bank_accounts WHERE id = ?`, id).
		Scan(&org, &bankName, &currency, &acct, &from)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, err
	}
	if acct.Valid {
		return Account{}, inputErr("that bank account already goes to an account")
	}
	created, err := s.createAccount(ctx, tx, actor,
		Account{Name: name, Type: accountType, Institution: truncate(org, 100), Currency: currency}, opening, openingDate)
	if err != nil {
		return Account{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE bank_accounts SET account_id = ?, ignored = 0 WHERE id = ?`, created.ID, id); err != nil {
		return Account{}, err
	}
	if err := audit.Record(ctx, tx, actor, "update", "bank_account", id,
		map[string]any{"name": bankName, "account_id": nil},
		map[string]any{"name": bankName, "account_id": created.ID}); err != nil {
		return Account{}, err
	}
	return created, tx.Commit()
}

// SaveDownload stores what a sync returned: balances for every account and
// transactions not seen before. It returns how many were new.
func (s *Store) SaveDownload(ctx context.Context, accounts []simplefin.Account) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	added := 0
	for _, a := range accounts {
		var id int64
		var ignored bool
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO bank_accounts (remote_conn, remote_id, org, name, currency, balance, balance_date, balance_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (remote_conn, remote_id) DO UPDATE SET org = excluded.org, name = excluded.name,
				currency = excluded.currency, balance = excluded.balance, balance_date = excluded.balance_date, balance_at = excluded.balance_at
			RETURNING id, ignored`,
			a.ConnectionID, a.ID, a.Org, a.Name, a.Currency, a.Balance, a.BalanceDate.Format(dateFormat), a.BalanceDate.UTC().Format(time.RFC3339)).
			Scan(&id, &ignored); err != nil {
			return 0, err
		}
		for _, t := range a.Transactions {
			if t.Amount > maxAmount || t.Amount < -maxAmount {
				continue
			}
			res, err := tx.ExecContext(ctx, `
				INSERT INTO bank_transactions (bank_account_id, remote_id, date, amount, description, bank_payee)
				VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (bank_account_id, remote_id) DO NOTHING`,
				id, t.ID, t.Posted.Format(dateFormat), t.Amount, t.Description, t.Payee)
			if err != nil {
				return 0, err
			}
			if n, _ := res.RowsAffected(); n > 0 && !ignored {
				added++
			}
		}
	}
	return added, tx.Commit()
}

// LogSync adds a sync log entry, keeping the newest keepSyncRuns.
func (s *Store) LogSync(ctx context.Context, run SyncRun) error {
	if run.Messages == nil {
		run.Messages = []string{}
	}
	messages, err := json.Marshal(run.Messages)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO sync_runs (at, username, ok, downloaded, messages) VALUES (?, ?, ?, ?, ?)`,
		s.now().UTC().Format(time.RFC3339), run.Username, run.OK, run.Downloaded, string(messages)); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`DELETE FROM sync_runs WHERE id NOT IN (SELECT id FROM sync_runs ORDER BY id DESC LIMIT ?)`, keepSyncRuns)
	return err
}

// SyncRuns returns the newest sync log entries.
func (s *Store) SyncRuns(ctx context.Context, limit int) ([]SyncRun, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT at, username, ok, downloaded, messages FROM sync_runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SyncRun{}
	for rows.Next() {
		var r SyncRun
		var messages string
		if err := rows.Scan(&r.At, &r.Username, &r.OK, &r.Downloaded, &messages); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(messages), &r.Messages); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// BankMatch is a recorded transaction that looks like a download.
type BankMatch struct {
	TransactionID int64  `json:"transaction_id"`
	Date          string `json:"date"`
	Payee         string `json:"payee"`
	CheckNumber   string `json:"check_number"`
}

// BankDownload is a downloaded transaction.
type BankDownload struct {
	ID            int64  `json:"id"`
	BankAccountID int64  `json:"bank_account_id"`
	AccountID     int64  `json:"account_id"`
	Date          string `json:"date"`
	Amount        int64  `json:"amount"`
	Description   string `json:"description"`
	State         string `json:"state"`
	TransactionID *int64 `json:"transaction_id"`

	// For one waiting for review: the recorded transaction it matches, or
	// else what to add it as.
	Match      *BankMatch `json:"match"`
	Payee      string     `json:"payee"`
	CategoryID *int64     `json:"category_id"`
	// Set when an automatic rule filled in the payee, category or transfer
	// above: the name of the rule or rules.
	Rule              string `json:"rule"`
	TransferAccountID *int64 `json:"transfer_account_id"`
}

// BankReview is what needs reviewing and what was handled lately.
type BankReview struct {
	Waiting []BankDownload `json:"waiting"`
	Handled []BankDownload `json:"handled"` // newest first, for undoing
}

const bankDownloadSelect = `
	SELECT b.id, b.bank_account_id, coalesce(a.account_id, 0), b.date, b.amount, b.description, b.state, b.transaction_id, b.bank_payee
	FROM bank_transactions b JOIN bank_accounts a ON a.id = b.bank_account_id`

func scanBankDownloads(rows *sql.Rows) ([]BankDownload, error) {
	defer rows.Close()
	out := []BankDownload{}
	for rows.Next() {
		var d BankDownload
		var txn sql.NullInt64
		var payee string
		if err := rows.Scan(&d.ID, &d.BankAccountID, &d.AccountID, &d.Date, &d.Amount, &d.Description, &d.State, &txn, &payee); err != nil {
			return nil, err
		}
		d.TransactionID = ptrID(txn)
		if d.Payee = payee; payee == "" {
			d.Payee = d.Description
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// matchCandidates returns recorded transactions that could be d: the same
// amount in its account, dated within matchDays, and not already matched to
// another download of that account. Nearest date first.
func matchCandidates(ctx context.Context, q queryer, d BankDownload) ([]BankMatch, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT t.id, t.date, t.payee, t.check_number
		FROM transactions t JOIN postings p ON p.transaction_id = t.id
		WHERE p.account_id = ?1 AND p.amount = ?2 AND t.kind = 'normal'
		  AND t.date BETWEEN date(?3, ?4) AND date(?3, ?5)
		  AND NOT EXISTS (SELECT 1 FROM bank_transactions b
		                  WHERE b.transaction_id = t.id AND b.bank_account_id = ?6)
		ORDER BY abs(julianday(t.date) - julianday(?3)), t.date, t.id`,
		d.AccountID, d.Amount, d.Date, daysModifier(-matchDays), daysModifier(matchDays), d.BankAccountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BankMatch
	for rows.Next() {
		var m BankMatch
		if err := rows.Scan(&m.TransactionID, &m.Date, &m.Payee, &m.CheckNumber); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func daysModifier(n int) string {
	if n < 0 {
		return "-" + strconv.Itoa(-n) + " days"
	}
	return "+" + strconv.Itoa(n) + " days"
}

// suggestion fills in the payee and category to add d with: those used the
// last time the bank sent this description, or by the last transaction with
// that payee.
func suggestion(ctx context.Context, q queryer, d *BankDownload) error {
	var txn int64
	err := q.QueryRowContext(ctx, `
		SELECT id FROM (
			SELECT t.id, 0 AS rank, t.date FROM bank_transactions b JOIN transactions t ON t.id = b.transaction_id
			WHERE b.description = ?1 COLLATE NOCASE
			UNION ALL
			SELECT t.id, 1, t.date FROM transactions t WHERE t.payee IN (?1 COLLATE NOCASE, ?2 COLLATE NOCASE) AND t.kind = 'normal'
		) ORDER BY rank, date DESC, id DESC LIMIT 1`, d.Description, d.Payee).Scan(&txn)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	t, err := getTransaction(ctx, q, txn)
	if err != nil {
		return err
	}
	if t.Payee != "" {
		d.Payee = t.Payee
	}
	// Only a simple transaction says which category to use.
	if len(t.Postings) == 2 {
		for _, p := range t.Postings {
			if p.CategoryID != nil {
				d.CategoryID = p.CategoryID
			}
		}
	}
	return nil
}

func waitingDownloads(ctx context.Context, q queryer) ([]BankDownload, error) {
	rows, err := q.QueryContext(ctx, bankDownloadSelect+` WHERE `+reviewable+` ORDER BY b.date, b.id`)
	if err != nil {
		return nil, err
	}
	list, err := scanBankDownloads(rows)
	if err != nil {
		return nil, err
	}
	// Each recorded transaction is suggested for one download only, so two
	// identical charges don't both claim it.
	type claim struct{ bankAccount, txn int64 }
	claimed := map[claim]bool{}
	// Closest dates pair up first.
	for days := 0; days <= matchDays; days++ {
		for i := range list {
			d := &list[i]
			if d.Match != nil {
				continue
			}
			candidates, err := matchCandidates(ctx, q, *d)
			if err != nil {
				return nil, err
			}
			for _, m := range candidates {
				k := claim{d.BankAccountID, m.TransactionID}
				if !claimed[k] && daysApart(m.Date, d.Date) <= days {
					claimed[k] = true
					d.Match = &m
					break
				}
			}
		}
	}
	return list, nil
}

// BankReview lists downloads waiting for review, oldest first, with
// suggestions, and the ones handled most recently.
func (s *Store) BankReview(ctx context.Context) (BankReview, error) {
	var r BankReview
	var err error
	if r.Waiting, err = waitingDownloads(ctx, s.db); err != nil {
		return r, err
	}
	rules, err := listRules(ctx, s.db)
	if err != nil {
		return r, err
	}
	// Matched ones too, in case the match is turned down. What the rules say
	// wins over what was used last time.
	for i := range r.Waiting {
		if err := suggestion(ctx, s.db, &r.Waiting[i]); err != nil {
			return r, err
		}
		applyRulesToDownload(rules, &r.Waiting[i])
	}
	rows, err := s.db.QueryContext(ctx, bankDownloadSelect+
		` WHERE b.state <> 'new' AND NOT `+waiting+` ORDER BY b.handled_at DESC, b.id DESC LIMIT 200`)
	if err != nil {
		return r, err
	}
	r.Handled, err = scanBankDownloads(rows)
	return r, err
}

// waitingDownload returns one download that is waiting for review.
func waitingDownload(ctx context.Context, q queryer, id int64) (BankDownload, error) {
	rows, err := q.QueryContext(ctx, bankDownloadSelect+` WHERE b.id = ? AND `+reviewable, id)
	if err != nil {
		return BankDownload{}, err
	}
	list, err := scanBankDownloads(rows)
	if err != nil {
		return BankDownload{}, err
	}
	if len(list) == 0 {
		return BankDownload{}, inputErr("that download isn't waiting for review; reload the page")
	}
	return list[0], nil
}

func (s *Store) setDownload(ctx context.Context, tx *sql.Tx, actor audit.Actor, action string, d BankDownload,
	state string, txn *int64, cleared bool) error {
	var handled any
	if state != BankNew {
		handled = s.now().UTC().Format(time.RFC3339Nano)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE bank_transactions SET state = ?, transaction_id = ?, cleared_by_us = ?, handled_at = ? WHERE id = ?`,
		state, nullableID(txn), cleared, handled, d.ID); err != nil {
		return err
	}
	after := d
	after.State, after.TransactionID = state, txn
	return audit.Record(ctx, tx, actor, action, "bank_transaction", d.ID, d, after)
}

// AddDownloadOptions says how to record a download.
type AddDownloadOptions struct {
	Payee string `json:"payee"`
	Memo  string `json:"memo"`
	// At most one: the category, or the other account of a transfer.
	CategoryID        *int64 `json:"category_id"`
	TransferAccountID *int64 `json:"transfer_account_id"`
}

// AddDownload records a download as a new, cleared transaction.
func (s *Store) AddDownload(ctx context.Context, actor audit.Actor, id int64, o AddDownloadOptions) (Transaction, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Transaction{}, err
	}
	defer tx.Rollback()
	created, err := s.addDownload(ctx, tx, actor, id, o)
	if err != nil {
		return Transaction{}, err
	}
	return created, tx.Commit()
}

func (s *Store) addDownload(ctx context.Context, tx *sql.Tx, actor audit.Actor, id int64, o AddDownloadOptions) (Transaction, error) {
	d, err := waitingDownload(ctx, tx, id)
	if err != nil {
		return Transaction{}, err
	}
	if o.CategoryID != nil && o.TransferAccountID != nil {
		return Transaction{}, inputErr("choose a category or a transfer account, not both")
	}
	if o.TransferAccountID != nil && *o.TransferAccountID == d.AccountID {
		return Transaction{}, inputErr("a transfer needs a different account")
	}
	t := Transaction{
		Date:  d.Date,
		Payee: o.Payee,
		Memo:  o.Memo,
		Postings: []Posting{
			{AccountID: &d.AccountID, Amount: d.Amount, Status: StatusCleared},
			{CategoryID: o.CategoryID, AccountID: o.TransferAccountID, Amount: -d.Amount},
		},
	}
	if o.CategoryID != nil {
		// As in the transaction editor, a tax-deductible category marks
		// the transaction.
		err := tx.QueryRowContext(ctx, `SELECT tax_deductible FROM categories WHERE id = ?`, *o.CategoryID).Scan(&t.TaxDeductible)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Transaction{}, err
		}
	}
	created, err := s.insertTransaction(ctx, tx, actor, t)
	if err != nil {
		return Transaction{}, err
	}
	if err := s.setDownload(ctx, tx, actor, "add", d, BankAdded, &created.ID, false); err != nil {
		return Transaction{}, err
	}
	// The other account may already have recorded its side.
	if o.TransferAccountID != nil {
		if err := absorbTransferSide(ctx, tx, actor, created.ID, map[int64]bool{d.AccountID: true}); err != nil {
			return Transaction{}, err
		}
		return getTransaction(ctx, tx, created.ID)
	}
	return created, nil
}

// match links d to a recorded transaction and marks it cleared.
func (s *Store) match(ctx context.Context, tx *sql.Tx, actor audit.Actor, d BankDownload, transactionID int64) error {
	candidates, err := matchCandidates(ctx, tx, d)
	if err != nil {
		return err
	}
	ok := false
	for _, c := range candidates {
		ok = ok || c.TransactionID == transactionID
	}
	if !ok {
		return inputErr("that transaction no longer matches this download; reload the page")
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE postings SET status = 'cleared' WHERE id = (
			SELECT id FROM postings WHERE transaction_id = ? AND account_id = ? AND amount = ? AND status = 'uncleared'
			ORDER BY id LIMIT 1)`, transactionID, d.AccountID, d.Amount)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	return s.setDownload(ctx, tx, actor, "match", d, BankMatched, &transactionID, n > 0)
}

// MatchPair is a download and the transaction it is.
type MatchPair struct {
	ID            int64 `json:"id"`
	TransactionID int64 `json:"transaction_id"`
}

// NewDownload is a download to add, and how.
type NewDownload struct {
	ID int64 `json:"id"`
	AddDownloadOptions
}

// AcceptDownloads matches and adds many downloads at once, all or none.
// They are what the user saw.
//
// A transfer between two bank accounts is downloaded by both. Transfers are
// added first, and a download that is the other side of one is matched to
// it instead of being added a second time.
func (s *Store) AcceptDownloads(ctx context.Context, actor audit.Actor, matches []MatchPair, adds []NewDownload) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range matches {
		d, err := waitingDownload(ctx, tx, m.ID)
		if err != nil {
			return err
		}
		if err := s.match(ctx, tx, actor, d, m.TransactionID); err != nil {
			return err
		}
	}
	adds = slices.Clone(adds)
	slices.SortStableFunc(adds, func(a, b NewDownload) int {
		switch {
		case (a.TransferAccountID != nil) == (b.TransferAccountID != nil):
			return 0
		case a.TransferAccountID != nil:
			return -1
		}
		return 1
	})
	transfers := map[int64]bool{} // transactions added here as transfers
	for _, n := range adds {
		d, err := waitingDownload(ctx, tx, n.ID)
		if err != nil {
			return err
		}
		candidates, err := matchCandidates(ctx, tx, d)
		if err != nil {
			return err
		}
		other := slices.IndexFunc(candidates, func(c BankMatch) bool { return transfers[c.TransactionID] })
		if other >= 0 {
			if err := s.match(ctx, tx, actor, d, candidates[other].TransactionID); err != nil {
				return err
			}
			continue
		}
		created, err := s.addDownload(ctx, tx, actor, n.ID, n.AddDownloadOptions)
		if err != nil {
			var ie *InputError
			if errors.As(err, &ie) {
				return inputErr("%s %q: %s", d.Date, d.Description, ie.Msg)
			}
			return err
		}
		if n.TransferAccountID != nil {
			transfers[created.ID] = true
		}
	}
	return tx.Commit()
}

// DismissDownload drops a download from review without recording it.
func (s *Store) DismissDownload(ctx context.Context, actor audit.Actor, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	d, err := waitingDownload(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := s.setDownload(ctx, tx, actor, "dismiss", d, BankDismissed, nil, false); err != nil {
		return err
	}
	return tx.Commit()
}

// UndoDownload sends a handled download back to review. A transaction that
// was added from it is deleted (not once reconciled); a matched one stays,
// and is uncleared again if matching cleared it.
func (s *Store) UndoDownload(ctx context.Context, actor audit.Actor, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, bankDownloadSelect+` WHERE b.id = ?`, id)
	if err != nil {
		return err
	}
	list, err := scanBankDownloads(rows)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return ErrNotFound
	}
	d := list[0]
	if d.State == BankNew {
		return inputErr("that download is already waiting for review")
	}
	var cleared bool
	if err := tx.QueryRowContext(ctx, `SELECT cleared_by_us FROM bank_transactions WHERE id = ?`, id).Scan(&cleared); err != nil {
		return err
	}
	if d.TransactionID != nil {
		switch {
		case d.State == BankAdded:
			// A transfer's other side may have been matched to it; that
			// download goes back to review too (its link goes NULL).
			if err := deleteTransaction(ctx, tx, actor, *d.TransactionID); err != nil {
				return err
			}
			d.TransactionID = nil
		case cleared:
			if _, err := tx.ExecContext(ctx, `
				UPDATE postings SET status = 'uncleared' WHERE id = (
					SELECT id FROM postings WHERE transaction_id = ? AND account_id = ? AND amount = ? AND status = 'cleared'
					ORDER BY id LIMIT 1)`, *d.TransactionID, d.AccountID, d.Amount); err != nil {
				return err
			}
		}
	}
	if err := s.setDownload(ctx, tx, actor, "undo", d, BankNew, nil, false); err != nil {
		return err
	}
	return tx.Commit()
}
