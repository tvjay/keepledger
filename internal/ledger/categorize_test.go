// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"testing"
)

func TestSetCategory(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	checking := mustAccount(t, s, "Checking", "checking", 0)
	savings := mustAccount(t, s, "Savings", "savings", 0)
	food := mustCategory(t, s, "Food", "expense", nil)
	add := func(other Posting) Transaction {
		t.Helper()
		other.Amount = 500
		got, err := s.CreateTransaction(ctx, actor, Transaction{Date: "2026-02-01", Payee: "Shop", Postings: []Posting{
			{AccountID: id(checking.ID), Amount: -500, Status: StatusCleared}, other,
		}})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	one, two := add(Posting{}), add(Posting{})
	transfer := add(Posting{AccountID: id(savings.ID)})

	// A transfer among them stops the whole change.
	if err := s.SetCategory(ctx, actor, []int64{one.ID, transfer.ID}, food.ID); err == nil {
		t.Fatal("a transfer was given a category")
	}
	reg, err := s.Register(ctx, checking.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range reg.Rows {
		if r.Counterpart == "Food" || r.Categorizable != (r.TransactionID != transfer.ID) {
			t.Errorf("before: %+v", r)
		}
	}

	if err := s.SetCategory(ctx, actor, []int64{one.ID, two.ID}, food.ID); err != nil {
		t.Fatal(err)
	}
	if reg, err = s.Register(ctx, checking.ID); err != nil {
		t.Fatal(err)
	}
	for _, r := range reg.Rows {
		if r.TransactionID != transfer.ID && (r.Counterpart != "Food" || r.Status != StatusCleared) {
			t.Errorf("after: %+v", r)
		}
	}
}
