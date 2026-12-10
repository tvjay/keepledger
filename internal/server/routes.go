// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/auth"
	"github.com/tvjay/keepledger/internal/backup"
	"github.com/tvjay/keepledger/internal/buildinfo"
	"github.com/tvjay/keepledger/internal/ledger"
	"github.com/tvjay/keepledger/internal/qif"
)

// routes lists every API endpoint and who may call it. The role tests
// walk this list, so every endpoint must be here.
func (s *Server) routes() []route {
	return []route{
		{"GET", "/api/version", public, s.version},
		{"GET", "/api/session", public, s.session},
		{"POST", "/api/login", public, s.login},
		{"POST", "/api/setup", public, s.completeSetup},
		{"POST", "/api/logout", selfService, s.logout},
		{"POST", "/api/me/password", selfService, s.changeOwnPassword},
		{"POST", "/api/me/username", selfService, s.changeOwnUsername},
		{"POST", "/api/me/preferences", selfService, s.setPreferences},

		{"GET", "/api/accounts", loggedIn, s.listAccounts},
		{"POST", "/api/accounts", adminOnly, s.createAccount},
		{"PUT", "/api/accounts/{id}", adminOnly, s.updateAccount},
		{"DELETE", "/api/accounts/{id}", adminOnly, s.deleteAccount},
		{"GET", "/api/accounts/{id}/register", loggedIn, s.register},
		{"GET", "/api/accounts/{id}/reconcile", loggedIn, s.reconcileView},
		{"POST", "/api/accounts/{id}/reconcile", adminOnly, s.startReconcile},
		{"POST", "/api/accounts/{id}/cleared", adminOnly, s.setCleared},
		{"GET", "/api/accounts/{id}/reconciliations", loggedIn, s.listReconciliations},
		{"POST", "/api/reconciliations/{id}/finish", adminOnly, s.finishReconcile},
		{"POST", "/api/reconciliations/{id}/cancel", adminOnly, s.cancelReconcile},
		{"POST", "/api/reconciliations/{id}/undo", adminOnly, s.undoReconcile},

		{"GET", "/api/categories", loggedIn, s.listCategories},
		{"POST", "/api/categories", adminOnly, s.createCategory},
		{"PUT", "/api/categories/{id}", adminOnly, s.updateCategory},
		{"DELETE", "/api/categories/{id}", adminOnly, s.deleteCategory},

		{"GET", "/api/transactions/{id}", loggedIn, s.getTransaction},
		{"POST", "/api/transactions", adminOnly, s.createTransaction},
		{"POST", "/api/transactions/category", adminOnly, s.setCategory},
		{"PUT", "/api/transactions/{id}", adminOnly, s.updateTransaction},
		{"DELETE", "/api/transactions/{id}", adminOnly, s.deleteTransaction},
		{"PUT", "/api/postings/{id}/status", adminOnly, s.setPostingStatus},
		{"GET", "/api/tags", loggedIn, s.listTags},

		{"GET", "/api/invoices", loggedIn, s.listInvoices},
		{"POST", "/api/invoices", adminOnly, s.createInvoice},
		{"PUT", "/api/invoices/{id}", adminOnly, s.updateInvoice},
		{"DELETE", "/api/invoices/{id}", adminOnly, s.deleteInvoice},
		{"POST", "/api/invoices/{id}/pay", adminOnly, s.payInvoice},
		{"POST", "/api/invoices/{id}/reopen", adminOnly, s.reopenInvoice},
		{"GET", "/api/invoices/{id}/candidates", loggedIn, s.paymentCandidates},
		{"POST", "/api/invoices/{id}/link", adminOnly, s.linkPayment},

		{"GET", "/api/bank", loggedIn, s.bankStatus},
		{"POST", "/api/bank/connect", adminOnly, s.connectBank},
		{"POST", "/api/bank/disconnect", adminOnly, s.disconnectBank},
		{"POST", "/api/bank/sync", adminOnly, s.syncBank},
		{"PUT", "/api/bank/accounts/{id}", adminOnly, s.setBankAccount},
		{"POST", "/api/bank/accounts/{id}/create", adminOnly, s.createBankAccount},
		{"GET", "/api/bank/review", loggedIn, s.bankReview},
		{"POST", "/api/bank/accept", adminOnly, s.acceptDownloads},
		{"POST", "/api/bank/import-file", adminOnly, s.importBankFile},
		{"POST", "/api/bank/transactions/{id}/add", adminOnly, s.addDownload},
		{"POST", "/api/bank/transactions/{id}/dismiss", adminOnly, s.dismissDownload},
		{"POST", "/api/bank/transactions/{id}/undo", adminOnly, s.undoDownload},

		{"GET", "/api/rules", loggedIn, s.listRules},
		{"GET", "/api/rules/history", adminOnly, s.ruleHistory},
		{"POST", "/api/rules", adminOnly, s.createRule},
		{"PUT", "/api/rules/order", adminOnly, s.reorderRules},
		{"POST", "/api/rules/preview", adminOnly, s.previewRules},
		{"POST", "/api/rules/apply", adminOnly, s.applyRules},
		{"PUT", "/api/rules/{id}", adminOnly, s.updateRule},
		{"DELETE", "/api/rules/{id}", adminOnly, s.deleteRule},

		{"GET", "/api/reports/balances", loggedIn, s.balancesReport},
		{"GET", "/api/reports/categories", loggedIn, s.categoriesReport},
		{"GET", "/api/books", loggedIn, s.booksStatus},
		{"GET", "/api/books/year", loggedIn, s.booksYear},
		{"PUT", "/api/books/lock", adminOnly, s.closeBooks},
		{"GET", "/api/reports/payees", loggedIn, s.payeesReport},
		{"GET", "/api/reports/payees.csv", loggedIn, s.payeesCSV},
		{"GET", "/api/export", loggedIn, s.exportAll},
		{"GET", "/api/accounts/{id}/register.csv", loggedIn, s.registerCSV},
		{"GET", "/api/reports/trends", loggedIn, s.trendsReport},
		{"GET", "/api/reports/tax-deductions", loggedIn, s.taxDeductionsReport},

		{"GET", "/api/users", adminOnly, s.listUsers},
		{"POST", "/api/users", adminOnly, s.createUser},
		{"DELETE", "/api/users/{id}", adminOnly, s.deleteUser},
		{"PUT", "/api/users/{id}/password", adminOnly, s.setUserPassword},
		{"PUT", "/api/users/{id}/username", adminOnly, s.renameUser},
		{"GET", "/api/audit", adminOnly, s.listAudit},

		{"POST", "/api/import/qif", adminOnly, s.importQIF},
		{"GET", "/api/imports", adminOnly, s.listImports},
		{"POST", "/api/imports/{id}/undo", adminOnly, s.undoImport},
		{"POST", "/api/clear-all", adminOnly, s.clearAll},

		{"GET", "/api/backups", adminOnly, s.listBackups},
		{"POST", "/api/backups", adminOnly, s.createBackup},
		{"PUT", "/api/backups/schedule", adminOnly, s.saveSchedule},
		{"GET", "/api/backups/{name}/download", adminOnly, s.downloadBackup},
		{"POST", "/api/backups/{name}/restore", adminOnly, s.restoreBackup},
		{"DELETE", "/api/backups/{name}", adminOnly, s.deleteBackup},
		{"GET", "/api/check", adminOnly, s.checkDatabase},
	}
}

