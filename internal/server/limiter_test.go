// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"fmt"
	"testing"
	"time"
)

func TestLoginLimiterBlocksAfterMaxFailures(t *testing.T) {
	l := newLoginLimiter()
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }

	for i := 0; i < maxFailures; i++ {
		if !l.allowed("ip:1.2.3.4") {
			t.Fatalf("blocked after %d failures", i)
		}
		l.fail("ip:1.2.3.4")
	}
	if l.allowed("ip:1.2.3.4") {
		t.Fatal("still allowed after maxFailures")
	}
	now = now.Add(failureWindow + time.Second)
	if !l.allowed("ip:1.2.3.4") {
		t.Fatal("still blocked after the window passed")
	}
}

// Trying many usernames must not grow the map without limit, and the
// client's IP must still be blocked.
func TestLoginLimiterCapsUsernameKeys(t *testing.T) {
	l := newLoginLimiter()
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }

	for i := 0; i < maxTracked*2; i++ {
		l.fail("ip:1.2.3.4", fmt.Sprintf("user:guess%d", i))
	}
	if n := len(l.failures); n > maxTracked {
		t.Errorf("tracking %d keys, want at most %d", n, maxTracked)
	}
	if l.allowed("ip:1.2.3.4") {
		t.Error("IP not blocked after many failures")
	}
}
