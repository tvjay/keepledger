// SPDX-License-Identifier: AGPL-3.0-or-later

// Package qif parses Quicken Interchange Format (QIF) exports.
//
// A QIF file is a sequence of "!" header lines, each followed by records of
// one-letter-prefixed lines ending in "^". Quicken's full export starts with
// an account list (between !Option:AutoSwitch and !Clear:AutoSwitch), then
// categories and classes, then each account's transactions: an !Account
// record naming the account, followed by !Type:Bank (or Cash, CCard, Oth A,
// Oth L, Invst) and its transactions.
//
// Investment transactions, securities, prices and memorized payees are
// counted but not parsed in detail.
package qif

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// File is a parsed QIF export.
type File struct {
	Accounts   []*Account // in the order they appear
	Categories []Category
	Classes    []string
	// Counts of records that were recognized but not imported.
	Memorized  int
	Securities int
	Prices     int
	Warnings   []string
}

// Account is one account and its transactions.
type Account struct {
	Name        string
	Type        string // QIF type: Bank, Cash, CCard, Oth A, Oth L, Invst, Port, 401(k)/403(b)
	Description string
	// Transactions holds bank-style transactions. For investment accounts
	// it is empty and InvestmentRecords counts what was skipped.
	Transactions      []Transaction
	InvestmentRecords int
	// Unnamed is set when the file never named the account (a register
	// exported without its !Account record); Name is then a placeholder.
	Unnamed bool
}

// IsInvestment reports whether the account holds securities.
func (a *Account) IsInvestment() bool {
	switch strings.ToLower(a.Type) {
	case "invst", "port", "401(k)/403(b)", "401(k)":
		return true
	}
	return false
}

// Category is a category definition from !Type:Cat.
type Category struct {
	Name        string // full name, "Auto:Fuel"
	Description string
	Income      bool
	TaxRelated  bool
}

// Transaction is a bank-style transaction. Amount is in cents: positive is
// money into the account.
type Transaction struct {
	Line     int    // line number of the record's first field
	Date     string // YYYY-MM-DD
	Amount   int64
	Cleared  string // "", "c" (cleared) or "R" (reconciled)
	Number   string
	Payee    string
	Memo     string
	Category string // as in the file: "Auto:Fuel/Class", "[Savings]", or ""
	Splits   []Split
}

// Split is one line of a split transaction. Amount uses the transaction's
// sign: the splits add up to the transaction amount.
type Split struct {
	Category string
	Memo     string
	Amount   int64
}

// Parse reads a QIF export. Text that isn't valid UTF-8 is read as
// Windows-1252, which is what Quicken for Windows writes.
func Parse(r io.Reader) (*File, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		data = decodeWindows1252(data)
	}
	p := &parser{file: &File{}, accountsByName: map[string]*Account{}}
	if err := p.run(data); err != nil {
		return nil, err
	}
	return p.file, nil
}

type section int

const (
	sectNone section = iota
	sectAccountList
	sectBank
	sectInvest
	sectCategory
	sectClass
	sectMemorized
	sectSecurity
	sectPrices
	sectOther
)

type parser struct {
	file           *File
	accountsByName map[string]*Account
	section        section
	autoSwitch     bool     // inside !Option:AutoSwitch ... !Clear:AutoSwitch
	lastAccount    *Account // set by the most recent !Account record
	current        *Account // account receiving transactions
	record         []field
}

type field struct {
	line  int
	code  byte
	value string
}

func (p *parser) warn(line int, format string, args ...any) {
	if len(p.file.Warnings) < 500 {
		p.file.Warnings = append(p.file.Warnings, fmt.Sprintf("line %d: ", line)+fmt.Sprintf(format, args...))
	}
}