// --- Version and session ---

type versionInfo struct {
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	BuildTime  string `json:"build_time"`
	License    string `json:"license"`
	Repository string `json:"repository"`
	Source     string `json:"source"` // this build's commit in the repository
}

func (s *Server) version(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return versionInfo{
		Version:    buildinfo.Version,
		Commit:     buildinfo.Commit,
		BuildTime:  buildinfo.BuildTime,
		License:    buildinfo.License,
		Repository: s.cfg.SourceURL,
		Source:     buildinfo.SourceLink(s.cfg.SourceURL),
	}, nil
}

type sessionInfo struct {
	User          *auth.User `json:"user"`
	SetupRequired bool       `json:"setup_required"`
}

func (s *Server) session(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	required, err := s.setupRequired(r)
	if err != nil {
		return nil, err
	}
	return sessionInfo{User: u, SetupRequired: required}, nil
}

// setupRequired reports whether first-run setup is still needed. Users
// that exist by another route (a restored backup) end setup too.
func (s *Server) setupRequired(r *http.Request) (bool, error) {
	if !s.setup.Required() {
		return false, nil
	}
	n, err := s.auth.CountUsers(r.Context())
	if err != nil {
		return false, err
	}
	if n > 0 {
		s.setup.Disable()
		return false, nil
	}
	return true, nil
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u auth.User) (any, error) {
	token, expires, err := s.auth.CreateSession(r.Context(), u.ID)
	if err != nil {
		return nil, err
	}
	setSessionCookie(w, r, token, expires)
	return sessionInfo{User: &u}, nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, _ *auth.User) (any, error) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	keys := []string{"ip:" + clientIP(r), "user:" + strings.ToLower(req.Username)}
	if !s.limiter.allowed(keys...) {
		return nil, errTooManyAttempts
	}
	u, err := s.auth.Authenticate(r.Context(), req.Username, req.Password)
	if errors.Is(err, auth.ErrInvalidLogin) {
		s.limiter.fail(keys...)
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	s.limiter.reset("user:" + strings.ToLower(req.Username))
	return s.startSession(w, r, u)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, _ *auth.User) (any, error) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.auth.DeleteSession(r.Context(), c.Value); err != nil {
			return nil, err
		}
	}
	clearSessionCookie(w, r)
	return nil, nil
}

