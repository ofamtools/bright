package launch

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// Keys, settings and nouns of Mabuchii are saved, and a newer version adds its own to them. Only
// the daemon does that, when it starts. A command or window beside it takes them as they are,
// whatever its version. Without a daemon, a command does it when nobody else has the data open.

const memory = ":memory:"

// openSaved opens the saved data for a command or a window. dc is the daemon that answers, or nil.
func OpenSaved(ctx context.Context, path string, dc *daemon.Client) (*store.Store, error) {
	if path == memory {
		return OpenAndMoveOn(ctx, path)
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
	return OpenAndMoveOn(ctx, path)
}

func OpenAndMoveOn(ctx context.Context, path string) (*store.Store, error) {
	st, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	if err := st.MoveOn(ctx); err != nil {
		_ = st.Close()
		return nil, err
	}
	return st, nil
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
// bytes for as long as it does, in every version of Mabuchii, also when that does nothing. To ask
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

// DaemonData is how the daemon opens the saved data and moves them on.
type DaemonData struct{ path string }

// NewDaemonData binds a database path to a daemon data opener.
func NewDaemonData(path string) DaemonData { return DaemonData{path: path} }

func (d DaemonData) Path() string { return d.path }

func (d DaemonData) Open(ctx context.Context) (*store.Store, error) {
	defer lockMove(ctx, d.path)()
	return store.Open(d.path)
}

func (d DaemonData) MoveOn(ctx context.Context, st *store.Store) error {
	defer lockMove(ctx, d.path)()
	return st.MoveOn(ctx)
}

// daemonForWindow gives the daemon that runs, or starts one. An older one goes on: it can be in
// the middle of a pipeline, so the window says how it follows.
func DaemonForWindow(dbPath, sockPath string) (dc *daemon.Client, notice string) {
	exe, _ := os.Executable()
	dc, err := daemon.EnsureRunningWithExe(dbPath, sockPath, exe)
	if err != nil {
		return nil, "No daemon, so panes end with this window: " + err.Error()
	}
	here := buildinfo.Current()
	st, err := dc.Status()
	if st.DataNotReady != "" {
		return dc, st.DataNotReady
	}
	if err != nil || here.Release() == "" || !buildinfo.IsOlderVersion(st.Version, st.Commit, here.Version, here.Commit) {
		return dc, ""
	}
	if st.Later != "" {
		return dc, st.Later
	}
	// The top row shows only half a line of it.
	return dc, "The daemon is still " + cmp.Or(st.Version, "older") + ": g U updates it now, or right after a release that runs"
}
