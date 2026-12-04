// SPDX-License-Identifier: AGPL-3.0-or-later

// Command keepledgerd is the keepledger web server. Everything is managed
// from the web UI; the one command-line option besides the server's own is
// --reset-password, for an admin who can't log in.
package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/tvjay/keepledger/internal/audit"
	"github.com/tvjay/keepledger/internal/auth"
	"github.com/tvjay/keepledger/internal/backup"
	"github.com/tvjay/keepledger/internal/banksync"
	"github.com/tvjay/keepledger/internal/buildinfo"
	"github.com/tvjay/keepledger/internal/config"
	"github.com/tvjay/keepledger/internal/db"
	"github.com/tvjay/keepledger/internal/maint"
	"github.com/tvjay/keepledger/internal/server"
	"github.com/tvjay/keepledger/web"
)

// serviceUser owns the data. Run as root, --reset-password switches to it
// so the files it touches stay readable by the service.
const serviceUser = "keepledger"

// exitRestart asks systemd to start the server again (the unit restarts
// on failure); used after a restore is queued from the web UI.
const exitRestart = 75

func main() {
	configPath := flag.String("config", "/etc/keepledger/config.toml", "path to the configuration file")
	showVersion := flag.Bool("version", false, "print version and exit")
	resetPassword := flag.String("reset-password", "", "set a new password for this `user` (for an admin locked out), then exit")
	flag.Parse()

	switch {
	case *showVersion:
		fmt.Println(buildinfo.String())
	case *resetPassword != "":
		if err := resetUserPassword(*configPath, *resetPassword); err != nil {
			fmt.Fprintln(os.Stderr, "keepledgerd:", err)
			os.Exit(1)
		}
	default:
		restart, err := run(*configPath)
		if err != nil {
			log.Fatal(err)
		}
		if restart {
			log.Print("restarting to restore a backup")
			os.Exit(exitRestart)
		}
	}
}

// openDatabase applies a restore queued from the web UI, then opens the
// database, backing it up first if this version will migrate it.
func openDatabase(ctx context.Context, cfg config.Config) (*sql.DB, error) {
	restored, err := maint.ApplyPendingRestore(ctx, cfg.DataDir, cfg.BackupDir)
	if err != nil {
		log.Printf("restore failed, keeping the current database: %v", err)
	} else if restored != nil {
		log.Printf("restored backup %s (the database it replaced is saved as %s)", restored.Backup, restored.Saved)
	}
	d, err := db.OpenBackingUp(filepath.Join(cfg.DataDir, db.FileName), func(d *sql.DB) error {
		path, err := backup.Create(ctx, d, cfg.BackupDir, "pre-upgrade", time.Now())
		if err == nil {
			log.Printf("database will be upgraded; backed it up first: %s", path)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if restored != nil {
		if err := maint.RecordRestore(ctx, d, restored); err != nil {
			log.Printf("record restore in the audit log: %v", err)
		}
	}
	return d, nil
}

// run serves until stopped. It reports whether the server should restart
// (a restore is waiting).
func run(configPath string) (bool, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return false, err
	}
	assets, err := web.Assets()
	if err != nil {
		return false, err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := openDatabase(ctx, cfg)
	if err != nil {
		return false, err
	}
	defer database.Close()

	users := auth.NewStore(database)
	n, err := users.CountUsers(ctx)
	if err != nil {
		return false, err
	}
	setup, err := auth.NewSetup(cfg.DataDir, n == 0)
	if err != nil {
		return false, err
	}
	if setup.Required() {
		log.Print("no users yet: open the web UI to create the admin account")
	}

	// The web UI's restore asks for a restart: stop serving, then exit so
	// systemd starts the server again and the restore is applied.
	restartRequested := make(chan struct{})
	var restart bool
	requestRestart := func() {
		select {
		case <-restartRequested:
		default:
			close(restartRequested)
		}
	}

	bank := banksync.New(database, cfg.SecretKeyFile)
	scheduleChanged := make(chan struct{}, 1)
	srv := &http.Server{
		Addr: cfg.Listen,
		Handler: server.New(cfg, assets, database, setup, bank, server.Hooks{
			Restart: requestRestart,
			ScheduleChanged: func() {
				select {
				case scheduleChanged <- struct{}{}:
				default: // a reload is already waiting
				}
			},
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	go expireSessions(ctx, users)
	go bank.Scheduled(ctx, log.Printf)
	go maint.Scheduled(ctx, database, cfg.BackupDir, scheduleChanged, log.Printf)

	errc := make(chan error, 1)
	go func() {
		log.Printf("%s listening on http://%s", buildinfo.String(), cfg.Listen)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return false, err
	case <-ctx.Done():
	case <-restartRequested:
		restart = true
		// Let the request that asked for it finish answering.
		time.Sleep(500 * time.Millisecond)
	}

	log.Print("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return false, err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return false, err
	}
	return restart, nil
}

// expireSessions deletes old login sessions every hour.
func expireSessions(ctx context.Context, users *auth.Store) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := users.DeleteExpiredSessions(ctx); err != nil && ctx.Err() == nil {
			log.Printf("expire sessions: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// resetUserPassword sets a new password for name, prompted for on the
// terminal (or read from standard input), and logs out their sessions.
func resetUserPassword(configPath, name string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	if err := dropPrivileges(); err != nil {
		return err
	}
	ctx := context.Background()
	d, err := openDatabase(ctx, cfg)
	if err != nil {
		return err
	}
	defer d.Close()
	store := auth.NewStore(d)
	u, err := store.UserByName(ctx, name)
	if err != nil {
		return fmt.Errorf("user %q: %w", name, err)
	}
	pw, err := readPassword(fmt.Sprintf("New password for %s (at least %d characters): ", u.Username, auth.MinPasswordLength))
	if err != nil {
		return err
	}
	if err := store.SetPassword(ctx, audit.Actor{Username: "keepledgerd --reset-password"}, u.ID, pw); err != nil {
		return err
	}
	fmt.Printf("Password changed for %s; their sessions were logged out.\n", u.Username)
	return nil
}

// dropPrivileges switches from root to the service user. Anyone else
// stays who they are and relies on file permissions.
func dropPrivileges() error {
	if os.Geteuid() != 0 {
		return nil
	}
	u, err := user.Lookup(serviceUser)
	if err != nil {
		return fmt.Errorf("look up user %s: %w", serviceUser, err)
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return err
	}
	if err := syscall.Setgroups([]int{gid}); err != nil {
		return fmt.Errorf("setgroups: %w", err)
	}
	if err := syscall.Setgid(gid); err != nil {
		return fmt.Errorf("setgid: %w", err)
	}
	if err := syscall.Setuid(uid); err != nil {
		return fmt.Errorf("setuid: %w", err)
	}
	syscall.Umask(0o027)
	return nil
}

// readPassword prompts twice on a terminal, or reads one line otherwise.
func readPassword(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("no password on standard input")
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(os.Stderr, prompt)
	first, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Again: ")
	second, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(first) != string(second) {
		return "", errors.New("passwords don't match")
	}
	return string(first), nil
}
