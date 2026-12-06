// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tvjay/keepledger/internal/auth"
	"github.com/tvjay/keepledger/internal/backup"
	"github.com/tvjay/keepledger/internal/maint"
)

// Settings > Backups: list, back up now (everything or one part), download, restore, and the
// database check.

type backupInfo struct {
	Name   string    `json:"name"`
	Time   time.Time `json:"time"`
	Reason string    `json:"reason"`
	Size   int64     `json:"size"`
	Scope  string    `json:"scope"` // "all", or the one part it holds
}

func toBackupInfo(f backup.File) backupInfo {
	return backupInfo{Name: filepath.Base(f.Path), Time: f.Time, Reason: f.Reason, Size: f.Size, Scope: string(backup.ScopeOfReason(f.Reason))}
}

type backupList struct {
	Backups  []backupInfo   `json:"backups"`
	Schedule maint.Schedule `json:"schedule"`
	NextRun  *time.Time     `json:"next_run"`    // nil when automatic backups are off
	ServerTZ string         `json:"server_zone"` // the schedule's time zone, e.g. "EST"
}

func (s *Server) listBackups(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	files, err := backup.List(s.cfg.BackupDir)
	if err != nil {
		return nil, err
	}
	sched, err := maint.LoadSchedule(r.Context(), s.db)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	zone, _ := now.Zone()
	out := backupList{Backups: []backupInfo{}, Schedule: sched, ServerTZ: zone}
	var last time.Time
	for _, f := range files {
		// Only whole backups count toward the schedule.
		if last.IsZero() && backup.ScopeOfReason(f.Reason) == backup.ScopeAll {
			last = f.Time
		}
		out.Backups = append(out.Backups, toBackupInfo(f))
	}
	if next, on := maint.NextRun(now, last, sched); on {
		out.NextRun = &next
	}
	return out, nil
}

// saveSchedule sets the automatic backup schedule and retention. The new
// retention applies after the next automatic backup.
func (s *Server) saveSchedule(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var sched maint.Schedule
	if err := decode(r, &sched); err != nil {
		return nil, err
	}
	if err := maint.SaveSchedule(r.Context(), s.db, u.Actor(), sched); err != nil {
		var ie *maint.InputError
		if errors.As(err, &ie) {
			return nil, &auth.InputError{Msg: ie.Msg}
		}
		return nil, err
	}
	if s.hooks.ScheduleChanged != nil {
		s.hooks.ScheduleChanged()
	}
	return s.listBackups(w, r, u)
}

func (s *Server) createBackup(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		Scope string `json:"scope"` // all (the default), transactions, categories or invoices
	}
	if r.ContentLength != 0 {
		if err := decode(r, &req); err != nil {
			return nil, err
		}
	}
	scope, err := backup.ParseScope(req.Scope)
	if err != nil {
		return nil, &auth.InputError{Msg: err.Error()}
	}
	if _, err := backup.CreatePart(r.Context(), s.db, s.cfg.BackupDir, scope, time.Now()); err != nil {
		return nil, err
	}
	return s.listBackups(w, r, u)
}

// fileResponse makes api() send a file as a download instead of JSON.
type fileResponse struct {
	path string
	name string
}

func (s *Server) downloadBackup(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	// An unknown name is maint.ErrNoBackup, which handleError reports as 404.
	f, err := maint.Find(s.cfg.BackupDir, r.PathValue("name"))
	if err != nil {
		return nil, err
	}
	return fileResponse{path: f.Path, name: filepath.Base(f.Path)}, nil
}

func (s *Server) deleteBackup(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	if err := maint.Delete(r.Context(), s.db, s.cfg.BackupDir, r.PathValue("name"), u.Actor()); err != nil {
		return nil, err
	}
	return s.listBackups(w, r, u)
}

// sendFile serves a fileResponse as an attachment.
func sendFile(w http.ResponseWriter, r *http.Request, f fileResponse) error {
	file, err := os.Open(f.path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(f.name, `"`, "")+`"`)
	http.ServeContent(w, r, f.name, info.ModTime(), file)
	return nil
}

// restoreConfirmation must be typed to confirm a restore.
const restoreConfirmation = "RESTORE"

// restoreBackup checks the admin's password, queues the backup to replace
// the database, and restarts the server, which applies it on the way up
// (saving the current database as a pre-restore backup first).
func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		Confirm         string `json:"confirm"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Confirm != restoreConfirmation {
		return nil, &auth.InputError{Msg: "type " + restoreConfirmation + " to confirm"}
	}
	if s.hooks.Restart == nil {
		return nil, &auth.InputError{Msg: "restoring isn't available here"}
	}
	if err := s.checkOwnPassword(r, u, req.CurrentPassword); err != nil {
		return nil, err
	}
	err := maint.TryRestore(r.Context(), s.db, s.cfg.BackupDir, r.PathValue("name"))
	if err == nil {
		err = maint.RequestRestore(r.Context(), s.cfg.DataDir, s.cfg.BackupDir, r.PathValue("name"), u.Actor())
	}
	if err != nil && !errors.Is(err, maint.ErrNoBackup) {
		err = &auth.InputError{Msg: "can't restore that backup: " + err.Error()}
	}
	if err != nil {
		return nil, err
	}
	s.hooks.Restart()
	return map[string]bool{"restarting": true}, nil
}

func (s *Server) checkDatabase(w http.ResponseWriter, r *http.Request, u *auth.User) (any, error) {
	return maint.Check(r.Context(), s.db)
}

// checkOwnPassword re-checks the signed-in user's password before a
// dangerous action, counting failures like logins.
func (s *Server) checkOwnPassword(r *http.Request, u *auth.User, password string) error {
	key := "user:" + strings.ToLower(u.Username)
	if !s.limiter.allowed(key) {
		return errTooManyAttempts
	}
	if err := s.auth.CheckPassword(r.Context(), u.ID, password); err != nil {
		if errors.Is(err, auth.ErrInvalidLogin) {
			s.limiter.fail(key)
			return &auth.InputError{Msg: "current password is wrong"}
		}
		return err
	}
	return nil
}
