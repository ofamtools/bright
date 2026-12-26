package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"bright/internal/buildinfo"
	"bright/internal/daemon"
	"bright/internal/domain"
	"bright/internal/store"
)

// Keys, settings and nouns of Bright are saved, and a newer version adds its own to them. Only
// the daemon does that, when it starts. A command or window beside it takes them as they are,
// whatever its version. Without a daemon, a command does it when nobody else has the data open.

const memory = ":memory:"

// openSaved opens the saved data for a command or a window. dc is the daemon that answers, or nil.
func openSaved(ctx context.Context, path string, dc *daemon.Client) (*store.Store, error) {
	if path == memory {
		return openAndMoveOn(ctx, path)
	}
	if dc != nil && keeps(dc, path) {
		return store.Open(path)
	}
	// Two first commands at once: the second waits here, and finds the data complete.
	unlock := lockMove(ctx, path)
	defer unlock()
	if inUse(path) {
		st, err := store.Open(path)
		if err != nil {
			return nil, err
		}
		nouns, err := st.List(ctx, domain.Query{Kind: "noun", Limit: 1, IncludeArchived: true})
		if err != nil || len(nouns) > 0 {
			return st, err
		}
		_ = st.Close() // nothing is in it yet, so nobody can be disturbed
	}
	return openAndMoveOn(ctx, path)
}

func openAndMoveOn(ctx context.Context, path string) (*store.Store, error) {
	st, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	if err := moveOn(ctx, st); err != nil {
		_ = st.Close()
		return nil, err
	}
	return st, nil
}

// moveOn adds what this version brings. Data of a newer version stay as they are.
func moveOn(ctx context.Context, st *store.Store) error {
	saved, err := st.SavedBy(ctx)
	if err != nil || buildinfo.NewerThanRunning(saved) {
		return err
	}
	return store.SeedDefaults(ctx, st)
}

// keeps is whether the daemon has this database open, and not another one.
func keeps(dc *daemon.Client, path string) bool {
	st, err := dc.Status()
	if err != nil {
		return true // it is there, so nothing is written on a guess
	}
	here, errHere := os.Stat(path)
	its, errIts := os.Stat(st.DBPath)
	return errHere == nil && errIts == nil && os.SameFile(here, its)
}

// inUse is whether another program has the database open. SQLite holds a read lock on these
// bytes for as long as it does, in every version of Bright, also when that does nothing. To ask
// takes no lock. Ask before this program opens the file: its own locks do not count, and end
// when it closes the file here.
func inUse(path string) bool {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	defer f.Close()
	lock := syscall.Flock_t{Type: syscall.F_WRLCK, Whence: io.SeekStart, Start: 0x40000002, Len: 510}
	err = syscall.FcntlFlock(f.Fd(), syscall.F_GETLK, &lock)
	return err != nil || lock.Type != syscall.F_UNLCK
}

// lockMove has all who move the same data on wait for each other. The lock ends with its program.
func lockMove(ctx context.Context, path string) (unlock func()) {
	dir := filepath.Join(filepath.Dir(path), "locks")
	if os.MkdirAll(dir, 0o700) != nil {
		return func() {}
	}
	f, err := os.OpenFile(filepath.Join(dir, "saved-data"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}
	}
	for until := time.Now().Add(20 * time.Second); time.Now().Before(until); {
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			break
		}
		select {
		case <-ctx.Done():
			return func() { _ = f.Close() }
		case <-time.After(10 * time.Millisecond):
		}
	}
	return func() { _ = f.Close() }
}

// openForDaemon is how the daemon opens the data. A daemon that took over panes never gives up:
// they would end with it. One that is started beside another must not touch the data.
func openForDaemon(ctx context.Context, path, sockPath string) func() (*store.Store, error) {
	tookOver := strings.TrimSpace(os.Getenv(daemon.EnvDaemonHandoff)) != ""
	first := true
	return func() (*store.Store, error) {
		if first && !tookOver {
			if dc, err := daemon.Dial(sockPath); err == nil {
				_ = dc.Detach()
				return nil, fmt.Errorf("a bright daemon is already listening on %s", sockPath)
			}
		}
		first = false
		for {
			unlock := lockMove(ctx, path)
			st, err := store.Open(path)
			if err == nil {
				err = moveOn(ctx, st)
				if err != nil && tookOver {
					fmt.Fprintf(os.Stderr, "bright daemon: the saved data stay as they were: %v\n", err)
					err = nil
				}
				if err != nil {
					_ = st.Close()
				}
			}
			unlock()
			if err == nil {
				return st, nil
			}
			if !tookOver {
				return nil, err
			}
			fmt.Fprintf(os.Stderr, "bright daemon: open the database for the panes that it took over: %v\n", err)
			select {
			case <-ctx.Done():
				return nil, err
			case <-time.After(time.Second):
			}
		}
	}
}

// daemonForWindow gives the daemon that runs, or starts one. An older one goes on: it can be in
// the middle of a pipeline, so the window says how it follows.
func daemonForWindow(dbPath, sockPath string) (dc *daemon.Client, notice string) {
	exe, _ := os.Executable()
	dc, err := daemon.EnsureRunningWithExe(dbPath, sockPath, exe)
	if err != nil {
		return nil, "No daemon, so panes end with this window: " + err.Error()
	}
	here := buildinfo.Current()
	st, err := dc.Status()
	if err != nil || here.Release() == "" || !buildinfo.IsOlderVersion(st.Version, st.Commit, here.Version, here.Commit) {
		return dc, ""
	}
	// The top row shows only half a line of it.
	return dc, "The daemon is still " + cmp.Or(st.Version, "older") + ": g U updates it now, else it follows by itself"
}
