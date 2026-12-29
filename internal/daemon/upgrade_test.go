package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/mux"
)

// TestRealBinaryExecUpgradePreservesLivePTYs compiles two distinct versions of
// the real `bright` binary (v0.3.6 -> v0.3.7), boots a detached daemon, spawns
// a live interactive shell pane with in-memory state (shell PID + shell variable),
// executes a real in-place `syscall.Exec` upgrade via UpgradeIfNeeded, and proves:
//   - Daemon PID is preserved, version upgrades to v0.3.7, generation advances 1 -> 2
//   - Live PTY pane stays alive with the EXACT same shell PID and shell variable
//   - VT100 screen output printed before upgrade is losslessly preserved
//   - An existing secondary Client automatically reconnects across the exec
//   - Closing the adopted pane cleanly terminates the child process
func TestRealBinaryExecUpgradePreservesLivePTYs(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real binary exec upgrade test in -short mode")
	}

	// Short /tmp path keeps Unix socket under macOS's 104-byte sun_path limit.
	dir, err := os.MkdirTemp("/tmp", "bright-exec-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	defer os.RemoveAll(dir)

	binV1 := filepath.Join(dir, "bright-v1")
	binV2 := filepath.Join(dir, "bright-v2")
	buildBrightBinary(t, binV1, "v0.3.6", "aaa1111")
	buildBrightBinary(t, binV2, "v0.3.7", "bbb2222")

	dbPath := filepath.Join(dir, "bright.db")
	sockPath := filepath.Join(dir, "b.sock")

	// Start real daemon v1.
	c1, err := EnsureRunningWithExe(dbPath, sockPath, binV1)
	if err != nil {
		t.Fatalf("start v1 daemon: %v", err)
	}
	defer func() {
		// Always stop the daemon process cleanly when test exits.
		if c, derr := Dial(sockPath); derr == nil {
			_ = c.StopDaemon()
			_ = c.Detach()
		}
	}()

	st1, err := c1.Status()
	if err != nil {
		t.Fatalf("v1 status: %v", err)
	}
	if st1.Version != "v0.3.6" || st1.Commit != "aaa1111" || st1.Generation != 1 {
		t.Fatalf("unexpected v1 status: %+v", st1)
	}

	// Keep a second client connected across the exec to verify automatic reconnect!
	observer, err := Dial(sockPath)
	if err != nil {
		t.Fatalf("dial observer client: %v", err)
	}
	defer observer.Detach()

	// Spawn a real interactive shell pane and set in-memory shell state + capture its PID.
	pane, err := c1.Spawn(mux.SpawnOptions{
		ID:      "pane-survive-exec",
		Title:   "Zero-Loss Shell",
		Harness: "shell",
		Command: "sh",
		Cols:    80,
		Rows:    24,
	})
	if err != nil {
		t.Fatalf("spawn pane on v1: %v", err)
	}
	time.Sleep(150 * time.Millisecond)

	if err := c1.SendLine(pane.ID, "KEEP_VAR=survived_exec_99; printf 'BEFORE_PID=%d\\n' $$", true); err != nil {
		t.Fatalf("send setup command: %v", err)
	}
	shellPID := waitMarkerInt(t, c1, pane.ID, "BEFORE_PID=", 4*time.Second)

	// The program of a shell with job control has a process group of its own, so only the
	// hangup of the terminal reaches it.
	job, err := c1.Spawn(mux.SpawnOptions{
		ID: "pane-job", Harness: "shell", Cols: 80, Rows: 24,
		Command: `set -m; sh -c 'echo JOB_PID=$$; exec sleep 300'; :`,
	})
	if err != nil {
		t.Fatalf("spawn job pane on v1: %v", err)
	}
	jobPID := waitMarkerInt(t, c1, job.ID, "JOB_PID=", 4*time.Second)
	t.Cleanup(func() {
		if t.Failed() {
			_ = syscall.Kill(jobPID, syscall.SIGKILL)
		}
	})
	_ = c1.Detach()

	// Run UpgradeIfNeeded pointing at binV2 (v0.3.7).
	restarted, st2, err := UpgradeIfNeeded(dbPath, sockPath, binV2, "v0.3.7", "bbb2222")
	if err != nil {
		t.Fatalf("UpgradeIfNeeded: %v", err)
	}
	if !restarted {
		t.Fatalf("expected restarted=true on v0.3.6 -> v0.3.7 upgrade")
	}
	if st2.PID != st1.PID {
		t.Fatalf("expected in-place syscall.Exec to keep daemon PID %d, got %d", st1.PID, st2.PID)
	}
	if st2.Version != "v0.3.7" || st2.Commit != "bbb2222" {
		t.Fatalf("expected upgraded daemon v0.3.7 (bbb2222), got %s (%s)", st2.Version, st2.Commit)
	}
	if st2.Generation != 2 {
		t.Fatalf("expected generation=2 after exec upgrade, got %d", st2.Generation)
	}
	if st2.PaneCount != 2 || len(st2.Panes) != 2 || !st2.Panes[0].Alive || st2.Panes[0].ID != pane.ID || !st2.Panes[1].Alive {
		t.Fatalf("expected live panes preserved after exec upgrade, got %+v", st2.Panes)
	}

	// Reconnect a fresh client and verify:
	// 1. Pre-upgrade VT screen text is STILL there (lossless VT state restore).
	// 2. Shell child process has the EXACT same PID and still holds KEEP_VAR in memory!
	c2, err := Dial(sockPath)
	if err != nil {
		t.Fatalf("dial upgraded daemon: %v", err)
	}
	defer c2.Detach()

	restoredText, err := c2.SnapshotText(pane.ID)
	if err != nil {
		t.Fatalf("snapshot after upgrade: %v", err)
	}
	if !strings.Contains(restoredText, fmt.Sprintf("BEFORE_PID=%d", shellPID)) {
		t.Fatalf("pre-upgrade VT screen output lost after exec upgrade:\n%s", restoredText)
	}

	if err := c2.SendLine(pane.ID, "echo AFTER_PID=$$ VAR=$KEEP_VAR", true); err != nil {
		t.Fatalf("send post-upgrade command: %v", err)
	}
	wantAfter := fmt.Sprintf("AFTER_PID=%d VAR=survived_exec_99", shellPID)
	waitPaneContains(t, c2, pane.ID, wantAfter, 4*time.Second)

	// Verify the pre-existing observer client transparently reconnected and works!
	obsText, err := observer.SnapshotText(pane.ID)
	if err != nil {
		t.Fatalf("observer client failed to auto-reconnect across exec upgrade: %v", err)
	}
	if !strings.Contains(obsText, wantAfter) {
		t.Fatalf("observer snapshot missing post-upgrade output:\n%s", obsText)
	}

	// Closing an adopted pane ends what ran in it.
	for _, p := range []struct {
		pane string
		pid  int
	}{{pane.ID, shellPID}, {job.ID, jobPID}} {
		if err := c2.Close(p.pane); err != nil {
			t.Fatalf("close adopted pane: %v", err)
		}
		waitProcessGone(t, p.pane, p.pid, st2.PID)
	}
}

