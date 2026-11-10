// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"fmt"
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

// Quicken editions that export one account per file: importing the files
// together must give the same result as one export of every account, with
// each transfer merged instead of imported from both sides.
func TestImportPerAccountFiles(t *testing.T) {
	ctx := context.Background()
	whole := parseSample(t)
	var files []qif.Named
	for _, a := range whole.Accounts {
		f := &qif.File{Categories: whole.Categories, Classes: whole.Classes}
		for _, b := range whole.Accounts {
			copyB := &qif.Account{Name: b.Name, Type: b.Type}
			if b.Name == a.Name {
				copyB.Transactions = b.Transactions
				copyB.InvestmentRecords = b.InvestmentRecords
			}
			f.Accounts = append(f.Accounts, copyB)
		}
		files = append(files, qif.Named{Name: a.Name + ".QIF", File: f})
	}
	merged, err := qif.Merge(files)
	if err != nil {
		t.Fatal(err)
	}

	s1, _ := newStore(t)
	want, err := s1.ImportQIF(ctx, actor, parseSample(t), ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := newStore(t)
	got, err := s2.ImportQIF(ctx, actor, merged, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Transactions != want.Transactions || got.TransfersMerged != want.TransfersMerged || got.TransfersMerged == 0 {
		t.Errorf("per-account files: %d transactions, %d transfers merged; one file: %d, %d",
			got.Transactions, got.TransfersMerged, want.Transactions, want.TransfersMerged)
	}
	balances := func(r *ImportResult) map[string]int64 {
		m := map[string]int64{}
		for _, a := range r.Accounts {
			m[a.Name] = a.Balance
			if !a.Investment && !a.Verified {
				t.Errorf("%s not verified: %+v", a.Name, a)
			}
		}
		return m
	}
	if g, w := balances(got), balances(want); fmt.Sprint(g) != fmt.Sprint(w) {
		t.Errorf("balances %v, want %v", g, w)
	}

	// The same account's transactions in two files would import twice.
	if _, err := qif.Merge(append(files, qif.Named{Name: "again.QIF", File: files[0].File})); err == nil {
		t.Error("merged two files holding the same account's transactions")
	}
}

// A register exported without its account record takes the file's name.
func TestMergeNamesUnnamedAccount(t *testing.T) {
	f, err := qif.Parse(strings.NewReader("!Type:Bank\nD01/02/2026\nT-5.00\nPCoffee\n^\n"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := qif.Merge([]qif.Named{{Name: `C:\exports\Haley's Checking.QIF`, File: f}})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Accounts) != 1 || m.Accounts[0].Name != "Haley's Checking" || len(m.Accounts[0].Transactions) != 1 {
		t.Errorf("accounts %+v", m.Accounts)
	}
}

// Quicken can date a transfer's two records differently (one side's date
// edited, or bank matching moved it). Within a few days, the two records
// are still one transfer; far apart, they are left as two.
func TestImportTransferDatedDifferently(t *testing.T) {
	file := func(name, txns string) qif.Named {
		f, err := qif.Parse(strings.NewReader("!Account\nN" + name + "\nTBank\n^\n!Type:Bank\n" + txns))
		if err != nil {
			t.Fatal(err)
		}
		return qif.Named{Name: name + ".QIF", File: f}
	}
	merged, err := qif.Merge([]qif.Named{
		file("Checking", "D03/17/2023\nT-37.00\nL[Haley]\n^\nD06/01/2023\nT-50.00\nL[Haley]\n^\n"),
		file("Haley", "D03/20/2023\nT37.00\nL[Checking]\n^\nD06/16/2023\nT50.00\nL[Checking]\n^\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newStore(t)
	res, err := s.ImportQIF(context.Background(), actor, merged, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// $37 three days apart: one transfer. $50 fifteen days apart: two.
	if res.Transactions != 3 || res.TransfersMerged != 1 {
		t.Errorf("transactions %d, merged %d; want 3 and 1", res.Transactions, res.TransfersMerged)
	}
	// The merged transfer keeps the date of the account the money left.
	var warned bool
	for _, w := range res.Warnings {
		warned = warned || strings.Contains(w, "$37.00") && strings.Contains(w, "2023-03-20") &&
			strings.HasSuffix(w, "imported once, dated 2023-03-17")
	}
	if !warned {
		t.Errorf("no warning about the $37.00 transfer: %v", res.Warnings)
	}
	// $37 once, plus the $50 from both sides.
	for _, a := range res.Accounts {
		if a.Name == "Checking" && a.Balance != -13700 || a.Name == "Haley" && a.Balance != 13700 {
			t.Errorf("%s balance %d", a.Name, a.Balance)
		}
	}
}
