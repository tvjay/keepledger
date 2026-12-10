// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"net/http"
	"strconv"
	"time"

	"github.com/tvjay/keepledger/internal/auth"
)

// booksStatus says how far the books are closed.
func (s *Server) booksStatus(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	through, err := s.ledger.BooksClosedThrough(r.Context())
	if err != nil {
		return nil, err
	}
	return map[string]string{"closed_through": through}, nil
}

// booksYear is the checklist for closing a year.
func (s *Server) booksYear(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	year := time.Now().Year() - 1
	if v := r.URL.Query().Get("year"); v != "" {
		var err error
		if year, err = strconv.Atoi(v); err != nil {
			return nil, errBadRequest{"year must be a number"}
		}
	}
	return s.ledger.YearCheck(r.Context(), year)
}

// closeBooks closes the books through a date, or reopens them with "".
func (s *Server) closeBooks(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		ClosedThrough string `json:"closed_through"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := s.ledger.CloseBooks(r.Context(), u.Actor(), req.ClosedThrough); err != nil {
		return nil, err
	}
	return s.booksStatus(w, r, u)
}
