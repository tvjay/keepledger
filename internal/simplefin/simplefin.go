// SPDX-License-Identifier: AGPL-3.0-or-later

// Package simplefin is a read-only client for the SimpleFIN protocol
// (https://www.simplefin.org/protocol.html).
//
// A user gets a one-time setup token from their SimpleFIN server (usually
// SimpleFIN Bridge). Claiming it returns an access URL carrying a username
// and password, which reads their accounts and transactions. The access
// URL is a secret: no error from this package contains it.
package simplefin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Error is a problem safe to show the user.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func errf(format string, args ...any) error { return &Error{Msg: fmt.Sprintf(format, args...)} }

// maxResponseBytes bounds what a server can send.
const maxResponseBytes = 32 << 20

// Client talks to SimpleFIN servers.
type Client struct {
	HTTP *http.Client
}

// New returns a Client that only follows redirects to HTTPS.
func New() *Client {
	return &Client{HTTP: &http.Client{
		Timeout: 45 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) >= 5 {
				return errors.New("redirect refused")
			}
			return nil
		},
	}}
}

func httpsURL(s string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, false
	}
	return u, true
}

// Claim exchanges a setup token for an access URL. A token works once.
func (c *Client) Claim(ctx context.Context, setupToken string) (string, error) {
	token := strings.Join(strings.Fields(setupToken), "")
	raw, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(token)
	}
	claim, ok := httpsURL(string(raw))
	if err != nil || !ok {
		return "", errf("that doesn't look like a SimpleFIN setup token; copy the whole token and try again")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, claim.String(), http.NoBody)
	if err != nil {
		return "", errf("that setup token has an invalid address")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", errf("couldn't reach %s", claim.Host)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4096))
	if err != nil {
		return "", errf("couldn't read the answer from %s", claim.Host)
	}
	switch {
	case res.StatusCode == http.StatusForbidden:
		return "", errf("this setup token was already used or doesn't exist. If you didn't use it, someone else " +
			"may have: disable it at your SimpleFIN server, then create a new one")
	case res.StatusCode != http.StatusOK:
		return "", errf("%s refused the setup token (HTTP %d)", claim.Host, res.StatusCode)
	}
	access, ok := httpsURL(string(body))
	if !ok || access.User == nil {
		return "", errf("%s didn't return a usable access address", claim.Host)
	}
	return access.String(), nil
}

// Account is one bank account and its transactions.
type Account struct {
	ConnectionID string // groups accounts at one institution login
	ID           string // unique within the connection
	Org          string // institution or connection name
	Name         string
	Currency     string
	Balance      int64 // cents
	BalanceDate  time.Time
	Transactions []Transaction
}

// Transaction is a posted bank transaction.
type Transaction struct {
	ID          string // unique within the account
	Posted      time.Time
	Amount      int64 // cents; positive is money into the account
	Description string
	Payee       string // a tidier name, when the server offers one
}

// Result is what the server returned. Warnings are its messages to the
// user (a bank needing attention, for example) and anything skipped here.
type Result struct {
	Accounts []Account
	Warnings []string
}

// decimal is an amount as sent: a string, or in some servers a number. It is
// kept as text because strings such as "-05.50" aren't valid JSON numbers.
type decimal string

func (d *decimal) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		s = string(b) // Cents rejects what isn't an amount
	}
	*d = decimal(s)
	return nil
}

type wireOrg struct {
	Domain string `json:"domain"`
	Name   string `json:"name"`
}

type wire struct {
	Errors  []string `json:"errors"` // protocol 1
	ErrList []struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
	} `json:"errlist"`
	Connections []struct {
		ConnID string `json:"conn_id"`
		Name   string `json:"name"`
	} `json:"connections"`
	Accounts []struct {
		ID           string  `json:"id"`
		Name         string  `json:"name"`
		ConnID       string  `json:"conn_id"`
		Org          wireOrg `json:"org"` // protocol 1
		Currency     string  `json:"currency"`
		Balance      decimal `json:"balance"`
		BalanceDate  int64   `json:"balance-date"`
		Transactions []struct {
			ID          string  `json:"id"`
			Posted      int64   `json:"posted"`
			Amount      decimal `json:"amount"`
			Description string  `json:"description"`
			Payee       string  `json:"payee"` // SimpleFIN Bridge adds it
			Pending     bool    `json:"pending"`
		} `json:"transactions"`
	} `json:"accounts"`
}

// Clean strips control characters from server-supplied text and shortens it
// to max characters.
func Clean(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}