func (s *Server) completeSetup(w http.ResponseWriter, r *http.Request, _ *auth.User) (any, error) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if _, err := s.setupRequired(r); err != nil {
		return nil, err
	}
	var admin auth.User
	err := s.setup.Complete(func() error {
		var err error
		admin, err = s.auth.CreateUser(r.Context(), audit.System, req.Username, req.Password, auth.RoleAdmin)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.startSession(w, r, admin)
}

func (s *Server) changeOwnPassword(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := s.checkOwnPassword(r, u, req.CurrentPassword); err != nil {
		return nil, err
	}
	// Changing the password ends every session, including this one, so
	// start a fresh one.
	if err := s.auth.SetPassword(r.Context(), u.Actor(), u.ID, req.NewPassword); err != nil {
		return nil, err
	}
	return s.startSession(w, r, *u)
}

// --- Accounts ---

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return s.ledger.Accounts(r.Context())
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		ledger.Account
		OpeningBalance int64  `json:"opening_balance"`
		OpeningDate    string `json:"opening_date"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.ledger.CreateAccount(r.Context(), u.Actor(), req.Account, req.OpeningBalance, req.OpeningDate)
}

func (s *Server) updateAccount(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var a ledger.Account
	if err := decode(r, &a); err != nil {
		return nil, err
	}
	a.ID = id
	return s.ledger.UpdateAccount(r.Context(), u.Actor(), a)
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return nil, s.ledger.DeleteAccount(r.Context(), u.Actor(), id)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return s.ledger.Register(r.Context(), id)
}

// --- Categories ---

func (s *Server) listCategories(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return s.ledger.Categories(r.Context())
}

func (s *Server) createCategory(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var c ledger.Category
	if err := decode(r, &c); err != nil {
		return nil, err
	}
	return s.ledger.CreateCategory(r.Context(), u.Actor(), c)
}

func (s *Server) updateCategory(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var c ledger.Category
	if err := decode(r, &c); err != nil {
		return nil, err
	}
	c.ID = id
	return s.ledger.UpdateCategory(r.Context(), u.Actor(), c)
}

func (s *Server) deleteCategory(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	n, err := s.ledger.DeleteCategory(r.Context(), u.Actor(), id)
	if err != nil {
		return nil, err
	}
	return map[string]int{"subcategories_deleted": n}, nil
}

// --- Transactions ---

func (s *Server) getTransaction(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return s.ledger.Transaction(r.Context(), id)
}

func (s *Server) createTransaction(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var t ledger.Transaction
	if err := decode(r, &t); err != nil {
		return nil, err
	}
	return s.ledger.CreateTransaction(r.Context(), u.Actor(), t)
}

func (s *Server) updateTransaction(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var t ledger.Transaction
	if err := decode(r, &t); err != nil {
		return nil, err
	}
	t.ID = id
	return s.ledger.UpdateTransaction(r.Context(), u.Actor(), t)
}

// setCategory puts several transactions in one category.
func (s *Server) setCategory(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		IDs        []int64 `json:"ids"`
		CategoryID int64   `json:"category_id"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return nil, s.ledger.SetCategory(r.Context(), u.Actor(), req.IDs, req.CategoryID)
}

