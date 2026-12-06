// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"net/http"

	"github.com/tvjay/keepledger/internal/auth"
	"github.com/tvjay/keepledger/internal/ledger"
)

// Automatic transaction rules.

func (s *Server) listRules(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return s.ledger.Rules(r.Context())
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var v ledger.Rule
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	return s.ledger.CreateRule(r.Context(), u.Actor(), v)
}

func (s *Server) updateRule(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var v ledger.Rule
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	v.ID = id
	return s.ledger.UpdateRule(r.Context(), u.Actor(), v)
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return nil, s.ledger.DeleteRule(r.Context(), u.Actor(), id)
}

func (s *Server) reorderRules(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := s.ledger.ReorderRules(r.Context(), u.Actor(), req.IDs); err != nil {
		return nil, err
	}
	return s.ledger.Rules(r.Context())
}

type ruleRun struct {
	OnlyUncategorized bool    `json:"only_uncategorized"` // leave transactions that already have a category alone
	IDs               []int64 `json:"ids"`                // apply: the previewed transactions to change
}

func (s *Server) previewRules(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req ruleRun
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.ledger.PreviewRules(r.Context(), req.OnlyUncategorized)
}

func (s *Server) applyRules(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req ruleRun
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	n, err := s.ledger.ApplyRules(r.Context(), u.Actor(), req.IDs, req.OnlyUncategorized)
	if err != nil {
		return nil, err
	}
	return map[string]int{"changed": n}, nil
}

// ruleHistory is what the Rules page groups to suggest rules.
func (s *Server) ruleHistory(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return s.ledger.RuleHistory(r.Context())
}
