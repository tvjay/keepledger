// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tvjay/keepledger/internal/auth"
)

// bytesResponse is a handler's result that is sent as a downloaded file.
type bytesResponse struct {
	name        string
	contentType string
	data        []byte
}

func sendBytes(w http.ResponseWriter, b bytesResponse) {
	w.Header().Set("Content-Type", b.contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+b.name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(b.data)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b.data)
}

var unsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// fileSafe makes s usable in a file name.
func fileSafe(s string) string {
	s = strings.Trim(unsafeFileChars.ReplaceAllString(s, "-"), "-.")
	if s == "" {
		return "export"
	}
	return s
}

// cents formats an amount as a plain decimal, "-12.34".
func cents(n int64) string {
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	return fmt.Sprintf("%s%d.%02d", sign, n/100, n%100)
}

// textCell guards text against a spreadsheet taking it for a formula.
func textCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// csvFile builds a CSV download. A byte order mark makes Excel read UTF-8.
func csvFile(name string, rows [][]string) (bytesResponse, error) {
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	if err := w.WriteAll(rows); err != nil {
		return bytesResponse{}, err
	}
	return bytesResponse{name: name, contentType: "text/csv; charset=utf-8", data: buf.Bytes()}, nil
}

// dateRange reads from and to, which default to the year so far.
func dateRange(r *http.Request) (from, to string) {
	q := r.URL.Query()
	from, to = q.Get("from"), q.Get("to")
	if from == "" || to == "" {
		now := time.Now()
		from, to = now.Format("2006")+"-01-01", now.Format("2006-01-02")
	}
	return from, to
}

func (s *Server) payeesReport(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	from, to := dateRange(r)
	rows, err := s.ledger.PayeeTotals(r.Context(), from, to)
	if err != nil {
		return nil, err
	}
	return map[string]any{"from": from, "to": to, "rows": rows}, nil
}

func (s *Server) payeesCSV(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	from, to := dateRange(r)
	rows, err := s.ledger.PayeeTotals(r.Context(), from, to)
	if err != nil {
		return nil, err
	}
	out := [][]string{{"Payee", "Transactions", "Spent", "Received", "Net"}}
	for _, p := range rows {
		out = append(out, []string{textCell(p.Payee), strconv.Itoa(p.Count), cents(p.Spent), cents(p.Received), cents(p.Received - p.Spent)})
	}
	return csvFile(fmt.Sprintf("keepledger-payees-%s-to-%s.csv", from, to), out)
}

// registerCSV downloads an account's register.
func (s *Server) registerCSV(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	reg, err := s.ledger.Register(r.Context(), id)
	if err != nil {
		return nil, err
	}
	out := [][]string{{"Date", "Check number", "Payee", "Memo", "Category or transfer", "Tags", "Status", "Amount", "Balance"}}
	for _, row := range reg.Rows {
		out = append(out, []string{row.Date, row.CheckNumber, textCell(row.Payee), textCell(row.Memo), textCell(row.Counterpart),
			textCell(strings.Join(row.Tags, ", ")), row.Status, cents(row.Amount), cents(row.Balance)})
	}
	return csvFile("keepledger-register-"+fileSafe(reg.Account.Name)+".csv", out)
}

// exportAll downloads the whole ledger as JSON (everything, structured) or
// CSV (one line per posting).
func (s *Server) exportAll(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	e, err := s.ledger.ExportAll(r.Context())
	if err != nil {
		return nil, err
	}
	stamp := time.Now().Format("2006-01-02")
	switch r.URL.Query().Get("format") {
	case "json":
		data, err := json.MarshalIndent(e, "", "  ")
		if err != nil {
			return nil, err
		}
		return bytesResponse{name: "keepledger-export-" + stamp + ".json", contentType: "application/json", data: data}, nil
	case "csv":
		out := [][]string{{"Transaction", "Date", "Payee", "Memo", "Check number", "Kind", "Tax deductible", "Hidden from reports",
			"Tags", "Account", "Category", "Line memo", "Status", "Amount"}}
		yes := func(b bool) string {
			if b {
				return "yes"
			}
			return ""
		}
		for _, t := range e.Transactions {
			for _, p := range t.Postings {
				out = append(out, []string{strconv.FormatInt(t.ID, 10), t.Date, textCell(t.Payee), textCell(t.Memo), t.CheckNumber, t.Kind,
					yes(t.TaxDeductible), yes(t.Hidden), textCell(strings.Join(t.Tags, ", ")),
					textCell(p.Account), textCell(p.Category), textCell(p.Memo), p.Status, cents(p.Amount)})
			}
		}
		return csvFile("keepledger-export-"+stamp+".csv", out)
	}
	return nil, errBadRequest{"format must be csv or json"}
}
