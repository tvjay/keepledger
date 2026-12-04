// SPDX-License-Identifier: AGPL-3.0-or-later

package simplefin

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCents(t *testing.T) {
	good := map[string]int64{
		"0": 0, "100": 10000, "-33293.43": -3329343, "+1.5": 150, ".07": 7, "-.5": -50, "12.3400": 1234,
	}
	for in, want := range good {
		got, err := Cents(in)
		if err != nil || got != want {
			t.Errorf("Cents(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "-", ".", "1.005", "1,000", "abc", "1e3", "--1", "99999999999999"} {
		if got, err := Cents(in); err == nil {
			t.Errorf("Cents(%q) = %d, want an error", in, got)
		}
	}
}

func TestClaimAndAccounts(t *testing.T) {
	claimed := false
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/claim/abc":
			if claimed {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			claimed = true
			w.Write([]byte(strings.Replace(srv.URL, "https://", "https://user:pw@", 1) + "/simplefin"))
		case "/simplefin/accounts":
			user, pw, _ := r.BasicAuth()
			if user != "user" || pw != "pw" || r.URL.Query().Get("start-date") != "1000" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Write([]byte(`{
				"errlist": [{"code": "con.auth", "msg": "Log in again\u0007 at your bank"}],
				"connections": [{"conn_id": "c1", "name": "A Bank"}],
				"accounts": [{
					"id": "a1", "name": "Checking", "conn_id": "c1", "currency": "USD",
					"balance": "10.25", "balance-date": 2000,
					"transactions": [
						{"id": "t1", "posted": 1500, "amount": "-04.00", "description": "COFFEE   SHOP", "payee": "Coffee Shop"},
						{"id": "t2", "posted": 0, "amount": "-9.00", "description": "waiting", "pending": true},
						{"id": "", "posted": 1500, "amount": "1.00", "description": "no id"}
					]
				}]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client()}
	ctx := context.Background()
	token := base64.StdEncoding.EncodeToString([]byte(srv.URL + "/claim/abc"))

	access, err := c.Claim(ctx, " "+token+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Claim(ctx, token); err == nil || !strings.Contains(err.Error(), "already used") {
		t.Errorf("second claim: %v", err)
	}
	plain := base64.StdEncoding.EncodeToString([]byte("http://example.com/claim"))
	if _, err := c.Claim(ctx, plain); err == nil {
		t.Error("claimed over plain HTTP")
	}

	res, err := c.Accounts(ctx, access, time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Accounts) != 1 {
		t.Fatalf("accounts: %+v", res)
	}
	a := res.Accounts[0]
	if a.Org != "A Bank" || a.Balance != 1025 || len(a.Transactions) != 1 {
		t.Errorf("account: %+v", a)
	}
	if got := a.Transactions[0]; got.Amount != -400 || got.Description != "COFFEE SHOP" || got.Payee != "Coffee Shop" {
		t.Errorf("transaction: %+v", got)
	}
	if len(res.Warnings) != 2 || res.Warnings[0] != "Log in again at your bank" {
		t.Errorf("warnings: %q", res.Warnings)
	}

	bad := strings.Replace(access, "user:pw@", "user:wrong@", 1)
	_, err = c.Accounts(ctx, bad, time.Unix(1000, 0))
	if err == nil || strings.Contains(err.Error(), "wrong") {
		t.Errorf("bad password: %v", err)
	}
}
