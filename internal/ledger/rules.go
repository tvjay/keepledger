// SPDX-License-Identifier: AGPL-3.0-or-later

// Automatic transaction rules. A rule has "if" conditions and "then"
// actions. Rules fill in the payee and category (or transfer account) that
// downloaded transactions are offered with, and can be run over
// transactions already recorded.

package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/tvjay/keepledger/internal/audit"
)

// Condition fields and operators.
const (
	FieldDescription = "description" // the bank's text, or a recorded transaction's payee
	FieldAmount      = "amount"      // size of the amount, in cents, ignoring direction
	FieldDirection   = "direction"   // "in" (money in) or "out"
	FieldAccount     = "account"     // the account it is in
)

// Condition is one "if". Text is used by description and direction, Number
// (cents, or an account ID) by amount and account.
type Condition struct {
	Field  string `json:"field"`
	Op     string `json:"op"`
	Text   string `json:"text"`
	Number int64  `json:"number"`
}

// Rule is "if conditions, then actions". With no actions set it does
// nothing.
type Rule struct {
	ID       int64       `json:"id"`
	Position int         `json:"position"`
	Name     string      `json:"name"`
	Enabled  bool        `json:"enabled"`
	MatchAll bool        `json:"match_all"` // all conditions, else any one
	If       []Condition `json:"conditions"`

	// The actions; zero values are left alone.
	SetPayee          string `json:"set_payee"`
	CategoryID        *int64 `json:"category_id"`
	TransferAccountID *int64 `json:"transfer_account_id"`
	// Stop keeps later rules from running after this one matches.
	Stop bool `json:"stop"`
}

// Label is what the rule is called in lists.
func (r Rule) Label() string {
	if r.Name != "" {
		return r.Name
	}
	for _, c := range r.If {
		if c.Field == FieldDescription && c.Text != "" {
			return c.Text
		}
	}
	return "Rule"
}

var textOps = []string{"contains", "starts_with", "ends_with", "equals"}

// validate cleans r and checks it makes sense.
func (r *Rule) validate() error {
	var err error
	if r.Name, err = cleanText("name", r.Name, 100); err != nil {
		return err
	}
	if r.SetPayee, err = cleanText("payee", r.SetPayee, 200); err != nil {
		return err
	}
	if len(r.If) == 0 {
		return inputErr("add at least one condition")
	}
	if len(r.If) > 20 {
		return inputErr("a rule can have at most 20 conditions")
	}
	for i := range r.If {
		c := &r.If[i]
		switch c.Field {
		case FieldDescription:
			if !slices.Contains(textOps, c.Op) {
				return inputErr("choose how the description is compared")
			}
			if c.Text, err = cleanText("description", c.Text, 200); err != nil {
				return err
			}
			if c.Text == "" {
				return inputErr("a description condition needs some text")
			}
		case FieldAmount:
			if !slices.Contains([]string{"equals", "at_least", "at_most"}, c.Op) {
				return inputErr("choose how the amount is compared")
			}
			if c.Number < 0 || c.Number > maxAmount {
				return inputErr("amount out of range")
			}
		case FieldDirection:
			if c.Op != "is" || (c.Text != "in" && c.Text != "out") {
				return inputErr("direction must be money in or money out")
			}
		case FieldAccount:
			if c.Op != "is" || c.Number <= 0 {
				return inputErr("choose an account")
			}
		default:
			return inputErr("unknown condition %q", c.Field)
		}
	}
	if r.TransferAccountID != nil && r.CategoryID != nil {
		return inputErr("set a category or a transfer account, not both")
	}
	if r.SetPayee == "" && r.CategoryID == nil && r.TransferAccountID == nil {
		return inputErr("choose what the rule does: set a payee, a category or a transfer")
	}
	return nil
}

