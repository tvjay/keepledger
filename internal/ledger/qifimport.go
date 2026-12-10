// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/qif"
)

// ImportOptions controls an import.
type ImportOptions struct {
	// DryRun does the whole import inside a database transaction and then
	// rolls it back, so the result shows exactly what an import would do.
	DryRun   bool
	Filename string
	SHA256   string // of the file, to refuse importing it twice
	// SkipUnusedCategories creates only the categories some imported
	// transaction uses (and their parents), not Quicken's whole category
	// list. The list still sets the kind and tax flag of those it creates.
	SkipUnusedCategories bool
}

// ImportAccount is one account's line in the import result. QIFTotal is
// the sum of the file's amounts for the account; Imported is how much the
// import changed its keepledger balance. They match unless something in the
// file couldn't be imported.
type ImportAccount struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	New          bool   `json:"new"`
	Transactions int    `json:"transactions"`
	QIFTotal     int64  `json:"qif_total"`
	Imported     int64  `json:"imported"`
	Balance      int64  `json:"balance"`
	Verified     bool   `json:"verified"`
	Investment   bool   `json:"investment"`
	Placeholder  bool   `json:"placeholder"` // not in the file; created because a transfer named it
	// NotExported: the file lists the account but has none of its
	// transactions, yet transfers from other accounts reached it, so its
	// balance is incomplete. Quicken does this when one account is exported
	// instead of <All Accounts>.
	NotExported bool `json:"not_exported"`
}

// ImportResult describes an import (or, with DryRun, what it would do).
type ImportResult struct {
	BatchID                  int64           `json:"batch_id"`
	DryRun                   bool            `json:"dry_run"`
	Filename                 string          `json:"filename"`
	Accounts                 []ImportAccount `json:"accounts"`
	CategoriesCreated        []string        `json:"categories_created"`
	UnusedCategoriesSkipped  int             `json:"unused_categories_skipped"`
	Transactions             int             `json:"transactions"`
	TransfersMerged          int             `json:"transfers_merged"`
	OpeningBalances          int             `json:"opening_balances"`
	InvestmentRecordsSkipped int             `json:"investment_records_skipped"`
	MemorizedSkipped         int             `json:"memorized_skipped"`
	SecuritiesSkipped        int             `json:"securities_skipped"`
	PricesSkipped            int             `json:"prices_skipped"`
	Warnings                 []string        `json:"warnings"`
}

