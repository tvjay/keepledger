// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"testing"
)

func TestPayeeTotalsAndExport(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	acct := mustAccount(t, s, "Checking", "checking", 0).ID
	food := mustCategory(t, s, "Food", "expense", nil).ID
	pay := mustCategory(t, s, "Pay", "income", nil).ID
	add := func(date, payee string, cat int64, amount int64) {
		t.Helper()
		if _, err := s.CreateTransaction(ctx, actor, Transaction{Date: date, Payee: payee, Postings: []Posting{
			{AccountID: &acct, Amount: amount}, {CategoryID: &cat, Amount: -amount}}}); err != nil {
			t.Fatal(err)
		}
	}
	add("2026-01-02", "Kroger", food, -1000)
	add("2026-01-09", "KROGER", food, -500)
	add("2026-01-10", "Kroger", food, 200) // a refund
	add("2026-01-15", "Acme", pay, 5000)
	add("2026-02-15", "Acme", pay, 5000)
	rows, err := s.PayeeTotals(ctx, "2026-01-01", "2026-01-31")
	if err != nil || len(rows) != 2 {
		t.Fatalf("%+v %v", rows, err)
	}
	got := map[string]PayeeTotal{}
	for _, r := range rows {
		got[r.Payee] = r
	}
	if k := got["Kroger"]; k.Count != 3 || k.Spent != 1300 || k.Received != 0 {
		t.Errorf("kroger: %+v", k)
	}
	if a := got["Acme"]; a.Count != 1 || a.Received != 5000 {
		t.Errorf("acme: %+v", a)
	}
	e, err := s.ExportAll(ctx)
	if err != nil || len(e.Transactions) != 5 || len(e.Transactions[0].Postings) != 2 || e.Transactions[0].Postings[0].Account != "Checking" ||
		e.Transactions[0].Postings[1].Category != "Food" {
		t.Fatalf("export: %+v %v", e.Transactions, err)
	}
}
