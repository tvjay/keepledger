// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config loads keepledger's configuration file.
//
// The file is TOML. While the configuration is only a few settings, just a
// subset is understood: blank lines, # comments and key = "string" pairs.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Config is keepledger's runtime configuration.
type Config struct {
	Listen    string // address the HTTP server binds to
	DataDir   string // database and attachments
	BackupDir string // nightly and pre-upgrade database backups
	SourceURL string // public source repository, linked from the UI (AGPL §13)
	// SecretKeyFile holds the key that encrypts the bank connection.
	SecretKeyFile string
}

// Default returns the configuration used for any setting the file leaves out.
func Default() Config {
	return Config{
		Listen:    "127.0.0.1:8080",
		DataDir:   "/var/lib/keepledger",
		BackupDir: "/var/backups/keepledger",
		SourceURL: "https://github.com/tvjay/keepledger",

		SecretKeyFile: "/etc/keepledger/secret.key",
	}
}

// Load reads the configuration file at path.
func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	cfg, err := Parse(f)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Parse reads configuration from r, starting from Default.
func Parse(r io.Reader) (Config, error) {
	cfg := Default()
	fields := map[string]*string{
		"listen":     &cfg.Listen,
		"data_dir":   &cfg.DataDir,
		"backup_dir": &cfg.BackupDir,
		"source_url": &cfg.SourceURL,

		"secret_key_file": &cfg.SecretKeyFile,
	}

	scanner := bufio.NewScanner(r)
	for lineNo := 1; scanner.Scan(); lineNo++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return Config{}, fmt.Errorf("line %d: expected key = \"value\"", lineNo)
		}
		key = strings.TrimSpace(key)
		dst, known := fields[key]
		if !known {
			return Config{}, fmt.Errorf("line %d: unknown setting %q", lineNo, key)
		}
		s, err := parseString(strings.TrimSpace(value))
		if err != nil {
			return Config{}, fmt.Errorf("line %d: %s: %w", lineNo, key, err)
		}
		*dst = s
	}
	if err := scanner.Err(); err != nil {
		return Config{}, err
	}

	if cfg.Listen == "" {
		return Config{}, errors.New("listen must not be empty")
	}
	if cfg.BackupDir == "" {
		return Config{}, errors.New("backup_dir must not be empty")
	}
	if cfg.DataDir == "" {
		return Config{}, errors.New("data_dir must not be empty")
	}
	return cfg, nil
}

// parseString parses a basic TOML string with an optional trailing comment.
// Escape sequences are not supported.
func parseString(v string) (string, error) {
	if !strings.HasPrefix(v, `"`) {
		return "", errors.New("value must be a quoted string")
	}
	end := strings.Index(v[1:], `"`)
	if end < 0 {
		return "", errors.New("missing closing quote")
	}
	s, rest := v[1:1+end], strings.TrimSpace(v[2+end:])
	if rest != "" && !strings.HasPrefix(rest, "#") {
		return "", fmt.Errorf("unexpected text after value: %q", rest)
	}
	if strings.Contains(s, `\`) {
		return "", errors.New("escape sequences are not supported")
	}
	return s, nil
}
