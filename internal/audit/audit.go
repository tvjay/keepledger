// SPDX-License-Identifier: AGPL-3.0-or-later

// Package audit records who changed what. Entries are written in the same
// database transaction as the change itself, so the log can't miss one.
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
)

// Actor is the user making a change. The zero Actor is the system itself
// (first-run setup, keepledgerd --reset-password).
type Actor struct {
	UserID   int64
	Username string
}

// System is the actor for changes not made by a logged-in user.
var System = Actor{Username: "system"}

func (a Actor) name() string {
	if a.Username == "" {
		return System.Username
	}
	return a.Username
}

// Entry is one audit log row.
type Entry struct {
	ID       int64           `json:"id"`
	At       string          `json:"at"`
	UserID   *int64          `json:"user_id"`
	Username string          `json:"username"`
	Action   string          `json:"action"`
	Entity   string          `json:"entity"`
	EntityID *int64          `json:"entity_id"`
	Before   json.RawMessage `json:"before"`
	After    json.RawMessage `json:"after"`
}

// Record appends an entry. before and after are stored as JSON; pass nil
// for "nothing" (before a create, after a delete).
func Record(ctx context.Context, tx *sql.Tx, actor Actor, action, entity string, entityID int64, before, after any) error {
	b, err := marshal(before)
	if err != nil {
		return err
	}
	a, err := marshal(after)
	if err != nil {
		return err
	}
	var userID, id any
	if actor.UserID != 0 {
		userID = actor.UserID
	}
	if entityID != 0 {
		id = entityID
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO audit_log (user_id, username, action, entity, entity_id, before, after)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		userID, actor.name(), action, entity, id, b, a)
	return err
}

func marshal(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// List returns up to limit entries, newest first, older than beforeID
// (0 for the newest).
func List(ctx context.Context, db *sql.DB, limit int, beforeID int64) ([]Entry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if beforeID <= 0 {
		beforeID = 1<<63 - 1
	}
	rows, err := db.QueryContext(ctx,
		`SELECT id, at, user_id, username, action, entity, entity_id, before, after
		 FROM audit_log WHERE id < ? ORDER BY id DESC LIMIT ?`, beforeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		var e Entry
		var userID, entityID sql.NullInt64
		var before, after sql.NullString
		if err := rows.Scan(&e.ID, &e.At, &userID, &e.Username, &e.Action, &e.Entity, &entityID, &before, &after); err != nil {
			return nil, err
		}
		if userID.Valid {
			e.UserID = &userID.Int64
		}
		if entityID.Valid {
			e.EntityID = &entityID.Int64
		}
		if before.Valid {
			e.Before = json.RawMessage(before.String)
		}
		if after.Valid {
			e.After = json.RawMessage(after.String)
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
