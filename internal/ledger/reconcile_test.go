// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"testing"
)

func TestReconcile(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	chk := mustAccount(t, s, "Checking", "checking", 100000) // opening balance is cleared
	food := mustCategory(t, s, "Food", KindExpense, nil)
	spend := func(date string, amount int64) Transaction {
		t.Helper()
		txn, err := s.CreateTransaction(ctx, actor, Transaction{
			Date: date, Payee: "Shop",
			Postings: []Posting{{AccountID: &chk.ID, Amount: -amount}, {CategoryID: &food.ID, Amount: amount}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return txn
	}
	a := spend("2026-01-05", 2000)
	b := spend("2026-01-20", 3000)
	c := spend("2026-02-03", 4000) // after the statement

	// Statement: $1,000 opening, $20 and $30 out -> $950.
	rec, err := s.StartReconciliation(ctx, actor, chk.ID, "2026-01-31", 95000)
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.Reconcile(ctx, chk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Current == nil || view.Current.ID != rec.ID || len(view.Lines) != 4 || view.ClearedBalance != 100000 {
		t.Fatalf("view %+v", view)
	}

	// Not balanced yet.
	if _, err := s.FinishReconciliation(ctx, actor, rec.ID, false); err == nil {
		t.Fatal("finished with a difference")
	}
	if n, err := s.SetLinesCleared(ctx, actor, chk.ID, []int64{a.Postings[0].ID, b.Postings[0].ID}, true); err != nil || n != 2 {
		t.Fatalf("mark cleared: %d, %v", n, err)
	}
	done, err := s.FinishReconciliation(ctx, actor, rec.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != ReconcileFinished || done.Lines != 3 { // opening + a + b
		t.Errorf("finished %+v", done)
	}

	// The lock: payee and category can change; amount, date and delete can't.
	got, _ := s.Transaction(ctx, a.ID)
	if got.Postings[0].Status != StatusReconciled || got.Postings[0].ReconciliationID == nil {
		t.Fatalf("not reconciled: %+v", got.Postings[0])
	}
	got.Payee = "Corner Shop"
	if _, err := s.UpdateTransaction(ctx, actor, got); err != nil {
		t.Errorf("renaming a reconciled transaction: %v", err)
	}
	changed := got
	changed.Postings = []Posting{{AccountID: &chk.ID, Amount: -2500}, {CategoryID: &food.ID, Amount: 2500}}
	if _, err := s.UpdateTransaction(ctx, actor, changed); err == nil {
		t.Error("changed a reconciled amount")
	}
	moved := got
	moved.Date = "2026-01-06"
	if _, err := s.UpdateTransaction(ctx, actor, moved); err == nil {
		t.Error("changed a reconciled date")
	}
	if err := s.DeleteTransaction(ctx, actor, a.ID); err == nil {
		t.Error("deleted a reconciled transaction")
	}
	if err := s.SetPostingStatus(ctx, actor, a.Postings[0].ID, StatusCleared); err == nil {
		t.Error("un-reconciled a line directly")
	}
	if err := s.SetPostingStatus(ctx, actor, c.Postings[0].ID, StatusReconciled); err == nil {
		t.Error("reconciled a line directly")
	}
	after, _ := s.Transaction(ctx, a.ID)
	if after.Postings[0].Status != StatusReconciled || after.Payee != "Corner Shop" {
		t.Errorf("after rename: %+v", after)
	}

	// Next statement doesn't balance; finish with an adjustment.
	rec2, err := s.StartReconciliation(ctx, actor, chk.ID, "2026-02-28", 90900)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartReconciliation(ctx, actor, chk.ID, "2025-12-31", 0); err == nil {
		t.Error("accepted a statement older than the last one")
	}
	s.SetLinesCleared(ctx, actor, chk.ID, []int64{c.Postings[0].ID}, true) // 95000 - 4000 = 91000
	fin, err := s.FinishReconciliation(ctx, actor, rec2.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if fin.AdjustmentTransactionID == nil {
		t.Fatal("no adjustment transaction")
	}
	acct, _ := s.Account(ctx, chk.ID)
	if acct.Balance != 90900 {
		t.Errorf("balance after adjustment %d", acct.Balance)
	}

	// Only the latest can be undone; undoing removes the adjustment and
	// returns its lines to cleared.
	if err := s.UndoReconciliation(ctx, actor, rec.ID); err == nil {
		t.Error("undid an older reconciliation")
	}
	if err := s.UndoReconciliation(ctx, actor, rec2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transaction(ctx, *fin.AdjustmentTransactionID); err == nil {
		t.Error("adjustment transaction survived the undo")
	}
	cAfter, _ := s.Transaction(ctx, c.ID)
	if cAfter.Postings[0].Status != StatusCleared {
		t.Errorf("line after undo: %s", cAfter.Postings[0].Status)
	}
	if list, _ := s.Reconciliations(ctx, chk.ID); len(list) != 1 {
		t.Errorf("history %+v", list)
	}

	// Cancelling an in-progress one keeps the cleared marks.
	rec3, _ := s.StartReconciliation(ctx, actor, chk.ID, "2026-02-28", 91000)
	if err := s.CancelReconciliation(ctx, actor, rec3.ID); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Reconcile(ctx, chk.ID); v.Current != nil || v.ClearedBalance != 91000 {
		t.Errorf("after cancel: current %+v, cleared %d", v.Current, v.ClearedBalance)
	}
}

func TestCentsText(t *testing.T) {
	for in, want := range map[int64]string{0: "$0.00", -5: "-$0.05", 123456789: "$1,234,567.89", -100000: "-$1,000.00"} {
		if got := centsText(in); got != want {
			t.Errorf("centsText(%d) = %q, want %q", in, got, want)
		}
	}
}
