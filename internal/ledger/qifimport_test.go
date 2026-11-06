// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/tvjay/keepledger/internal/qif"
)

func parseSample(t *testing.T) *qif.File {
	t.Helper()
	f, err := os.Open("../qif/testdata/sample.qif")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	q, err := qif.Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestImportQIF(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	opts := ImportOptions{Filename: "sample.qif", SHA256: "abc"}

	// A dry run reports everything and changes nothing.
	dry := opts
	dry.DryRun = true
	preview, err := s.ImportQIF(ctx, actor, parseSample(t), dry)
	if err != nil {
		t.Fatal(err)
	}
	if accts, _ := s.Accounts(ctx); len(accts) != 0 {
		t.Fatalf("dry run created %d accounts", len(accts))
	}

	res, err := s.ImportQIF(ctx, actor, parseSample(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.BatchID == 0 || preview.Transactions != res.Transactions {
		t.Errorf("preview %d transactions, import %d (batch %d)", preview.Transactions, res.Transactions, res.BatchID)
	}
	// Checking: 5 (incl. opening); Visa: 1. Savings' two are the other
	// halves of Checking's transfers; its $0 opening balance is skipped.
	if res.Transactions != 6 || res.TransfersMerged != 2 || res.OpeningBalances != 1 || res.InvestmentRecordsSkipped != 1 {
		t.Errorf("result %+v", res)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("warnings %v", res.Warnings)
	}
	if got := strings.Join(res.CategoriesCreated, ","); got != "Salary,Auto,Auto:Fuel,Charity,Groceries,Dining" {
		t.Errorf("categories created %s", got)
	}

	want := map[string]struct {
		balance  int64
		verified bool
	}{
		"Checking":  {292000, true},
		"Savings":   {40000, true},
		"Visa":      {-4510, true},
		"Brokerage": {0, false},
	}
	for _, a := range res.Accounts {
		w, ok := want[a.Name]
		if !ok || a.Balance != w.balance || a.Verified != w.verified || a.Imported != a.QIFTotal && w.verified {
			t.Errorf("account %+v", a)
		}
	}
	if unbalanced, _ := s.Unbalanced(ctx); len(unbalanced) != 0 {
		t.Errorf("unbalanced %v", unbalanced)
	}

	// Details: the opening balance, cleared status of each transfer side,
	// tags from classes, tax-deductible categories.
	accts, _ := s.Accounts(ctx)
	ids := map[string]int64{}
	for _, a := range accts {
		ids[a.Name] = a.ID
	}
	chk, _ := s.Register(ctx, ids["Checking"])
	if chk.Rows[0].Kind != KindOpening || chk.Rows[0].Status != StatusReconciled || chk.Rows[0].Date != "1998-01-01" {
		t.Errorf("opening row %+v", chk.Rows[0])
	}
	if chk.Rows[1].Counterpart != "--Split--" || len(chk.Rows[1].Tags) != 1 || chk.Rows[1].Tags[0] != "Vacation" {
		t.Errorf("split row %+v", chk.Rows[1])
	}
	sav, _ := s.Register(ctx, ids["Savings"])
	if len(sav.Rows) != 2 || sav.Rows[0].Status != StatusCleared || sav.Rows[1].Status != StatusUncleared {
		t.Errorf("savings rows %+v", sav.Rows)
	}
	cats, _ := s.Categories(ctx)
	for _, c := range cats {
		if (c.Name == "Charity") != c.TaxDeductible {
			t.Errorf("category %s tax deductible = %v", c.FullName, c.TaxDeductible)
		}
		if c.Name == "Salary" && c.Kind != KindIncome || c.Name == "Dining" && c.Kind != KindExpense {
			t.Errorf("category %s kind %s", c.FullName, c.Kind)
		}
	}

	// The same file can't be imported twice.
	if _, err := s.ImportQIF(ctx, actor, parseSample(t), opts); err == nil {
		t.Error("imported the same file twice")
	}

	// Undo removes everything, after which the file can be imported again.
	counts, err := s.UndoImport(ctx, actor, res.BatchID)
	if err != nil {
		t.Fatal(err)
	}
	if counts["transactions"] != 6 || counts["accounts"] != 4 || counts["categories"] != 6 {
		t.Errorf("undo counts %v", counts)
	}
	if accts, _ := s.Accounts(ctx); len(accts) != 0 {
		t.Errorf("%d accounts left after undo", len(accts))
	}
	if _, err := s.ImportQIF(ctx, actor, parseSample(t), opts); err != nil {
		t.Errorf("re-import after undo: %v", err)
	}
}

func TestImportIntoExistingAccount(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	existing := mustAccount(t, s, "checking", "checking", 0) // matched case-insensitively
	res, err := s.ImportQIF(ctx, actor, parseSample(t), ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range res.Accounts {
		if strings.EqualFold(a.Name, "Checking") && a.New {
			t.Errorf("existing account not reused: %+v", a)
		}
	}
	got, _ := s.Account(ctx, existing.ID)
	if got.Balance != 292000 {
		t.Errorf("balance %d", got.Balance)
	}
}

// A file that lists Savings but only exports Checking's register (Quicken's
// export of one account): Savings is flagged as not exported.
func TestImportFlagsAccountsNotExported(t *testing.T) {
	s, _ := newStore(t)
	q, err := qif.Parse(strings.NewReader(`!Option:AutoSwitch
!Account
NChecking
TBank
^
NSavings
TBank
^
NEmpty
TBank
^
!Clear:AutoSwitch
!Account
NChecking
TBank
^
!Type:Bank
D01/02/2026
T-100.00
PMove to savings
L[Savings]
^
`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.ImportQIF(context.Background(), actor, q, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ImportAccount{}
	for _, a := range res.Accounts {
		got[a.Name] = a
	}
	if a := got["Savings"]; !a.NotExported || a.Verified || a.Imported != 10000 {
		t.Errorf("Savings: %+v", a)
	}
	if a := got["Checking"]; a.NotExported || !a.Verified {
		t.Errorf("Checking: %+v", a)
	}
	// Listed with no activity at all: nothing is missing.
	if a := got["Empty"]; a.NotExported || !a.Verified {
		t.Errorf("Empty: %+v", a)
	}
}

func TestImportSkipUnusedCategories(t *testing.T) {
	// Like a real Quicken list: an old Utilities:Natural Gas that nothing
	// uses next to the Natural Gas that is used, plus an unused tree.
	const file = `!Option:AutoSwitch
!Account
NChecking
TBank
^
!Clear:AutoSwitch
!Type:Cat
NSalary
I
^
NBills
E
^
NBills:Natural Gas
E
^
NBills:Utilities
E
^
NBills:Utilities:Natural Gas
E
^
NOld
E
^
NOld:Sub
E
^
!Account
NChecking
TBank
^
!Type:Bank
D01/02/2026
T2500.00
PPaycheck
LSalary
^
D01/03/2026
T-80.00
PGas company
LBills:Natural Gas
^
`
	parse := func() *qif.File {
		q, err := qif.Parse(strings.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	s, _ := newStore(t)
	ctx := context.Background()
	res, err := s.ImportQIF(ctx, actor, parse(), ImportOptions{SkipUnusedCategories: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(res.CategoriesCreated, ","); got != "Salary,Bills,Bills:Natural Gas" {
		t.Errorf("categories created %s", got)
	}
	if res.UnusedCategoriesSkipped != 4 {
		t.Errorf("skipped %d, want 4", res.UnusedCategoriesSkipped)
	}
	// The category list still sets the kind of those it creates.
	cats, _ := s.Categories(ctx)
	for _, c := range cats {
		if c.FullName == "Salary" && c.Kind != KindIncome {
			t.Errorf("Salary kind %q", c.Kind)
		}
	}
	// Without the option, everything in the list comes over.
	s2, _ := newStore(t)
	all, err := s2.ImportQIF(ctx, actor, parse(), ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if all.UnusedCategoriesSkipped != 0 || len(all.CategoriesCreated) != 7 {
		t.Errorf("without the option: %v (skipped %d)", all.CategoriesCreated, all.UnusedCategoriesSkipped)
	}
}

// Transactions in a category Quicken marks tax-related come in marked tax
// deductible, so they appear in the tax deduction report.
func TestImportMarksTaxDeductible(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	if _, err := s.ImportQIF(ctx, actor, parseSample(t), ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	r, err := s.TaxDeductions(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Groups) != 1 || r.Groups[0].Category != "Charity" || len(r.Groups[0].Items) == 0 {
		t.Errorf("deductions after import: %+v", r.Groups)
	}
}
