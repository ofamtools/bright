package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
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
	"bright/internal/mux"
	"bright/internal/store"
)

// EnvDaemonHandoff points a freshly exec'd daemon binary at its mode-0600 JSON
// state handoff file so it inherits the Unix socket listener and every live PTY
// master FD without killing any running panes or child processes.
const EnvDaemonHandoff = "BRIGHT_DAEMON_HANDOFF"

// startWithin is how long a new daemon may take until it answers. One that ends is noticed at once.
const startWithin = 30 * time.Second

const unknownMethod = "unknown daemon method"

// ErrLegacyDaemonHasLivePanes is returned when UpgradeIfNeeded encounters an
// older daemon binary that predates in-place exec handoff (`daemon.upgrade`)
// and still has live panes running. Rather than killing those live panes, the
// caller is informed so it can keep them alive (e.g. upgrading only the TUI).
var ErrLegacyDaemonHasLivePanes = errors.New("running daemon predates zero-loss exec upgrade and has live panes")

type daemonHandoff struct {
	Format     int               `json:"format,omitempty"`
	UnixFD     int               `json:"unixFD"`
	Generation int               `json:"generation"`
	StartedAt  time.Time         `json:"startedAt,omitempty"`
	DBPath     string            `json:"dbPath,omitempty"`
	Panes      []mux.HandoffPane `json:"panes,omitempty"`
}

var (
	upgradeStartHookMu sync.RWMutex
	upgradeStartHook   func(dbPath, sockPath, exePath string) (*Client, error)
)

// SetUpgradeStartHook overrides the cold-start daemon launch step inside
// UpgradeIfNeeded for deterministic in-process tests. Returns a restore function.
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

// EnsureRunning is EnsureRunningWithExe with this program.
func EnsureRunning(dbPath, sockPath string) (*Client, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve executable: %w", err)
	}
	return EnsureRunningWithExe(dbPath, sockPath, exe)
}