func (s *Server) deleteTransaction(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return nil, s.ledger.DeleteTransaction(r.Context(), u.Actor(), id)
}

func (s *Server) setPostingStatus(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Status string `json:"status"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return nil, s.ledger.SetPostingStatus(r.Context(), u.Actor(), id, req.Status)
}

func (s *Server) listTags(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return s.ledger.Tags(r.Context())
}

// --- Invoices ---

func (s *Server) listInvoices(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return s.ledger.Invoices(r.Context())
}

func (s *Server) createInvoice(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var v ledger.Invoice
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	return s.ledger.CreateInvoice(r.Context(), u.Actor(), v)
}

func (s *Server) updateInvoice(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var v ledger.Invoice
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	v.ID = id
	return s.ledger.UpdateInvoice(r.Context(), u.Actor(), v)
}

func (s *Server) deleteInvoice(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return nil, s.ledger.DeleteInvoice(r.Context(), u.Actor(), id)
}

func (s *Server) payInvoice(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Date      string `json:"date"`
		AccountID int64  `json:"account_id"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.ledger.PayInvoice(r.Context(), u.Actor(), id, req.Date, req.AccountID)
}

func (s *Server) reopenInvoice(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return s.ledger.ReopenInvoice(r.Context(), u.Actor(), id)
}

func (s *Server) paymentCandidates(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return s.ledger.PaymentCandidates(r.Context(), id)
}

