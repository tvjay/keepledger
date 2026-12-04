// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"database/sql"
	"time"
)

// RegisterRow is one line of an account register: a posting to the
// account, with the balance after it.
type RegisterRow struct {
	TransactionID int64    `json:"transaction_id"`
	PostingID     int64    `json:"posting_id"`
	Date          string   `json:"date"`
	CheckNumber   string   `json:"check_number"`
	Payee         string   `json:"payee"`
	Memo          string   `json:"memo"`
	Kind          string   `json:"kind"`
	Hidden        bool     `json:"hidden_from_reports"`
	TaxDeductible bool     `json:"tax_deductible"`
	Status        string   `json:"status"`
	Amount        int64    `json:"amount"`
	Balance       int64    `json:"balance"`
	Counterpart   string   `json:"counterpart"` // category, "[Other account]", or "--Split--"
	Tags          []string `json:"tags"`
	// Categorizable lines can have their category set several at a time
	// (see SetCategory).
	Categorizable bool `json:"categorizable"`
}

// Register is an account with its postings, oldest first.
type Register struct {
	Account Account       `json:"account"`
	Rows    []RegisterRow `json:"rows"`
}

// Register returns the account register for accountID.
func (s *Store) Register(ctx context.Context, accountID int64) (Register, error) {
	acct, err := s.Account(ctx, accountID)
	if err != nil {
		return Register{}, err
	}

	accountNames, err := s.accountNames(ctx)
	if err != nil {
		return Register{}, err
	}
	cats, err := s.Categories(ctx)
	if err != nil {
		return Register{}, err
	}
	categoryNames := make(map[int64]string, len(cats))
	for _, c := range cats {
		categoryNames[c.ID] = c.FullName
	}

	// Every posting of every transaction touching the account, to work out
	// what each register line was paid to or from.
	type line struct {
		id       int64
		account  sql.NullInt64
		category sql.NullInt64
		amount   int64
		memo     string
		status   string
		date     string
		payee    string
		txnMemo  string
		checkNum string
		kind     string
		hidden   bool
		tax      bool
		txnID    int64
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, p.account_id, p.category_id, p.amount, p.memo, p.status,
		       t.date, t.payee, t.memo, t.check_number, t.kind, t.hidden_from_reports, t.tax_deductible, t.id
		FROM postings p JOIN transactions t ON t.id = p.transaction_id
		WHERE p.transaction_id IN (SELECT transaction_id FROM postings WHERE account_id = ?)
		ORDER BY t.date, t.id, p.id`, accountID)
	if err != nil {
		return Register{}, err
	}
	defer rows.Close()
	var lines []line
	byTxn := map[int64][]int{}
	for rows.Next() {
		var l line
		if err := rows.Scan(&l.id, &l.account, &l.category, &l.amount, &l.memo, &l.status,
			&l.date, &l.payee, &l.txnMemo, &l.checkNum, &l.kind, &l.hidden, &l.tax, &l.txnID); err != nil {
			return Register{}, err
		}
		byTxn[l.txnID] = append(byTxn[l.txnID], len(lines))
		lines = append(lines, l)
	}
	if err := rows.Err(); err != nil {
		return Register{}, err
	}

	tags, err := s.tagsByTransaction(ctx, accountID)
	if err != nil {
		return Register{}, err
	}

	reg := Register{Account: acct, Rows: []RegisterRow{}}
	var balance int64
	for _, l := range lines {
		if !l.account.Valid || l.account.Int64 != accountID {
			continue
		}
		balance += l.amount
		memo := l.memo
		if memo == "" {
			memo = l.txnMemo
		}
		var others []line
		for _, i := range byTxn[l.txnID] {
			if lines[i].id != l.id {
				others = append(others, lines[i])
			}
		}
		row := RegisterRow{
			TransactionID: l.txnID,
			PostingID:     l.id,
			Date:          l.date,
			CheckNumber:   l.checkNum,
			Payee:         l.payee,
			Memo:          memo,
			Kind:          l.kind,
			Hidden:        l.hidden,
			TaxDeductible: l.tax,
			Status:        l.status,
			Amount:        l.amount,
			Balance:       balance,
			Tags:          tags[l.txnID],
		}
		row.Categorizable = l.kind == KindNormal && len(others) == 1 && !others[0].account.Valid
		if row.Tags == nil {
			row.Tags = []string{}
		}
		switch {
		case len(others) > 1:
			row.Counterpart = "--Split--"
		case len(others) == 1 && others[0].account.Valid:
			row.Counterpart = "[" + accountNames[others[0].account.Int64] + "]"
		case len(others) == 1 && others[0].category.Valid:
			row.Counterpart = categoryNames[others[0].category.Int64]
		case l.kind == KindOpening:
			row.Counterpart = "Opening Balance"
		default:
			row.Counterpart = "Uncategorized"
		}
		reg.Rows = append(reg.Rows, row)
	}
	return reg, nil
}

func (s *Store) accountNames(ctx context.Context) (map[int64]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name FROM accounts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}

func (s *Store) tagsByTransaction(ctx context.Context, accountID int64) (map[int64][]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT tt.transaction_id, g.name FROM transaction_tags tt JOIN tags g ON g.id = tt.tag_id
		WHERE tt.transaction_id IN (SELECT transaction_id FROM postings WHERE account_id = ?)
		ORDER BY g.name COLLATE NOCASE`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := map[int64][]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		tags[id] = append(tags[id], name)
	}
	return tags, rows.Err()
}