// ImportQIF imports a parsed Quicken export.
//
// Accounts are matched to existing ones by name (case-insensitive) or
// created; categories likewise, by full name. Quicken writes each transfer
// into both accounts; the copies are merged into one keepledger transfer.
// An "Opening Balance" transfer from an account to itself becomes that
// account's opening balance. Classes become tags. Investment accounts are
// created (so transfers into them land) but their investment transactions
// are skipped until keepledger tracks securities.
func (s *Store) ImportQIF(ctx context.Context, actor audit.Actor, f *qif.File, opts ImportOptions) (*ImportResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if opts.SHA256 != "" {
		var at string
		var id int64
		err := tx.QueryRowContext(ctx,
			`SELECT id, at FROM import_batches WHERE sha256 = ? AND undone_at IS NULL`, opts.SHA256).Scan(&id, &at)
		if err == nil {
			return nil, inputErr("this file was already imported on %s (import %d); undo that import first to import it again", at[:10], id)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}

	res := &ImportResult{
		DryRun:            opts.DryRun,
		Filename:          opts.Filename,
		Accounts:          []ImportAccount{},
		CategoriesCreated: []string{},
		Warnings:          append([]string{}, f.Warnings...),
		MemorizedSkipped:  f.Memorized,
		SecuritiesSkipped: f.Securities,
		PricesSkipped:     f.Prices,
	}
	batch, err := tx.ExecContext(ctx,
		`INSERT INTO import_batches (username, source, filename, sha256, summary) VALUES (?, 'qif', ?, ?, '{}')`,
		actor.Username, opts.Filename, opts.SHA256)
	if err != nil {
		return nil, err
	}
	if res.BatchID, err = batch.LastInsertId(); err != nil {
		return nil, err
	}

	im := &qifImporter{
		ctx: ctx, tx: tx, res: res, batch: res.BatchID, filename: opts.Filename,
		skipUnused: opts.SkipUnusedCategories,
		accounts:   map[string]int64{},
		info:       map[int64]*ImportAccount{},
		categories: map[string]int64{},
		catKinds:   map[string]string{},
		catDefs:    map[string]qif.Category{},
		deductible: map[int64]bool{},
		fileNames:  map[string]bool{},
	}
	if err := im.load(f); err != nil {
		return nil, err
	}
	if err := im.run(f); err != nil {
		return nil, err
	}
	if err := im.verify(); err != nil {
		return nil, err
	}

	if opts.DryRun {
		res.BatchID = 0
		return res, nil // the deferred rollback undoes everything
	}
	summary, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE import_batches SET summary = ? WHERE id = ?`, string(summary), res.BatchID); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, tx, actor, "import", "import_batch", res.BatchID, nil, map[string]any{
		"filename":           opts.Filename,
		"transactions":       res.Transactions,
		"accounts":           len(res.Accounts),
		"categories_created": len(res.CategoriesCreated),
	}); err != nil {
		return nil, err
	}
	return res, tx.Commit()
}

type qifImporter struct {
	ctx        context.Context
	tx         *sql.Tx
	res        *ImportResult
	batch      int64
	filename   string
	skipUnused bool

	accounts   map[string]int64 // lower-case name -> ID
	info       map[int64]*ImportAccount
	order      []int64                 // accounts in result order
	categories map[string]int64        // lower-case full name -> ID
	catKinds   map[string]string       // lower-case full name -> income/expense
	catDefs    map[string]qif.Category // from !Type:Cat, by lower-case full name
	deductible map[int64]bool          // IDs of tax-deductible categories
	fileNames  map[string]bool         // lower-case names of accounts in the file
}

func (im *qifImporter) warn(format string, args ...any) {
	if len(im.res.Warnings) < 500 {
		im.res.Warnings = append(im.res.Warnings, fmt.Sprintf(format, args...))
	}
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// load reads the existing accounts and categories.
func (im *qifImporter) load(f *qif.File) error {
	rows, err := im.tx.QueryContext(im.ctx, `SELECT id, name FROM accounts`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		im.accounts[strings.ToLower(name)] = id
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cats, err := listCategories(im.ctx, im.tx)
	if err != nil {
		return err
	}
	for _, c := range cats {
		im.categories[strings.ToLower(c.FullName)] = c.ID
		im.catKinds[strings.ToLower(c.FullName)] = c.Kind
		if c.TaxDeductible {
			im.deductible[c.ID] = true
		}
	}
	for _, a := range f.Accounts {
		im.fileNames[strings.ToLower(a.Name)] = true
	}
	for _, c := range f.Categories {
		im.catDefs[strings.ToLower(c.Name)] = c
	}
	return nil
}

// accountType maps a QIF account type to a keepledger one.
func accountType(qifType, name string) string {
	switch strings.ToLower(strings.Join(strings.Fields(qifType), " ")) {
	case "bank":
		if strings.Contains(strings.ToLower(name), "saving") {
			return "savings"
		}
		return "checking"
	case "cash":
		return "cash"
	case "ccard":
		return "credit_card"
	case "oth a":
		return "asset"
	case "oth l":
		return "liability"
	case "port", "401(k)/403(b)", "401(k)":
		return "retirement"
	case "invst":
		return "brokerage"
	}
	return "asset"
}

// account returns the ID of the named account, creating it if needed.
func (im *qifImporter) account(name, qifType string, placeholder bool) (int64, error) {
	name = truncate(name, 100)
	key := strings.ToLower(name)
	if id, ok := im.accounts[key]; ok {
		if _, seen := im.info[id]; !seen {
			im.info[id] = &ImportAccount{Name: name, Type: accountType(qifType, name)}
			im.order = append(im.order, id)
		}
		return id, nil
	}
	typ := accountType(qifType, name)
	note := "Imported from Quicken"
	if im.filename != "" {
		note += " (" + im.filename + ")"
	}
	res, err := im.tx.ExecContext(im.ctx,
		`INSERT INTO accounts (name, type, notes, import_batch_id) VALUES (?, ?, ?, ?)`, name, typ, note, im.batch)
	if err != nil {
		return 0, fmt.Errorf("create account %q: %w", name, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	im.accounts[key] = id
	im.info[id] = &ImportAccount{Name: name, Type: typ, New: true, Placeholder: placeholder}
	im.order = append(im.order, id)
	if placeholder {
		im.warn("account %q isn't in the file but transfers name it; created it as an asset account", name)
	}
	return id, nil
}

// category returns the ID of a category by full name ("Auto:Fuel"),
// creating it and any missing parents. incomeHint guesses the kind of a
// new top-level category the file doesn't define.
func (im *qifImporter) category(fullName string, incomeHint bool) (int64, error) {
	var parts []string
	for _, p := range strings.Split(fullName, ":") {
		if p = truncate(p, 100); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return 0, nil
	}
	var parent sql.NullInt64
	var path string
	parentKind := ""
	for i, part := range parts {
		if i == 0 {
			path = part
		} else {
			path += ":" + part
		}
		key := strings.ToLower(path)
		if id, ok := im.categories[key]; ok {
			parent = sql.NullInt64{Int64: id, Valid: true}
			parentKind = im.catKinds[key]
			continue
		}
		kind := parentKind
		def, defined := im.catDefs[key]
		if i == 0 {
			kind = KindExpense
			if (defined && def.Income) || (!defined && incomeHint) {
				kind = KindIncome
			}
		}
		taxDeductible := defined && def.TaxRelated && kind == KindExpense
		res, err := im.tx.ExecContext(im.ctx,
			`INSERT INTO categories (parent_id, name, kind, tax_deductible, import_batch_id) VALUES (?, ?, ?, ?, ?)`,
			parent, part, kind, taxDeductible, im.batch)
		if err != nil {
			return 0, fmt.Errorf("create category %q: %w", path, err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return 0, err
		}
		im.categories[key] = id
		im.catKinds[key] = kind
		if taxDeductible {
			im.deductible[id] = true
		}
		im.res.CategoriesCreated = append(im.res.CategoriesCreated, path)
		parent = sql.NullInt64{Int64: id, Valid: true}
		parentKind = kind
	}
	return parent.Int64, nil
}

func qifStatus(c string) string {
	switch c {
	case "c":
		return StatusCleared
	case "R":
		return StatusReconciled
	}
	return StatusUncleared
}

// planned is a transaction ready to insert.
type planned struct {
	t       Transaction
	account int64 // the QIF account it came from
	line    int
}

func transferKey(from, to int64, date string, amountTo int64) string {
	return fmt.Sprintf("%d>%d|%s|%d", from, to, date, amountTo)
}

func id64(v int64) *int64 { return &v }

// plainTransfer is a transfer planned from one account's record, waiting
// for the other account's record of it.
type plainTransfer struct {
	p        *planned
	from, to int64 // the record's account, and the other account
	amount   int64 // into from: negative when money left from
	mirrored bool  // the other account's record was found and merged
}

// transferDateSlack is how many days apart a transfer's two records may be
// dated and still be recognized as the same transfer.
const transferDateSlack = 10

// pairLooseTransfers merges transfers whose two records Quicken dated
// differently (one side's date edited, or bank matching moved it), which
// the exact match by date missed: same two accounts, opposite amounts, at
// most transferDateSlack days apart, nearest first. The merged transfer
// keeps the date of the account the money left, and a warning names it.
func (im *qifImporter) pairLooseTransfers(out []*planned, plain []*plainTransfer) []*planned {
	var loose []*plainTransfer
	for _, x := range plain {
		if !x.mirrored {
			loose = append(loose, x)
		}
	}
	used := map[*plainTransfer]bool{}
	drop := map[*planned]bool{}
	for _, a := range loose {
		if used[a] {
			continue
		}
		var best *plainTransfer
		bestDays := transferDateSlack + 1
		for _, b := range loose {
			if used[b] || b == a || b.from != a.to || b.to != a.from || b.amount != -a.amount {
				continue
			}
			if d := daysApart(a.p.t.Date, b.p.t.Date); d < bestDays {
				best, bestDays = b, d
			}
		}
		if best == nil {
			continue
		}
		keep, gone := a, best
		if keep.amount > 0 {
			keep, gone = best, a
		}
		keep.p.t.Postings[1].Status = gone.p.t.Postings[0].Status
		drop[gone.p] = true
		used[a], used[best] = true, true
		im.res.TransfersMerged++
		amount := keep.amount
		if amount < 0 {
			amount = -amount
		}
		im.warn("transfer of %s from %q to %q is dated %s in %q and %s in %q; imported once, dated %s",
			centsText(amount), im.info[keep.from].Name, im.info[keep.to].Name,
			keep.p.t.Date, im.info[keep.from].Name, gone.p.t.Date, im.info[gone.from].Name, keep.p.t.Date)
	}
	if len(drop) == 0 {
		return out
	}
	kept := out[:0]
	for _, p := range out {
		if !drop[p] {
			kept = append(kept, p)
		}
	}
	return kept
}

// daysApart is the number of days between two YYYY-MM-DD dates, or a large
// number if either doesn't parse.
func daysApart(a, b string) int {
	ta, errA := time.Parse(dateFormat, a)
	tb, errB := time.Parse(dateFormat, b)
	if errA != nil || errB != nil {
		return 1 << 30
	}
	d := ta.Sub(tb).Hours() / 24
	if d < 0 {
		d = -d
	}
	return int(d + 0.5)
}

// run imports the accounts and their transactions.
func (im *qifImporter) run(f *qif.File) error {
	// Create every account first, in file order, so transfers can name them.
	acctIDs := make([]int64, len(f.Accounts))
	for i, a := range f.Accounts {
		id, err := im.account(a.Name, a.Type, false)
		if err != nil {
			return err
		}
		acctIDs[i] = id
		info := im.info[id]
		info.Investment = a.IsInvestment()
		info.Transactions += len(a.Transactions)
		for _, t := range a.Transactions {
			info.QIFTotal += t.Amount
		}
		if a.IsInvestment() {
			im.res.InvestmentRecordsSkipped += a.InvestmentRecords
		}
	}

	// The category list comes over even where nothing uses a category,
	// unless only used ones were asked for: transactions create those as
	// they go (counted as skipped after the transactions are imported).
	if !im.skipUnused {
		for _, c := range f.Categories {
			if _, err := im.category(c.Name, c.Income); err != nil {
				return err
			}
		}
	}

	// Split transactions are built first: a transfer leg inside a split is
	// mirrored by a plain transaction in the other account, which must be
	// recognized as the same money whichever comes first in the file.
	splitLegs := map[string][]*Posting{}
	prebuilt := map[[2]int]*planned{}
	for ai, a := range f.Accounts {
		for ti, q := range a.Transactions {
			if len(q.Splits) == 0 {
				continue
			}
			p, legs, err := im.buildSplit(acctIDs[ai], a.Name, q)
			if err != nil {
				return err
			}
			prebuilt[[2]int{ai, ti}] = p
			for key, posting := range legs {
				splitLegs[key] = append(splitLegs[key], posting...)
			}
		}
	}

	// Plain transfers already planned, waiting for their mirror.
	emitted := map[string][]*Posting{}
	var plain []*plainTransfer             // plain transfers planned from one side
	byLeg := map[*Posting]*plainTransfer{} // keyed by the other side's posting
	var out []*planned
	for ai, a := range f.Accounts {
		aid := acctIDs[ai]
		for ti, q := range a.Transactions {
			if p, ok := prebuilt[[2]int{ai, ti}]; ok {
				out = append(out, p)
				continue
			}
			cat, transfer, class := qif.SplitCategory(q.Category)
			t := Transaction{
				Date:        q.Date,
				Payee:       truncate(q.Payee, 200),
				Memo:        truncate(q.Memo, 1000),
				CheckNumber: truncate(q.Number, 20),
				Kind:        KindNormal,
			}
			if class != "" {
				t.Tags = []string{truncate(class, 50)}
			}
			main := Posting{AccountID: id64(aid), Amount: q.Amount, Status: qifStatus(q.Cleared)}

			switch {
			case transfer != "" && strings.EqualFold(truncate(transfer, 100), truncate(a.Name, 100)):
				// "Opening Balance" in Quicken is a transfer from the
				// account to itself.
				if q.Amount == 0 {
					continue
				}
				t.Kind = KindOpening
				if t.Payee == "" {
					t.Payee = "Opening Balance"
				}
				t.Postings = []Posting{main, {Amount: -q.Amount}}
				im.res.OpeningBalances++

			case transfer != "":
				bid, err := im.account(transfer, "", !im.fileNames[strings.ToLower(transfer)])
				if err != nil {
					return err
				}
				// The mirror is money arriving here from B: a split leg in
				// B or a plain transfer from B already planned.
				key := transferKey(bid, aid, q.Date, q.Amount)
				if legs := splitLegs[key]; len(legs) > 0 {
					legs[0].Status = main.Status
					splitLegs[key] = legs[1:]
					im.res.TransfersMerged++
					continue
				}
				if legs := emitted[key]; len(legs) > 0 {
					legs[0].Status = main.Status
					byLeg[legs[0]].mirrored = true
					emitted[key] = legs[1:]
					im.res.TransfersMerged++
					continue
				}
				t.Postings = []Posting{main, {AccountID: id64(bid), Amount: -q.Amount}}
				p := &planned{t: t, account: aid, line: q.Line}
				back := transferKey(aid, bid, q.Date, -q.Amount)
				emitted[back] = append(emitted[back], &p.t.Postings[1])
				pt := &plainTransfer{p: p, from: aid, to: bid, amount: q.Amount}
				plain = append(plain, pt)
				byLeg[&p.t.Postings[1]] = pt
				out = append(out, p)
				continue

			default:
				cid, err := im.category(cat, q.Amount > 0)
				if err != nil {
					return err
				}
				counter := Posting{Amount: -q.Amount}
				if cid != 0 {
					counter.CategoryID = id64(cid)
				}
				t.Postings = []Posting{main, counter}
			}
			out = append(out, &planned{t: t, account: aid, line: q.Line})
		}
	}

	out = im.pairLooseTransfers(out, plain)

	for _, p := range out {
		if err := im.insert(p); err != nil {
			return err
		}
	}
	im.res.Transactions = len(out)
	if im.skipUnused {
		for key := range im.catDefs {
			if _, created := im.categories[key]; !created {
				im.res.UnusedCategoriesSkipped++
			}
		}
	}
	return nil
}

// buildSplit plans a split transaction. It returns the transfer legs it
// contains, keyed for matching their mirrors.
func (im *qifImporter) buildSplit(aid int64, acctName string, q qif.Transaction) (*planned, map[string][]*Posting, error) {
	t := Transaction{
		Date:        q.Date,
		Payee:       truncate(q.Payee, 200),
		Memo:        truncate(q.Memo, 1000),
		CheckNumber: truncate(q.Number, 20),
		Kind:        KindNormal,
	}
	postings := []Posting{{AccountID: id64(aid), Amount: q.Amount, Status: qifStatus(q.Cleared)}}
	var sum int64
	tags := map[string]bool{}
	type legRef struct {
		key   string
		index int
	}
	var refs []legRef
	for _, sp := range q.Splits {
		sum += sp.Amount
		cat, transfer, class := qif.SplitCategory(sp.Category)
		if class != "" {
			tags[truncate(class, 50)] = true
		}
		p := Posting{Amount: -sp.Amount, Memo: truncate(sp.Memo, 1000)}
		switch {
		case transfer != "" && strings.EqualFold(truncate(transfer, 100), truncate(acctName, 100)):
			im.warn("line %d: split line transfers to its own account %q; imported as uncategorized", q.Line, acctName)
		case transfer != "":
			bid, err := im.account(transfer, "", !im.fileNames[strings.ToLower(transfer)])
			if err != nil {
				return nil, nil, err
			}
			p.AccountID = id64(bid)
			refs = append(refs, legRef{transferKey(aid, bid, q.Date, -sp.Amount), len(postings)})
		default:
			cid, err := im.category(cat, sp.Amount > 0)
			if err != nil {
				return nil, nil, err
			}
			if cid != 0 {
				p.CategoryID = id64(cid)
			}
		}
		postings = append(postings, p)
	}
	if sum != q.Amount {
		im.warn("line %d: split lines add up to %d cents but the transaction is %d; the difference is uncategorized",
			q.Line, sum, q.Amount)
		postings = append(postings, Posting{Amount: sum - q.Amount})
	}
	for tag := range tags {
		t.Tags = append(t.Tags, tag)
	}
	t.Postings = postings
	p := &planned{t: t, account: aid, line: q.Line}
	legs := map[string][]*Posting{}
	for _, r := range refs {
		legs[r.key] = append(legs[r.key], &p.t.Postings[r.index])
	}
	return p, legs, nil
}

// insert validates and writes one planned transaction.
func (im *qifImporter) insert(p *planned) error {
	t := p.t
	if err := normalizeTransaction(im.ctx, im.tx, &t); err != nil {
		var ie *InputError
		if errors.As(err, &ie) {
			return inputErr("account %q, line %d: %s", im.info[p.account].Name, p.line, ie.Msg)
		}
		return err
	}
	// Like the transaction editor: a line in a tax-deductible category
	// marks the transaction tax deductible.
	for _, p := range t.Postings {
		if p.CategoryID != nil && im.deductible[*p.CategoryID] {
			t.TaxDeductible = true
		}
	}
	if err := checkOpen(im.ctx, im.tx, t.Date); err != nil {
		return err
	}
	res, err := im.tx.ExecContext(im.ctx,
		`INSERT INTO transactions (date, payee, memo, check_number, kind, tax_deductible, import_batch_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.Date, t.Payee, t.Memo, t.CheckNumber, t.Kind, t.TaxDeductible, im.batch)
	if err != nil {
		return err
	}
	if t.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	return writeLines(im.ctx, im.tx, t)
}

// verify fills in each account's imported total and new balance.
func (im *qifImporter) verify() error {
	for _, id := range im.order {
		info := im.info[id]
		if err := im.tx.QueryRowContext(im.ctx, `
			SELECT coalesce(sum(p.amount), 0) FROM postings p JOIN transactions t ON t.id = p.transaction_id
			WHERE t.import_batch_id = ? AND p.account_id = ?`, im.batch, id).Scan(&info.Imported); err != nil {
			return err
		}
		acct, err := getAccount(im.ctx, im.tx, id)
		if err != nil {
			return err
		}
		info.Balance = acct.Balance
		info.Verified = !info.Investment && !info.Placeholder && info.Imported == info.QIFTotal
		info.NotExported = !info.Investment && !info.Placeholder && info.Transactions == 0 && info.Imported != 0
		im.res.Accounts = append(im.res.Accounts, *info)
	}
	return nil
}

// ImportBatch is one past import.
type ImportBatch struct {
	ID       int64           `json:"id"`
	At       string          `json:"at"`
	Username string          `json:"username"`
	Source   string          `json:"source"`
	Filename string          `json:"filename"`
	Summary  json.RawMessage `json:"summary"`
	UndoneAt *string         `json:"undone_at"`
}

// Imports lists past imports, newest first.
func (s *Store) Imports(ctx context.Context) ([]ImportBatch, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, at, username, source, filename, summary, undone_at FROM import_batches ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ImportBatch{}
	for rows.Next() {
		var b ImportBatch
		var summary string
		var undone sql.NullString
		if err := rows.Scan(&b.ID, &b.At, &b.Username, &b.Source, &b.Filename, &summary, &undone); err != nil {
			return nil, err
		}
		b.Summary = json.RawMessage(summary)
		if undone.Valid {
			b.UndoneAt = &undone.String
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// UndoImport deletes everything an import created: its transactions (even
// if edited since), then its categories and accounts that nothing else
// uses. Accounts or categories still in use are kept and counted.
func (s *Store) UndoImport(ctx context.Context, actor audit.Actor, id int64) (map[string]int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var undone sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT undone_at FROM import_batches WHERE id = ?`, id).Scan(&undone)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if undone.Valid {
		return nil, inputErr("import %d was already undone", id)
	}

	counts := map[string]int{}
	var oldest string
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(min(date), '') FROM transactions WHERE import_batch_id = ?`, id).Scan(&oldest); err != nil {
		return nil, err
	}
	if oldest != "" {
		if err := checkOpen(ctx, tx, oldest); err != nil {
			return nil, err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM transactions WHERE import_batch_id = ?`, id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	counts["transactions"] = int(n)

	// Categories: delete unused leaves repeatedly, so whole imported
	// subtrees go.
	for {
		res, err := tx.ExecContext(ctx, `
			DELETE FROM categories WHERE import_batch_id = ?
			  AND id NOT IN (SELECT category_id FROM postings WHERE category_id IS NOT NULL)
			  AND id NOT IN (SELECT parent_id FROM categories WHERE parent_id IS NOT NULL)`, id)
		if err != nil {
			return nil, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			break
		}
		counts["categories"] += int(n)
	}
	res, err = tx.ExecContext(ctx, `
		DELETE FROM accounts WHERE import_batch_id = ?
		  AND id NOT IN (SELECT account_id FROM postings WHERE account_id IS NOT NULL)`, id)
	if err != nil {
		return nil, err
	}
	n, _ = res.RowsAffected()
	counts["accounts"] = int(n)
	for table, key := range map[string]string{"categories": "categories_kept", "accounts": "accounts_kept"} {
		var kept int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM `+table+` WHERE import_batch_id = ?`, id).Scan(&kept); err != nil {
			return nil, err
		}
		counts[key] = kept
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE import_batches SET undone_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ?`, id); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, tx, actor, "undo_import", "import_batch", id, nil, counts); err != nil {
		return nil, err
	}
	return counts, tx.Commit()
}
