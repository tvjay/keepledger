// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"strings"
	"sync"
	"time"
)

// Failed logins allowed per key (client IP, username) within the window.
const (
	maxFailures   = 10
	failureWindow = 15 * time.Minute
	// maxTracked caps the keys held in memory. Usernames are chosen by the
	// client, so once full, new username keys are not added; the client's
	// IP key still counts its attempts.
	maxTracked = 10000
)

// loginLimiter counts failed password attempts in memory.
// A restart clears it, which is fine for a two-user household server.
type loginLimiter struct {
	mu       sync.Mutex
	failures map[string]*failureCount
	now      func() time.Time
}

type failureCount struct {
	n     int
	first time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{failures: map[string]*failureCount{}, now: time.Now}
}

// allowed reports whether none of keys is over the limit.
func (l *loginLimiter) allowed(keys ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for _, k := range keys {
		if f, ok := l.failures[k]; ok {
			if now.Sub(f.first) > failureWindow {
				delete(l.failures, k)
				continue
			}
			if f.n >= maxFailures {
				return false
			}
		}
	}
	return true
}

// fail records a failed attempt for each key.
func (l *loginLimiter) fail(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.failures) >= maxTracked {
		for k, f := range l.failures {
			if now.Sub(f.first) > failureWindow {
				delete(l.failures, k)
			}
		}
	}
	for _, k := range keys {
		f, ok := l.failures[k]
		if !ok && len(l.failures) >= maxTracked && strings.HasPrefix(k, "user:") {
			continue
		}
		if !ok || now.Sub(f.first) > failureWindow {
			f = &failureCount{first: now}
			l.failures[k] = f
		}
		f.n++
	}
}

// reset forgets failures for keys after a successful login.
func (l *loginLimiter) reset(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range keys {
		delete(l.failures, k)
	}
}