// EnsureRunningWithExe connects to the daemon for (dbPath, sockPath), automatically
// launching a detached background `<exePath> daemon serve` process if none is listening yet.
func EnsureRunningWithExe(dbPath, sockPath, exePath string) (*Client, error) {
	if c, err := Dial(sockPath); err == nil || errors.Is(err, ErrNoAnswer) {
		return c, err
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
	_ = logFile.Close()
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()

	// It moves the saved data on before it answers, and that can take a while after many releases.
	deadline := time.Now().Add(startWithin)
	for {
		c, derr := Dial(sockPath)
		if derr == nil || errors.Is(derr, ErrNoAnswer) {
			return c, derr
		}
		select {
		case <-ended:
			if c, err := Dial(sockPath); err == nil { // another one was first
				return c, nil
			}
			return nil, fmt.Errorf("the bright daemon ended at once; %s says why", LogPath(sockPath))
		case <-time.After(35 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the bright daemon does not answer after %s: %w", startWithin, derr)
		}
	}
}

// daemonPeer knows the version of the daemon at the other end of a connection.
type daemonPeer struct {
	conn    net.Conn
	version string
}

// at asks once for each connection: an upgrade closes it.
func (p *daemonPeer) at(conn net.Conn, ask func() string) string {
	if p.conn != conn {
		p.conn, p.version = conn, ask()
	}
	return p.version
}

// refused is the error of a call. A daemon that is older than this program does not know all
// of its calls, and then the error says so. The caller holds reqMu.
func (c *Client) refused(text string) error {
	if !strings.HasPrefix(text, unknownMethod) {
		return errors.New(text)
	}
	its := c.peer.at(c.reqConn, func() string {
		var resp rpcResp
		var st Status
		if c.reqEnc.Encode(rpcReq{Method: "daemon.status"}) != nil {
			return ""
		}
		line, err := c.reqRdr.ReadBytes('\n')
		if err != nil || json.Unmarshal(line, &resp) != nil || json.Unmarshal(resp.Data, &st) != nil {
			return ""
		}
		return st.Version
	})
	here := buildinfo.Current().Release()
	if !buildinfo.Newer(here, its) {
		return errors.New(text)
	}
	return fmt.Errorf("%s (%s)", store.Follows("this", here, its), text)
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
// binary version/commit WITHOUT killing any live PTY panes or losing SQLite data.
//
//   - If no daemon is running, it starts one with exePath and returns restarted=true.
//   - If the running daemon is already up-to-date, it leaves it untouched (restarted=false). If
//     its data are not of its version yet, it has the daemon try that now.
//   - If the running daemon is older, it performs a zero-loss in-place exec upgrade
//     via `daemon.upgrade`, preserving the Unix socket, daemon PID, all live PTY FDs,
//     running child processes, and full VT100 screen buffers.
//   - While a release runs, that daemon stays, and follows by itself right after it: restarted=false
//     and Status.Later says so. The setting daemon.wait_for_release turns that off.
//   - If the running daemon is a legacy binary that predates `daemon.upgrade`:
//   - With 0 live panes, it safely falls back to stop+start.
//   - With live panes running, it refuses to kill them and returns ErrLegacyDaemonHasLivePanes.
func UpgradeIfNeeded(dbPath, sockPath, exePath, installedVersion, installedCommit string) (restarted bool, st Status, err error) {
	dc, dialErr := Dial(sockPath)
	if errors.Is(dialErr, ErrNoAnswer) {
		return false, Status{}, dialErr
	}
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
		defer dc.Detach()
		if st.Waiting {
			return false, st, errors.New(st.DataNotReady)
		}
		if st.DataNotReady != "" {
			if err := dc.MoveDataOn(); err != nil {
				return false, st, err
			}
			st, err = dc.Status()
		}
		return false, st, err
	}

	return execUpgradeWithClient(dc, dbPath, sockPath, exePath, st, true)
}

// ExecUpgrade unconditionally re-execs the running daemon in place using exePath
// while keeping all live PTY panes, child processes, and VT screens alive.
// If no daemon is running, it starts one with exePath.
func ExecUpgrade(dbPath, sockPath, exePath string) (Status, error) {
	dc, dialErr := Dial(sockPath)
	if errors.Is(dialErr, ErrNoAnswer) {
		return Status{}, dialErr
	}
	if dialErr != nil {
		nc, startErr := startDaemonForUpgrade(dbPath, sockPath, exePath)
		if startErr != nil {
			return Status{}, startErr
		}
		defer nc.Detach()
		return nc.Status()
	}

	st, err := dc.Status()
	if err != nil {
		_ = dc.Detach()
		return Status{}, err
	}
	_, st, err = execUpgradeWithClient(dc, dbPath, sockPath, exePath, st, false)
	return st, err
}

func execUpgradeWithClient(dc *Client, dbPath, sockPath, exePath string, st Status, wait bool) (bool, Status, error) {
	resp, uerr := dc.askUpgrade(exePath, wait)
	if uerr == nil {
		_ = dc.Detach()
		if resp.Later != "" || resp.AlreadyCurrent {
			st.Later = resp.Later
			return false, st, nil
		}
		now, err := waitDaemonGeneration(sockPath, resp.Generation, startWithin)
		if err == nil && now.NotUpgraded != "" {
			err = errors.New(now.NotUpgraded)
		}
		return err == nil, now, err
	}

	if !isUnknownUpgradeMethod(uerr) {
		_ = dc.Detach()
		return false, Status{}, uerr
	}

	// Legacy daemon binary (predates `daemon.upgrade`): NEVER kill live panes!
	// It is asked again, for a pane can have started since. No answer counts as a live pane.
	if now, err := dc.Status(); err != nil {
		_ = dc.Detach()
		return false, Status{}, fmt.Errorf("%w (%s does not say which): %w", ErrLegacyDaemonHasLivePanes, st.Version, err)
	} else {
		st = now
	}
	if live := countLivePanes(st); live > 0 {
		_ = dc.Detach()
		return false, Status{}, fmt.Errorf("%w (%s, %d live pane(s)); live panes left running", ErrLegacyDaemonHasLivePanes, st.Version, live)
	}

	// Safe fallback when zero live panes exist on a legacy daemon.
	if stopErr := dc.StopDaemon(); stopErr != nil {
		_ = dc.Detach()
		return false, Status{}, fmt.Errorf("stop outdated idle daemon: %w", stopErr)
	}
	_ = dc.Detach()
	waitSocketDown(sockPath, 3*time.Second)

	nc, startErr := startDaemonForUpgrade(dbPath, sockPath, exePath)
	if startErr != nil {
		return false, Status{}, fmt.Errorf("start upgraded daemon: %w", startErr)
	}
	defer nc.Detach()
	now, err := nc.Status()
	return err == nil, now, err
}

func isUnknownUpgradeMethod(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, unknownMethod) && strings.Contains(msg, "daemon.upgrade")
}

func countLivePanes(st Status) int {
	if len(st.Panes) > 0 {
		n := 0
		for _, p := range st.Panes {
			if p.Alive {
				n++
			}
		}
		return n
	}
	return st.PaneCount
}

// openWithin is how long an upgrade waits for the new daemon to open its data.
const openWithin = 20 * time.Second

func waitDaemonGeneration(sockPath string, beforeGen int, timeout time.Duration) (Status, error) {
	deadline, answered := time.Now().Add(timeout), false
	backoff := 20 * time.Millisecond
	var lastErr error
	for time.Now().Before(deadline) {
		c, derr := Dial(sockPath)
		if derr == nil {
			st, serr := c.Status()
			_ = c.Detach()
			if serr == nil && st.Generation > beforeGen && !st.Waiting {
				return st, nil
			}
			lastErr = serr
			if st.Waiting {
				lastErr = errors.New(st.DataNotReady)
				if !answered {
					deadline, answered = time.Now().Add(openWithin), true
				}
			}
		} else {
			lastErr = derr
		}
		time.Sleep(backoff)
		if backoff < 100*time.Millisecond {
			backoff += 15 * time.Millisecond
		}
	}
	if answered && lastErr != nil {
		return Status{}, lastErr
	}
	if lastErr != nil {
		return Status{}, fmt.Errorf("the daemon began the upgrade, but the new one did not answer within %s: %w", timeout, lastErr)
	}
	return Status{}, fmt.Errorf("the daemon began the upgrade, but still runs as before after %s", timeout)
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

func resolveUpgradeBinary(requested string) (string, error) {
	bin := strings.TrimSpace(requested)
	if bin == "" {
		resolved, err := buildinfo.ResolveExecutablePath()
		if err != nil {
			exe, eerr := os.Executable()
			if eerr != nil {
				return "", fmt.Errorf("resolve upgrade binary: %w", err)
			}
			bin = exe
		} else {
			bin = resolved
		}
	}
	if abs, err := filepath.Abs(bin); err == nil {
		bin = abs
	}
	info, err := os.Stat(bin)
	if err != nil {
		return "", fmt.Errorf("stat upgrade binary %s: %w", bin, err)
	}
	if info.IsDir() || info.Mode()&0o111 == 0 {
		return "", fmt.Errorf("upgrade binary %s is not executable", bin)
	}
	return bin, nil
}

func (s *Server) takeHandoffPath() string {
	s.mu.Lock()
	hp := s.handoffPath
	s.handoffPath = ""
	s.mu.Unlock()
	if hp != "" {
		return hp
	}
	hp = strings.TrimSpace(os.Getenv(EnvDaemonHandoff))
	if hp != "" {
		// Clear immediately so newly spawned child panes never inherit the handoff path.
		_ = os.Unsetenv(EnvDaemonHandoff)
	}
	return hp
}

func loadHandoff(path string) (*daemonHandoff, error) {
	h, err := readHandoff(path)
	_ = os.Remove(path)
	return h, err
}

func adoptUnixListener(fd int) (net.Listener, error) {
	syscall.CloseOnExec(fd)
	f := os.NewFile(uintptr(fd), "bright-unix-listener")
	if f == nil {
		return nil, fmt.Errorf("invalid inherited unix listener fd %d", fd)
	}
	ln, err := net.FileListener(f)
	_ = f.Close()
	if err != nil {
		return nil, fmt.Errorf("adopt unix listener fd %d: %w", fd, err)
	}
	return ln, nil
}

// ExportHandoff snapshots the listening Unix socket FD and all live PTY master
// FDs + lossless VT states into a mode-0600 JSON handoff file.
func (s *Server) ExportHandoff() (handoffPath string, keepFiles []*os.File, paneCount int, err error) {
	s.mu.RLock()
	ln := s.listener
	gen := s.generation
	startedAt := s.startedAt
	sockPath, dbPath := s.sockPath, s.dbPath
	s.mu.RUnlock()

	ul, ok := ln.(*net.UnixListener)
	if !ok || ul == nil {
		return "", nil, 0, fmt.Errorf("unix listener unavailable for handoff")
	}
	ul.SetUnlinkOnClose(false)
	unixFile, err := ul.File()
	if err != nil {
		return "", nil, 0, fmt.Errorf("dup unix listener: %w", err)
	}
	unixFD, err := onFD(unixFile, func(uintptr) error { return nil })
	if err != nil {
		_ = unixFile.Close()
		return "", nil, 0, fmt.Errorf("fd of the unix listener: %w", err)
	}
	keepFiles = append(keepFiles, unixFile)

	panes, paneFiles, err := s.mux.ExportForUpgrade()
	if err != nil {
		for _, f := range keepFiles {
			_ = f.Close()
		}
		return "", nil, 0, err
	}
	keepFiles = append(keepFiles, paneFiles...)

	payload := daemonHandoff{
		Format:     handoffFormat,
		UnixFD:     unixFD,
		Generation: gen,
		StartedAt:  startedAt,
		DBPath:     dbPath,
		Panes:      panes,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		for _, f := range keepFiles {
			_ = f.Close()
		}
		return "", nil, 0, fmt.Errorf("marshal daemon handoff: %w", err)
	}

	handoffPath = filepath.Join(filepath.Dir(sockPath), fmt.Sprintf("bright-handoff-%d-%d.json", os.Getpid(), time.Now().UnixNano()))
	if err := os.WriteFile(handoffPath, raw, 0o600); err != nil {
		for _, f := range keepFiles {
			_ = f.Close()
		}
		return "", nil, 0, fmt.Errorf("write daemon handoff: %w", err)
	}
	return handoffPath, keepFiles, len(panes), nil
}

// onFD gives the descriptor of a file to do and returns it. File.Fd would make the socket
// blocking for all who share it: then the listener is closed only after one more client has
// connected.
func onFD(f *os.File, do func(fd uintptr) error) (fd int, err error) {
	conn, err := f.SyscallConn()
	if err != nil {
		return -1, err
	}
	cerr := conn.Control(func(sysfd uintptr) {
		fd, err = int(sysfd), do(sysfd)
	})
	return fd, cmp.Or(cerr, err)
}

func (s *Server) handleUpgradeConn(conn net.Conn, enc *json.Encoder, req rpcReq) {
	errResp := func(err error) {
		_ = enc.Encode(rpcResp{ID: req.ID, Error: err.Error()})
	}

	var p struct {
		ExePath string `json:"exePath"`
		Wait    bool   `json:"wait"` // until no release runs
	}
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &p); err != nil {
			errResp(err)
			return
		}
	}

	bin, err := resolveUpgradeBinary(p.ExePath)
	if err != nil {
		errResp(err)
		return
	}

	if p.Wait {
		resp := UpgradeResponse{PID: os.Getpid(), ExePath: bin, AlreadyCurrent: s.alreadyRunning(bin)}
		if !resp.AlreadyCurrent { // else there is nothing to wait for
			resp.Later = s.waitForRelease(context.Background())
		}
		if resp.AlreadyCurrent || resp.Later != "" {
			data, _ := json.Marshal(resp)
			_ = enc.Encode(rpcResp{ID: req.ID, Data: data})
			return
		}
	}

	if s.upgrading.Load() || !s.checking.CompareAndSwap(false, true) {
		errResp(errors.New("daemon upgrade already in progress"))
		return
	}
	defer s.checking.Store(false)

	handoffPath, keepFiles, paneCount, err := s.checkedHandoff(bin)
	if err != nil {
		errResp(errors.New(s.refuse(err)))
		return
	}
	if s.stopping.Load() || !s.upgrading.CompareAndSwap(false, true) {
		discard(handoffPath, keepFiles)
		return
	}
	s.flushPanesToStore()

	s.mu.RLock()
	gen := s.generation
	s.mu.RUnlock()

	data, _ := json.Marshal(UpgradeResponse{
		PID:        os.Getpid(),
		Generation: gen,
		PaneCount:  paneCount,
		ExePath:    bin,
	})
	_ = enc.Encode(rpcResp{ID: req.ID, Data: data})
	_ = conn.Close()

	go s.execUpgrade(bin, handoffPath, keepFiles)
}