func (s *Server) linkPayment(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		TransactionID int64 `json:"transaction_id"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.ledger.LinkPayment(r.Context(), u.Actor(), id, req.TransactionID)
}

// --- Reports ---

func (s *Server) balancesReport(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	date := r.URL.Query().Get("date")
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	rows, err := s.ledger.BalancesAsOf(r.Context(), date)
	if err != nil {
		return nil, err
	}
	return map[string]any{"date": date, "rows": rows}, nil
}

func (s *Server) categoriesReport(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	if from == "" || to == "" {
		now := time.Now()
		from, to = now.Format("2006")+"-01-01", now.Format("2006-01-02")
	}
	rows, err := s.ledger.CategoryTotals(r.Context(), from, to)
	if err != nil {
		return nil, err
	}
	return map[string]any{"from": from, "to": to, "rows": rows}, nil
}

// taxDeductionsReport lists a year's tax deductions by category; with no
// year, the latest year that has any.
func (s *Server) taxDeductionsReport(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	year := 0
	if v := r.URL.Query().Get("year"); v != "" {
		var err error
		if year, err = strconv.Atoi(v); err != nil {
			return nil, errBadRequest{"year must be a number"}
		}
	}
	return s.ledger.TaxDeductions(r.Context(), year)
}

// --- Users and audit (admin) ---

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return s.auth.Users(r.Context())
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.auth.CreateUser(r.Context(), u.Actor(), req.Username, req.Password, req.Role)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	if id == u.ID {
		return nil, &auth.InputError{Msg: "you can't delete yourself"}
	}
	return nil, s.auth.DeleteUser(r.Context(), u.Actor(), id)
}

func (s *Server) setUserPassword(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := s.auth.SetPassword(r.Context(), u.Actor(), id, req.Password); err != nil {
		return nil, err
	}
	if id == u.ID {
		return s.startSession(w, r, *u)
	}
	return nil, nil
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	return audit.List(r.Context(), s.db, limit, before)
}

func (s *Server) changeOwnUsername(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		Username        string `json:"username"`
		CurrentPassword string `json:"current_password"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := s.checkOwnPassword(r, u, req.CurrentPassword); err != nil {
		return nil, err
	}
	renamed, err := s.auth.RenameUser(r.Context(), u.Actor(), u.ID, req.Username)
	if err != nil {
		return nil, err
	}
	return sessionInfo{User: &renamed}, nil
}

