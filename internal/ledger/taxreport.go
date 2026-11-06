// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"time"
)

// TaxDeduction is one category line of a tax-deductible transaction.
type TaxDeduction struct {
	TransactionID int64  `json:"transaction_id"`
	Date          string `json:"date"`
	Payee         string `json:"payee"`
	Memo          string `json:"memo"`     // the line's memo, or the transaction's
	Accounts      string `json:"accounts"` // the account(s) the money moved through
	Amount        int64  `json:"amount"`   // positive for spending
}

// TaxDeductionGroup is a category's deductible lines and their total.
type TaxDeductionGroup struct {
	CategoryID *int64         `json:"category_id"` // nil for uncategorized
	Category   string         `json:"category"`
	Total      int64          `json:"total"`
	Items      []TaxDeduction `json:"items"`
}

// TaxDeductionReport lists a year's tax-deductible transactions by category.
type TaxDeductionReport struct {
	Year   int                 `json:"year"`
	Years  []int               `json:"years"` // years to choose from, newest first
	Groups []TaxDeductionGroup `json:"groups"`
	Total  int64               `json:"total"`
}

// TaxDeductions reports the tax-deductible transactions dated in year,
// grouped by category. Of each transaction, only the deductible lines
// count: those in tax-deductible categories when it has any (a paycheck
// split shows its tax lines, not the salary), otherwise its non-income
// category lines (a transaction marked deductible by hand). Like the other
// reports it leaves out opening balances and transactions hidden from
// reports. year 0 means the latest year with deductions, or this year if
// there are none.
func (s *Store) TaxDeductions(ctx context.Context, year int) (TaxDeductionReport, error) {
	years, err := s.deductionYears(ctx)
	if err != nil {
		return TaxDeductionReport{}, err
	}
	thisYear := time.Now().Year()
	if year == 0 {
		year = thisYear
		if len(years) > 0 {
			year = years[0]
		}
	}
	if year < 1900 || year > 9999 {
		return TaxDeductionReport{}, inputErr("year must be between 1900 and 9999")
	}
	for _, y := range []int{thisYear, year} {
		if !slices.Contains(years, y) {
			years = append(years, y)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(years)))

	cats, err := listCategories(ctx, s.db)
	if err != nil {
		return TaxDeductionReport{}, err
	}
	byID := map[int64]Category{}
	for _, c := range cats {
		byID[c.ID] = c
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.date, t.payee, coalesce(nullif(p.memo, ''), t.memo), p.category_id, p.amount,
			coalesce((SELECT group_concat(a.name, ', ') FROM postings p2 JOIN accounts a ON a.id = p2.account_id
				WHERE p2.transaction_id = t.id), '')
		FROM transactions t JOIN postings p ON p.transaction_id = t.id
		WHERE t.tax_deductible = 1 AND `+reportable+`
		  AND p.account_id IS NULL AND substr(t.date, 1, 4) = ?
		ORDER BY t.date, t.id, p.id`, strconv.Itoa(year))
	if err != nil {
		return TaxDeductionReport{}, err
	}
	defer rows.Close()

	type line struct {
		d     TaxDeduction
		catID *int64
	}
	var lines []line
	for rows.Next() {
		var l line
		if err := rows.Scan(&l.d.TransactionID, &l.d.Date, &l.d.Payee, &l.d.Memo, &l.catID, &l.d.Amount, &l.d.Accounts); err != nil {
			return TaxDeductionReport{}, err
		}
		lines = append(lines, l)
	}
	if err := rows.Err(); err != nil {
		return TaxDeductionReport{}, err
	}

	// Which lines of each transaction count (lines arrive grouped by
	// transaction).
	deductibleCat := func(id *int64) bool { return id != nil && byID[*id].TaxDeductible }
	var counted []line
	for i := 0; i < len(lines); {
		j := i
		hasDeductible := false
		for ; j < len(lines) && lines[j].d.TransactionID == lines[i].d.TransactionID; j++ {
			hasDeductible = hasDeductible || deductibleCat(lines[j].catID)
		}
		for _, l := range lines[i:j] {
			if hasDeductible && deductibleCat(l.catID) ||
				!hasDeductible && (l.catID == nil || byID[*l.catID].Kind != KindIncome) {
				counted = append(counted, l)
			}
		}
		i = j
	}

	byCategory := map[int64]*TaxDeductionGroup{}
	var uncategorized *TaxDeductionGroup
	out := TaxDeductionReport{Year: year, Years: years, Groups: []TaxDeductionGroup{}}
	for _, l := range counted {
		d, catID := l.d, l.catID
		var g *TaxDeductionGroup
		if catID == nil {
			if uncategorized == nil {
				uncategorized = &TaxDeductionGroup{Category: "Uncategorized"}
			}
			g = uncategorized
		} else {
			if byCategory[*catID] == nil {
				id := *catID
				byCategory[id] = &TaxDeductionGroup{CategoryID: &id, Category: byID[id].FullName}
			}
			g = byCategory[*catID]
		}
		g.Items = append(g.Items, d)
		g.Total += d.Amount
		out.Total += d.Amount
	}
	for _, g := range byCategory {
		out.Groups = append(out.Groups, *g)
	}
	sort.Slice(out.Groups, func(i, j int) bool { return out.Groups[i].Category < out.Groups[j].Category })
	if uncategorized != nil {
		out.Groups = append(out.Groups, *uncategorized)
	}
	return out, nil
}

// deductionYears returns the years that have tax-deductible transactions,
// newest first.
func (s *Store) deductionYears(ctx context.Context) ([]int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT CAST(substr(t.date, 1, 4) AS INTEGER) FROM transactions t
		WHERE t.tax_deductible = 1 AND `+reportable+` ORDER BY 1 DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	years := []int{}
	for rows.Next() {
		var y int
		if err := rows.Scan(&y); err != nil {
			return nil, err
		}
		years = append(years, y)
	}
	return years, rows.Err()
}