// Cents parses a decimal amount such as "-33.40" without rounding.
func Cents(s string) (int64, error) {
	s = strings.TrimSpace(s)
	neg := strings.HasPrefix(s, "-")
	if neg || strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	whole, frac, _ := strings.Cut(s, ".")
	frac = strings.TrimRight(frac, "0")
	if (whole == "" && frac == "") || len(frac) > 2 || len(whole) > 13 {
		return 0, fmt.Errorf("unusable amount %q", s)
	}
	digits := "0" + whole + frac + strings.Repeat("0", 2-len(frac))
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("unusable amount %q", s)
		}
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, err
	}
	if neg {
		n = -n
	}
	return n, nil
}

// Accounts reads every account, with posted transactions since since (the
// protocol allows at most 90 days back). Pending ones are left out.
func (c *Client) Accounts(ctx context.Context, accessURL string, since time.Time) (*Result, error) {
	u, ok := httpsURL(accessURL)
	if !ok || u.User == nil {
		return nil, errf("the saved SimpleFIN access address is unusable; disconnect and connect again")
	}
	user := u.User.Username()
	password, _ := u.User.Password()
	u.User = nil
	u = u.JoinPath("accounts")
	q := u.Query()
	q.Set("version", "2")
	q.Set("start-date", strconv.FormatInt(since.Unix(), 10))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errf("the saved SimpleFIN access address is unusable; disconnect and connect again")
	}
	req.SetBasicAuth(user, password)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, errf("couldn't reach %s", u.Host)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusPaymentRequired:
		return nil, errf("SimpleFIN says payment is required; check your subscription")
	case http.StatusForbidden:
		return nil, errf("SimpleFIN refused access; it may have been revoked. Disconnect, then connect with a new setup token")
	default:
		return nil, errf("%s answered with HTTP %d", u.Host, res.StatusCode)
	}
	var w wire
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponseBytes)).Decode(&w); err != nil {
		return nil, errf("couldn't understand the answer from %s", u.Host)
	}
	return convert(w), nil
}

func convert(w wire) *Result {
	out := &Result{Accounts: []Account{}, Warnings: []string{}}
	warn := func(s string) {
		if s = Clean(s, 300); s != "" && len(out.Warnings) < 20 {
			out.Warnings = append(out.Warnings, s)
		}
	}
	for _, e := range w.ErrList {
		warn(e.Msg)
	}
	// Servers may repeat errlist messages in the old errors list.
	if len(w.ErrList) == 0 {
		for _, e := range w.Errors {
			warn(e)
		}
	}
	connections := map[string]string{}
	for _, c := range w.Connections {
		connections[c.ConnID] = c.Name
	}
	for _, a := range w.Accounts {
		acct := Account{
			ConnectionID: a.ConnID,
			ID:           a.ID,
			Org:          Clean(connections[a.ConnID], 100),
			Name:         Clean(a.Name, 100),
			Currency:     Clean(a.Currency, 100),
			BalanceDate:  time.Unix(a.BalanceDate, 0).UTC(),
		}
		if acct.ConnectionID == "" {
			acct.ConnectionID = a.Org.Domain
			if acct.ConnectionID == "" {
				acct.ConnectionID = a.Org.Name
			}
		}
		if acct.Org == "" {
			acct.Org = Clean(a.Org.Name, 100)
			if acct.Org == "" {
				acct.Org = Clean(a.Org.Domain, 100)
			}
		}
		balance, err := Cents(string(a.Balance))
		if a.ID == "" || err != nil {
			warn(fmt.Sprintf("skipped account %q: it has no usable ID or balance", acct.Name))
			continue
		}
		acct.Balance = balance
		skipped := 0
		for _, t := range a.Transactions {
			if t.Pending || t.Posted <= 0 {
				continue
			}
			amount, err := Cents(string(t.Amount))
			if t.ID == "" || err != nil {
				skipped++
				continue
			}
			acct.Transactions = append(acct.Transactions, Transaction{
				ID:          t.ID,
				Posted:      time.Unix(t.Posted, 0).UTC(),
				Amount:      amount,
				Description: Clean(t.Description, 200),
				Payee:       Clean(t.Payee, 200),
			})
		}
		if skipped > 0 {
			warn(fmt.Sprintf("%s: skipped %d transactions without a usable ID or amount", acct.Name, skipped))
		}
		out.Accounts = append(out.Accounts, acct)
	}
	return out
}
