// SPDX-License-Identifier: AGPL-3.0-or-later

// Importing a bank's OFX/QFX/CSV file: the rows join the downloads waiting
// for review, exactly as SimpleFIN's do, so they are matched, categorized
// and accepted the same way. Nothing here changes the ledger itself.

package ledger

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/bankfile"
)

// fileSource marks the bank_accounts rows made for file imports (one per
// ledger account). They are not accounts at a bank, so the Bank page's
// account list leaves them out.
const fileSource = "file"

// FileImport is what reading a file did, or would do.
type FileImport struct {
	Total int `json:"total"` // rows in the file
	New   int `json:"new"`   // now waiting for review
	// Already is how many were here already: from an earlier import of the
	// same rows, or the same money already downloaded from the bank.
	Already int    `json:"already"`
	First   string `json:"first"` // dates of the new rows
	Last    string `json:"last"`
	// Sample is some of the new rows.
	Sample []bankfile.Row `json:"sample"`
}

const fileSampleSize = 8

// ImportBankFile adds the rows of a file to the account's downloads. With
// dryRun nothing is kept.
func (s *Store) ImportBankFile(ctx context.Context, actor audit.Actor, accountID int64, filename string,
	rows []bankfile.Row, dryRun bool) (FileImport, error) {
	var res FileImport
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	acct, err := getAccount(ctx, tx, accountID)
	if errors.Is(err, ErrNotFound) {
		return res, inputErr("choose an account to import into")
	}
	if err != nil {
		return res, err
	}
	if acct.Closed {
		return res, inputErr("%q is closed", acct.Name)
	}
	var ba int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO bank_accounts (remote_conn, remote_id, org, name, currency, balance, balance_date, account_id)
		VALUES (?1, ?2, 'File import', ?3, ?4, 0, ?5, ?6)
		ON CONFLICT (remote_conn, remote_id) DO UPDATE SET name = excluded.name, account_id = excluded.account_id, ignored = 0
		RETURNING id`,
		fileSource, strconv.FormatInt(accountID, 10), acct.Name, acct.Currency, s.today(), accountID).Scan(&ba)
	if err != nil {
		return res, err
	}
	// Money already downloaded from the bank itself for this account. Each
	// such row covers one file row.
	spent := map[int64]bool{}
	for _, r := range rows {
		res.Total++
		if r.Amount > maxAmount || r.Amount < -maxAmount {
			return res, inputErr("%s %q: the amount is too large", r.Date, r.Description)
		}
		if !ValidDate(r.Date) {
			return res, inputErr("%q is not a date", r.Date)
		}
		var have bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM bank_transactions WHERE bank_account_id = ? AND remote_id = ?)`, ba, r.ID).Scan(&have); err != nil {
			return res, err
		}
		if !have {
			var other int64
			err := tx.QueryRowContext(ctx, `
				SELECT b.id FROM bank_transactions b JOIN bank_accounts a ON a.id = b.bank_account_id
				WHERE a.account_id = ?1 AND a.id <> ?2 AND b.date = ?3 AND b.amount = ?4
				ORDER BY b.id`, accountID, ba, r.Date, r.Amount).Scan(&other)
			// Take the first not yet used by an earlier row of this file.
			if err == nil && spent[other] {
				err = tx.QueryRowContext(ctx, `
					SELECT b.id FROM bank_transactions b JOIN bank_accounts a ON a.id = b.bank_account_id
					WHERE a.account_id = ?1 AND a.id <> ?2 AND b.date = ?3 AND b.amount = ?4 AND b.id NOT IN (`+idList(spent)+`)
					ORDER BY b.id`, accountID, ba, r.Date, r.Amount).Scan(&other)
			}
			switch {
			case err == nil:
				spent[other] = true
				have = true
			case !errors.Is(err, sql.ErrNoRows):
				return res, err
			}
		}
		if have {
			res.Already++
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO bank_transactions (bank_account_id, remote_id, date, amount, description) VALUES (?, ?, ?, ?, ?)`,
			ba, r.ID, r.Date, r.Amount, truncate(r.Description, 500)); err != nil {
			return res, err
		}
		res.New++
		if res.First == "" || r.Date < res.First {
			res.First = r.Date
		}
		if r.Date > res.Last {
			res.Last = r.Date
		}
		if len(res.Sample) < fileSampleSize {
			res.Sample = append(res.Sample, r)
		}
	}
	if res.Total == 0 {
		return res, inputErr("the file has no transactions")
	}
	if dryRun {
		return res, nil
	}
	if err := audit.Record(ctx, tx, actor, "import", "bank_file", accountID, nil,
		map[string]any{"file": filename, "account": acct.Name, "rows": res.Total, "new": res.New, "already": res.Already}); err != nil {
		return res, err
	}
	return res, tx.Commit()
}

// idList is a comma-separated list of the IDs in set, for an IN clause (the
// IDs are integers we read from the database).
func idList(set map[int64]bool) string {
	out := ""
	for id := range set {
		if out != "" {
			out += ","
		}
		out += strconv.FormatInt(id, 10)
	}
	return out
}
