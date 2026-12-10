// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"testing"
	"time"

	"github.com/tvjay/keepledger/internal/bankfile"
	"github.com/tvjay/keepledger/internal/simplefin"
)

func TestImportBankFile(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	acct := mustAccount(t, s, "Checking", "checking", 0).ID
	rows := []bankfile.Row{
		{ID: "1", Date: "2026-01-05", Amount: -1000, Description: "COFFEE"},
		{ID: "2", Date: "2026-01-05", Amount: -1000, Description: "COFFEE"},
		{ID: "3", Date: "2026-01-07", Amount: 5000, Description: "PAY"},
	}
	dry, err := s.ImportBankFile(ctx, actor, acct, "a.csv", rows, true)
	if err != nil || dry.New != 3 {
		t.Fatalf("dry run: %+v %v", dry, err)
	}
	if r, _ := s.BankReview(ctx); len(r.Waiting) != 0 {
		t.Fatal("a dry run kept rows")
	}
	if res, err := s.ImportBankFile(ctx, actor, acct, "a.csv", rows, false); err != nil || res.New != 3 || res.First != "2026-01-05" || res.Last != "2026-01-07" {
		t.Fatalf("import: %+v %v", res, err)
	}
	if r, _ := s.BankReview(ctx); len(r.Waiting) != 3 || r.Waiting[0].AccountID != acct {
		t.Fatalf("review: %+v", r.Waiting)
	}
	// The same file again adds nothing.
	if res, _ := s.ImportBankFile(ctx, actor, acct, "a.csv", rows, false); res.New != 0 || res.Already != 3 {
		t.Errorf("again: %+v", res)
	}
	// The file's accounts are not listed as bank accounts.
	if list, _ := s.BankAccounts(ctx); len(list) != 0 {
		t.Errorf("file source listed: %+v", list)
	}
}

// Money SimpleFIN already downloaded is not offered a second time.
func TestImportBankFileOverlap(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	acct := mustAccount(t, s, "Checking", "checking", 0).ID
	day := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	if _, err := s.SaveDownload(ctx, []simplefin.Account{{ConnectionID: "c", ID: "a", Org: "Bank", Name: "Chk", Currency: "USD",
		BalanceDate: day, Transactions: []simplefin.Transaction{{ID: "t1", Posted: day, Amount: -1000, Description: "COFFEE"}}}}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.BankAccounts(ctx)
	if err := s.SetBankAccount(ctx, actor, list[0].ID, &acct, false, nil); err != nil {
		t.Fatal(err)
	}
	rows := []bankfile.Row{
		{ID: "1", Date: "2026-01-05", Amount: -1000, Description: "COFFEE"},
		{ID: "2", Date: "2026-01-05", Amount: -1000, Description: "COFFEE"},
	}
	res, err := s.ImportBankFile(ctx, actor, acct, "a.ofx", rows, false)
	if err != nil || res.New != 1 || res.Already != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if res, _ = s.ImportBankFile(ctx, actor, acct, "a.ofx", rows, false); res.New != 0 {
		t.Errorf("not repeatable: %+v", res)
	}
}
