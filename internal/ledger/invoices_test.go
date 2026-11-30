// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"errors"
	"testing"
)

func TestInvoices(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	checking := mustAccount(t, s, "Checking", "checking", 0)
	fees := mustCategory(t, s, "Fees", KindIncome, nil)
	food := mustCategory(t, s, "Food", KindExpense, nil)

	good := Invoice{Number: "17", Client: "Acme", IssuedOn: "2026-01-01", DueOn: "2026-01-31", Amount: 50000, CategoryID: id(fees.ID)}
	for name, change := range map[string]func(*Invoice){
		"no client":        func(v *Invoice) { v.Client = " " },
		"zero amount":      func(v *Invoice) { v.Amount = 0 },
		"bad date":         func(v *Invoice) { v.DueOn = "soon" },
		"due before sent":  func(v *Invoice) { v.DueOn = "2025-12-31" },
		"expense category": func(v *Invoice) { v.CategoryID = id(food.ID) },
	} {
		bad := good
		change(&bad)
		var ie *InputError
		if _, err := s.CreateInvoice(ctx, actor, bad); !errors.As(err, &ie) {
			t.Errorf("%s: %v", name, err)
		}
	}

	v, err := s.CreateInvoice(ctx, actor, good)
	if err != nil {
		t.Fatal(err)
	}
	balance := func() int64 {
		t.Helper()
		a, err := s.Account(ctx, checking.ID)
		if err != nil {
			t.Fatal(err)
		}
		return a.Balance
	}
	if v.PaidOn != nil || balance() != 0 {
		t.Fatalf("an open invoice: paid %v, balance %d", v.PaidOn, balance())
	}

	if _, err := s.PayInvoice(ctx, actor, v.ID, "2026-02-02", 999); err == nil {
		t.Error("paid into a missing account")
	}
	paid, err := s.PayInvoice(ctx, actor, v.ID, "2026-02-02", checking.ID)
	if err != nil {
		t.Fatal(err)
	}
	if paid.PaidOn == nil || *paid.PaidOn != "2026-02-02" || paid.PaidAccountID == nil || *paid.PaidAccountID != checking.ID || balance() != 50000 {
		t.Fatalf("paid: %+v, balance %d", paid, balance())
	}
	totals, err := s.CategoryTotals(ctx, "2026-02-01", "2026-02-28")
	if err != nil || len(totals) != 1 || totals[0].Amount != 50000 {
		t.Errorf("income on the payment date: %+v %v", totals, err)
	}
	if _, err := s.PayInvoice(ctx, actor, v.ID, "2026-02-02", checking.ID); err == nil {
		t.Error("paid twice")
	}
	if _, err := s.UpdateInvoice(ctx, actor, paid); err == nil {
		t.Error("changed a paid invoice")
	}

	open, err := s.ReopenInvoice(ctx, actor, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if open.PaidOn != nil || balance() != 0 {
		t.Fatalf("reopened: %+v, balance %d", open, balance())
	}

	// Deleting the payment from the register reopens the invoice too.
	paid, err = s.PayInvoice(ctx, actor, v.ID, "2026-02-03", checking.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTransaction(ctx, actor, *paid.PaymentTransactionID); err != nil {
		t.Fatal(err)
	}
	list, err := s.Invoices(ctx)
	if err != nil || len(list) != 1 || list[0].PaidOn != nil || list[0].PaymentTransactionID != nil {
		t.Fatalf("after deleting the payment: %+v %v", list, err)
	}

	// Deleting a category leaves its invoices uncategorized.
	if _, err := s.DeleteCategory(ctx, actor, fees.ID); err != nil {
		t.Fatal(err)
	}
	list, err = s.Invoices(ctx)
	if err != nil || len(list) != 1 || list[0].CategoryID != nil {
		t.Fatalf("after deleting the category: %+v %v", list, err)
	}
	if _, err := s.PayInvoice(ctx, actor, v.ID, "2026-02-04", checking.ID); err != nil {
		t.Errorf("paying uncategorized: %v", err)
	}

	if _, err := s.ClearAll(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Invoices(ctx); err != nil || len(list) != 0 {
		t.Errorf("after reset: %+v %v", list, err)
	}
}