func (c Condition) matches(s ruleSubject) bool {
	switch c.Field {
	case FieldDescription:
		d, t := strings.ToLower(s.Description), strings.ToLower(c.Text)
		switch c.Op {
		case "contains":
			return strings.Contains(d, t)
		case "starts_with":
			return strings.HasPrefix(d, t)
		case "ends_with":
			return strings.HasSuffix(d, t)
		case "equals":
			return d == t
		}
	case FieldAmount:
		a := s.Amount
		if a < 0 {
			a = -a
		}
		switch c.Op {
		case "equals":
			return a == c.Number
		case "at_least":
			return a >= c.Number
		case "at_most":
			return a <= c.Number
		}
	case FieldDirection:
		return (c.Text == "in") == (s.Amount > 0) && s.Amount != 0
	case FieldAccount:
		return s.AccountID == c.Number
	}
	return false
}

// ruleSubject is what rules look at.
type ruleSubject struct {
	Description string
	Amount      int64 // negative is money out of the account
	AccountID   int64
}

func (r Rule) matches(s ruleSubject) bool {
	if !r.Enabled || len(r.If) == 0 {
		return false
	}
	for _, c := range r.If {
		if c.matches(s) != r.MatchAll {
			return !r.MatchAll
		}
	}
	return r.MatchAll
}

// ruleResult is what the rules that matched decided.
type ruleResult struct {
	Payee      string
	CategoryID *int64
	TransferID *int64
	Rules      []Rule // those that matched, in order
}

func (x ruleResult) matched() bool { return len(x.Rules) > 0 }

// evaluate runs rules in order. Later rules override earlier ones for what
// they set; a category and a transfer replace each other.
func evaluate(rules []Rule, s ruleSubject) ruleResult {
	var out ruleResult
	for _, r := range rules {
		if !r.matches(s) {
			continue
		}
		out.Rules = append(out.Rules, r)
		if r.SetPayee != "" {
			out.Payee = r.SetPayee
		}
		if r.CategoryID != nil {
			out.CategoryID, out.TransferID = r.CategoryID, nil
		}
		if r.TransferAccountID != nil {
			out.TransferID, out.CategoryID = r.TransferAccountID, nil
		}
		if r.Stop {
			break
		}
	}
	return out
}

func (x ruleResult) names() string {
	var n []string
	for _, r := range x.Rules {
		n = append(n, r.Label())
	}
	return strings.Join(n, ", ")
}

const ruleSelect = `SELECT id, position, name, enabled, match_all, conditions, set_payee, category_id, transfer_account_id, stop FROM rules`

func scanRules(rows *sql.Rows) ([]Rule, error) {
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		var r Rule
		var cond string
		var cat, acct sql.NullInt64
		if err := rows.Scan(&r.ID, &r.Position, &r.Name, &r.Enabled, &r.MatchAll, &cond, &r.SetPayee, &cat, &acct, &r.Stop); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cond), &r.If); err != nil {
			return nil, err
		}
		r.CategoryID, r.TransferAccountID = ptrID(cat), ptrID(acct)
		out = append(out, r)
	}
	return out, rows.Err()
}

