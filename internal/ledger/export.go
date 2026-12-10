// SPDX-License-Identifier: AGPL-3.0-or-later

// The payee report and the full export of the books.

package ledger

import (
	"context"
	"database/sql"
	"strings"
)

// PayeeTotal is what one payee received from you and paid you over a period.
type PayeeTotal struct {
	Payee string `json:"payee"` // "" for transactions with no payee
	Count int    `json:"count"` // transactions
	// Spent and Received are in the same sense as the category report: money
	// that went to expense categories, and money that came in as income
	// (refunds make them smaller).
	Spent    int64 `json:"spent"`
	Received int64 `json:"received"`
}

// PayeeTotals totals income and expense by payee for transactions dated
// from..to inclusive, with the report rules of CategoryTotals: transfers,
// opening balances and transactions hidden from reports are left out.
// Payees that differ only in capital letters are one.
func (s *Store) PayeeTotals(ctx context.Context, from, to string) ([]PayeeTotal, error) {
	if !ValidDate(from) || !ValidDate(to) {
		return nil, inputErr("dates must be YYYY-MM-DD")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.payee, t.id, coalesce(c.kind, 'uncategorized'), sum(p.amount)
		FROM postings p
		JOIN transactions t ON t.id = p.transaction_id
		LEFT JOIN categories c ON c.id = p.category_id
		WHERE t.date BETWEEN ? AND ? AND `+reportable+` AND p.account_id IS NULL
		GROUP BY t.id, coalesce(c.kind, 'uncategorized')`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byKey := map[string]*PayeeTotal{}
	seen := map[string]map[int64]bool{}
	for rows.Next() {
		var payee, kind string
		var id, sum int64
		if err := rows.Scan(&payee, &id, &kind, &sum); err != nil {
			return nil, err
		}
		payee = strings.TrimSpace(payee)
		key := strings.ToLower(payee)
		p := byKey[key]
		if p == nil {
			p = &PayeeTotal{Payee: payee}
			byKey[key] = p
			seen[key] = map[int64]bool{}
		}
		if !seen[key][id] {
			seen[key][id] = true
			p.Count++
		}
		if kind == KindIncome {
			p.Received += -sum
		} else {
			p.Spent += sum
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]PayeeTotal, 0, len(byKey))
	for _, p := range byKey {
		out = append(out, *p)
	}
	return out, nil
}

// ExportPosting is one line of an exported transaction.
type ExportPosting struct {
	Account  string `json:"account,omitempty"`  // one of Account and Category, or neither
	Category string `json:"category,omitempty"` // the category's full name
	Amount   int64  `json:"amount"`             // cents; money into an account is positive
	Memo     string `json:"memo"`
	Status   string `json:"status,omitempty"` // of an account line
}

// ExportTransaction is a transaction as exported.
type ExportTransaction struct {
	ID            int64           `json:"id"`
	Date          string          `json:"date"`
	Payee         string          `json:"payee"`
	Memo          string          `json:"memo"`
	CheckNumber   string          `json:"check_number"`
	Kind          string          `json:"kind"`
	Hidden        bool            `json:"hidden_from_reports"`
	TaxDeductible bool            `json:"tax_deductible"`
	Tags          []string        `json:"tags"`
	Postings      []ExportPosting `json:"postings"`
}

// Export is everything in the books, in names rather than IDs where it can
// be, so the file can be read without keepledger.
type Export struct {
	Accounts     []Account           `json:"accounts"`
	Categories   []Category          `json:"categories"`
	Transactions []ExportTransaction `json:"transactions"`
}

// ExportAll returns the accounts, categories and every transaction, oldest
// first.
func (s *Store) ExportAll(ctx context.Context) (Export, error) {
	var e Export
	var err error
	if e.Accounts, err = s.Accounts(ctx); err != nil {
		return e, err
	}
	if e.Categories, err = s.Categories(ctx); err != nil {
		return e, err
	}
	accountNames, err := s.accountNames(ctx)
	if err != nil {
		return e, err
	}
	categoryNames := make(map[int64]string, len(e.Categories))
	for _, c := range e.Categories {
		categoryNames[c.ID] = c.FullName
	}

	tags := map[int64][]string{}
	err = func() error {
		rows, err := s.db.QueryContext(ctx, `
		SELECT tt.transaction_id, g.name FROM transaction_tags tt JOIN tags g ON g.id = tt.tag_id
		ORDER BY tt.transaction_id, g.name COLLATE NOCASE`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				return err
			}
			tags[id] = append(tags[id], name)
		}
		return rows.Err()
	}()
	if err != nil {
		return e, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.date, t.payee, t.memo, t.check_number, t.kind, t.hidden_from_reports, t.tax_deductible,
		       p.account_id, p.category_id, p.amount, p.memo, p.status
		FROM transactions t LEFT JOIN postings p ON p.transaction_id = t.id
		ORDER BY t.date, t.id, p.id`)
	if err != nil {
		return e, err
	}
	defer rows.Close()
	e.Transactions = []ExportTransaction{}
	for rows.Next() {
		var t ExportTransaction
		var acct, cat sql.NullInt64
		var amount sql.NullInt64
		var pmemo, status sql.NullString
		if err := rows.Scan(&t.ID, &t.Date, &t.Payee, &t.Memo, &t.CheckNumber, &t.Kind, &t.Hidden, &t.TaxDeductible,
			&acct, &cat, &amount, &pmemo, &status); err != nil {
			return e, err
		}
		n := len(e.Transactions)
		if n == 0 || e.Transactions[n-1].ID != t.ID {
			t.Tags = tags[t.ID]
			if t.Tags == nil {
				t.Tags = []string{}
			}
			t.Postings = []ExportPosting{}
			e.Transactions = append(e.Transactions, t)
			n++
		}
		if !amount.Valid {
			continue
		}
		p := ExportPosting{Amount: amount.Int64, Memo: pmemo.String}
		if acct.Valid {
			p.Account, p.Status = accountNames[acct.Int64], status.String
		}
		if cat.Valid {
			p.Category = categoryNames[cat.Int64]
		}
		e.Transactions[n-1].Postings = append(e.Transactions[n-1].Postings, p)
	}
	return e, rows.Err()
}
