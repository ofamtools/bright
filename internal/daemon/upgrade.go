package daemon

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"bright/internal/buildinfo"
)

var (
	upgradeStartHookMu sync.RWMutex
	upgradeStartHook   func(dbPath, sockPath, exePath string) (*Client, error)
)

// SetUpgradeStartHook overrides the daemon launch step inside UpgradeIfNeeded
// for deterministic in-process tests. Returns a restore function.
func SetUpgradeStartHook(fn func(dbPath, sockPath, exePath string) (*Client, error)) func() {
	upgradeStartHookMu.Lock()
	prev := upgradeStartHook
	upgradeStartHook = fn
	upgradeStartHookMu.Unlock()
	return func() {
		upgradeStartHookMu.Lock()
		upgradeStartHook = prev
		upgradeStartHookMu.Unlock()
	}
}

// EnsureRunningWithExe connects to the daemon for (dbPath, sockPath), automatically
// launching a detached background `<exePath> daemon serve` process if none is listening yet.
func EnsureRunningWithExe(dbPath, sockPath, exePath string) (*Client, error) {
	if c, err := Dial(sockPath); err == nil {
		return c, nil
	}
	if strings.TrimSpace(exePath) == "" {
		var err error
		exePath, err = buildinfo.ResolveExecutablePath()
		if err != nil {
			exePath, err = os.Executable()
			if err != nil {
				return nil, fmt.Errorf("resolve executable: %w", err)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(LogPath(sockPath), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exePath, "daemon", "serve", "--db", dbPath, "--socket", sockPath)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("spawn bright daemon (%s): %w", exePath, err)
	}
	_ = cmd.Process.Release()
	_ = logFile.Close()

	deadline := time.Now().Add(3 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		c, derr := Dial(sockPath)
		if derr == nil {
			return c, nil
		}
		lastErr = derr
		time.Sleep(35 * time.Millisecond)
	}
	return nil, fmt.Errorf("bright daemon did not start within 3s: %w", lastErr)
}

func startDaemonForUpgrade(dbPath, sockPath, exePath string) (*Client, error) {
	upgradeStartHookMu.RLock()
	hook := upgradeStartHook
	upgradeStartHookMu.RUnlock()
	if hook != nil {
		return hook(dbPath, sockPath, exePath)
	}
	return EnsureRunningWithExe(dbPath, sockPath, exePath)
}

// UpgradeIfNeeded ensures the daemon listening on sockPath is running the installed
// binary version/commit without losing any SQLite data.
//
// If no daemon is running, it starts one with exePath and returns restarted=true.
// If the running daemon is already up-to-date, it leaves it untouched and returns restarted=false.
// If the running daemon is older, it gracefully stops it (flushing live pane metadata
// to SQLite before exit), waits for the socket to close, and starts the new binary.
func UpgradeIfNeeded(dbPath, sockPath, exePath, installedVersion, installedCommit string) (restarted bool, st Status, err error) {
	dc, dialErr := Dial(sockPath)
	if dialErr != nil {
		nc, startErr := startDaemonForUpgrade(dbPath, sockPath, exePath)
		if startErr != nil {
			return false, Status{}, startErr
		}
		defer nc.Detach()
		st, err = nc.Status()
		return true, st, err
	}

	st, err = dc.Status()
	if err != nil {
		_ = dc.Detach()
		return false, Status{}, err
	}

	if !buildinfo.IsOlderVersion(st.Version, st.Commit, installedVersion, installedCommit) {
		_ = dc.Detach()
		return false, st, nil
	}

	// Graceful stop flushes live pane metadata to SQLite before shutting down.
	if stopErr := dc.StopDaemon(); stopErr != nil {
		_ = dc.Detach()
		return false, st, fmt.Errorf("stop outdated daemon: %w", stopErr)
	}
	_ = dc.Detach()

	waitSocketDown(sockPath, 3*time.Second)

	nc, startErr := startDaemonForUpgrade(dbPath, sockPath, exePath)
	if startErr != nil {
		return false, Status{}, fmt.Errorf("start upgraded daemon: %w", startErr)
	}
	defer nc.Detach()
	newStatus, statusErr := nc.Status()
	return true, newStatus, statusErr
}

func waitSocketDown(sockPath string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sockPath); os.IsNotExist(err) {
			return
		}
		conn, derr := net.DialTimeout("unix", sockPath, 100*time.Millisecond)
		if derr != nil {
			return
		}
		_ = conn.Close()
		time.Sleep(35 * time.Millisecond)
	}
}