func listRules(ctx context.Context, q queryer) ([]Rule, error) {
	rows, err := q.QueryContext(ctx, ruleSelect+` ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	return scanRules(rows)
}

func getRule(ctx context.Context, q queryer, id int64) (Rule, error) {
	rows, err := q.QueryContext(ctx, ruleSelect+` WHERE id = ?`, id)
	if err != nil {
		return Rule{}, err
	}
	list, err := scanRules(rows)
	if err != nil {
		return Rule{}, err
	}
	if len(list) == 0 {
		return Rule{}, ErrNotFound
	}
	return list[0], nil
}

// Rules lists the rules in the order they run.
func (s *Store) Rules(ctx context.Context) ([]Rule, error) {
	return listRules(ctx, s.db)
}

// checkRuleTargets makes sure the account and category a rule names exist.
func checkRuleTargets(ctx context.Context, q queryer, r Rule) error {
	if r.CategoryID != nil {
		if err := categoryExists(ctx, q, *r.CategoryID); err != nil {
			return err
		}
	}
	if r.TransferAccountID != nil {
		if err := accountExists(ctx, q, *r.TransferAccountID); err != nil {
			return err
		}
	}
	for _, c := range r.If {
		if c.Field == FieldAccount {
			if err := accountExists(ctx, q, c.Number); err != nil {
				return err
			}
		}
	}
	return nil
}

func ruleArgs(r Rule) ([]any, error) {
	cond, err := json.Marshal(r.If)
	if err != nil {
		return nil, err
	}
	return []any{r.Name, r.Enabled, r.MatchAll, string(cond), r.SetPayee, nullableID(r.CategoryID), nullableID(r.TransferAccountID), r.Stop}, nil
}

// CreateRule adds a rule at the end of the list.
func (s *Store) CreateRule(ctx context.Context, actor audit.Actor, r Rule) (Rule, error) {
	if err := r.validate(); err != nil {
		return Rule{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Rule{}, err
	}
	defer tx.Rollback()
	if err := checkRuleTargets(ctx, tx, r); err != nil {
		return Rule{}, err
	}
	args, err := ruleArgs(r)
	if err != nil {
		return Rule{}, err
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO rules (position, name, enabled, match_all, conditions, set_payee, category_id, transfer_account_id, stop)
		VALUES ((SELECT coalesce(max(position), 0) + 1 FROM rules), ?, ?, ?, ?, ?, ?, ?, ?)`, args...)
	if err != nil {
		return Rule{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Rule{}, err
	}
	created, err := getRule(ctx, tx, id)
	if err != nil {
		return Rule{}, err
	}
	if err := audit.Record(ctx, tx, actor, "create", "rule", id, nil, created); err != nil {
		return Rule{}, err
	}
	return created, tx.Commit()
}

// UpdateRule replaces a rule's conditions and actions (not its position).
func (s *Store) UpdateRule(ctx context.Context, actor audit.Actor, r Rule) (Rule, error) {
	if err := r.validate(); err != nil {
		return Rule{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Rule{}, err
	}
	defer tx.Rollback()
	before, err := getRule(ctx, tx, r.ID)
	if err != nil {
		return Rule{}, err
	}
	if err := checkRuleTargets(ctx, tx, r); err != nil {
		return Rule{}, err
	}
	args, err := ruleArgs(r)
	if err != nil {
		return Rule{}, err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE rules SET name = ?, enabled = ?, match_all = ?, conditions = ?, set_payee = ?, category_id = ?,
		       transfer_account_id = ?, stop = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ?`,
		append(args, r.ID)...)
	if err != nil {
		return Rule{}, err
	}
	after, err := getRule(ctx, tx, r.ID)
	if err != nil {
		return Rule{}, err
	}
	if err := audit.Record(ctx, tx, actor, "update", "rule", r.ID, before, after); err != nil {
		return Rule{}, err
	}
	return after, tx.Commit()
}

// DeleteRule removes a rule.
func (s *Store) DeleteRule(ctx context.Context, actor audit.Actor, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := getRule(ctx, tx, id)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM rules WHERE id = ?`, id); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, actor, "delete", "rule", id, before, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// ReorderRules sets the order rules run in. ids must be every rule.
func (s *Store) ReorderRules(ctx context.Context, actor audit.Actor, ids []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := listRules(ctx, tx)
	if err != nil {
		return err
	}
	have := make([]int64, len(current))
	for i, r := range current {
		have[i] = r.ID
	}
	want := slices.Clone(ids)
	slices.Sort(have)
	slices.Sort(want)
	if !slices.Equal(have, want) {
		return inputErr("the rules changed; reload the page")
	}
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE rules SET position = ? WHERE id = ?`, i+1, id); err != nil {
			return err
		}
	}
	if err := audit.Record(ctx, tx, actor, "reorder", "rule", 0, nil, ids); err != nil {
		return err
	}
	return tx.Commit()
}

// applyToDownload fills in what the rules say for d, over the payee and
// category already suggested.
func applyRulesToDownload(rules []Rule, d *BankDownload) {
	res := evaluate(rules, ruleSubject{Description: d.Description, Amount: d.Amount, AccountID: d.AccountID})
	if !res.matched() {
		return
	}
	d.Rule = res.names()
	if res.Payee != "" {
		d.Payee = res.Payee
	}
	if res.CategoryID != nil {
		d.CategoryID, d.TransferAccountID = res.CategoryID, nil
	}
	if res.TransferID != nil && *res.TransferID != d.AccountID {
		d.TransferAccountID, d.CategoryID = res.TransferID, nil
	}
}

// RuleChange is what running the rules would change on a recorded
// transaction.
type RuleChange struct {
	TransactionID int64  `json:"transaction_id"`
	Date          string `json:"date"`
	Account       string `json:"account"`
	Amount        int64  `json:"amount"`
	Payee         string `json:"payee"`     // now
	NewPayee      string `json:"new_payee"` // "" when unchanged
	Category      string `json:"category"`  // now, "" when none
	NewCategory   string `json:"new_category"`
	NewCategoryID *int64 `json:"new_category_id"`
	Rule          string `json:"rule"`
}

// simpleSubject returns what rules see of t, and its category line, when t
// is a normal transaction of one account line and one category or empty
// line. Anything else (splits, transfers, opening balances) is left to be
// edited by hand.
func simpleSubject(t Transaction) (ruleSubject, *Posting, bool) {
	if t.Kind != KindNormal || len(t.Postings) != 2 {
		return ruleSubject{}, nil, false
	}
	var acct, other *Posting
	for i := range t.Postings {
		if t.Postings[i].AccountID != nil {
			if acct != nil {
				return ruleSubject{}, nil, false
			}
			acct = &t.Postings[i]
		} else {
			other = &t.Postings[i]
		}
	}
	if acct == nil || other == nil {
		return ruleSubject{}, nil, false
	}
	return ruleSubject{Description: t.Payee, Amount: acct.Amount, AccountID: *acct.AccountID}, other, true
}

// planRules works out the changes the rules make to the recorded
// transactions (restricted to ids when given). Rules that set a transfer
// are not applied to recorded transactions. With onlyUncategorized, a
// transaction that already has a category keeps it.
func (s *Store) planRules(ctx context.Context, q queryer, ids []int64, onlyUncategorized bool) ([]RuleChange, error) {
	rules, err := listRules(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(rules) == 0 {
		return []RuleChange{}, nil
	}
	cats, err := listCategories(ctx, q)
	if err != nil {
		return nil, err
	}
	catName := map[int64]string{}
	for _, c := range cats {
		catName[c.ID] = c.FullName
	}
	if ids == nil {
		ids, err = queryIDs(ctx, q, `SELECT id FROM transactions WHERE kind = 'normal' ORDER BY date, id`)
		if err != nil {
			return nil, err
		}
	}
	changes := []RuleChange{}
	lock, err := lockedThrough(ctx, q)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		t, err := getTransaction(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if openAfter(lock, t.Date) != nil {
			continue // in a closed period
		}
		subj, other, ok := simpleSubject(t)
		if !ok {
			continue
		}
		// Rules that make a transfer don't apply here.
		var usable []Rule
		for _, r := range rules {
			if r.TransferAccountID == nil {
				usable = append(usable, r)
			}
		}
		res := evaluate(usable, subj)
		if !res.matched() {
			continue
		}
		ch := RuleChange{TransactionID: t.ID, Date: t.Date, Amount: subj.Amount, Payee: t.Payee, Rule: res.names()}
		if err := q.QueryRowContext(ctx, `SELECT name FROM accounts WHERE id = ?`, subj.AccountID).Scan(&ch.Account); err != nil {
			return nil, err
		}
		if other.CategoryID != nil {
			ch.Category = catName[*other.CategoryID]
		}
		if res.Payee != "" && res.Payee != t.Payee {
			ch.NewPayee = res.Payee
		}
		if res.CategoryID != nil && (other.CategoryID == nil || *other.CategoryID != *res.CategoryID) &&
			!(onlyUncategorized && other.CategoryID != nil) {
			ch.NewCategoryID = res.CategoryID
			ch.NewCategory = catName[*res.CategoryID]
		}
		if ch.NewPayee == "" && ch.NewCategoryID == nil {
			continue
		}
		changes = append(changes, ch)
	}
	return changes, nil
}

// PreviewRules lists what running the rules over the recorded transactions
// would change, without changing anything.
func (s *Store) PreviewRules(ctx context.Context, onlyUncategorized bool) ([]RuleChange, error) {
	return s.planRules(ctx, s.db, nil, onlyUncategorized)
}

// ApplyRules runs the rules over the given transactions, all or none. It
// recomputes the changes, so what is applied is what the rules say now.
func (s *Store) ApplyRules(ctx context.Context, actor audit.Actor, ids []int64, onlyUncategorized bool) (int, error) {
	if len(ids) == 0 {
		return 0, inputErr("choose at least one transaction")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	changes, err := s.planRules(ctx, tx, ids, onlyUncategorized)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return 0, inputErr("a transaction no longer exists; reload the page")
		}
		return 0, err
	}
	for _, ch := range changes {
		before, err := getTransaction(ctx, tx, ch.TransactionID)
		if err != nil {
			return 0, err
		}
		_, other, _ := simpleSubject(before)
		if ch.NewPayee != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE transactions SET payee = ? WHERE id = ?`, ch.NewPayee, ch.TransactionID); err != nil {
				return 0, err
			}
		}
		if ch.NewCategoryID != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE postings SET category_id = ? WHERE id = ?`, *ch.NewCategoryID, other.ID); err != nil {
				return 0, err
			}
			var deductible bool
			if err := tx.QueryRowContext(ctx, `SELECT tax_deductible FROM categories WHERE id = ?`, *ch.NewCategoryID).Scan(&deductible); err != nil {
				return 0, err
			}
			if deductible && !before.TaxDeductible {
				if _, err := tx.ExecContext(ctx, `UPDATE transactions SET tax_deductible = 1 WHERE id = ?`, ch.TransactionID); err != nil {
					return 0, err
				}
			}
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE transactions SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ?`, ch.TransactionID); err != nil {
			return 0, err
		}
		after, err := getTransaction(ctx, tx, ch.TransactionID)
		if err != nil {
			return 0, err
		}
		if err := audit.Record(ctx, tx, actor, "update", "transaction", ch.TransactionID, before, after); err != nil {
			return 0, err
		}
	}
	return len(changes), tx.Commit()
}

