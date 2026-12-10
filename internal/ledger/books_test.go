// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"strings"
	"testing"
)

func TestCloseBooks(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	acct := mustAccount(t, s, "Checking", "checking", 0).ID
	food := mustCategory(t, s, "Food", "expense", nil).ID
	other := mustCategory(t, s, "Fun", "expense", nil).ID
	add := func(date string) Transaction {
		t.Helper()
		tr, err := s.CreateTransaction(ctx, actor, Transaction{Date: date, Payee: "X", Postings: []Posting{
			{AccountID: &acct, Amount: -100}, {CategoryID: &food, Amount: 100}}})
		if err != nil {
			t.Fatal(err)
		}
		return tr
	}
	old := add("2025-06-01")
	recent := add("2026-03-01")

	if err := s.CloseBooks(ctx, actor, "2999-01-01"); err == nil {
		t.Error("closed through a future date")
	}
	if err := s.CloseBooks(ctx, actor, "2025-12-31"); err != nil {
		t.Fatal(err)
	}
	refused := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "closed through 2025-12-31") {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err := s.CreateTransaction(ctx, actor, Transaction{Date: "2025-12-31", Postings: []Posting{{AccountID: &acct, Amount: 1}, {CategoryID: &food, Amount: -1}}})
	refused("create", err)
	old.Payee = "Changed"
	_, err = s.UpdateTransaction(ctx, actor, old)
	refused("edit", err)
	refused("delete", s.DeleteTransaction(ctx, actor, old.ID))
	refused("set category", s.SetCategory(ctx, actor, []int64{old.ID}, other))
	// Moving an open transaction into the closed year is refused too.
	recent.Date = "2025-01-01"
	_, err = s.UpdateTransaction(ctx, actor, recent)
	refused("move into closed", err)
	recent.Date = "2026-03-01"
	if _, err := s.UpdateTransaction(ctx, actor, recent); err != nil {
		t.Errorf("open transaction: %v", err)
	}
	// Clearing is still allowed.
	if err := s.SetPostingStatus(ctx, actor, old.Postings[0].ID, StatusCleared); err != nil {
		t.Errorf("clearing: %v", err)
	}

	c, err := s.YearCheck(ctx, 2025)
	if err != nil || c.Transactions != 1 || c.Expenses != 100 || len(c.Unreconciled) != 1 {
		t.Errorf("year check: %+v %v", c, err)
	}

	if err := s.CloseBooks(ctx, actor, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTransaction(ctx, actor, old.ID); err != nil {
		t.Errorf("after reopening: %v", err)
	}
}