func (s *Server) alreadyRunning(bin string) bool {
	s.mu.RLock()
	mock := s.execFn != nil
	s.mu.RUnlock()
	cur := buildinfo.Current()
	if mock || (cur.Release() == "" && (cur.Commit == "" || cur.Commit == "none")) {
		return false
	}
	target, err := buildinfo.ProbeInstalledBinary(context.Background(), bin)
	return err == nil && !buildinfo.IsOlderVersion(cur.Version, cur.Commit, target.Version, target.Commit)
}

// checkedHandoff shows that this daemon can hand over its panes and that binary can take them.
func (s *Server) checkedHandoff(binary string) (path string, files []*os.File, panes int, err error) {
	path, files, panes, err = s.ExportHandoff()
	if err != nil {
		return "", nil, 0, err
	}
	s.mu.RLock()
	started := s.execFn == nil // a test that replaces the exec starts no binary
	s.mu.RUnlock()
	if started {
		err = checkBinary(context.Background(), binary, path, panes)
	}
	if err != nil {
		discard(path, files)
	}
	return path, files, panes, err
}

func discard(handoffPath string, files []*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
	_ = os.Remove(handoffPath)
}

func (s *Server) refuse(reason error) string {
	text := notUpgraded(reason)
	fmt.Fprintln(os.Stderr, "bright daemon:", text)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notUpgraded = text
	return text
}

