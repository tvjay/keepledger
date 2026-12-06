// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"testing"
)

func TestRulesEvaluate(t *testing.T) {
	cat := func(n int64) *int64 { return &n }
	rules := []Rule{
		{ID: 1, Enabled: true, MatchAll: true, If: []Condition{{Field: FieldDescription, Op: "contains", Text: "starbucks"}},
			SetPayee: "Starbucks", CategoryID: cat(10)},
		{ID: 2, Enabled: true, MatchAll: true, If: []Condition{
			{Field: FieldDescription, Op: "starts_with", Text: "sq *"}, {Field: FieldDirection, Op: "is", Text: "out"}},
			CategoryID: cat(20), Stop: true},
		{ID: 3, Enabled: false, MatchAll: true, If: []Condition{{Field: FieldDescription, Op: "contains", Text: "sq"}}, CategoryID: cat(99)},
		{ID: 4, Enabled: true, MatchAll: false, If: []Condition{
			{Field: FieldAmount, Op: "at_least", Number: 100000}, {Field: FieldAccount, Op: "is", Number: 7}}, CategoryID: cat(30)},
	}
	got := evaluate(rules, ruleSubject{Description: "STARBUCKS #123", Amount: -450, AccountID: 1})
	if got.Payee != "Starbucks" || *got.CategoryID != 10 || len(got.Rules) != 1 {
		t.Errorf("starbucks: %+v", got)
	}
	got = evaluate(rules, ruleSubject{Description: "SQ *Coffee", Amount: -450, AccountID: 1})
	if got.CategoryID == nil || *got.CategoryID != 20 {
		t.Errorf("square: %+v", got)
	}
	if got := evaluate(rules, ruleSubject{Description: "SQ *Refund", Amount: 450, AccountID: 1}); got.matched() {
		t.Errorf("a deposit matched a money-out rule, or a disabled rule ran: %+v", got)
	}
	// "any": one condition is enough; amount ignores direction.
	if got := evaluate(rules, ruleSubject{Description: "x", Amount: 5, AccountID: 7}); !got.matched() {
		t.Error("any-match on account failed")
	}
	if got := evaluate(rules, ruleSubject{Description: "x", Amount: -250000, AccountID: 1}); !got.matched() {
		t.Error("any-match on a large outgoing amount failed")
	}
}

func TestRulesStoreAndApply(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	acct := mustAccount(t, s, "Checking", "checking", 0).ID
	groceries := mustCategory(t, s, "Groceries", "expense", nil).ID

	bad := Rule{Enabled: true, MatchAll: true, If: []Condition{{Field: FieldDescription, Op: "contains", Text: "kroger"}}}
	if _, err := s.CreateRule(ctx, actor, bad); err == nil {
		t.Error("a rule with no action was accepted")
	}
	r, err := s.CreateRule(ctx, actor, Rule{Name: "Kroger", Enabled: true, MatchAll: true,
		If:       []Condition{{Field: FieldDescription, Op: "contains", Text: "kroger"}},
		SetPayee: "Kroger", CategoryID: &groceries})
	if err != nil || r.Position != 1 {
		t.Fatalf("create: %+v %v", r, err)
	}
	// A recorded, uncategorized transaction.
	txn, err := s.CreateTransaction(ctx, actor, Transaction{Date: "2026-05-01", Payee: "KROGER #55", Postings: []Posting{
		{AccountID: &acct, Amount: -2500}, {Amount: 2500}}})
	if err != nil {
		t.Fatal(err)
	}
	changes, err := s.PreviewRules(ctx, true)
	if err != nil || len(changes) != 1 || changes[0].NewPayee != "Kroger" || changes[0].NewCategoryID == nil {
		t.Fatalf("preview: %+v %v", changes, err)
	}
	if n, err := s.ApplyRules(ctx, actor, []int64{txn.ID}, true); err != nil || n != 1 {
		t.Fatalf("apply: %d %v", n, err)
	}
	got, _ := s.Transaction(ctx, txn.ID)
	if got.Payee != "Kroger" || got.Postings[1].CategoryID == nil && got.Postings[0].CategoryID == nil {
		t.Errorf("after apply: %+v", got)
	}
	if again, _ := s.PreviewRules(ctx, true); len(again) != 0 {
		t.Errorf("a second preview still has changes: %+v", again)
	}

	// Review: the rule's payee and category fill in a download's suggestion.
	d := BankDownload{Description: "KROGER #9", Payee: "KROGER #9", Amount: -100, AccountID: acct}
	rules, _ := s.Rules(ctx)
	applyRulesToDownload(rules, &d)
	if d.Payee != "Kroger" || d.CategoryID == nil || d.Rule != "Kroger" {
		t.Errorf("download: %+v", d)
	}

	if err := s.ReorderRules(ctx, actor, []int64{r.ID, 999}); err == nil {
		t.Error("reorder accepted a wrong list")
	}
	if err := s.DeleteRule(ctx, actor, r.ID); err != nil {
		t.Fatal(err)
	}
}
