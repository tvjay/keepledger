// SPDX-License-Identifier: GPL-3.0-or-later

// Package buildinfo holds version information stamped in at link time.
package buildinfo

import (
	"fmt"
	"strings"
)

// Set with -ldflags "-X github.com/tvjay/keepledger/internal/buildinfo.Version=...".
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = "" // RFC 3339, UTC
)

// License is the SPDX identifier for keepledger's license.
const License = "GPL-3.0-or-later"

// String returns a one-line version description.
func String() string {
	return fmt.Sprintf("keepledger %s (commit %s, %s)", Version, Commit, License)
}

// SourceLink returns a link to the source of this exact build, for the source
// offer in the UI. base is the repository URL.
func SourceLink(base string) string {
	if Commit == "unknown" || base == "" {
		return base
	}
	return strings.TrimSuffix(base, "/") + "/tree/" + Commit
}
