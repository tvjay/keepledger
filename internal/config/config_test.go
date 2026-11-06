// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"strings"
	"testing"
)

func TestParseEmptyUsesDefaults(t *testing.T) {
	cfg, err := Parse(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg != Default() {
		t.Errorf("got %+v, want defaults %+v", cfg, Default())
	}
}

func TestParseValues(t *testing.T) {
	input := `# keepledger configuration
listen = "0.0.0.0:9000"   # trailing comment

data_dir = "/srv/keepledger"
`
	cfg, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "0.0.0.0:9000" {
		t.Errorf("listen = %q", cfg.Listen)
	}
	if cfg.DataDir != "/srv/keepledger" {
		t.Errorf("data_dir = %q", cfg.DataDir)
	}
	if cfg.SourceURL != Default().SourceURL {
		t.Errorf("source_url = %q, want default", cfg.SourceURL)
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"unknown key", `listn = "x"`},
		{"unquoted", `listen = 8080`},
		{"unterminated", `listen = "x`},
		{"trailing text", `listen = "x" y`},
		{"escape", `data_dir = "C:\x"`},
		{"empty listen", `listen = ""`},
		{"no equals", `listen`},
		{"section", `[server]`},
	}
	for _, tt := range tests {
		if _, err := Parse(strings.NewReader(tt.input)); err == nil {
			t.Errorf("%s: expected an error", tt.name)
		}
	}
}
