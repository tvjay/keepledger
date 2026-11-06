// SPDX-License-Identifier: AGPL-3.0-or-later

// Package web embeds the built frontend (web/dist) into the server binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Assets returns the built frontend files.
func Assets() (fs.FS, error) {
	return fs.Sub(dist, "dist")
}
