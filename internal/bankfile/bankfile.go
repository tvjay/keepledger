// SPDX-License-Identifier: AGPL-3.0-or-later

// Package bankfile reads the transaction files banks let you download:
// OFX and QFX (the same format) and CSV. It only parses; what the rows mean
// for the ledger is decided elsewhere.
package bankfile

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tvjay/keepledger/internal/qif"
)

// Row is one transaction in a file.
type Row struct {
	// ID identifies the row so reading the same file again finds the same
	// rows: the bank's own number for OFX, a fingerprint for CSV.
	ID          string `json:"id"`
	Date        string `json:"date"` // YYYY-MM-DD
	Amount      int64  `json:"amount"`
	Description string `json:"description"`
}

// Parse reads data as OFX/QFX or CSV, whichever it looks like.
func Parse(data []byte) ([]Row, error) {
	text := strings.TrimPrefix(string(data), "\ufeff")
	head := text
	if len(head) > 4096 {
		head = head[:4096]
	}
	upper := strings.ToUpper(head)
	if strings.Contains(upper, "OFXHEADER") || strings.Contains(upper, "<OFX") {
		return parseOFX(text)
	}
	return parseCSV(text)
}

// ParseAmount reads a money amount such as "-1,234.50", "(12.30)", "$5" or
// "12.30-" into cents. Banks' sign styles are normalized here; the digits
// are read by qif.ParseAmount.
func ParseAmount(s string) (int64, error) {
	s = strings.TrimSpace(s)
	neg := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		neg, s = true, s[1:len(s)-1]
	}
	s = strings.NewReplacer("$", "", " ", "", " ", "").Replace(s)
	if strings.HasSuffix(s, "-") {
		neg, s = !neg, strings.TrimSuffix(s, "-")
	}
	if strings.HasPrefix(s, "-") {
		neg, s = !neg, s[1:]
	}
	n, err := qif.ParseAmount(s)
	if err != nil {
		return 0, err
	}
	if neg {
		n = -n
	}
	return n, nil
}

var ofxTxn = regexp.MustCompile(`(?is)<STMTTRN>(.*?)(?:</STMTTRN>|<STMTTRN>|</BANKTRANLIST>|$)`)

// ofxField returns the value of the first <tag> in block. OFX 1 has no
// closing tags (the value runs to the next "<"); OFX 2 has them.
func ofxField(block, tag string) string {
	i := strings.Index(strings.ToUpper(block), "<"+tag+">")
	if i < 0 {
		return ""
	}
	v := block[i+len(tag)+2:]
	if j := strings.IndexAny(v, "<\r\n"); j >= 0 {
		v = v[:j]
	}
	return unescapeXML(strings.TrimSpace(v))
}

func unescapeXML(s string) string {
	return strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'", "&#39;", "'").Replace(s)
}

func parseOFX(text string) ([]Row, error) {
	matches := ofxTxn.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil, errors.New("no transactions found in this OFX file")
	}
	var rows []Row
	seen := map[string]bool{}
	for _, m := range matches {
		b := m[1]
		posted := ofxField(b, "DTPOSTED")
		if len(posted) < 8 {
			return nil, fmt.Errorf("a transaction has no posted date (%q)", posted)
		}
		d, err := time.Parse("20060102", posted[:8])
		if err != nil {
			return nil, fmt.Errorf("can't read the date %q", posted)
		}
		amount, err := ParseAmount(ofxField(b, "TRNAMT"))
		if err != nil {
			return nil, err
		}
		name, memo := ofxField(b, "NAME"), ofxField(b, "MEMO")
		if name == "" {
			name = ofxField(b, "PAYEE")
		}
		desc := name
		switch {
		case desc == "":
			desc = memo
		case memo != "" && !strings.EqualFold(memo, name):
			desc += " " + memo
		}
		id := ofxField(b, "FITID")
		if id == "" {
			id = fingerprint(d.Format("2006-01-02"), amount, desc, seen)
		} else {
			// Some banks reuse a FITID within one file.
			base := id
			for n := 2; seen[id]; n++ {
				id = base + "#" + strconv.Itoa(n)
			}
			seen[id] = true
		}
		rows = append(rows, Row{ID: id, Date: d.Format("2006-01-02"), Amount: amount, Description: collapse(desc)})
	}
	return rows, nil
}

