// SPDX-License-Identifier: AGPL-3.0-or-later

package banksync

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/db"
	"github.com/tvjay/keepledger/internal/ledger"
	"github.com/tvjay/keepledger/internal/simplefin"
)

// TestSync runs a connection from setup token to reviewed ledger.
func TestSync(t *testing.T) {
	ctx := context.Background()
	actor := audit.System
	posted := func(date string) int64 {
		d, err := time.Parse("2006-01-02", date)
		if err != nil {
			t.Fatal(err)
		}
		return d.Add(12 * time.Hour).Unix()
	}
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Write([]byte(strings.Replace(srv.URL, "https://", "https://u:secretpw@", 1)))
			return
		}
		fmt.Fprintf(w, `{"connections": [{"conn_id": "c", "name": "Bank"}], "accounts": [{
			"id": "a", "name": "Checking", "conn_id": "c", "currency": "USD", "balance": "-35.00", "balance-date": %d,
			"transactions": [
				{"id": "1", "posted": %d, "amount": "-10.00", "description": "GROCER 123"},
				{"id": "2", "posted": %d, "amount": "-10.00", "description": "GROCER 123"},
				{"id": "3", "posted": %d, "amount": "-15.00", "description": "POWER CO"}
			]}]}`, posted("2026-03-12"), posted("2026-03-10"), posted("2026-03-11"), posted("2026-03-12"))
	}))
	defer srv.Close()

	d, err := db.Open(filepath.Join(t.TempDir(), db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	keyFile := filepath.Join(t.TempDir(), "secret.key")
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	if err := os.WriteFile(keyFile, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(d, keyFile)
	s.Client = &simplefin.Client{HTTP: srv.Client()}
	clock := time.Date(2026, 3, 13, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	l := ledger.NewStore(d)

	if _, err := s.Sync(ctx, "t", 0); err != ErrNotConnected {
		t.Fatalf("sync without a connection: %v", err)
	}
	token := base64.StdEncoding.EncodeToString([]byte(srv.URL + "/claim/x"))
	if err := s.Connect(ctx, actor, token); err != nil {
		t.Fatal(err)
	}
	var sealed []byte
	if err := d.QueryRow(`SELECT access FROM bank_connection`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sealed), "secretpw") {
		t.Error("access URL stored in the clear")
	}
	if due, err := s.due(ctx); err != nil || !due {
		t.Errorf("due after connecting: %v %v", due, err)
	}

	run, err := s.Sync(ctx, "t", 0)
	if err != nil || !run.OK || run.Downloaded != 3 {
		t.Fatalf("first sync: %+v %v", run, err)
	}
	if _, err := s.Sync(ctx, "t", 0); err == nil {
		t.Error("synced twice in a row")
	}
	clock = clock.Add(2 * time.Minute)
	if run, err = s.Sync(ctx, "t", 0); err != nil || run.Downloaded != 0 {
		t.Fatalf("second sync: %+v %v", run, err)
	}
	if due, err := s.due(ctx); err != nil || due {
		t.Errorf("due right after syncing: %v %v", due, err)
	}

	checking, err := l.CreateAccount(ctx, actor, ledger.Account{Name: "Checking", Type: "checking"}, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	food, err := l.CreateCategory(ctx, actor, ledger.Category{Name: "Food", Kind: ledger.KindExpense})
	if err != nil {
		t.Fatal(err)
	}
	// Typed in by hand before the bank had it.
	typed, err := l.CreateTransaction(ctx, actor, ledger.Transaction{
		Date: "2026-03-09", Payee: "Grocer", Postings: []ledger.Posting{
			{AccountID: &checking.ID, Amount: -1000},
			{CategoryID: &food.ID, Amount: 1000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	review := func() ledger.BankReview {
		t.Helper()
		r, err := l.BankReview(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if n := len(review().Waiting); n != 0 {
		t.Fatalf("%d waiting before an account is chosen", n)
	}
	banks, err := l.BankAccounts(ctx)
	if err != nil || len(banks) != 1 {
		t.Fatalf("bank accounts: %+v %v", banks, err)
	}
	if err := l.SetBankAccount(ctx, actor, banks[0].ID, &checking.ID, false, nil); err != nil {
		t.Fatal(err)
	}

	r := review()
	if len(r.Waiting) != 3 {
		t.Fatalf("waiting: %+v", r.Waiting)
	}
	first, second, power := r.Waiting[0], r.Waiting[1], r.Waiting[2]
	if first.Match == nil || first.Match.TransactionID != typed.ID || second.Match != nil || power.Match != nil {
		t.Fatalf("matches: %+v", r.Waiting)
	}

	if err := l.AcceptDownloads(ctx, actor, []ledger.MatchPair{{ID: first.ID, TransactionID: typed.ID}}, nil); err != nil {
		t.Fatal(err)
	}
	status := func(id int64) string {
		t.Helper()
		x, err := l.Transaction(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return x.Postings[0].Status
	}
	if got := status(typed.ID); got != ledger.StatusCleared {
		t.Errorf("matched transaction is %s", got)
	}
	if err := l.AcceptDownloads(ctx, actor, []ledger.MatchPair{{ID: second.ID, TransactionID: typed.ID}}, nil); err == nil {
		t.Error("matched one transaction twice")
	}

	// The same description now suggests how the first one was recorded.
	r = review()
	if got := r.Waiting[0]; got.Payee != "Grocer" || got.CategoryID == nil || *got.CategoryID != food.ID {
		t.Errorf("suggestion: %+v", got)
	}
	added, err := l.AddDownload(ctx, actor, second.ID, ledger.AddDownloadOptions{Payee: "Grocer", CategoryID: &food.ID})
	if err != nil {
		t.Fatal(err)
	}
	if added.Date != "2026-03-11" || added.Postings[0].Amount != -1000 || added.Postings[0].Status != ledger.StatusCleared {
		t.Errorf("added: %+v", added)
	}
	if _, err := l.AddDownload(ctx, actor, second.ID, ledger.AddDownloadOptions{}); err == nil {
		t.Error("added a download twice")
	}
	if err := l.DismissDownload(ctx, actor, power.ID); err != nil {
		t.Fatal(err)
	}
	r = review()
	if len(r.Waiting) != 0 || len(r.Handled) != 3 {
		t.Fatalf("after handling: %+v", r)
	}
	banks, err = l.BankAccounts(ctx)
	if err != nil || banks[0].Balance != -3500 || *banks[0].LedgerBalance != -2000 {
		t.Errorf("balances: %+v %v", banks, err)
	}

	// Deleting an added transaction sends its download back to review.
	if err := l.DeleteTransaction(ctx, actor, added.ID); err != nil {
		t.Fatal(err)
	}
	if r = review(); len(r.Waiting) != 1 || r.Waiting[0].ID != second.ID {
		t.Fatalf("after deleting: %+v", r.Waiting)
	}
	for _, id := range []int64{first.ID, power.ID} {
		if err := l.UndoDownload(ctx, actor, id); err != nil {
			t.Fatal(err)
		}
	}
	if got := status(typed.ID); got != ledger.StatusUncleared {
		t.Errorf("after undoing the match: %s", got)
	}
	if n := len(review().Waiting); n != 3 {
		t.Errorf("%d waiting after undo", n)
	}

	from := "2026-03-12"
	if err := l.SetBankAccount(ctx, actor, banks[0].ID, &checking.ID, false, &from); err != nil {
		t.Fatal(err)
	}
	if n := len(review().Waiting); n != 1 {
		t.Errorf("%d waiting from %s", n, from)
	}

	// A different key can't read the saved connection.
	other := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32)))
	if err := os.WriteFile(keyFile, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Hour)
	if run, err = s.Sync(ctx, "t", 0); err != nil || run.OK || len(run.Messages) != 1 {
		t.Errorf("wrong key: %+v %v", run, err)
	}
	if err := s.Disconnect(ctx, actor); err != nil {
		t.Fatal(err)
	}

	// Reset clears the downloads too.
	if _, err := l.ClearAll(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if banks, err = l.BankAccounts(ctx); err != nil || len(banks) != 0 {
		t.Errorf("after reset: %+v %v", banks, err)
	}
}

// TestAcceptAll adds both sides of a transfer between two bank accounts and
// an ordinary payment in one go, and nothing at all if one of them fails.
func TestAcceptAll(t *testing.T) {
	ctx := context.Background()
	actor := audit.System
	d, err := db.Open(filepath.Join(t.TempDir(), db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	l := ledger.NewStore(d)
	day := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	download := func(id string, amount int64) []simplefin.Transaction {
		return []simplefin.Transaction{{ID: id, Posted: day, Amount: amount, Description: "MOVE " + id}}
	}
	checkingTxns := append(download("out", -5000), download("fee", -200)...)
	if _, err := l.SaveDownload(ctx, []simplefin.Account{
		{ConnectionID: "c", ID: "1", Name: "Checking", Currency: "USD", BalanceDate: day, Transactions: checkingTxns},
		{ConnectionID: "c", ID: "2", Name: "Savings", Currency: "USD", BalanceDate: day, Transactions: download("in", 5000)},
	}); err != nil {
		t.Fatal(err)
	}
	banks, err := l.BankAccounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, b := range banks {
		// Both banks report a zero balance, so the suggested opening balance
		// undoes the downloads.
		a, err := l.CreateBankAccount(ctx, actor, b.ID, b.Name, "checking", b.OpeningBalance, b.OpeningDate)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.CreateBankAccount(ctx, actor, b.ID, b.Name+" 2", "checking", 0, ""); err == nil {
			t.Error("created a second account for one bank account")
		}
		if b.OpeningDate != "2026-03-10" || b.FirstDate != "2026-03-10" || a.Balance != b.OpeningBalance {
			t.Errorf("opening: %+v, account %+v", b, a)
		}
		ids[b.Name] = a.ID
	}
	review, err := l.BankReview(ctx)
	if err != nil || len(review.Waiting) != 3 {
		t.Fatalf("waiting: %+v %v", review.Waiting, err)
	}
	savings := ids["Savings"]
	var adds []ledger.NewDownload
	for _, w := range review.Waiting {
		n := ledger.NewDownload{ID: w.ID}
		n.Payee = w.Payee
		if w.Description == "MOVE out" {
			n.TransferAccountID = &savings
		}
		adds = append(adds, n)
	}
	count := func() (n int) {
		t.Helper()
		if err := d.QueryRow(`SELECT count(*) FROM transactions WHERE kind = 'normal'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	bad := append(append([]ledger.NewDownload{}, adds...), ledger.NewDownload{ID: 999})
	if err := l.AcceptDownloads(ctx, actor, nil, bad); err == nil || count() != 0 {
		t.Fatalf("with a bad one: %v, %d transactions", err, count())
	}
	if err := l.AcceptDownloads(ctx, actor, nil, adds); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 2 {
		t.Errorf("%d transactions, want the transfer once and the fee", n)
	}
	if review, err = l.BankReview(ctx); err != nil || len(review.Waiting) != 0 {
		t.Errorf("still waiting: %+v %v", review.Waiting, err)
	}
	a, err := l.Account(ctx, savings)
	if err != nil || a.Balance != 0 || a.ClearedBalance != 0 {
		t.Errorf("savings: %+v %v", a, err)
	}
}

// TestTransferAbsorbsOtherSide: both banks' sides of a transfer were added as
// uncategorized; making one a transfer folds the other into it.
func TestTransferAbsorbsOtherSide(t *testing.T) {
	ctx := context.Background()
	actor := audit.System
	d, err := db.Open(filepath.Join(t.TempDir(), db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	l := ledger.NewStore(d)
	day := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	if _, err := l.SaveDownload(ctx, []simplefin.Account{
		{ConnectionID: "c", ID: "1", Name: "Savings", Currency: "USD", BalanceDate: day,
			Transactions: []simplefin.Transaction{{ID: "out", Posted: day, Amount: -5000, Description: "TO CHECKING"}}},
		{ConnectionID: "c", ID: "2", Name: "Checking", Currency: "USD", BalanceDate: day,
			Transactions: []simplefin.Transaction{{ID: "in", Posted: day.AddDate(0, 0, 1), Amount: 5000, Description: "FROM SAVINGS"}}},
	}); err != nil {
		t.Fatal(err)
	}
	banks, err := l.BankAccounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, b := range banks {
		a, err := l.CreateBankAccount(ctx, actor, b.ID, b.Name, "checking", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		ids[b.Name] = a.ID
	}
	savings, checking := ids["Savings"], ids["Checking"]
	review, err := l.BankReview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	added := map[string]ledger.Transaction{}
	for _, w := range review.Waiting {
		x, err := l.AddDownload(ctx, actor, w.ID, ledger.AddDownloadOptions{Memo: w.Description})
		if err != nil {
			t.Fatal(err)
		}
		added[w.Description] = x
	}
	out := added["TO CHECKING"]
	out.Postings[1].AccountID = &checking
	got, err := l.UpdateTransaction(ctx, actor, out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Transaction(ctx, added["FROM SAVINGS"].ID); err != ledger.ErrNotFound {
		t.Errorf("the other side is still there: %v", err)
	}
	if p := got.Postings[1]; p.Status != ledger.StatusCleared || p.Memo != "FROM SAVINGS" {
		t.Errorf("transfer line: %+v", p)
	}
	for id, want := range map[int64]int64{savings: -5000, checking: 5000} {
		if a, err := l.Account(ctx, id); err != nil || a.Balance != want {
			t.Errorf("balance %+v %v, want %d", a, err, want)
		}
	}
	if review, err = l.BankReview(ctx); err != nil || len(review.Waiting) != 0 {
		t.Errorf("waiting again: %+v %v", review.Waiting, err)
	}
	// Saving the transfer again takes nothing else.
	if _, err := l.UpdateTransaction(ctx, actor, got); err != nil {
		t.Fatal(err)
	}
}

func TestReach(t *testing.T) {
	const day = 24 * time.Hour
	for days, want := range map[int]time.Duration{0: history, 30: 30 * day, 60: 60 * day, 90: 90*day - time.Hour} {
		if err := CheckDays(days); err != nil || reach(days) != want {
			t.Errorf("%d days: %v %v", days, reach(days), err)
		}
	}
	if CheckDays(365) == nil {
		t.Error("365 days allowed")
	}
}