// waitProcessGone also accepts a dead process that somebody else than the daemon has to clear
// away: its own parent died first, so it went to init.
func waitProcessGone(t *testing.T, pane string, pid, daemonPID int) {
	t.Helper()
	var ps string
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(40 * time.Millisecond) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		out, _ := exec.Command("ps", "-o", "stat=", "-o", "ppid=", "-o", "pgid=", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
		ps = strings.TrimSpace(string(out))
		if f := strings.Fields(ps); len(f) > 1 && strings.HasPrefix(f[0], "Z") && f[1] != strconv.Itoa(daemonPID) {
			return
		}
	}
	t.Fatalf("process %d of closed pane %s is still there (daemon is %d); state, parent, group, command: %s", pid, pane, daemonPID, ps)
}

// TestUpgradeIfNeededNeverKillsLivePanesOnLegacyDaemon proves that if a running
// daemon predates `daemon.upgrade` (returns "unknown daemon method \"daemon.upgrade\"")
// and has live panes, UpgradeIfNeeded refuses to kill them and returns
// ErrLegacyDaemonHasLivePanes instead of calling daemon.stop.
func TestUpgradeIfNeededNeverKillsLivePanesOnLegacyDaemon(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bright-leg-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	defer os.RemoveAll(dir)
	sockPath := filepath.Join(dir, "legacy.sock")
	dbPath := filepath.Join(dir, "bright.db")

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen legacy mock: %v", err)
	}
	defer ln.Close()

	stopCalled := false
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				rdr := bufio.NewReader(c)
				enc := json.NewEncoder(c)
				for {
					line, err := rdr.ReadBytes('\n')
					if err != nil {
						return
					}
					var req rpcReq
					if err := json.Unmarshal(line, &req); err != nil {
						return
					}
					switch req.Method {
					case "subscribe":
						return
					case "mux.list":
						data, _ := json.Marshal([]mux.PaneInfo{{ID: "pane-1", Alive: true}})
						_ = enc.Encode(rpcResp{ID: req.ID, Data: data})
					case "daemon.status":
						data, _ := json.Marshal(Status{
							PID:       4242,
							Version:   "v0.3.6",
							Commit:    "old111",
							PaneCount: 1,
							Panes:     []mux.PaneInfo{{ID: "pane-1", Alive: true}},
						})
						_ = enc.Encode(rpcResp{ID: req.ID, Data: data})
					case "daemon.stop":
						stopCalled = true
						_ = enc.Encode(rpcResp{ID: req.ID, Data: json.RawMessage(`{"stopping":true}`)})
					default:
						_ = enc.Encode(rpcResp{ID: req.ID, Error: fmt.Sprintf("unknown daemon method %q", req.Method)})
					}
				}
			}(conn)
		}
	}()

	restarted, st, err := UpgradeIfNeeded(dbPath, sockPath, "/bin/true", "v0.3.7", "new222")
	if !errors.Is(err, ErrLegacyDaemonHasLivePanes) {
		t.Fatalf("expected ErrLegacyDaemonHasLivePanes, got restarted=%v st=%+v err=%v", restarted, st, err)
	}
	if restarted {
		t.Fatalf("expected restarted=false when refusing to kill live panes on legacy daemon")
	}
	if stopCalled {
		t.Fatalf("daemon.stop MUST NOT be called when legacy daemon has live panes")
	}
}

