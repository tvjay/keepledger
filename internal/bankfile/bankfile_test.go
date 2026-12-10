// SPDX-License-Identifier: AGPL-3.0-or-later

package bankfile

import "testing"

func TestParseOFX1(t *testing.T) {
	// OFX 1: SGML, no closing tags on values.
	const f = `OFXHEADER:100
DATA:OFXSGML
VERSION:102

<OFX><BANKMSGSRSV1><STMTTRNRS><STMTRS><BANKTRANLIST>
<STMTTRN>
<TRNTYPE>DEBIT
<DTPOSTED>20260105120000[-5:EST]
<TRNAMT>-45.67
<FITID>A1
<NAME>KROGER #123
<MEMO>GROCERY
</STMTTRN>
<STMTTRN>
<TRNTYPE>CREDIT
<DTPOSTED>20260106
<TRNAMT>1,000.5
<FITID>A2
<NAME>PAYROLL
</STMTTRN>
</BANKTRANLIST></STMTRS></STMTTRNRS></BANKMSGSRSV1></OFX>`
	rows, err := Parse([]byte(f))
	if err != nil || len(rows) != 2 {
		t.Fatalf("%v %v", rows, err)
	}
	if rows[0] != (Row{ID: "A1", Date: "2026-01-05", Amount: -4567, Description: "KROGER #123 GROCERY"}) {
		t.Errorf("row 0: %+v", rows[0])
	}
	if rows[1].Amount != 100050 || rows[1].Description != "PAYROLL" {
		t.Errorf("row 1: %+v", rows[1])
	}
}

func TestParseOFX2(t *testing.T) {
	const f = `<?xml version="1.0"?><?OFX OFXHEADER="200"?><OFX><STMTTRN><DTPOSTED>20260201</DTPOSTED><TRNAMT>-5.00</TRNAMT><FITID>X</FITID><NAME>AT&amp;T</NAME></STMTTRN></OFX>`
	rows, err := Parse([]byte(f))
	if err != nil || len(rows) != 1 || rows[0].Description != "AT&T" || rows[0].Amount != -500 {
		t.Fatalf("%+v %v", rows, err)
	}
}

func TestParseCSV(t *testing.T) {
	const f = "Account activity\n\nPosting Date,Description,Debit,Credit\n03/04/2026,\"COFFEE, INC\",4.50,\n03/04/2026,COFFEE INC,4.50,\n03/15/2026,REFUND,,12.00\n"
	rows, err := Parse([]byte(f))
	if err != nil || len(rows) != 3 {
		t.Fatalf("%+v %v", rows, err)
	}
	if rows[0].Date != "2026-03-04" || rows[0].Amount != -450 || rows[0].Description != "COFFEE, INC" {
		t.Errorf("row 0: %+v", rows[0])
	}
	if rows[2].Amount != 1200 {
		t.Errorf("credit: %+v", rows[2])
	}
	// Identical rows get different IDs, and the same file gives the same IDs.
	again, _ := Parse([]byte("Posting Date,Description,Debit,Credit\n03/04/2026,COFFEE INC,4.50,\n03/04/2026,COFFEE INC,4.50,\n"))
	if again[0].ID == again[1].ID || again[0].ID != rows[1].ID && again[1].ID != rows[1].ID {
		t.Errorf("ids: %v %v", again, rows)
	}
}

func TestCSVDayFirstAndSigned(t *testing.T) {
	rows, err := Parse([]byte("Date;Amount;Memo\n25/12/2026;(10,00);Gift\n01/02/2026;5,5-;x\n"))
	if err == nil {
		t.Logf("semicolon with comma decimals: %+v", rows)
	}
	rows, err = Parse([]byte("Date,Amount,Description\n25/12/2026,-10.00,Gift\n01/02/2026,\"1,000.00\",x\n"))
	if err != nil || rows[0].Date != "2026-12-25" || rows[1].Date != "2026-02-01" || rows[1].Amount != 100000 {
		t.Fatalf("%+v %v", rows, err)
	}
}

func TestCSVErrors(t *testing.T) {
	if _, err := Parse([]byte("a,b\n1,2\n")); err == nil {
		t.Error("no date column accepted")
	}
	if _, err := Parse([]byte("Date,Amount\n2026-01-01,abc\n")); err == nil {
		t.Error("bad amount accepted")
	}
}

func TestParseAmount(t *testing.T) {
	for in, want := range map[string]int64{"12": 1200, "-0.5": -50, "(3.20)": -320, "$1,234.5": 123450, "7.00-": -700, "1.000": 100} {
		if got, err := ParseAmount(in); err != nil || got != want {
			t.Errorf("%q: %d %v", in, got, err)
		}
	}
	if _, err := ParseAmount("1.234"); err == nil {
		t.Error("fraction of a cent accepted")
	}
}
