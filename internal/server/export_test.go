// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"net/http"
	"strings"
	"testing"
)

func TestCents(t *testing.T) {
	for in, want := range map[int64]string{0: "0.00", 5: "0.05", -1234: "-12.34", 100000: "1000.00"} {
		if got := cents(in); got != want {
			t.Errorf("%d: %q", in, got)
		}
	}
	if textCell("=1+1") != "'=1+1" || textCell("Kroger") != "Kroger" {
		t.Error("textCell")
	}
}

func TestExportsAndPayees(t *testing.T) {
	e := newEnv(t)
	cookie := e.setupAdmin()
	viewer := e.viewerSession()
	for _, path := range []string{"/api/export?format=csv", "/api/export?format=json", "/api/reports/payees?from=2000-01-01&to=2100-01-01",
		"/api/reports/payees.csv", "/api/accounts/1/register.csv"} {
		for _, who := range []string{cookie, viewer} {
			rec := e.do("GET", path, who, nil)
			if path == "/api/accounts/1/register.csv" && rec.Code == http.StatusNotFound {
				continue // no account in this fixture
			}
			if rec.Code != http.StatusOK {
				t.Errorf("%s: %d %s", path, rec.Code, rec.Body.String())
			}
		}
	}
	rec := e.do("GET", "/api/export?format=csv", cookie, nil)
	if !strings.HasPrefix(rec.Body.String(), "\ufeffTransaction,Date") || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("csv: %q %v", rec.Body.String(), rec.Header())
	}
	if rec := e.do("GET", "/api/export?format=xml", cookie, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad format: %d", rec.Code)
	}
}
