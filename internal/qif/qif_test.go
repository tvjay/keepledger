// SPDX-License-Identifier: AGPL-3.0-or-later

package qif

import (
	"os"
	"strings"
	"testing"
)

func TestParseSample(t *testing.T) {
	f, err := os.Open("testdata/sample.qif")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	q, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Warnings) != 0 {
		t.Errorf("warnings: %v", q.Warnings)
	}

	names := []string{}
	for _, a := range q.Accounts {
		names = append(names, a.Name+"/"+a.Type)
	}
	if got := strings.Join(names, ","); got != "Checking/Bank,Savings/Bank,Visa/CCard,Brokerage/Invst" {
		t.Errorf("accounts %s", got)
	}

	chk := q.Accounts[0]
	if len(chk.Transactions) != 5 {
		t.Fatalf("checking has %d transactions", len(chk.Transactions))
	}
	open := chk.Transactions[0]
	if open.Date != "1998-01-01" || open.Amount != 100000 || open.Cleared != "R" || open.Category != "[Checking]" {
		t.Errorf("opening %+v", open)
	}
	kroger := chk.Transactions[1]
	if kroger.Date != "2005-02-03" || kroger.Amount != -8000 || kroger.Cleared != "c" || kroger.Number != "1001" ||
		len(kroger.Splits) != 2 || kroger.Splits[0].Memo != "food" || kroger.Splits[1].Amount != -3000 {
		t.Errorf("split %+v", kroger)
	}

	visa := q.Accounts[2]
	if visa.Transactions[0].Payee != "Café" {
		t.Errorf("Windows-1252 payee decoded as %q", visa.Transactions[0].Payee)
	}
	if !q.Accounts[3].IsInvestment() || q.Accounts[3].InvestmentRecords != 1 {
		t.Errorf("investment account %+v", q.Accounts[3])
	}

	if len(q.Categories) != 4 || !q.Categories[0].Income || !q.Categories[0].TaxRelated || q.Categories[2].Name != "Auto:Fuel" {
		t.Errorf("categories %+v", q.Categories)
	}
	if len(q.Classes) != 1 || q.Memorized != 1 {
		t.Errorf("classes %v, memorized %d", q.Classes, q.Memorized)
	}
}

func TestParseDate(t *testing.T) {
	good := map[string]string{
		"1/5/98":     "1998-01-05",
		"1/5'05":     "2005-01-05",
		" 1/ 5' 5":   "2005-01-05",
		"12/31/1999": "1999-12-31",
		"2/29'24":    "2024-02-29",
		"3/4/05":     "2005-03-04",
		"2024-06-30": "2024-06-30",
	}
	for in, want := range good {
		if got, err := ParseDate(in); err != nil || got != want {
			t.Errorf("ParseDate(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"2/30'24", "13/1/05", "yesterday", "1/2"} {
		if _, err := ParseDate(in); err == nil {
			t.Errorf("ParseDate(%q) accepted", in)
		}
	}
}

func TestParseAmount(t *testing.T) {
	good := map[string]int64{
		"1,234.56": 123456,
		"-80.00":   -8000,
		"-.5":      -50,
		"12":       1200,
		"3.500":    350,
		"$1.00":    100,
	}
	for in, want := range good {
		if got, err := ParseAmount(in); err != nil || got != want {
			t.Errorf("ParseAmount(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "abc", "1.005", "-"} {
		if _, err := ParseAmount(in); err == nil {
			t.Errorf("ParseAmount(%q) accepted", in)
		}
	}
}

func TestSplitCategory(t *testing.T) {
	tests := []struct{ in, cat, transfer, class string }{
		{"Auto:Fuel", "Auto:Fuel", "", ""},
		{"Auto:Fuel/Trip", "Auto:Fuel", "", "Trip"},
		{"[Savings]", "", "Savings", ""},
		{"[Savings]/Trip", "", "Savings", "Trip"},
		{"", "", "", ""},
	}
	for _, tt := range tests {
		c, tr, cl := SplitCategory(tt.in)
		if c != tt.cat || tr != tt.transfer || cl != tt.class {
			t.Errorf("SplitCategory(%q) = %q %q %q", tt.in, c, tr, cl)
		}
	}
}

func TestSingleRegisterExport(t *testing.T) {
	q, err := Parse(strings.NewReader("!Type:Bank\nD1/2/2020\nT-5.00\nPShop\n^\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Accounts) != 1 || q.Accounts[0].Name != "Imported Bank" || len(q.Accounts[0].Transactions) != 1 {
		t.Errorf("accounts %+v", q.Accounts)
	}
	if len(q.Warnings) != 1 {
		t.Errorf("want one warning about the missing account name, got %v", q.Warnings)
	}
}
