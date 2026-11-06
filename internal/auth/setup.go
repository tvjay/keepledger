// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// legacySetupCodeFile is where versions before 0.2 kept a one-time code
// that first-run setup asked for. Setup no longer uses it; a leftover copy
// is removed.
const legacySetupCodeFile = "setup-code"

// Setup guards first-run setup: while no user exists, the web UI offers to
// create the first admin.
type Setup struct {
	mu     sync.Mutex
	needed bool
}

// NewSetup prepares first-run setup. needed reports whether no users exist
// yet.
func NewSetup(dataDir string, needed bool) (*Setup, error) {
	path := filepath.Join(dataDir, legacySetupCodeFile)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return &Setup{needed: needed}, nil
}

// Required reports whether setup still has to be done.
func (s *Setup) Required() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.needed
}

// Disable ends setup without creating a user, for when users exist by
// another route (a database restored from a backup).
func (s *Setup) Disable() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.needed = false
}

// Complete runs create (which makes the first admin), then ends setup.
// Holding the lock means two simultaneous requests can't both create one.
func (s *Setup) Complete(create func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.needed {
		return &InputError{Msg: "setup is already complete"}
	}
	if err := create(); err != nil {
		return err
	}
	s.needed = false
	return nil
}