// BalanceRow is an account's balance on a date.
type BalanceRow struct {
	AccountID int64  `json:"account_id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Closed    bool   `json:"closed"`
	Balance   int64  `json:"balance"`
}

// BalancesAsOf returns every account's balance at the end of date.
func (s *Store) BalancesAsOf(ctx context.Context, date string) ([]BalanceRow, error) {
	if !ValidDate(date) {
		return nil, inputErr("date must be YYYY-MM-DD")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, a.name, a.type, a.closed,
		       coalesce(sum(CASE WHEN t.date <= ? THEN p.amount END), 0)
		FROM accounts a
		LEFT JOIN postings p ON p.account_id = a.id
		LEFT JOIN transactions t ON t.id = p.transaction_id
		GROUP BY a.id ORDER BY a.closed, a.name COLLATE NOCASE`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BalanceRow{}
	for rows.Next() {
		var b BalanceRow
		if err := rows.Scan(&b.AccountID, &b.Name, &b.Type, &b.Closed, &b.Balance); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// CategoryTotal is the total for one category over a period. Amount is
// positive for money received (income) or spent (expense); refunds make
// it smaller or negative.
type CategoryTotal struct {
	CategoryID *int64 `json:"category_id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"` // income, expense or uncategorized
	Amount     int64  `json:"amount"`
}

// reportable is the SQL condition (on transactions t) for what income and
// expense reports count: no opening balances, nothing hidden from reports.
const reportable = `t.kind = 'normal' AND t.hidden_from_reports = 0`

// CategoryTotals totals income and expense by category for transactions
// dated from..to inclusive. Opening balances and transactions hidden from
// reports are left out.
func (s *Store) CategoryTotals(ctx context.Context, from, to string) ([]CategoryTotal, error) {
	if !ValidDate(from) || !ValidDate(to) {
		return nil, inputErr("dates must be YYYY-MM-DD")
	}
	cats, err := s.Categories(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.category_id, sum(p.amount)
		FROM postings p JOIN transactions t ON t.id = p.transaction_id
		WHERE t.date BETWEEN ? AND ? AND `+reportable+`
		  AND p.account_id IS NULL
		GROUP BY p.category_id`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sums := map[int64]int64{}
	var uncategorized int64
	for rows.Next() {
		var id sql.NullInt64
		var sum int64
		if err := rows.Scan(&id, &sum); err != nil {
			return nil, err
		}
		if id.Valid {
			sums[id.Int64] = sum
		} else {
			uncategorized = sum
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := []CategoryTotal{}
	for _, c := range cats {
		sum, ok := sums[c.ID]
		if !ok {
			continue
		}
		if c.Kind == KindIncome {
			sum = -sum
		}
		id := c.ID
		out = append(out, CategoryTotal{CategoryID: &id, Name: c.FullName, Kind: c.Kind, Amount: sum})
	}
	if uncategorized != 0 {
		out = append(out, CategoryTotal{Name: "Uncategorized", Kind: "uncategorized", Amount: uncategorized})
	}
	return out, nil
}

// TrendPoint is one calendar month: income and expenses during it (as in
// CategoryTotals) and net worth at its end.
type TrendPoint struct {
	Month    string `json:"month"` // YYYY-MM
	Income   int64  `json:"income"`
	Expenses int64  `json:"expenses"`
	NetWorth int64  `json:"net_worth"`
}

// Trends returns the last `months` calendar months up to and including the
// month of `through` (YYYY-MM-DD), oldest first.
func (s *Store) Trends(ctx context.Context, months int, through string) ([]TrendPoint, error) {
	if months < 1 || months > 120 {
		return nil, inputErr("months must be between 1 and 120")
	}
	end, err := time.Parse(dateFormat, through)
	if err != nil {
		return nil, inputErr("date must be YYYY-MM-DD")
	}
	last := time.Date(end.Year(), end.Month(), 1, 0, 0, 0, 0, time.UTC)
	first := last.AddDate(0, -(months - 1), 0)
	points := make([]TrendPoint, months)
	index := map[string]int{}
	for i := range points {
		m := first.AddDate(0, i, 0).Format("2006-01")
		points[i].Month = m
		index[m] = i
	}
	from := first.Format(dateFormat)
	to := last.AddDate(0, 1, -1).Format(dateFormat)

	// Income and expenses by month, with the same rules as CategoryTotals.
	rows, err := s.db.QueryContext(ctx, `
		SELECT substr(t.date, 1, 7), coalesce(c.kind, 'uncategorized'), sum(p.amount)
		FROM postings p
		JOIN transactions t ON t.id = p.transaction_id
		LEFT JOIN categories c ON c.id = p.category_id
		WHERE t.date BETWEEN ? AND ? AND `+reportable+`
		  AND p.account_id IS NULL
		GROUP BY 1, 2`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var month, kind string
		var sum int64
		if err := rows.Scan(&month, &kind, &sum); err != nil {
			return nil, err
		}
		i, ok := index[month]
		if !ok {
			continue
		}
		if kind == KindIncome {
			points[i].Income += -sum
		} else {
			points[i].Expenses += sum
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Net worth: everything before the first month, then each month's
	// change in account balances.
	var running int64
	if err := s.db.QueryRowContext(ctx, `
		SELECT coalesce(sum(p.amount), 0) FROM postings p JOIN transactions t ON t.id = p.transaction_id
		WHERE p.account_id IS NOT NULL AND t.date < ?`, from).Scan(&running); err != nil {
		return nil, err
	}
	change := make([]int64, months)
	rows2, err := s.db.QueryContext(ctx, `
		SELECT substr(t.date, 1, 7), sum(p.amount) FROM postings p JOIN transactions t ON t.id = p.transaction_id
		WHERE p.account_id IS NOT NULL AND t.date BETWEEN ? AND ?
		GROUP BY 1`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows2.Close()
	for rows2.Next() {
		var month string
		var sum int64
		if err := rows2.Scan(&month, &sum); err != nil {
			return nil, err
		}
		if i, ok := index[month]; ok {
			change[i] = sum
		}
	}
	if err := rows2.Err(); err != nil {
		return nil, err
	}
	for i := range points {
		running += change[i]
		points[i].NetWorth = running
	}
	return points, nil
}