func buildBrightBinary(t *testing.T, outPath, version, commit string) {
	t.Helper()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	ldflags := fmt.Sprintf("-X ofam.dev/mabuchii/internal/buildinfo.Version=%s -X ofam.dev/mabuchii/internal/buildinfo.Commit=%s", version, commit)
	cmd := exec.Command("go", "build", "-ldflags", ldflags, "-o", outPath, "./cmd/bright")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build bright %s: %v\n%s", version, err, string(out))
	}
}

func waitPaneContains(t *testing.T, c *Client, paneID, needle string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		txt, err := c.SnapshotText(paneID)
		if err == nil {
			last = txt
			if strings.Contains(txt, needle) {
				return txt
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("pane %s did not contain %q within %s; last snapshot:\n%s", paneID, needle, timeout, last)
	return ""
}

func waitMarkerInt(t *testing.T, c *Client, paneID, prefix string, timeout time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		txt, err := c.SnapshotText(paneID)
		if err == nil {
			last = txt
			if n := extractMarkerInt(txt, prefix); n > 0 {
				return n
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("pane %s did not emit numeric %q within %s; last snapshot:\n%s", paneID, prefix, timeout, last)
	return 0
}

func extractMarkerInt(text, prefix string) int {
	for _, line := range strings.Split(text, "\n") {
		idx := strings.Index(line, prefix)
		if idx < 0 {
			continue
		}
		rest := strings.TrimSpace(line[idx+len(prefix):])
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		if n, err := strconv.Atoi(fields[0]); err == nil && n > 0 {
			return n
		}
	}
	return 0
}
