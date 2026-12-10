// SPDX-License-Identifier: AGPL-3.0-or-later

// Package server implements keepledger's HTTP interface: a JSON API under
// /api and the embedded web UI.
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/tvjay/keepledger/internal/auth"
	"github.com/tvjay/keepledger/internal/banksync"
	"github.com/tvjay/keepledger/internal/config"
	"github.com/tvjay/keepledger/internal/ledger"
	"github.com/tvjay/keepledger/internal/maint"
	"github.com/tvjay/keepledger/internal/simplefin"
)

// sessionCookie is the name of the login session cookie.
const sessionCookie = "keepledger_session"

// maxBodyBytes limits request bodies.
const maxBodyBytes = 1 << 20

// maxImportBytes limits import uploads (base64, so about 48 MB of file).
const maxImportBytes = 64 << 20

// access says who may call a route.
type access int

const (
	public      access = iota // anyone, logged in or not
	loggedIn                  // any user; must not change shared data
	selfService               // any user; changes only their own login (logout, own password)
	adminOnly                 // admins only
)

// handlerFunc handles an API call. u is nil when nobody is logged in.
// The returned value is sent as JSON; a nil value sends {"ok": true}.
type handlerFunc func(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error)

type route struct {
	method string
	path   string
	access access
	handle handlerFunc
}

// Server holds what the handlers need.
type Server struct {
	cfg     config.Config
	db      *sql.DB
	auth    *auth.Store
	ledger  *ledger.Store
	bank    *banksync.Service
	setup   *auth.Setup
	limiter *loginLimiter
	hooks   Hooks
}

// Hooks are the process-level actions handlers can trigger. Either may be
// nil (in tests).
type Hooks struct {
	Restart         func() // restart the server, to apply a restore
	ScheduleChanged func() // the backup schedule was saved
}

// New returns the root handler. assets holds the built web UI; setup
// guards first-run creation of the admin user.
func New(cfg config.Config, assets fs.FS, db *sql.DB, setup *auth.Setup, bank *banksync.Service, hooks Hooks) http.Handler {
	s := &Server{
		hooks:   hooks,
		cfg:     cfg,
		db:      db,
		auth:    auth.NewStore(db),
		ledger:  ledger.NewStore(db),
		bank:    bank,
		setup:   setup,
		limiter: newLoginLimiter(),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	for _, rt := range s.routes() {
		mux.Handle(rt.method+" "+rt.path, s.api(rt))
	}
	mux.Handle("/", spa(assets))
	return securityHeaders(mux)
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.PingContext(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "database unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// api wraps a route with request checks, authentication, role
// enforcement and error handling.
func (s *Server) api(rt route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if err := checkSameOrigin(r); err != nil {
				writeError(w, http.StatusForbidden, err.Error())
				return
			}
			limit := int64(maxBodyBytes)
			if strings.HasPrefix(rt.path, "/api/import/") || rt.path == "/api/bank/import-file" {
				limit = maxImportBytes
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}

		var user *auth.User
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			u, err := s.auth.SessionUser(r.Context(), c.Value)
			switch {
			case err == nil:
				user = &u
			case errors.Is(err, auth.ErrNoSession):
				clearSessionCookie(w, r)
			default:
				s.internalError(w, r, err)
				return
			}
		}
		if rt.access != public && user == nil {
			writeError(w, http.StatusUnauthorized, "not logged in")
			return
		}
		if rt.access == adminOnly && !user.IsAdmin() {
			writeError(w, http.StatusForbidden, "read-only users can't make changes")
			return
		}

		v, err := rt.handle(w, r, user)
		if err != nil {
			s.handleError(w, r, err)
			return
		}
		if f, ok := v.(fileResponse); ok {
			if err := sendFile(w, r, f); err != nil {
				s.handleError(w, r, err)
			}
			return
		}
		if b, ok := v.(bytesResponse); ok {
			sendBytes(w, b)
			return
		}
		if v == nil {
			v = map[string]bool{"ok": true}
		}
		writeJSON(w, http.StatusOK, v)
	})
}

// checkSameOrigin blocks cross-site requests that change data. Browsers
// can't send a cross-origin application/json POST without a CORS
// preflight (which we never approve), and Origin, when sent, must match.
func checkSameOrigin(r *http.Request) error {
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "application/json" {
		return errors.New("requests that change data must be application/json")
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return errors.New("cross-site request refused")
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		host := strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
		if host != r.Host {
			return errors.New("cross-origin request refused")
		}
	}
	return nil
}

// errBadRequest wraps malformed input (bad JSON, bad IDs).
type errBadRequest struct{ msg string }

func (e errBadRequest) Error() string { return e.msg }

var errTooManyAttempts = errors.New("too many failed attempts; try again in 15 minutes")

func (s *Server) handleError(w http.ResponseWriter, r *http.Request, err error) {
	var authInput *auth.InputError
	var ledgerInput *ledger.InputError
	var bad errBadRequest
	var bankErr *simplefin.Error
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &authInput), errors.As(err, &ledgerInput), errors.As(err, &bad), errors.As(err, &bankErr):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "request too large")
	case errors.Is(err, ledger.ErrNotFound), errors.Is(err, auth.ErrNotFound), errors.Is(err, maint.ErrNoBackup):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, auth.ErrInvalidLogin):
		writeError(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, errTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, err.Error())
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	writeError(w, http.StatusInternalServerError, "internal error; see the server log")
}

// decode reads a JSON body into v, rejecting unknown fields.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return err
		}
		return errBadRequest{"invalid request body: " + err.Error()}
	}
	if _, err := dec.Token(); err != io.EOF {
		return errBadRequest{"invalid request body: unexpected data after JSON value"}
	}
	return nil
}

// pathID parses the {id} path parameter.
func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errBadRequest{fmt.Sprintf("invalid id %q", r.PathValue("id"))}
	}
	return id, nil
}

// fromProxy reports whether r came through a reverse proxy on this host,
// whose X-Forwarded-* headers can be trusted.
func fromProxy(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isHTTPS reports whether the browser connected over HTTPS.
func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return fromProxy(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// clientIP returns the browser's address, as seen by the reverse proxy if
// there is one.
func clientIP(r *http.Request) string {
	if fromProxy(r) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteStrictMode,
	})
}

// spa serves the built UI, falling back to index.html so client-side
// routes survive a page reload.
func spa(assets fs.FS) http.Handler {
	files := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name != "" {
			if info, err := fs.Stat(assets, name); err == nil && !info.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					// Vite puts a content hash in these names.
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, assets, "index.html")
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
