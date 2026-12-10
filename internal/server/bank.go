// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"encoding/base64"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/tvjay/keepledger/internal/auth"
	"github.com/tvjay/keepledger/internal/bankfile"
	"github.com/tvjay/keepledger/internal/banksync"
	"github.com/tvjay/keepledger/internal/ledger"
)

// bankStatus is the bank sync page. It never includes the access URL.
type bankStatus struct {
	ConnectedAt string               `json:"connected_at"` // "" when not connected
	Accounts    []ledger.BankAccount `json:"accounts"`
	Runs        []ledger.SyncRun     `json:"runs"`
}

func (s *Server) bankStatus(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var st bankStatus
	var err error
	if st.ConnectedAt, err = s.bank.ConnectedAt(r.Context()); err != nil {
		return nil, err
	}
	if st.Accounts, err = s.ledger.BankAccounts(r.Context()); err != nil {
		return nil, err
	}
	if st.Runs, err = s.ledger.SyncRuns(r.Context(), 10); err != nil {
		return nil, err
	}
	return st, nil
}

// connectBank claims the token and downloads right away, so the accounts to
// choose from are there.
func (s *Server) connectBank(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		SetupToken string `json:"setup_token"`
		Days       int    `json:"days"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	// Before the token is used up.
	if err := banksync.CheckDays(req.Days); err != nil {
		return nil, err
	}
	if err := s.bank.Connect(r.Context(), u.Actor(), req.SetupToken); err != nil {
		return nil, err
	}
	return s.bank.Sync(r.Context(), u.Username, req.Days)
}

func (s *Server) disconnectBank(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return nil, s.bank.Disconnect(r.Context(), u.Actor())
}

// syncBank downloads what the bank offers for the usual reach. How far back
// to go is chosen once, when connecting.
func (s *Server) syncBank(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return s.bank.Sync(r.Context(), u.Username, 0)
}

func (s *Server) setBankAccount(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		AccountID  *int64  `json:"account_id"`
		Ignored    bool    `json:"ignored"`
		ImportFrom *string `json:"import_from"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return nil, s.ledger.SetBankAccount(r.Context(), u.Actor(), id, req.AccountID, req.Ignored, req.ImportFrom)
}

// createBankAccount makes a new account for a bank account to feed.
func (s *Server) createBankAccount(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Name           string `json:"name"`
		Type           string `json:"type"`
		OpeningBalance int64  `json:"opening_balance"`
		OpeningDate    string `json:"opening_date"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.ledger.CreateBankAccount(r.Context(), u.Actor(), id, req.Name, req.Type, req.OpeningBalance, req.OpeningDate)
}

func (s *Server) bankReview(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return s.ledger.BankReview(r.Context())
}

func (s *Server) addDownload(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req ledger.AddDownloadOptions
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.ledger.AddDownload(r.Context(), u.Actor(), id, req)
}

// acceptDownloads matches and adds several downloads together.
func (s *Server) acceptDownloads(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		Matches []ledger.MatchPair   `json:"matches"`
		Adds    []ledger.NewDownload `json:"adds"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return nil, s.ledger.AcceptDownloads(r.Context(), u.Actor(), req.Matches, req.Adds)
}

func (s *Server) dismissDownload(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return nil, s.ledger.DismissDownload(r.Context(), u.Actor(), id)
}

func (s *Server) undoDownload(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return nil, s.ledger.UndoDownload(r.Context(), u.Actor(), id)
}

// importBankFile reads a bank's OFX/QFX/CSV download into an account's
// downloads, to be reviewed on the Bank page. With dry_run it only says what
// it would do.
func (s *Server) importBankFile(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		AccountID     int64  `json:"account_id"`
		Filename      string `json:"filename"`
		ContentBase64 string `json:"content_base64"`
		DryRun        bool   `json:"dry_run"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	data, err := base64.StdEncoding.DecodeString(req.ContentBase64)
	if err != nil {
		return nil, errBadRequest{"file content is not valid base64"}
	}
	name := filepath.Base(strings.ReplaceAll(req.Filename, `\`, "/"))
	if len(data) == 0 {
		return nil, &ledger.InputError{Msg: name + " is empty"}
	}
	rows, err := bankfile.Parse(data)
	if err != nil {
		return nil, &ledger.InputError{Msg: "can't read " + name + ": " + err.Error()}
	}
	return s.ledger.ImportBankFile(r.Context(), u.Actor(), req.AccountID, name, rows, req.DryRun)
}