// holdWithin is how long an upgrade waits until no pane is read any more.
const holdWithin = time.Second

// lastHandoff replaces the handoff that showed that the upgrade can be done. The panes went on
// since then. If it fails now, there is still the first one.
func (s *Server) lastHandoff(firstPath string, firstFiles []*os.File) (string, []*os.File) {
	path, files, _, err := s.ExportHandoff()
	if err != nil {
		fmt.Fprintf(os.Stderr, "bright daemon: the upgrade uses an older picture of the panes: %v\n", err)
		return firstPath, firstFiles
	}
	discard(firstPath, firstFiles)
	return path, files
}

func (s *Server) execUpgrade(binary, handoffPath string, keepFiles []*os.File) {
	// Stop background monitors/scheduler/web server without killing ANY live PTY sessions.
	defer close(s.stopped)
	s.stopWork()
	s.mux.StopMonitorOnly()
	if late := s.mux.HoldOutput(holdWithin); late > 0 {
		fmt.Fprintf(os.Stderr, "bright daemon: %d panes are still read, some of their output can be lost\n", late)
	}
	handoffPath, keepFiles = s.lastHandoff(handoffPath, keepFiles)

	s.mu.Lock()
	ln := s.listener
	s.listener = nil
	for ch := range s.subs {
		close(ch)
		delete(s.subs, ch)
	}
	for ch := range s.appSubs {
		close(ch)
		delete(s.appSubs, ch)
	}
	execFn := s.execFn
	dbPath := s.dbPath
	sockPath := s.sockPath
	s.mu.Unlock()

	if ln != nil {
		if ul, ok := ln.(*net.UnixListener); ok {
			ul.SetUnlinkOnClose(false)
		}
		_ = ln.Close()
	}

	// Release SQLite locks cleanly before replacing the process image.
	if s.store != nil {
		_ = s.store.Close()
	}

	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, EnvDaemonHandoff+"=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, EnvDaemonHandoff+"="+handoffPath)

	argv := []string{binary, "daemon", "serve", "--db", dbPath, "--socket", sockPath}
	if execFn == nil {
		execFn = syscall.Exec
	}
	var err error
	for _, f := range keepFiles {
		if _, cerr := onFD(f, mux.ClearCloseOnExec); cerr != nil {
			err = cerr
		}
	}
	if err == nil {
		err = execFn(binary, argv, env)
	}
	s.handedOver = keepFiles

	// Reached only in tests (mock execFn) or if syscall.Exec failed.
	// On nil error in an in-process test, the adopting server now owns the inherited FDs.
	if err != nil {
		s.fail(err, keepFiles)
		discard(handoffPath, keepFiles)
	}
	select {
	case s.upgradeDone <- err:
	default:
	}
}

// fail keeps what the Server that follows in this process needs. The first file is the socket.
func (s *Server) fail(reason error, files []*os.File) {
	fmt.Fprintf(os.Stderr, "bright daemon: the exec of the upgrade failed: %v\n", reason)
	var ln net.Listener
	if len(files) > 0 {
		ln, _ = net.FileListener(files[0])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed, s.listener = reason, ln
}
