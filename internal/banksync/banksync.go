// SPDX-License-Identifier: AGPL-3.0-or-later

// Package banksync keeps the SimpleFIN connection and downloads from it:
// on request, and every few hours on its own. The access URL is encrypted
// with a key kept outside the database, so a backup alone can't read the
// bank.
package banksync

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/ledger"
	"github.com/tvjay/keepledger/internal/simplefin"
)

const (
	// history is how far back an automatic download reaches: all SimpleFIN
	// Bridge recommends asking for (45 days), so nothing is missed after an
	// outage or when an account stops being ignored. Downloads the user
	// starts can reach back further (see CheckDays).
	history = 44 * 24 * time.Hour
	// interval between automatic downloads. SimpleFIN allows about 24
	// requests a day.
	interval = 6 * time.Hour
	// minGap between any two downloads, so a button can't use up the quota.
	minGap = time.Minute
)

// ErrNotConnected is returned when there is no bank connection.
var ErrNotConnected = &simplefin.Error{Msg: "no bank connection; connect with a SimpleFIN setup token first"}

// CheckDays reports whether days is a reach the user may choose for a
// download: 30, 60 or 90, or 0 for the automatic one.
func CheckDays(days int) error {
	switch days {
	case 0, 30, 60, 90:
		return nil
	}
	return &simplefin.Error{Msg: "choose 30, 60 or 90 days"}
}

// reach is how far back a download of days goes.
func reach(days int) time.Duration {
	switch days {
	case 0:
		return history
	case 90:
		// The most the Bridge allows in a request, less an hour to stay
		// inside it.
		return 90*24*time.Hour - time.Hour
	}
	return time.Duration(days) * 24 * time.Hour
}

// Service manages the connection.
type Service struct {
	db      *sql.DB
	ledger  *ledger.Store
	keyFile string
	Client  *simplefin.Client
	now     func() time.Time

	mu   sync.Mutex // one claim or download at a time
	last time.Time  // when the last download started
}

// New returns a Service that encrypts with the base64 key in keyFile.
func New(db *sql.DB, keyFile string) *Service {
	return &Service{db: db, ledger: ledger.NewStore(db), keyFile: keyFile, Client: simplefin.New(), now: time.Now}
}

func (s *Service) cipher() (cipher.AEAD, error) {
	raw, err := os.ReadFile(s.keyFile)
	if err != nil {
		return nil, &simplefin.Error{Msg: "can't read the encryption key " + s.keyFile + "; reinstalling the package creates it"}
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != 32 {
		return nil, &simplefin.Error{Msg: s.keyFile + " must hold 32 bytes in base64"}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// ConnectedAt returns when the connection was made, or "" without one.
func (s *Service) ConnectedAt(ctx context.Context) (string, error) {
	var at string
	err := s.db.QueryRowContext(ctx, `SELECT connected_at FROM bank_connection`).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return at, err
}

// Connect claims a setup token and saves the access URL it gives.
func (s *Service) Connect(ctx context.Context, actor audit.Actor, setupToken string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Everything that could fail is checked first: a token works only once.
	aead, err := s.cipher()
	if err != nil {
		return err
	}
	at, err := s.ConnectedAt(ctx)
	if err != nil {
		return err
	}
	if at != "" {
		return &simplefin.Error{Msg: "already connected; disconnect first"}
	}
	access, err := s.Client.Claim(ctx, setupToken)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := aead.Seal(nonce, nonce, []byte(access), nil)
	// The claim can't be repeated, so save it even if the browser left.
	ctx = context.WithoutCancel(ctx)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO bank_connection (id, access) VALUES (1, ?)`, sealed); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, actor, "connect", "bank_connection", 1, nil, nil); err != nil {
		return err
	}
	s.last = time.Time{}
	return tx.Commit()
}

// Disconnect forgets the access URL. Downloads and account choices stay, so
// connecting again doesn't offer the same transactions twice.
func (s *Service) Disconnect(ctx context.Context, actor audit.Actor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM bank_connection`)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotConnected
	}
	if err := audit.Record(ctx, tx, actor, "disconnect", "bank_connection", 1, nil, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) access(ctx context.Context) (string, error) {
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT access FROM bank_connection`).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotConnected
	}
	if err != nil {
		return "", err
	}
	aead, err := s.cipher()
	if err != nil {
		return "", err
	}
	broken := &simplefin.Error{Msg: "the saved connection can't be decrypted with this server's key " +
		"(a backup from another server?); disconnect and connect again"}
	if len(sealed) < aead.NonceSize() {
		return "", broken
	}
	plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], nil)
	if err != nil {
		return "", broken
	}
	return string(plain), nil
}

// Sync downloads now, logs the run, and returns it. days is how far back to
// ask (see CheckDays); the bank may offer less. A failure to reach or read
// the bank is in the run, not an error.
func (s *Service) Sync(ctx context.Context, username string, days int) (ledger.SyncRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := ledger.SyncRun{Username: username, Messages: []string{}}
	if err := CheckDays(days); err != nil {
		return run, err
	}
	if wait := minGap - s.now().Sub(s.last); wait > 0 {
		return run, &simplefin.Error{Msg: "just synced; wait a minute before syncing again"}
	}
	access, err := s.access(ctx)
	if errors.Is(err, ErrNotConnected) {
		return run, err
	}
	var res *simplefin.Result
	if err == nil {
		s.last = s.now()
		res, err = s.Client.Accounts(ctx, access, s.now().Add(-reach(days)))
	}
	// Log the outcome even if the browser stopped waiting.
	ctx = context.WithoutCancel(ctx)
	var shown *simplefin.Error
	switch {
	case errors.As(err, &shown):
		run.Messages = append(run.Messages, shown.Msg)
	case err != nil:
		return run, err
	default:
		if run.Downloaded, err = s.ledger.SaveDownload(ctx, res.Accounts); err != nil {
			return run, err
		}
		run.OK = true
		// The Bridge notes that more than 45 days is above what it
		// recommends. The user chose that, and can't act on the note.
		run.Messages = slices.DeleteFunc(res.Warnings, func(w string) bool {
			return strings.Contains(w, "exceeds recommended range")
		})
	}
	return run, s.ledger.LogSync(ctx, run)
}

// due reports whether an automatic download is due.
func (s *Service) due(ctx context.Context) (bool, error) {
	at, err := s.ConnectedAt(ctx)
	if err != nil || at == "" {
		return false, err
	}
	runs, err := s.ledger.SyncRuns(ctx, 1)
	if err != nil || len(runs) == 0 {
		return err == nil, err
	}
	last, err := time.Parse(time.RFC3339, runs[0].At)
	return err != nil || s.now().Sub(last) >= interval, nil
}

// Scheduled downloads every few hours until ctx is done.
func (s *Service) Scheduled(ctx context.Context, logf func(string, ...any)) {
	// Wake at an odd interval: SimpleFIN asks clients not to all call on
	// the hour.
	t := time.NewTicker(17 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		due, err := s.due(ctx)
		if err == nil && due {
			var run ledger.SyncRun
			run, err = s.Sync(ctx, "schedule", 0)
			if err == nil && !run.OK {
				logf("bank sync failed: %s", strings.Join(run.Messages, "; "))
			}
		}
		if err != nil && ctx.Err() == nil {
			logf("bank sync: %v", err)
		}
	}
}