// RuleHistoryItem is a download that was recorded, and how: the bank's
// description with the payee and category it ended up with. Suggested rules
// are found by grouping these.
type RuleHistoryItem struct {
	Description string `json:"description"`
	Payee       string `json:"payee"`
	CategoryID  int64  `json:"category_id"`
}

// maxRuleHistory bounds how much history suggestions look at (newest first).
const maxRuleHistory = 5000

// RuleHistory lists recorded downloads that are one account line and one
// category, newest first.
func (s *Store) RuleHistory(ctx context.Context) ([]RuleHistoryItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT b.description, t.payee, p.category_id
		FROM bank_transactions b
		JOIN transactions t ON t.id = b.transaction_id
		JOIN postings p ON p.transaction_id = t.id AND p.category_id IS NOT NULL
		WHERE b.state IN ('added', 'matched') AND t.kind = 'normal'
		  AND (SELECT count(*) FROM postings q WHERE q.transaction_id = t.id) = 2
		  AND EXISTS (SELECT 1 FROM postings q WHERE q.transaction_id = t.id AND q.account_id IS NOT NULL)
		ORDER BY b.date DESC, b.id DESC LIMIT ?`, maxRuleHistory)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RuleHistoryItem{}
	for rows.Next() {
		var h RuleHistoryItem
		if err := rows.Scan(&h.Description, &h.Payee, &h.CategoryID); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// queryIDs runs a query that returns one integer column and collects it.
func queryIDs(ctx context.Context, q queryer, query string) ([]int64, error) {
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
