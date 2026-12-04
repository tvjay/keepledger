// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"database/sql"
	"errors"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/db"
)

var actor = audit.Actor{UserID: 0, Username: "test"}

func newStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return NewStore(d), d
}

func id(v int64) *int64 { return &v }

func mustAccount(t *testing.T, s *Store, name, typ string, opening int64) Account {
	t.Helper()
	a, err := s.CreateAccount(context.Background(), actor, Account{Name: name, Type: typ}, opening, "2026-01-01")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func mustCategory(t *testing.T, s *Store, name, kind string, parent *int64) Category {
	t.Helper()
	c, err := s.CreateCategory(context.Background(), actor, Category{Name: name, Kind: kind, ParentID: parent})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestOpeningBalance(t *testing.T) {
	s, _ := newStore(t)
	a := mustAccount(t, s, "Checking", "checking", 125000)
	if a.Balance != 125000 || a.ClearedBalance != 125000 {
		t.Fatalf("balance %d cleared %d", a.Balance, a.ClearedBalance)
	}
	reg, err := s.Register(context.Background(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Rows) != 1 || reg.Rows[0].Counterpart != "Opening Balance" || reg.Rows[0].Kind != KindOpening {
		t.Fatalf("register %+v", reg.Rows)
	}
	// Opening balances are not income.
	totals, err := s.CategoryTotals(context.Background(), "2026-01-01", "2026-12-31")
	if err != nil || len(totals) != 0 {
		t.Fatalf("totals %+v, %v", totals, err)
	}
}

func TestTransactionValidation(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	chk := mustAccount(t, s, "Checking", "checking", 0)
	food := mustCategory(t, s, "Food", KindExpense, nil)

	bad := []Transaction{
		{Date: "2026-13-01", Postings: []Posting{{AccountID: &chk.ID, Amount: -1}, {CategoryID: &food.ID, Amount: 1}}},
		{Date: "2026-02-01", Postings: []Posting{{AccountID: &chk.ID, Amount: -1}, {CategoryID: &food.ID, Amount: 2}}},
		{Date: "2026-02-01", Postings: []Posting{{AccountID: &chk.ID, Amount: 0}}},
		{Date: "2026-02-01", Postings: []Posting{{CategoryID: &food.ID, Amount: -1}, {Amount: 1}}},
		{Date: "2026-02-01", Postings: []Posting{{AccountID: id(999), Amount: -1}, {CategoryID: &food.ID, Amount: 1}}},
		{Date: "2026-02-01", Postings: []Posting{{AccountID: &chk.ID, CategoryID: &food.ID, Amount: 0}, {Amount: 0}}},
	}
	for i, txn := range bad {
		_, err := s.CreateTransaction(ctx, actor, txn)
		var ie *InputError
		if !errors.As(err, &ie) {
			t.Errorf("case %d: got %v, want an InputError", i, err)
		}
	}
}

func TestSplitTransferAndRegister(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	chk := mustAccount(t, s, "Checking", "checking", 100000)
	sav := mustAccount(t, s, "Savings", "savings", 0)
	auto := mustCategory(t, s, "Auto", KindExpense, nil)
	fuel := mustCategory(t, s, "Fuel", KindIncome, &auto.ID) // kind is taken from the parent
	if fuel.Kind != KindExpense || fuel.FullName != "Auto:Fuel" {
		t.Fatalf("subcategory %+v", fuel)
	}
	food := mustCategory(t, s, "Food", KindExpense, nil)
	salary := mustCategory(t, s, "Salary", KindIncome, nil)

	// Split purchase.
	split, err := s.CreateTransaction(ctx, actor, Transaction{
		Date: "2026-02-03", Payee: "Kroger", Tags: []string{"trip", "Trip", " "},
		Postings: []Posting{
			{AccountID: &chk.ID, Amount: -8000, Status: StatusCleared},
			{CategoryID: &fuel.ID, Amount: 3000},
			{CategoryID: &food.ID, Amount: 5000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(split.Tags) != 1 {
		t.Errorf("tags not de-duplicated: %v", split.Tags)
	}
	// Transfer.
	if _, err := s.CreateTransaction(ctx, actor, Transaction{
		Date: "2026-02-02",
		Postings: []Posting{
			{AccountID: &chk.ID, Amount: -20000},
			{AccountID: &sav.ID, Amount: 20000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Paycheck.
	if _, err := s.CreateTransaction(ctx, actor, Transaction{
		Date: "2026-02-15", Payee: "Employer",
		Postings: []Posting{
			{AccountID: &chk.ID, Amount: 300000},
			{CategoryID: &salary.ID, Amount: -300000},
		},
	}); err != nil {
		t.Fatal(err)
	}

	reg, err := s.Register(ctx, chk.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		counterpart string
		balance     int64
	}{
		{"Opening Balance", 100000},
		{"[Savings]", 80000},
		{"--Split--", 72000},
		{"Salary", 372000},
	}
	if len(reg.Rows) != len(want) {
		t.Fatalf("register has %d rows, want %d", len(reg.Rows), len(want))
	}
	for i, w := range want {
		if reg.Rows[i].Counterpart != w.counterpart || reg.Rows[i].Balance != w.balance {
			t.Errorf("row %d: %q %d, want %q %d", i, reg.Rows[i].Counterpart, reg.Rows[i].Balance, w.counterpart, w.balance)
		}
	}
	if reg.Account.Balance != 372000 {
		t.Errorf("account balance %d", reg.Account.Balance)
	}
	if reg.Account.ClearedBalance != 92000 { // opening + cleared split
		t.Errorf("cleared balance %d", reg.Account.ClearedBalance)
	}

	savReg, _ := s.Register(ctx, sav.ID)
	if len(savReg.Rows) != 1 || savReg.Rows[0].Counterpart != "[Checking]" {
		t.Errorf("savings register %+v", savReg.Rows)
	}

	totals, err := s.CategoryTotals(ctx, "2026-02-01", "2026-02-28")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, tt := range totals {
		got[tt.Name] = tt.Amount
	}
	if got["Auto:Fuel"] != 3000 || got["Food"] != 5000 || got["Salary"] != 300000 {
		t.Errorf("category totals %v", got)
	}

	bal, err := s.BalancesAsOf(ctx, "2026-02-02")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bal {
		if b.Name == "Checking" && b.Balance != 80000 {
			t.Errorf("checking as of 2026-02-02 = %d", b.Balance)
		}
	}

	// Categories in use, or with a subcategory in use, can't be deleted.
	if _, err := s.DeleteCategory(ctx, actor, food.ID); err == nil {
		t.Error("deleted a category in use")
	}
	if _, err := s.DeleteCategory(ctx, actor, auto.ID); err == nil || !strings.Contains(err.Error(), "Auto:Fuel") {
		t.Errorf("deleted a category whose subcategory is in use, or didn't name it: %v", err)
	}
	// Accounts with history can't be deleted.
	if err := s.DeleteAccount(ctx, actor, chk.ID); err == nil {
		t.Error("deleted an account with transactions")
	}
	// A category can't become its own ancestor.
	auto.ParentID = &fuel.ID
	if _, err := s.UpdateCategory(ctx, actor, auto); err == nil {
		t.Error("made a category its own grandchild")
	}
}

func TestUpdateDeleteAndAudit(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	chk := mustAccount(t, s, "Checking", "checking", 0)
	food := mustCategory(t, s, "Food", KindExpense, nil)
	txn, err := s.CreateTransaction(ctx, actor, Transaction{
		Date: "2026-03-01", Payee: "Cafe",
		Postings: []Posting{{AccountID: &chk.ID, Amount: -500}, {CategoryID: &food.ID, Amount: 500}},
	})
	if err != nil {
		t.Fatal(err)
	}
	txn.Payee = "Corner Cafe"
	txn.Postings = []Posting{{AccountID: &chk.ID, Amount: -650}, {CategoryID: &food.ID, Amount: 650}}
	if _, err := s.UpdateTransaction(ctx, actor, txn); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Transaction(ctx, txn.ID)
	if got.Payee != "Corner Cafe" || got.Postings[0].Amount != -650 {
		t.Fatalf("after update: %+v", got)
	}
	if err := s.SetPostingStatus(ctx, actor, got.Postings[0].ID, StatusCleared); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPostingStatus(ctx, actor, got.Postings[1].ID, StatusCleared); err == nil {
		t.Error("set status on a category line")
	}
	if err := s.DeleteTransaction(ctx, actor, txn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transaction(ctx, txn.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted transaction still found: %v", err)
	}

	entries, err := audit.List(ctx, d, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, e := range entries {
		if e.Entity == "transaction" || e.Entity == "posting" {
			actions = append(actions, e.Action)
		}
	}
	want := []string{"delete", "set_status", "update", "create"}
	if len(actions) != len(want) {
		t.Fatalf("audit actions %v, want %v", actions, want)
	}
	for i := range want {
		if actions[i] != want[i] {
			t.Fatalf("audit actions %v, want %v", actions, want)
		}
	}
}

// TestRandomLedgerBalances is a property test: after many random
// transactions, every transaction balances and each account's balance
// equals the sum of the amounts the test put into it.
func TestRandomLedgerBalances(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	r := rand.New(rand.NewPCG(1, 2))

	var accounts []Account
	expected := map[int64]int64{}
	for i, typ := range []string{"checking", "savings", "credit_card", "cash"} {
		opening := r.Int64N(1_000_000) - 200_000
		a := mustAccount(t, s, typ+string(rune('A'+i)), typ, opening)
		accounts = append(accounts, a)
		expected[a.ID] = opening
	}
	var cats []Category
	for _, name := range []string{"Food", "Rent", "Fun"} {
		cats = append(cats, mustCategory(t, s, name, KindExpense, nil))
	}

	for n := 0; n < 300; n++ {
		lines := 2 + r.IntN(4)
		var postings []Posting
		var sum int64
		for i := 0; i < lines-1; i++ {
			amt := r.Int64N(2_000_000) - 1_000_000
			sum += amt
			switch r.IntN(3) {
			case 0:
				a := accounts[r.IntN(len(accounts))]
				postings = append(postings, Posting{AccountID: &a.ID, Amount: amt})
				expected[a.ID] += amt
			case 1:
				c := cats[r.IntN(len(cats))]
				postings = append(postings, Posting{CategoryID: &c.ID, Amount: amt})
			default:
				postings = append(postings, Posting{Amount: amt})
			}
		}
		// The last line is always an account, and balances the rest.
		a := accounts[r.IntN(len(accounts))]
		postings = append(postings, Posting{AccountID: &a.ID, Amount: -sum})
		expected[a.ID] += -sum
		if _, err := s.CreateTransaction(ctx, actor, Transaction{Date: "2026-04-01", Postings: postings}); err != nil {
			t.Fatalf("transaction %d: %v", n, err)
		}
	}

	unbalanced, err := s.Unbalanced(ctx)
	if err != nil || len(unbalanced) != 0 {
		t.Fatalf("unbalanced transactions %v, %v", unbalanced, err)
	}
	all, err := s.Accounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if a.Balance != expected[a.ID] {
			t.Errorf("%s balance %d, want %d", a.Name, a.Balance, expected[a.ID])
		}
		reg, err := s.Register(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(reg.Rows); n > 0 && reg.Rows[n-1].Balance != a.Balance {
			t.Errorf("%s register ends at %d, balance %d", a.Name, reg.Rows[n-1].Balance, a.Balance)
		}
	}
}

// A reimbursed purchase hidden from reports stays out of income and
// expense totals but still moves the account balance.
func TestHiddenFromReports(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	chk := mustAccount(t, s, "Checking", "checking", 0)
	travel := mustCategory(t, s, "Travel", KindExpense, nil)
	other := mustCategory(t, s, "Other Income", KindIncome, nil)

	trip, err := s.CreateTransaction(ctx, actor, Transaction{
		Date: "2026-06-01", Payee: "Airline", HiddenFromReports: true,
		Postings: []Posting{{AccountID: &chk.ID, Amount: -40000}, {CategoryID: &travel.ID, Amount: 40000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !trip.HiddenFromReports {
		t.Fatal("hidden flag not saved")
	}
	if _, err := s.CreateTransaction(ctx, actor, Transaction{
		Date: "2026-06-20", Payee: "Employer reimbursement", HiddenFromReports: true,
		Postings: []Posting{{AccountID: &chk.ID, Amount: 40000}, {CategoryID: &other.ID, Amount: -40000}},
	}); err != nil {
		t.Fatal(err)
	}
	totals, err := s.CategoryTotals(ctx, "2026-01-01", "2026-12-31")
	if err != nil || len(totals) != 0 {
		t.Fatalf("hidden transactions in totals: %+v, %v", totals, err)
	}
	bal, _ := s.BalancesAsOf(ctx, "2026-06-10")
	if bal[0].Balance != -40000 {
		t.Errorf("balance on 2026-06-10 = %d, want -40000 (hidden still counts)", bal[0].Balance)
	}
	reg, _ := s.Register(ctx, chk.ID)
	if len(reg.Rows) != 2 || !reg.Rows[0].Hidden {
		t.Errorf("register rows %+v", reg.Rows)
	}

	// Unhiding brings it back into reports.
	trip.HiddenFromReports = false
	if _, err := s.UpdateTransaction(ctx, actor, trip); err != nil {
		t.Fatal(err)
	}
	totals, _ = s.CategoryTotals(ctx, "2026-01-01", "2026-12-31")
	if len(totals) != 1 || totals[0].Amount != 40000 {
		t.Errorf("after unhiding: %+v", totals)
	}
}

func TestTaxDeductible(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	chk := mustAccount(t, s, "Checking", "checking", 0)
	charity := mustCategory(t, s, "Charity", KindExpense, nil)

	gift, err := s.CreateTransaction(ctx, actor, Transaction{
		Date: "2026-03-01", Payee: "Food Bank", TaxDeductible: true,
		Postings: []Posting{{AccountID: &chk.ID, Amount: -10000}, {CategoryID: &charity.ID, Amount: 10000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Transaction(ctx, gift.ID); !got.TaxDeductible {
		t.Fatal("tax deductible flag not saved")
	}
	reg, _ := s.Register(ctx, chk.ID)
	if len(reg.Rows) != 1 || !reg.Rows[0].TaxDeductible {
		t.Errorf("register rows %+v", reg.Rows)
	}
	// Deductible transactions are ordinary expenses in reports.
	totals, _ := s.CategoryTotals(ctx, "2026-01-01", "2026-12-31")
	if len(totals) != 1 || totals[0].Amount != 10000 {
		t.Errorf("totals %+v", totals)
	}
	gift.TaxDeductible = false
	if _, err := s.UpdateTransaction(ctx, actor, gift); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Transaction(ctx, gift.ID); got.TaxDeductible {
		t.Error("tax deductible flag not cleared")
	}
}

func TestCategoryTaxDeductible(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	c, err := s.CreateCategory(ctx, actor, Category{Name: "Charity", Kind: KindExpense, TaxDeductible: true})
	if err != nil {
		t.Fatal(err)
	}
	if !c.TaxDeductible {
		t.Fatal("category tax deductible flag not saved")
	}
	c.TaxDeductible = false
	if c, err = s.UpdateCategory(ctx, actor, c); err != nil || c.TaxDeductible {
		t.Fatalf("after update: %+v, %v", c, err)
	}
}

func TestCategoryTaxDeductibleMarksExisting(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	chk := mustAccount(t, s, "Checking", "checking", 0)
	charity := mustCategory(t, s, "Charity", KindExpense, nil)
	gift, err := s.CreateTransaction(ctx, actor, Transaction{
		Date: "2026-03-01", Payee: "Food Bank",
		Postings: []Posting{{AccountID: &chk.ID, Amount: -10000}, {CategoryID: &charity.ID, Amount: 10000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	marked := func(deductible, want bool) {
		t.Helper()
		charity.TaxDeductible = deductible
		if charity, err = s.UpdateCategory(ctx, actor, charity); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.Transaction(ctx, gift.ID); got.TaxDeductible != want {
			t.Errorf("category deductible %v: transaction marked %v, want %v", deductible, got.TaxDeductible, want)
		}
	}
	marked(true, true)
	marked(false, true) // turning it off leaves marks
}

func TestTrends(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	chk := mustAccount(t, s, "Checking", "checking", 100000) // opened 2026-01-01
	food := mustCategory(t, s, "Food", KindExpense, nil)
	pay := mustCategory(t, s, "Salary", KindIncome, nil)
	add := func(date string, amount int64, cat int64, hidden bool) {
		t.Helper()
		if _, err := s.CreateTransaction(ctx, actor, Transaction{
			Date: date, HiddenFromReports: hidden,
			Postings: []Posting{{AccountID: &chk.ID, Amount: amount}, {CategoryID: &cat, Amount: -amount}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("2026-02-15", 300000, pay.ID, false)
	add("2026-02-20", -5000, food.ID, false)
	add("2026-03-31", -7000, food.ID, false)
	add("2026-03-10", -9999, food.ID, true) // hidden: out of expenses, still in net worth

	pts, err := s.Trends(ctx, 3, "2026-03-15")
	if err != nil {
		t.Fatal(err)
	}
	want := []TrendPoint{
		{"2026-01", 0, 0, 100000},
		{"2026-02", 300000, 5000, 395000},
		{"2026-03", 0, 7000, 378001},
	}
	if len(pts) != len(want) {
		t.Fatalf("got %+v", pts)
	}
	for i := range want {
		if pts[i] != want[i] {
			t.Errorf("month %d: got %+v, want %+v", i, pts[i], want[i])
		}
	}
	if _, err := s.Trends(ctx, 0, "2026-03-15"); err == nil {
		t.Error("0 months accepted")
	}
}

// Deleting a category takes its unused subcategories with it.
func TestDeleteCategoryBranch(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	home := mustCategory(t, s, "Home", KindExpense, nil)
	repairs := mustCategory(t, s, "Repairs", KindExpense, &home.ID)
	mustCategory(t, s, "Plumbing", KindExpense, &repairs.ID)
	mustCategory(t, s, "Garden", KindExpense, &home.ID)
	keep := mustCategory(t, s, "Food", KindExpense, nil)

	n, err := s.DeleteCategory(ctx, actor, home.ID)
	if err != nil || n != 3 {
		t.Fatalf("delete Home: %d subcategories, %v", n, err)
	}
	cats, _ := s.Categories(ctx)
	if len(cats) != 1 || cats[0].ID != keep.ID {
		t.Errorf("left: %+v", cats)
	}
	var deletes int
	d.QueryRowContext(ctx, `SELECT count(*) FROM audit_log WHERE action = 'delete' AND entity = 'category'`).Scan(&deletes)
	if deletes != 4 {
		t.Errorf("%d deletions in the audit log, want 4", deletes)
	}
	if _, err := s.DeleteCategory(ctx, actor, home.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting again: %v", err)
	}
}

func TestTaxDeductions(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	chk := mustAccount(t, s, "Checking", "checking", 0)
	charity := mustCategory(t, s, "Charity", KindExpense, nil)
	medical := mustCategory(t, s, "Medical", KindExpense, nil)
	food := mustCategory(t, s, "Food", KindExpense, nil)
	add := func(date string, deductible, hidden bool, lines ...Posting) {
		t.Helper()
		var total int64
		for _, l := range lines {
			total += l.Amount
		}
		postings := append([]Posting{{AccountID: &chk.ID, Amount: -total}}, lines...)
		if _, err := s.CreateTransaction(ctx, actor, Transaction{
			Date: date, Payee: "P " + date, Postings: postings, TaxDeductible: deductible, HiddenFromReports: hidden,
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("2025-03-01", true, false, Posting{CategoryID: &charity.ID, Amount: 10000})
	add("2025-06-01", true, false, Posting{CategoryID: &medical.ID, Amount: 4000}, Posting{CategoryID: &charity.ID, Amount: 500, Memo: "split"})
	add("2025-07-01", false, false, Posting{CategoryID: &food.ID, Amount: 9999})   // not deductible
	add("2025-08-01", true, true, Posting{CategoryID: &charity.ID, Amount: 7777})  // hidden from reports
	add("2026-01-15", true, false, Posting{CategoryID: &charity.ID, Amount: 2500}) // another year

	r, err := s.TaxDeductions(ctx, 2025)
	if err != nil {
		t.Fatal(err)
	}
	if r.Total != 14500 || len(r.Groups) != 2 {
		t.Fatalf("2025: total %d, groups %+v", r.Total, r.Groups)
	}
	if g := r.Groups[0]; g.Category != "Charity" || g.Total != 10500 || len(g.Items) != 2 || g.Items[1].Memo != "split" || g.Items[0].Accounts != "Checking" {
		t.Errorf("Charity: %+v", g)
	}
	if g := r.Groups[1]; g.Category != "Medical" || g.Total != 4000 {
		t.Errorf("Medical: %+v", g)
	}
	if len(r.Years) < 2 || r.Years[0] < r.Years[1] {
		t.Errorf("years %v", r.Years)
	}
	// Splits with a line in a tax-deductible category count only those
	// lines: a paycheck shows its withheld tax, not the salary; a split
	// purchase shows the donation, not the groceries.
	salary := mustCategory(t, s, "Salary", KindIncome, nil)
	taxes, err := s.CreateCategory(ctx, actor, Category{Name: "Property Tax", Kind: KindExpense, TaxDeductible: true})
	if err != nil {
		t.Fatal(err)
	}
	gifts, _ := s.CreateCategory(ctx, actor, Category{Name: "Donations", Kind: KindExpense, TaxDeductible: true})
	add("2024-05-01", true, false, Posting{CategoryID: &salary.ID, Amount: -300000}, Posting{CategoryID: &taxes.ID, Amount: 40000})
	add("2024-05-02", true, false, Posting{CategoryID: &food.ID, Amount: 6000}, Posting{CategoryID: &gifts.ID, Amount: 2000})
	r, err = s.TaxDeductions(ctx, 2024)
	if err != nil {
		t.Fatal(err)
	}
	if r.Total != 42000 || len(r.Groups) != 2 || r.Groups[0].Category != "Donations" || r.Groups[1].Category != "Property Tax" {
		t.Errorf("2024 splits: total %d, groups %+v", r.Total, r.Groups)
	}

	// No year: the latest with deductions.
	if r, _ := s.TaxDeductions(ctx, 0); r.Year != 2026 || r.Total != 2500 {
		t.Errorf("default year %d total %d", r.Year, r.Total)
	}
}