func (s *Server) renameUser(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Username string `json:"username"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.auth.RenameUser(r.Context(), u.Actor(), id, req.Username)
}

func (s *Server) trendsReport(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	months, err := strconv.Atoi(r.URL.Query().Get("months"))
	if err != nil {
		months = 12
	}
	return s.ledger.Trends(r.Context(), months, time.Now().Format("2006-01-02"))
}

// --- Imports (admin) ---

type qifUpload struct {
	Filename      string `json:"filename"`
	ContentBase64 string `json:"content_base64"`
}

// importQIF imports one QIF file, or several imported together (Quicken
// editions that export one account per file): files are combined first so
// transfers between them are recognized once.
func (s *Server) importQIF(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		qifUpload                        // a single file, as before
		Files                []qifUpload `json:"files"` // or several
		DryRun               bool        `json:"dry_run"`
		SkipUnusedCategories bool        `json:"skip_unused_categories"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	uploads := req.Files
	if len(uploads) == 0 {
		uploads = []qifUpload{req.qifUpload}
	}
	var parsed []qif.Named
	var names, sums []string
	seen := map[string]string{}
	for _, up := range uploads {
		name := filepath.Base(strings.ReplaceAll(up.Filename, `\`, "/"))
		data, err := base64.StdEncoding.DecodeString(up.ContentBase64)
		if err != nil {
			return nil, errBadRequest{"file content is not valid base64"}
		}
		if len(data) == 0 {
			return nil, &ledger.InputError{Msg: name + " is empty"}
		}
		sum := sha256.Sum256(data)
		h := hex.EncodeToString(sum[:])
		if prev, dup := seen[h]; dup {
			return nil, &ledger.InputError{Msg: fmt.Sprintf("%s and %s are the same file", prev, name)}
		}
		seen[h] = name
		f, err := qif.Parse(bytes.NewReader(data))
		if err != nil {
			return nil, &ledger.InputError{Msg: "can't read " + name + " as QIF: " + err.Error()}
		}
		if len(f.Accounts) == 0 {
			return nil, &ledger.InputError{Msg: "no accounts or transactions found in " + name + "; is it a Quicken QIF export?"}
		}
		parsed = append(parsed, qif.Named{Name: name, File: f})
		names = append(names, name)
		sums = append(sums, h)
	}
	f, err := qif.Merge(parsed)
	if err != nil {
		return nil, &ledger.InputError{Msg: err.Error()}
	}
	// The same set of files, in any order, can't be imported twice.
	fingerprint := sums[0]
	if len(sums) > 1 {
		sort.Strings(sums)
		all := sha256.Sum256([]byte(strings.Join(sums, "\n")))
		fingerprint = hex.EncodeToString(all[:])
	}
	return s.ledger.ImportQIF(r.Context(), u.Actor(), f, ledger.ImportOptions{
		DryRun:               req.DryRun,
		Filename:             joinFileNames(names),
		SHA256:               fingerprint,
		SkipUnusedCategories: req.SkipUnusedCategories,
	})
}

// joinFileNames lists uploaded file names for the import history, briefly.
func joinFileNames(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	s := strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	if len(s) > 200 {
		s = fmt.Sprintf("%s and %d more files", names[0], len(names)-1)
	}
	return s
}

func (s *Server) listImports(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return s.ledger.Imports(r.Context())
}

func (s *Server) undoImport(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return s.ledger.UndoImport(r.Context(), u.Actor(), id)
}

// clearConfirmation must be typed to confirm a reset.
const clearConfirmation = "DELETE"

type clearResult struct {
	Backup  string         `json:"backup"`
	Deleted map[string]int `json:"deleted"`
}

// clearAll is the reset (Settings > Preferences): after the admin's password and a typed
// confirmation, it backs up the database, then deletes all financial data
// (users and the audit log stay). No backup, no clear.
func (s *Server) clearAll(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		Confirm         string `json:"confirm"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Confirm != clearConfirmation {
		return nil, &auth.InputError{Msg: "type " + clearConfirmation + " to confirm"}
	}
	if err := s.checkOwnPassword(r, u, req.CurrentPassword); err != nil {
		return nil, err
	}
	path, err := backup.Create(r.Context(), s.db, s.cfg.BackupDir, "pre-clear", time.Now())
	if err != nil {
		return nil, fmt.Errorf("backup before clearing failed, nothing was deleted: %w", err)
	}
	deleted, err := s.ledger.ClearAll(r.Context(), u.Actor())
	if err != nil {
		return nil, err
	}
	return clearResult{Backup: path, Deleted: deleted}, nil
}

func (s *Server) setPreferences(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	// Only the preferences sent are changed.
	var req struct {
		TimeZone     *string `json:"time_zone"`
		HideInvoices *bool   `json:"hide_invoices"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	updated := *u
	var err error
	if req.TimeZone != nil {
		if updated, err = s.auth.SetTimeZone(r.Context(), u.Actor(), u.ID, *req.TimeZone); err != nil {
			return nil, err
		}
	}
	if req.HideInvoices != nil {
		if updated, err = s.auth.SetHideInvoices(r.Context(), u.Actor(), u.ID, *req.HideInvoices); err != nil {
			return nil, err
		}
	}
	return sessionInfo{User: &updated}, nil
}

// --- Reconciliation ---

func (s *Server) reconcileView(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return s.ledger.Reconcile(r.Context(), id)
}

func (s *Server) startReconcile(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		StatementDate    string `json:"statement_date"`
		StatementBalance int64  `json:"statement_balance"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.ledger.StartReconciliation(r.Context(), u.Actor(), id, req.StatementDate, req.StatementBalance)
}

func (s *Server) setCleared(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		PostingIDs []int64 `json:"posting_ids"`
		Cleared    bool    `json:"cleared"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	n, err := s.ledger.SetLinesCleared(r.Context(), u.Actor(), id, req.PostingIDs, req.Cleared)
	if err != nil {
		return nil, err
	}
	return map[string]int{"changed": n}, nil
}

func (s *Server) listReconciliations(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return s.ledger.Reconciliations(r.Context(), id)
}

func (s *Server) finishReconcile(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Adjust bool `json:"adjust"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.ledger.FinishReconciliation(r.Context(), u.Actor(), id, req.Adjust)
}

func (s *Server) cancelReconcile(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return nil, s.ledger.CancelReconciliation(r.Context(), u.Actor(), id)
}

func (s *Server) undoReconcile(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return nil, s.ledger.UndoReconciliation(r.Context(), u.Actor(), id)
}