func (p *parser) run(data []byte) error {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for lineNo := 1; sc.Scan(); lineNo++ {
		line := strings.TrimRight(sc.Text(), "\r \t")
		if line == "" {
			continue
		}
		if line[0] == '!' {
			if len(p.record) > 0 {
				p.warn(lineNo, "record not ended with ^ before %q; using it anyway", line)
				p.endRecord()
			}
			p.header(lineNo, line)
			continue
		}
		if line[0] == '^' {
			p.endRecord()
			continue
		}
		p.record = append(p.record, field{line: lineNo, code: line[0], value: strings.TrimSpace(line[1:])})
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if len(p.record) > 0 {
		p.endRecord()
	}
	return nil
}

func (p *parser) header(lineNo int, line string) {
	h := strings.ToLower(strings.Join(strings.Fields(line), " "))
	switch {
	case h == "!option:autoswitch":
		p.autoSwitch = true
		p.section = sectAccountList
	case h == "!clear:autoswitch":
		p.autoSwitch = false
		p.section = sectNone
	case h == "!account":
		p.section = sectAccountList
	case strings.HasPrefix(h, "!type:"):
		t := strings.TrimSpace(line[strings.Index(line, ":")+1:])
		switch strings.ToLower(strings.Join(strings.Fields(t), " ")) {
		case "bank", "cash", "ccard", "oth a", "oth l":
			p.startAccount(lineNo, t, sectBank)
		case "invst", "port", "401(k)/403(b)":
			p.startAccount(lineNo, t, sectInvest)
		case "cat":
			p.section = sectCategory
		case "class":
			p.section = sectClass
		case "memorized":
			p.section = sectMemorized
		case "security":
			p.section = sectSecurity
		case "prices":
			p.section = sectPrices
		default:
			p.section = sectOther
			p.warn(lineNo, "skipping unsupported section %q", line)
		}
	case strings.HasPrefix(h, "!option:") || strings.HasPrefix(h, "!clear:"):
		// Other options don't change the data.
	default:
		p.section = sectOther
		p.warn(lineNo, "skipping unknown header %q", line)
	}
}

// startAccount begins an account's transactions. The account is the one
// named by the preceding !Account record; a file exported from a single
// register has none, so it gets a placeholder name.
func (p *parser) startAccount(lineNo int, qifType string, sect section) {
	p.section = sect
	acct := p.lastAccount
	if acct == nil {
		name := "Imported " + qifType
		acct = p.account(name)
		acct.Unnamed = true
		p.warn(lineNo, "no !Account record before !Type:%s; using the account name %q", qifType, name)
	}
	if acct.Type == "" {
		acct.Type = qifType
	}
	p.current = acct
	p.lastAccount = nil
}

// account returns the account with this name, creating it.
func (p *parser) account(name string) *Account {
	key := strings.ToLower(name)
	if a, ok := p.accountsByName[key]; ok {
		return a
	}
	a := &Account{Name: name}
	p.accountsByName[key] = a
	p.file.Accounts = append(p.file.Accounts, a)
	return a
}

func (p *parser) endRecord() {
	rec := p.record
	p.record = nil
	if len(rec) == 0 {
		return
	}
	switch p.section {
	case sectAccountList:
		p.accountRecord(rec)
	case sectBank:
		p.transactionRecord(rec)
	case sectInvest:
		p.current.InvestmentRecords++
	case sectCategory:
		p.categoryRecord(rec)
	case sectClass:
		for _, f := range rec {
			if f.code == 'N' && f.value != "" {
				p.file.Classes = append(p.file.Classes, f.value)
			}
		}
	case sectMemorized:
		p.file.Memorized++
	case sectSecurity:
		p.file.Securities++
	case sectPrices:
		p.file.Prices++
	case sectNone:
		p.warn(rec[0].line, "record outside any section; skipped")
	}
}

func (p *parser) accountRecord(rec []field) {
	var name, typ, desc string
	for _, f := range rec {
		switch f.code {
		case 'N':
			name = f.value
		case 'T':
			typ = f.value
		case 'D':
			desc = f.value
		}
	}
	if name == "" {
		p.warn(rec[0].line, "account record without a name; skipped")
		return
	}
	a := p.account(name)
	if typ != "" {
		a.Type = typ
	}
	if desc != "" {
		a.Description = desc
	}
	// In the AutoSwitch list, records only define accounts. Outside it, the
	// record names the account whose transactions follow.
	if !p.autoSwitch {
		p.lastAccount = a
	}
}

func (p *parser) categoryRecord(rec []field) {
	var c Category
	for _, f := range rec {
		switch f.code {
		case 'N':
			c.Name = f.value
		case 'D':
			c.Description = f.value
		case 'I':
			c.Income = true
		case 'E':
			c.Income = false
		case 'T':
			c.TaxRelated = true
		}
	}
	if c.Name == "" {
		p.warn(rec[0].line, "category record without a name; skipped")
		return
	}
	p.file.Categories = append(p.file.Categories, c)
}

func (p *parser) transactionRecord(rec []field) {
	t := Transaction{Line: rec[0].line}
	var split *Split
	haveDate, haveAmount := false, false
	for _, f := range rec {
		switch f.code {
		case 'D':
			d, err := ParseDate(f.value)
			if err != nil {
				p.warn(f.line, "%v; transaction skipped", err)
				return
			}
			t.Date, haveDate = d, true
		case 'T', 'U':
			if haveAmount && f.code == 'U' {
				continue // U repeats T in newer exports
			}
			a, err := ParseAmount(f.value)
			if err != nil {
				p.warn(f.line, "%v; transaction skipped", err)
				return
			}
			t.Amount, haveAmount = a, true
		case 'C':
			switch strings.TrimSpace(f.value) {
			case "*", "c", "C":
				t.Cleared = "c"
			case "X", "x", "R", "r":
				t.Cleared = "R"
			}
		case 'N':
			t.Number = f.value
		case 'P':
			t.Payee = f.value
		case 'M':
			t.Memo = f.value
		case 'L':
			t.Category = f.value
		case 'S':
			t.Splits = append(t.Splits, Split{Category: f.value})
			split = &t.Splits[len(t.Splits)-1]
		case 'E':
			if split != nil {
				split.Memo = f.value
			}
		case '$':
			if split == nil {
				p.warn(f.line, "split amount without a split category; ignored")
				continue
			}
			a, err := ParseAmount(f.value)
			if err != nil {
				p.warn(f.line, "%v; split amount ignored", err)
				continue
			}
			split.Amount = a
		case 'A', '%', 'F', 'K', 'Q', 'G':
			// Address lines, split percentages and flags: not kept.
		}
	}
	if !haveDate {
		p.warn(t.Line, "transaction without a date; skipped")
		return
	}
	if !haveAmount {
		// A transaction with splits but no total: use their sum.
		for _, s := range t.Splits {
			t.Amount += s.Amount
		}
	}
	p.current.Transactions = append(p.current.Transactions, t)
}

// ParseDate reads Quicken dates: "1/5/98", "1/5'05", "01/05/2005",
// " 1/ 5' 5", "2005-01-05". A two-digit year after an apostrophe is
// 20xx; after a slash it is 19xx from 70 to 99 and 20xx below 70.
func ParseDate(s string) (string, error) {
	raw := s
	s = strings.ReplaceAll(s, " ", "")
	if len(s) == 10 && s[4] == '-' && s[7] == '-' {
		if _, err := time.Parse("2006-01-02", s); err != nil {
			return "", fmt.Errorf("invalid date %q", raw)
		}
		return s, nil
	}
	apostrophe := strings.Contains(s, "'")
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\'' || r == '-' || r == '.' })
	if len(parts) != 3 {
		return "", fmt.Errorf("invalid date %q", raw)
	}
	m, err1 := strconv.Atoi(parts[0])
	d, err2 := strconv.Atoi(parts[1])
	y, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return "", fmt.Errorf("invalid date %q", raw)
	}
	if len(parts[2]) <= 2 {
		switch {
		case apostrophe:
			y += 2000
		case y >= 70:
			y += 1900
		default:
			y += 2000
		}
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if t.Year() != y || int(t.Month()) != m || t.Day() != d {
		return "", fmt.Errorf("invalid date %q", raw)
	}
	return t.Format("2006-01-02"), nil
}