// fingerprint is a row's ID when the file gives none: its content plus how
// many identical rows came before it.
func fingerprint(date string, amount int64, desc string, seen map[string]bool) string {
	base := fmt.Sprintf("%s|%d|%s", date, amount, strings.ToLower(collapse(desc)))
	for n := 1; ; n++ {
		sum := sha256.Sum256([]byte(base + "|" + strconv.Itoa(n)))
		id := "h" + hex.EncodeToString(sum[:8])
		if !seen[id] {
			seen[id] = true
			return id
		}
	}
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

// --- CSV ---

var (
	dateNames   = []string{"date", "posted date", "posting date", "post date", "transaction date", "posted", "trans date", "trans. date"}
	descNames   = []string{"description", "payee", "name", "merchant", "details", "transaction", "memo", "original description", "narrative"}
	amountNames = []string{"amount", "transaction amount", "amt"}
	debitNames  = []string{"debit", "debits", "withdrawal", "withdrawals", "money out", "paid out"}
	creditNames = []string{"credit", "credits", "deposit", "deposits", "money in", "paid in"}
	idNames     = []string{"transaction id", "id", "reference", "reference number", "fitid", "ref", "confirmation"}
)

func find(header []string, names []string) int {
	for _, n := range names {
		for i, h := range header {
			if h == n {
				return i
			}
		}
	}
	return -1
}

func parseCSV(text string) ([]Row, error) {
	delim := ','
	first := text
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = first[:i]
	}
	if c := map[rune]int{',': strings.Count(first, ","), ';': strings.Count(first, ";"), '\t': strings.Count(first, "\t")}; c[';'] > c[','] || c['\t'] > c[','] {
		delim = ';'
		if c['\t'] > c[';'] {
			delim = '\t'
		}
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.TrimLeadingSpace = true
	var records [][]string
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("can't read this as CSV: %v", err)
		}
		records = append(records, rec)
	}
	// The header is the first row (within a few, for banks that put a title
	// above it) that has a date column and an amount or debit/credit columns.
	hdr, date, desc, amount, debit, credit, idc := -1, -1, -1, -1, -1, -1, -1
	for i := 0; i < len(records) && i < 25; i++ {
		h := make([]string, len(records[i]))
		for j, c := range records[i] {
			h[j] = strings.ToLower(strings.TrimSpace(c))
		}
		d, a, db, cr := find(h, dateNames), find(h, amountNames), find(h, debitNames), find(h, creditNames)
		if d >= 0 && (a >= 0 || db >= 0 || cr >= 0) {
			hdr, date, amount, debit, credit = i, d, a, db, cr
			desc, idc = find(h, descNames), find(h, idNames)
			break
		}
	}
	if hdr < 0 {
		return nil, errors.New("can't find the columns: the first row of a CSV file needs a Date column and an Amount column (or Debit and Credit columns)")
	}
	body := records[hdr+1:]
	cell := func(rec []string, i int) string {
		if i < 0 || i >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[i])
	}
	var dates []string
	for _, rec := range body {
		dates = append(dates, dateOnly(cell(rec, date)))
	}
	layout, err := dateLayout(dates)
	if err != nil {
		return nil, err
	}
	var rows []Row
	seen := map[string]bool{}
	for n, rec := range body {
		ds := dateOnly(cell(rec, date))
		if ds == "" && strings.TrimSpace(strings.Join(rec, "")) == "" {
			continue // blank line
		}
		if ds == "" {
			continue // a total or note line
		}
		d, err := time.Parse(layout, ds)
		if err != nil {
			return nil, fmt.Errorf("line %d: can't read the date %q", hdr+2+n, ds)
		}
		var amt int64
		if amount >= 0 && cell(rec, amount) != "" {
			amt, err = ParseAmount(cell(rec, amount))
		} else {
			var out, in int64
			if s := cell(rec, debit); s != "" {
				out, err = ParseAmount(s)
			}
			if s := cell(rec, credit); s != "" && err == nil {
				in, err = ParseAmount(s)
			}
			// Debits are usually listed as positive numbers.
			if out < 0 {
				out = -out
			}
			amt = in - out
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", hdr+2+n, err)
		}
		description := collapse(cell(rec, desc))
		id := ""
		if idc >= 0 {
			id = cell(rec, idc)
		}
		day := d.Format("2006-01-02")
		if id == "" || seen[id] {
			id = fingerprint(day, amt, description, seen)
		} else {
			seen[id] = true
		}
		rows = append(rows, Row{ID: id, Date: day, Amount: amt, Description: description})
	}
	if len(rows) == 0 {
		return nil, errors.New("no transactions found in this CSV file")
	}
	return rows, nil
}

// dateLayout picks the date format the whole column uses. Slashed dates are
// month first unless some value can only be day first.
func dateLayout(dates []string) (string, error) {
	var sample string
	for _, d := range dates {
		if d != "" {
			sample = d
			break
		}
	}
	if sample == "" {
		return "", errors.New("no dates found")
	}
	if len(sample) >= 10 && sample[4] == '-' {
		return "2006-01-02", nil
	}
	if len(sample) >= 10 && sample[4] == '/' {
		return "2006/01/02", nil
	}
	sep := "/"
	if strings.Contains(sample, "-") {
		sep = "-"
	}
	dayFirst, monthFirst := false, false
	year4 := true
	for _, d := range dates {
		parts := strings.Split(d, sep)
		if len(parts) != 3 {
			continue
		}
		a, _ := strconv.Atoi(parts[0])
		b, _ := strconv.Atoi(parts[1])
		dayFirst = dayFirst || a > 12
		monthFirst = monthFirst || b > 12
		year4 = year4 && len(parts[2]) == 4
	}
	if dayFirst && monthFirst {
		return "", errors.New("the dates are not all in one format")
	}
	y := "2006"
	if !year4 {
		y = "06"
	}
	if dayFirst {
		return "02" + sep + "01" + sep + y, nil
	}
	return "1" + sep + "2" + sep + y, nil
}

// dateOnly drops a time of day after the date.
func dateOnly(s string) string {
	if i := strings.IndexAny(s, " T"); i > 0 {
		return s[:i]
	}
	return s
}
