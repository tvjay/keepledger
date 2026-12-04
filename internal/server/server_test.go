// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/auth"
	"github.com/tvjay/keepledger/internal/banksync"
	"github.com/tvjay/keepledger/internal/config"
	"github.com/tvjay/keepledger/internal/db"
)

const testPassword = "a long test password"

type testEnv struct {
	t         *testing.T
	handler   http.Handler
	srv       *Server
	dataDir   string
	backupDir string
	restarts  int // times the server asked to restart
	// times the backup schedule was saved
	scheduleChanges int
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.BackupDir = t.TempDir()
	d, err := db.Open(filepath.Join(cfg.DataDir, db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	setup, err := auth.NewSetup(cfg.DataDir, true)
	if err != nil {
		t.Fatal(err)
	}
	assets := fstest.MapFS{
		"index.html":    {Data: []byte(`<div id="root"></div>`)},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	e := &testEnv{t: t, dataDir: cfg.DataDir, backupDir: cfg.BackupDir}
	bank := banksync.New(d, filepath.Join(cfg.DataDir, "secret.key"))
	e.handler = New(cfg, assets, d, setup, bank, Hooks{
		Restart:         func() { e.restarts++ },
		ScheduleChanged: func() { e.scheduleChanges++ },
	})
	// A second Server value over the same database, for route listing and
	// direct store access.
	e.srv = &Server{cfg: cfg, db: d, auth: auth.NewStore(d), setup: setup}
	return e
}

// do sends a request with an optional session cookie and JSON body.
func (e *testEnv) do(method, target, cookie string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var req *http.Request
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		req = httptest.NewRequest(method, target, strings.NewReader(string(b)))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, target, nil)
		if method != http.MethodGet {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func sessionFrom(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Errorf("session cookie flags: %+v", c)
			}
			return c.Value
		}
	}
	t.Fatalf("no session cookie; status %d body %s", rec.Code, rec.Body)
	return ""
}

// setupAdmin completes first-run setup and returns the admin's session.
func (e *testEnv) setupAdmin() string {
	e.t.Helper()
	rec := e.do("POST", "/api/setup", "", map[string]string{
		"username": "admin", "password": testPassword,
	})
	if rec.Code != http.StatusOK {
		e.t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	return sessionFrom(e.t, rec)
}

func (e *testEnv) login(username string) string {
	e.t.Helper()
	rec := e.do("POST", "/api/login", "", map[string]string{"username": username, "password": testPassword})
	if rec.Code != http.StatusOK {
		e.t.Fatalf("login %s: %d %s", username, rec.Code, rec.Body)
	}
	return sessionFrom(e.t, rec)
}

func (e *testEnv) viewerSession() string {
	e.t.Helper()
	if _, err := e.srv.auth.CreateUser(context.Background(), audit.System, "viewer", testPassword, auth.RoleViewer); err != nil {
		e.t.Fatal(err)
	}
	return e.login("viewer")
}

// concretePath fills in path parameters.
func concretePath(p string) string { return strings.ReplaceAll(p, "{id}", "1") }

func TestHealthzAndHeaders(t *testing.T) {
	e := newEnv(t)
	rec := e.do("GET", "/healthz", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	for _, h := range []string{"X-Content-Type-Options", "Content-Security-Policy", "X-Frame-Options"} {
		if rec.Header().Get(h) == "" {
			t.Errorf("missing header %s", h)
		}
	}
}

func TestVersionIsPublic(t *testing.T) {
	e := newEnv(t)
	rec := e.do("GET", "/api/version", "", nil)
	var info versionInfo
	if err := json.NewDecoder(rec.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	if info.License != "AGPL-3.0-or-later" || info.Source == "" {
		t.Errorf("unexpected version info %+v", info)
	}
}

func TestSPA(t *testing.T) {
	e := newEnv(t)
	tests := []struct {
		path string
		code int
		body string
	}{
		{"/", http.StatusOK, `id="root"`},
		{"/accounts/42", http.StatusOK, `id="root"`},
		{"/assets/app.js", http.StatusOK, "console.log"},
		{"/api/nope", http.StatusNotFound, "not found"},
	}
	for _, tt := range tests {
		rec := e.do("GET", tt.path, "", nil)
		if rec.Code != tt.code || !strings.Contains(rec.Body.String(), tt.body) {
			t.Errorf("%s: status %d, body %q", tt.path, rec.Code, rec.Body.String())
		}
	}
}

func TestSetup(t *testing.T) {
	e := newEnv(t)
	var s sessionInfo
	json.NewDecoder(e.do("GET", "/api/session", "", nil).Body).Decode(&s)
	if !s.SetupRequired || s.User != nil {
		t.Fatalf("before setup: %+v", s)
	}

	rec := e.do("POST", "/api/setup", "", map[string]string{"username": "admin", "password": "too short"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("short password: %d %s", rec.Code, rec.Body)
	}
	cookie := e.setupAdmin()

	json.NewDecoder(e.do("GET", "/api/session", cookie, nil).Body).Decode(&s)
	if s.SetupRequired || s.User == nil || s.User.Role != auth.RoleAdmin {
		t.Fatalf("after setup: %+v", s)
	}
	// Setup can't be repeated.
	rec = e.do("POST", "/api/setup", "", map[string]string{"username": "evil", "password": testPassword})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("second setup: %d %s", rec.Code, rec.Body)
	}
}

func TestLoginLogout(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	rec := e.do("POST", "/api/login", "", map[string]string{"username": "admin", "password": "wrong password!!"})
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: %d", rec.Code)
	}
	cookie := e.login("admin")
	if rec := e.do("GET", "/api/accounts", cookie, nil); rec.Code != http.StatusOK {
		t.Fatalf("accounts: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("POST", "/api/logout", cookie, nil); rec.Code != http.StatusOK {
		t.Fatalf("logout: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("GET", "/api/accounts", cookie, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("after logout: %d", rec.Code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	for i := 0; i < maxFailures; i++ {
		e.do("POST", "/api/login", "", map[string]string{"username": "admin", "password": "wrong password!!"})
	}
	rec := e.do("POST", "/api/login", "", map[string]string{"username": "admin", "password": testPassword})
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("after %d failures: %d", maxFailures, rec.Code)
	}
}

// Every route except the public ones needs a login.
func TestRoutesRequireLogin(t *testing.T) {
	e := newEnv(t)
	for _, rt := range e.srv.routes() {
		if rt.access == public {
			continue
		}
		rec := e.do(rt.method, concretePath(rt.path), "", map[string]string{})
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without login: %d, want 401", rt.method, rt.path, rec.Code)
		}
	}
}

// The read-only viewer is refused every admin route, and every route that
// changes data is admin-only unless it only changes the caller's own login.
func TestViewerIsReadOnly(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	viewer := e.viewerSession()
	for _, rt := range e.srv.routes() {
		mutating := rt.method != http.MethodGet
		if mutating && rt.access != adminOnly && rt.access != selfService && rt.access != public {
			t.Errorf("%s %s changes data but isn't admin-only", rt.method, rt.path)
		}
		if rt.access != adminOnly {
			continue
		}
		rec := e.do(rt.method, concretePath(rt.path), viewer, map[string]string{})
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as viewer: %d, want 403", rt.method, rt.path, rec.Code)
		}
	}
	// The viewer can still read.
	if rec := e.do("GET", "/api/accounts", viewer, nil); rec.Code != http.StatusOK {
		t.Errorf("viewer reading accounts: %d", rec.Code)
	}
}

func TestCrossSiteRequestsRefused(t *testing.T) {
	e := newEnv(t)
	cookie := e.setupAdmin()

	// A form post (not JSON) is refused.
	req := httptest.NewRequest("POST", "/api/accounts", strings.NewReader("name=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("form post: %d", rec.Code)
	}

	// JSON from another origin is refused.
	req = httptest.NewRequest("POST", "/api/accounts", strings.NewReader(`{"name":"x","type":"cash"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
	rec = httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-origin JSON: %d", rec.Code)
	}
}

func TestLedgerAPI(t *testing.T) {
	e := newEnv(t)
	cookie := e.setupAdmin()

	rec := e.do("POST", "/api/accounts", cookie, map[string]any{
		"name": "Checking", "type": "checking", "opening_balance": 100000, "opening_date": "2026-01-01",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create account: %d %s", rec.Code, rec.Body)
	}
	var acct struct {
		ID      int64 `json:"id"`
		Balance int64 `json:"balance"`
	}
	json.NewDecoder(rec.Body).Decode(&acct)
	if acct.Balance != 100000 {
		t.Errorf("opening balance %d", acct.Balance)
	}

	rec = e.do("POST", "/api/categories", cookie, map[string]any{"name": "Food", "kind": "expense"})
	var cat struct{ ID int64 }
	json.NewDecoder(rec.Body).Decode(&cat)

	rec = e.do("POST", "/api/transactions", cookie, map[string]any{
		"date": "2026-01-05", "payee": "Kroger",
		"postings": []map[string]any{
			{"account_id": acct.ID, "amount": -2500},
			{"category_id": cat.ID, "amount": 2500},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create transaction: %d %s", rec.Code, rec.Body)
	}

	// Unbalanced transactions are rejected with a readable message.
	rec = e.do("POST", "/api/transactions", cookie, map[string]any{
		"date": "2026-01-05",
		"postings": []map[string]any{
			{"account_id": acct.ID, "amount": -2500},
			{"category_id": cat.ID, "amount": 2000},
		},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "balance") {
		t.Errorf("unbalanced: %d %s", rec.Code, rec.Body)
	}
	// Unknown fields are rejected.
	rec = e.do("POST", "/api/categories", cookie, map[string]any{"name": "X", "kind": "expense", "bogus": 1})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d", rec.Code)
	}

	rec = e.do("GET", "/api/accounts/1/register", cookie, nil)
	var reg struct {
		Rows []struct {
			Balance     int64  `json:"balance"`
			Counterpart string `json:"counterpart"`
		} `json:"rows"`
	}
	json.NewDecoder(rec.Body).Decode(&reg)
	if len(reg.Rows) != 2 || reg.Rows[1].Balance != 97500 || reg.Rows[1].Counterpart != "Food" {
		t.Errorf("register %+v", reg.Rows)
	}

	rec = e.do("GET", "/api/audit", cookie, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"admin"`) {
		t.Errorf("audit: %d %s", rec.Code, rec.Body)
	}
}

func TestChangeOwnUsername(t *testing.T) {
	e := newEnv(t)
	cookie := e.setupAdmin()
	rec := e.do("POST", "/api/me/username", cookie, map[string]string{"username": "jay", "current_password": "wrong password!!"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("wrong password: %d %s", rec.Code, rec.Body)
	}
	rec = e.do("POST", "/api/me/username", cookie, map[string]string{"username": "jay", "current_password": testPassword})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"jay"`) {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body)
	}
	// Still logged in, under the new name.
	var s sessionInfo
	json.NewDecoder(e.do("GET", "/api/session", cookie, nil).Body).Decode(&s)
	if s.User == nil || s.User.Username != "jay" {
		t.Errorf("session after rename: %+v", s.User)
	}
	e.login("jay")
}

func TestInvoiceAPI(t *testing.T) {
	e := newEnv(t)
	cookie := e.setupAdmin()
	rec := e.do("POST", "/api/accounts", cookie, map[string]any{"name": "Checking", "type": "checking"})
	var acct struct{ ID int64 }
	json.NewDecoder(rec.Body).Decode(&acct)

	// The same fields the web form sends.
	rec = e.do("POST", "/api/invoices", cookie, map[string]any{
		"number": "17", "client": "Acme", "issued_on": "2026-01-01", "due_on": "2026-01-31",
		"amount": 50000, "category_id": nil, "memo": "",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create invoice: %d %s", rec.Code, rec.Body)
	}
	rec = e.do("POST", "/api/invoices/1/pay", cookie, map[string]any{"date": "2026-02-02", "account_id": acct.ID})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"paid_on":"2026-02-02"`) {
		t.Fatalf("pay: %d %s", rec.Code, rec.Body)
	}
	rec = e.do("POST", "/api/invoices/1/reopen", cookie, map[string]any{})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"paid_on":null`) {
		t.Fatalf("reopen: %d %s", rec.Code, rec.Body)
	}
	rec = e.do("POST", "/api/transactions", cookie, map[string]any{
		"date":     "2026-02-03",
		"postings": []map[string]any{{"account_id": acct.ID, "amount": 50000}, {"amount": -50000}},
	})
	var deposit struct{ ID int64 }
	json.NewDecoder(rec.Body).Decode(&deposit)
	if rec := e.do("GET", "/api/invoices/1/candidates", cookie, nil); !strings.Contains(rec.Body.String(), `"date":"2026-02-03"`) {
		t.Fatalf("candidates: %d %s", rec.Code, rec.Body)
	}
	rec = e.do("POST", "/api/invoices/1/link", cookie, map[string]any{"transaction_id": deposit.ID})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"payment_linked":true`) {
		t.Fatalf("link: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("DELETE", "/api/invoices/1", cookie, map[string]any{}); rec.Code >= 300 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("GET", "/api/invoices", cookie, nil); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("after delete: %s", rec.Body)
	}
}

func TestClearAll(t *testing.T) {
	e := newEnv(t)
	cookie := e.setupAdmin()
	rec := e.do("POST", "/api/accounts", cookie, map[string]any{
		"name": "Checking", "type": "checking", "opening_balance": 100000, "opening_date": "2026-01-01",
	})
	var acct struct{ ID int64 }
	json.NewDecoder(rec.Body).Decode(&acct)
	rec = e.do("POST", "/api/categories", cookie, map[string]any{"name": "Food", "kind": "expense"})
	var cat struct{ ID int64 }
	json.NewDecoder(rec.Body).Decode(&cat)
	// A subcategory: its parent link must not block deleting the parent.
	rec = e.do("POST", "/api/categories", cookie, map[string]any{"name": "Groceries", "kind": "expense", "parent_id": cat.ID})
	if rec.Code != http.StatusOK {
		t.Fatalf("create subcategory: %d %s", rec.Code, rec.Body)
	}
	// ...and a top-level category with the same name as the subcategory.
	if rec := e.do("POST", "/api/categories", cookie, map[string]any{"name": "Groceries", "kind": "expense"}); rec.Code != http.StatusOK {
		t.Fatalf("create top-level Groceries: %d %s", rec.Code, rec.Body)
	}
	rec = e.do("POST", "/api/transactions", cookie, map[string]any{
		"date": "2026-01-05", "payee": "Kroger", "tags": []string{"groceries"},
		"postings": []map[string]any{
			{"account_id": acct.ID, "amount": -2500},
			{"category_id": cat.ID, "amount": 2500},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create transaction: %d %s", rec.Code, rec.Body)
	}

	// Both the typed confirmation and the password are required.
	rec = e.do("POST", "/api/clear-all", cookie, map[string]string{"current_password": testPassword, "confirm": "delete"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("wrong confirmation: %d %s", rec.Code, rec.Body)
	}
	rec = e.do("POST", "/api/clear-all", cookie, map[string]string{"current_password": "wrong password!!", "confirm": "DELETE"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("wrong password: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("GET", "/api/accounts", cookie, nil); !strings.Contains(rec.Body.String(), "Checking") {
		t.Fatal("data deleted by a refused clear")
	}

	rec = e.do("POST", "/api/clear-all", cookie, map[string]string{"current_password": testPassword, "confirm": "DELETE"})
	if rec.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", rec.Code, rec.Body)
	}
	var res clearResult
	json.NewDecoder(rec.Body).Decode(&res)
	if res.Deleted["accounts"] != 1 || res.Deleted["categories"] != 3 || res.Deleted["transactions"] != 2 || res.Deleted["tags"] != 1 {
		t.Errorf("deleted counts %v", res.Deleted)
	}
	if _, err := os.Stat(res.Backup); err != nil {
		t.Errorf("backup %q: %v", res.Backup, err)
	}

	for _, path := range []string{"/api/accounts", "/api/categories", "/api/tags", "/api/invoices"} {
		if rec := e.do("GET", path, cookie, nil); strings.TrimSpace(rec.Body.String()) != "[]" {
			t.Errorf("%s after clear: %s", path, rec.Body)
		}
	}
	// The admin is still logged in, and the clear is in the audit log.
	if rec := e.do("GET", "/api/audit", cookie, nil); !strings.Contains(rec.Body.String(), "clear_all") {
		t.Errorf("clear not in the audit log: %s", rec.Body)
	}
	e.login("admin")
}

func TestBackupsAndRestore(t *testing.T) {
	e := newEnv(t)
	cookie := e.setupAdmin()
	e.do("POST", "/api/accounts", cookie, map[string]any{"name": "Before", "type": "checking"})

	rec := e.do("POST", "/api/backups", cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("back up: %d %s", rec.Code, rec.Body)
	}
	var list backupList
	json.NewDecoder(rec.Body).Decode(&list)
	if len(list.Backups) != 1 || list.Backups[0].Reason != "manual" || list.Schedule.RetentionDays != 30 || list.NextRun == nil {
		t.Fatalf("backups %+v", list)
	}
	name := list.Backups[0].Name

	// Download: the SQLite file, as an attachment.
	rec = e.do("GET", "/api/backups/"+name+"/download", cookie, nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "SQLite format 3") ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), name) {
		t.Fatalf("download: %d %q", rec.Code, rec.Header().Get("Content-Disposition"))
	}
	// Only listed backups can be named.
	for _, bad := range []string{"keepledger.db", "..%2Fkeepledger.db", "nope.db"} {
		if rec := e.do("GET", "/api/backups/"+bad+"/download", cookie, nil); rec.Code != http.StatusNotFound {
			t.Errorf("download %s: %d", bad, rec.Code)
		}
	}

	// Restore needs the typed confirmation and the password, then queues
	// the backup and asks the server to restart.
	restore := "/api/backups/" + name + "/restore"
	if rec := e.do("POST", restore, cookie, map[string]string{"current_password": testPassword, "confirm": "restore"}); rec.Code != http.StatusBadRequest {
		t.Errorf("wrong confirmation: %d", rec.Code)
	}
	if rec := e.do("POST", restore, cookie, map[string]string{"current_password": "wrong password!!", "confirm": "RESTORE"}); rec.Code != http.StatusBadRequest {
		t.Errorf("wrong password: %d", rec.Code)
	}
	if e.restarts != 0 {
		t.Fatal("restarted after a refused restore")
	}
	if rec := e.do("POST", restore, cookie, map[string]string{"current_password": testPassword, "confirm": "RESTORE"}); rec.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body)
	}
	if e.restarts != 1 {
		t.Errorf("restarts %d", e.restarts)
	}
	if _, err := os.Stat(filepath.Join(e.dataDir, "restore-pending.json")); err != nil {
		t.Errorf("restore not queued: %v", err)
	}

	if rec := e.do("GET", "/api/check", cookie, nil); !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Errorf("check: %s", rec.Body)
	}
}

func TestBackupSchedule(t *testing.T) {
	e := newEnv(t)
	cookie := e.setupAdmin()
	// A recent backup, so the next one isn't treated as missed (due now).
	e.do("POST", "/api/backups", cookie, nil)
	weekly := map[string]any{"frequency": "weekly", "time": "22:30", "weekday": 0, "retention_days": 90, "min_keep": 4}
	rec := e.do("PUT", "/api/backups/schedule", cookie, weekly)
	if rec.Code != http.StatusOK {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	var list backupList
	json.NewDecoder(rec.Body).Decode(&list)
	if list.Schedule.Frequency != "weekly" || list.Schedule.RetentionDays != 90 || list.NextRun == nil || list.NextRun.Weekday() != time.Sunday {
		t.Errorf("after saving: %+v next %v", list.Schedule, list.NextRun)
	}
	if e.scheduleChanges != 1 {
		t.Errorf("schedule changes signaled: %d", e.scheduleChanges)
	}

	rec = e.do("PUT", "/api/backups/schedule", cookie, map[string]any{"frequency": "hourly", "time": "03:15", "retention_days": 30, "min_keep": 7})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad frequency: %d %s", rec.Code, rec.Body)
	}

	rec = e.do("PUT", "/api/backups/schedule", cookie, map[string]any{"frequency": "off", "time": "03:15", "retention_days": 30, "min_keep": 7})
	json.NewDecoder(rec.Body).Decode(&list)
	if rec.Code != http.StatusOK || list.NextRun != nil {
		t.Errorf("off: %d next %v", rec.Code, list.NextRun)
	}
	if rec := e.do("GET", "/api/audit", cookie, nil); !strings.Contains(rec.Body.String(), "backup_schedule") {
		t.Error("schedule change not in the audit log")
	}
}

func TestDeleteBackup(t *testing.T) {
	e := newEnv(t)
	cookie := e.setupAdmin()
	e.do("POST", "/api/backups", cookie, nil)
	var list backupList
	json.NewDecoder(e.do("GET", "/api/backups", cookie, nil).Body).Decode(&list)
	name := list.Backups[0].Name

	// Only listed backups can be named.
	for _, bad := range []string{"keepledger.db", "..%2Fdata%2Fkeepledger.db", "nope.db"} {
		if rec := e.do("DELETE", "/api/backups/"+bad, cookie, nil); rec.Code != http.StatusNotFound {
			t.Errorf("delete %s: %d", bad, rec.Code)
		}
	}
	rec := e.do("DELETE", "/api/backups/"+name, cookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	json.NewDecoder(rec.Body).Decode(&list)
	if len(list.Backups) != 0 {
		t.Errorf("still listed: %+v", list.Backups)
	}
	if _, err := os.Stat(filepath.Join(e.backupDir, name)); !os.IsNotExist(err) {
		t.Errorf("file still there: %v", err)
	}
	if rec := e.do("GET", "/api/audit", cookie, nil); !strings.Contains(rec.Body.String(), name) {
		t.Error("deletion not in the audit log")
	}
	if rec := e.do("DELETE", "/api/backups/"+name, cookie, nil); rec.Code != http.StatusNotFound {
		t.Errorf("second delete: %d", rec.Code)
	}
}

// Preferences change one at a time, and a viewer has their own.
func TestHideInvoicesPreference(t *testing.T) {
	e := newEnv(t)
	e.setupAdmin()
	viewer := e.viewerSession()
	set := func(body map[string]any) auth.User {
		t.Helper()
		rec := e.do("POST", "/api/me/preferences", viewer, body)
		var got sessionInfo
		if err := json.NewDecoder(rec.Body).Decode(&got); err != nil || got.User == nil {
			t.Fatalf("preferences: %d %v", rec.Code, err)
		}
		return *got.User
	}
	set(map[string]any{"time_zone": "America/New_York"})
	if u := set(map[string]any{"hide_invoices": true}); !u.HideInvoices || u.TimeZone != "America/New_York" {
		t.Errorf("after hiding: %+v", u)
	}
	if u := set(map[string]any{"time_zone": ""}); !u.HideInvoices {
		t.Errorf("after changing the time zone: %+v", u)
	}
}