// ParseAmount reads US-style amounts such as "-1,234.56" as cents.
func ParseAmount(s string) (int64, error) {
	raw := s
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	s = strings.TrimPrefix(s, "$")
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	} else if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" && frac == "" {
		return 0, fmt.Errorf("invalid amount %q", raw)
	}
	if len(frac) > 2 {
		// Quicken sometimes writes more decimals; they must be zeros.
		if strings.Trim(frac[2:], "0") != "" {
			return 0, fmt.Errorf("amount %q has fractions of a cent", raw)
		}
		frac = frac[:2]
	}
	for len(frac) < 2 {
		frac += "0"
	}
	if whole == "" {
		whole = "0"
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w > 1e13 {
		return 0, fmt.Errorf("invalid amount %q", raw)
	}
	f, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid amount %q", raw)
	}
	cents := w*100 + f
	if neg {
		cents = -cents
	}
	return cents, nil
}

// SplitCategory splits a QIF category field into its parts:
// "[Savings]/Trip" -> transfer "Savings", class "Trip";
// "Auto:Fuel/Trip" -> category "Auto:Fuel", class "Trip".
func SplitCategory(s string) (category, transfer, class string) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") {
		if end := strings.Index(s, "]"); end > 0 {
			transfer = strings.TrimSpace(s[1:end])
			rest := s[end+1:]
			if strings.HasPrefix(rest, "/") {
				class = strings.TrimSpace(rest[1:])
			}
			return "", transfer, class
		}
	}
	if i := strings.Index(s, "/"); i >= 0 {
		class = strings.TrimSpace(s[i+1:])
		s = s[:i]
	}
	return strings.TrimSpace(s), "", class
}

// windows1252 maps bytes 0x80-0x9F, where it differs from Latin-1.
var windows1252 = [32]rune{
	'€', 0x81, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0x8D, 'Ž', 0x8F,
	0x90, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0x9D, 'ž', 'Ÿ',
}

func decodeWindows1252(b []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(b) + len(b)/8)
	for _, c := range b {
		switch {
		case c < 0x80:
			out.WriteByte(c)
		case c < 0xA0:
			out.WriteRune(windows1252[c-0x80])
		default:
			out.WriteRune(rune(c))
		}
	}
	return out.Bytes()
}
