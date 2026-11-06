// SPDX-License-Identifier: AGPL-3.0-or-later

// Package ledger is keepledger's double-entry book of accounts.
//
// Every transaction is a set of postings that sum to zero. A posting moves
// money into (+) or out of (-) an account, or records where it came from or
// went to: an income or expense category, or nowhere yet (uncategorized).
// Amounts are integer cents.
//
// Spending $50 on groceries from checking:
//
//	Checking   -5000
//	Groceries  +5000
//
// A transfer is just two account postings. The register shows each
// account's postings with a running balance, Quicken-style.
package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// ErrNotFound is returned for an unknown ID.
var ErrNotFound = errors.New("not found")

// InputError is a problem with the caller's request, safe to show the user.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputErr(format string, args ...any) error {
	return &InputError{Msg: fmt.Sprintf(format, args...)}
}

// Posting statuses.
const (
	StatusUncleared  = "uncleared"
	StatusCleared    = "cleared"
	StatusReconciled = "reconciled"
)

// Transaction kinds.
const (
	KindNormal  = "normal"
	KindOpening = "opening"
)

// Category kinds.
const (
	KindIncome  = "income"
	KindExpense = "expense"
)

// AccountTypes lists the valid account types.
var AccountTypes = []string{
	"checking", "savings", "credit_card", "cash", "loan",
	"asset", "liability", "brokerage", "retirement",
}

// maxAmount bounds a single posting (ten trillion dollars), so sums of up
// to maxPostings postings can't overflow int64.
const (
	maxAmount   = 1_000_000_000_000_000
	maxPostings = 500
)

const dateFormat = "2006-01-02"

// Store reads and writes the ledger.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// NewStore returns a Store using db.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db, now: time.Now}
}

// queryer is satisfied by *sql.DB and *sql.Tx.
type queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) today() string { return s.now().Format(dateFormat) }

// ValidDate reports whether d is a real YYYY-MM-DD date.
func ValidDate(d string) bool {
	_, err := time.Parse(dateFormat, d)
	return err == nil
}

// cleanText trims s and checks its length.
func cleanText(field, s string, max int) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		return "", inputErr("%s must be at most %d characters", field, max)
	}
	if strings.ContainsAny(s, "\x00") {
		return "", inputErr("%s contains invalid characters", field)
	}
	return s, nil
}

func nullableID(id *int64) any {
	if id == nil {
		return nil
	}
	return *id
}

func ptrID(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}
