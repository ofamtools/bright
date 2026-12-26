package mux

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"bright/internal/domain"
	"bright/internal/vt"

	"github.com/creack/pty"
)

// SpawnOptions configures a new multiplexed PTY session.
type SpawnOptions struct {
	ID            string
	Title         string
	Harness       string
	HarnessSpec   *HarnessSpec
	Model         string
	Command       string
	Cwd           string
	TaskID        string
	LaneID        string
	ProjectID     string
	InitialPrompt string
	Cols          int
	Rows          int
	Env           []string
}

// PaneHistory holds a frozen copy-mode snapshot of a pane's full scrollback
// buffer followed by its visible screen grid.
type PaneHistory struct {
	Lines      []string `json:"lines"`
	Cols       int      `json:"cols"`
	Rows       int      `json:"rows"`
	CurX       int      `json:"curX"`
	CurY       int      `json:"curY"`
	Scrollback int      `json:"scrollback"`
}

// PaneInfo is an immutable snapshot of a live multiplexed pane's metadata.
type PaneInfo struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Harness    string     `json:"harness"`
	Model      string     `json:"model"`
	Command    string     `json:"command"`
	Cwd        string     `json:"cwd"`
	TaskID     string     `json:"taskId"`
	LaneID     string     `json:"laneId,omitempty"`
	ProjectID  string     `json:"projectId,omitempty"`
	Status     string     `json:"runStatus"` // running, idle, needs_input, exited
	Alive      bool       `json:"alive"`
	ExitCode   int        `json:"exitCode"`
	PID        int        `json:"pid,omitempty"` // the program that the pane started
	Cols       int        `json:"cols"`
	Rows       int        `json:"rows"`
	StartedAt  time.Time  `json:"startedAt"`
	LastOutput time.Time  `json:"lastOutput"`
	Epoch      uint64     `json:"epoch"`
	Box        BoxState   `json:"box,omitempty"`
	Unsent     string     `json:"unsent,omitempty"` // the start of the user's unsent text
	Shell      ShellState `json:"shell,omitempty"`
	Typed      bool       `json:"typed,omitempty"` // somebody typed into it since it started
}

type paneSession struct {
	resizeMu   sync.Mutex
	mu         sync.RWMutex
	id         string
	title      string
	harness    string
	model      string
	command    string
	cwd        string
	taskID     string
	laneID     string
	projectID  string
	cmd        *exec.Cmd
	pid        int
	ptmx       *os.File
	term       *vt.Terminal
	alive      bool
	exitCode   int
	cols       int
	rows       int
	startedAt  time.Time
	lastOutput time.Time
	needsInput bool
	lastStatus string
	lastScanEp uint64
	// Output before this time is the pane redrawing itself because we asked it to.
	repaintUntil time.Time
	reading      *reading
	cleanupDir   string
	input        *inputBox
	keys         paneKeys
}

// StateChangeFunc is notified off-thread whenever a live pane changes lifecycle state
// (running -> idle / needs_input / exited) or produces new screen text to scan.
type StateChangeFunc func(info PaneInfo, plainText string)

// Multiplexer manages multiple concurrent PTY agent/shell sessions with zero-lag
// background I/O readers, coalesced dirty notifications, and active agent state tracking.
// Strictly encapsulated.
type Multiplexer struct {
	mu            sync.RWMutex
	panes         map[string]*paneSession
	order         []string
	claimed       map[string]bool // every pane ID handed out or given, never reused
	idSource      PaneIDSource
	onDirty       func(paneID string)
	onStateChange StateChangeFunc
	paneEnv       func(env []string) []string
	stopCh        chan struct{}
	stopOnce      sync.Once
	attended      attendance
}

// New creates a new Multiplexer. onDirty is called (non-blocking) whenever a pane
// produces output or changes lifecycle state.
func New(onDirty func(paneID string)) *Multiplexer {
	m := &Multiplexer{
		panes:    make(map[string]*paneSession),
		claimed:  make(map[string]bool),
		idSource: randomPaneID,
		onDirty:  onDirty,
		stopCh:   make(chan struct{}),
	}
	go m.monitorLoop(m.stopCh)
	return m
}

// SetDirtyCallback updates the dirty notification handler.
func (m *Multiplexer) SetDirtyCallback(fn func(paneID string)) {
	m.mu.Lock()
	m.onDirty = fn
	m.mu.Unlock()
}

// SetStateChangeCallback registers a handler invoked off-thread when a pane transitions
// state (running -> idle / needs_input / exited) or emits new scannable output.
func (m *Multiplexer) SetStateChangeCallback(fn StateChangeFunc) {
	m.mu.Lock()
	m.onStateChange = fn
	m.mu.Unlock()
}

// SetPaneEnv registers a function that adds variables to the environment of each new pane.
// It gets the environment the pane would have without it.
func (m *Multiplexer) SetPaneEnv(fn func(env []string) []string) {
	m.mu.Lock()
	m.paneEnv = fn
	m.mu.Unlock()
}

func (m *Multiplexer) moreEnv(env []string) []string {
	m.mu.RLock()
	fn := m.paneEnv
	m.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(env)
}

// Spawn launches a new live PTY process managed by the multiplexer.
func (m *Multiplexer) Spawn(opts SpawnOptions) (PaneInfo, error) {
	if opts.Cols < 20 {
		opts.Cols = 100
	}
	if opts.Rows < 6 {
		opts.Rows = 28
	}
	if opts.Harness == "" {
		opts.Harness = "shell"
	}
	h := BuiltinHarness(opts.Harness)
	if opts.HarnessSpec != nil {
		h = *opts.HarnessSpec
	}
	modelArgs, err := h.ModelArgs(opts.Model)
	if err != nil {
		return PaneInfo{}, err
	}
	if opts.Model == "" {
		opts.Model = h.Model
	}
	if opts.Title == "" {
		opts.Title = h.Title
	}
	opts.Cwd = domain.ResolveCwd(opts.Cwd)
	if opts.Cwd == "" {
		if wd, err := os.Getwd(); err == nil {
			opts.Cwd = wd
		}
	}
	if err := domain.CheckCwd(opts.Cwd); err != nil {
		return PaneInfo{}, err
	}
	id, err := m.claimPaneID(opts.ID)
	if err != nil {
		return PaneInfo{}, err
	}
	opts.ID = id

	bin, args := h.BuildCommand(opts.Command, opts.InitialPrompt)
	if strings.TrimSpace(opts.Command) == "" {
		args = append(modelArgs, args...)
	}
	cmdStr := bin
	if len(args) > 0 {
		cmdStr += " " + strings.Join(args, " ")
	}

	env := append(os.Environ(),
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"BRIGHT_PANE_ID="+opts.ID,
		"BRIGHT_TASK_ID="+opts.TaskID,
		"BRIGHT_LANE_ID="+opts.LaneID,
		"BRIGHT_PROJECT_ID="+opts.ProjectID,
	)
	if exe, err := os.Executable(); err == nil && exe != "" {
		env = append(env, "BRIGHT_BIN="+exe)
	}
	if len(opts.Env) > 0 {
		env = append(env, opts.Env...)
	}

	env = append(env, m.moreEnv(env)...)

	isShellInit := (h.ID == "shell" || strings.EqualFold(strings.TrimSpace(opts.Harness), "shell")) &&
		strings.TrimSpace(opts.Command) == "" &&
		strings.TrimSpace(opts.InitialPrompt) != ""
	var cleanupDir string
	nativeShellInit := false
	if isShellInit {
		args, env, cleanupDir, nativeShellInit = prepareInteractiveShellInit(bin, args, env, opts.InitialPrompt)
	}

	cmd := exec.Command(bin, args...)
	cmd.Dir = opts.Cwd
	cmd.Env = env

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{
		Rows: uint16(opts.Rows),
		Cols: uint16(opts.Cols),
	})
	if err != nil {
		if cleanupDir != "" {
			_ = os.RemoveAll(cleanupDir)
		}
		return PaneInfo{}, fmt.Errorf("spawn %s: %w", cmdStr, err)
	}

	sess := newPaneSession(opts, cmdStr, cmd, ptmx, cleanupDir)
	m.mu.Lock()
	if _, exists := m.panes[opts.ID]; !exists {
		m.order = append(m.order, opts.ID)
	}
	m.panes[opts.ID] = sess
	m.mu.Unlock()

	go sess.readLoop(ptmx, m.fireDirty)
	go sess.waitLoop(m.onSessionExit)
	if isShellInit && !nativeShellInit {
		if cmdText := strings.TrimSpace(opts.InitialPrompt); cmdText != "" {
			go sess.submitInitialShellCommand(cmdText)
		}
	}

	m.fireDirty(opts.ID)
	return sess.info(), nil
}

func (s *paneSession) submitInitialShellCommand(cmdText string) {
	// Wait until the interactive shell finishes startup and renders a visible prompt
	// (up to 3s for slow .zshrc/git prompts) so ZLE/termios init never drops the command.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.RLock()
		alive := s.alive
		lastOut := s.lastOutput
		s.mu.RUnlock()
		if !alive {
			return
		}
		recent := s.term.RecentLines(4)
		if len(recent) > 0 {
			quiet := time.Since(lastOut)
			if detectIdlePrompt(recent) && quiet >= 60*time.Millisecond {
				break
			}
			// Fallback for custom prompts not ending in $, %, >, ❯, or ›.
			if quiet >= 300*time.Millisecond {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.mu.RLock()
	alive := s.alive
	s.mu.RUnlock()
	if !alive {
		return
	}
	normalized := strings.ReplaceAll(cmdText, "\r\n", "\n")
	if err := s.write([]byte(normalized)); err != nil {
		return
	}
	time.Sleep(40 * time.Millisecond)
	_ = s.write([]byte{'\r'})
}

func newPaneSession(opts SpawnOptions, cmdStr string, cmd *exec.Cmd, ptmx *os.File, cleanupDir string) *paneSession {
	now := time.Now().UTC()
	pid := 0
	if cmd != nil && cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	sess := &paneSession{
		id:         opts.ID,
		title:      opts.Title,
		harness:    opts.Harness,
		model:      opts.Model,
		command:    cmdStr,
		cwd:        opts.Cwd,
		taskID:     opts.TaskID,
		laneID:     opts.LaneID,
		projectID:  opts.ProjectID,
		cmd:        cmd,
		pid:        pid,
		ptmx:       ptmx,
		term:       vt.New(opts.Cols, opts.Rows),
		alive:      true,
		cols:       opts.Cols,
		rows:       opts.Rows,
		startedAt:  now,
		lastOutput: now,
		reading:    newReading(),
		cleanupDir: cleanupDir,
		input:      newInputBox(BoxEmpty, "", true),
	}
	// Answer VT100 DSR/DA/OSC terminal queries directly back to the PTY so TUI agents
	// (claude, codex, agy, omp) initialize immediately without blocking.
	sess.term.SetReplyHandler(sess.replyToPTY)
	return sess
}

// repaintWindow is how long a quiet pane gets to redraw after a resize or an upgrade.
const repaintWindow = 2 * time.Second

// expectRepaint keeps the status of a pane that is not working while it redraws.
func (s *paneSession) expectRepaint() {
	status := s.info().Status
	s.mu.Lock()
	defer s.mu.Unlock()
	if status != "running" && s.lastStatus != "running" {
		s.repaintUntil = time.Now().Add(repaintWindow)
	}
}

// endRepaint makes output count as work again.
func (s *paneSession) endRepaint() {
	s.mu.Lock()
	s.repaintUntil = time.Time{}
	s.mu.Unlock()
}

// noteOutput records a chunk as activity, unless the pane is only redrawing.
func (s *paneSession) noteOutput(chunk []byte) {
	now := time.Now().UTC()
	needs := detectNeedsInput(chunk)
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Before(s.repaintUntil) {
		return
	}
	s.lastOutput = now
	s.needsInput = needs
}

func (s *paneSession) paneID() string { return s.id }

func (s *paneSession) replyToPTY(reply []byte) { _ = s.write(reply) }

// Write forwards raw keystrokes directly into the pane's PTY with zero buffering delay.
func (m *Multiplexer) Write(paneID string, data []byte) error {
	sess, err := m.session(paneID)
	if err != nil {
		return err
	}
	return sess.typeKeys(data)
}

func (s *paneSession) write(data []byte) error {
	s.mu.RLock()
	ptmx := s.ptmx
	alive := s.alive
	s.mu.RUnlock()
	if !alive || ptmx == nil {
		return errors.New("pane is not running")
	}
	_, err := ptmx.Write(data)
	return err
}

// SendLine writes text to a pane and optionally presses Enter (\r) after a brief settle
// pause so interactive agent TUIs (claude, codex, agy, omp) submit cleanly instead of
// treating CR as part of a pasted burst.
func (m *Multiplexer) SendLine(paneID, text string, submit bool) error {
	if err := m.Write(paneID, []byte(text)); err != nil {
		return err
	}
	if submit {
		go func() {
			time.Sleep(submitPause)
			_ = m.Write(paneID, []byte{'\r'})
		}()
	}
	return nil
}

// Resize updates both the VT100 grid and the kernel PTY window size (TIOCSWINSZ).
func (m *Multiplexer) Resize(paneID string, cols, rows int) error {
	if cols < 10 || rows < 4 {
		return nil
	}
	sess, err := m.session(paneID)
	if err != nil {
		return err
	}
	sess.resize(cols, rows)
	return nil
}

func (s *paneSession) resize(cols, rows int) {
	// Serialize grid and kernel changes without holding mu across VT calls.
	s.resizeMu.Lock()
	defer s.resizeMu.Unlock()

	s.mu.RLock()
	unchanged := s.cols == cols && s.rows == rows
	s.mu.RUnlock()
	if unchanged {
		return
	}

	s.expectRepaint()
	s.term.Resize(cols, rows)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cols, s.rows = cols, rows
	// Setsize uses the raw descriptor. Keep it locked until the ioctl returns
	// so neither exit nor stop can detach and close the file in the meantime.
	if s.alive && s.ptmx != nil {
		_ = pty.Setsize(s.ptmx, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
	}
}

// Stop terminates a running pane cleanly (SIGTERM -> SIGKILL fallback) and closes its PTY.
func (m *Multiplexer) Stop(paneID string) error {
	sess, err := m.session(paneID)
	if err != nil {
		return err
	}
	sess.terminate()
	m.fireDirty(paneID)
	return nil
}

// Close kills the pane's process group, closes its PTY, and removes it from the multiplexer
// so it disappears immediately from all live views.
func (m *Multiplexer) Close(paneID string) error {
	m.mu.Lock()
	sess, ok := m.panes[paneID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("pane %q not found", paneID)
	}
	delete(m.panes, paneID)
	filtered := m.order[:0]
	for _, id := range m.order {
		if id != paneID {
			filtered = append(filtered, id)
		}
	}
	m.order = filtered
	m.mu.Unlock()

	sess.terminate()
	m.fireDirty(paneID)
	return nil
}

func (s *paneSession) terminate() {
	s.mu.Lock()
	cmd := s.cmd
	pid := s.pid
	ptmx := s.detachLocked()
	s.mu.Unlock()
	if ptmx != nil {
		_ = ptmx.Close()
	}
	if cmd != nil && cmd.Process != nil {
		p := cmd.Process
		pgid := p.Pid
		_ = syscall.Kill(-pgid, syscall.SIGHUP)
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		_ = p.Signal(syscall.SIGTERM)
		go func(proc *os.Process, g int) {
			time.Sleep(150 * time.Millisecond)
			_ = syscall.Kill(-g, syscall.SIGKILL)
			_ = proc.Kill()
		}(p, pgid)
		return
	}
	if pid > 0 {
		_ = syscall.Kill(-pid, syscall.SIGHUP)
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		_ = syscall.Kill(pid, syscall.SIGTERM)
		go func(target int) {
			time.Sleep(150 * time.Millisecond)
			_ = syscall.Kill(-target, syscall.SIGKILL)
			_ = syscall.Kill(target, syscall.SIGKILL)
		}(pid)
	}
}

// StopMonitorOnly halts the background state monitor and clears callbacks without
// terminating any live PTY sessions (used right before in-place daemon exec).
func (m *Multiplexer) StopMonitorOnly() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
	})
	m.mu.Lock()
	m.onStateChange = nil
	m.onDirty = nil
	m.mu.Unlock()
}

// StopAll cleanly shuts down every active PTY pane and the background state monitor.
func (m *Multiplexer) StopAll() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
	})
	m.mu.Lock()
	m.onStateChange = nil
	m.onDirty = nil
	ids := append([]string(nil), m.order...)
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Stop(id)
	}
}

// Detach is a no-op for an in-process Multiplexer (used by remote daemon clients).
func (m *Multiplexer) Detach() error { return nil }

// IsRemote reports false for an in-process Multiplexer.
func (m *Multiplexer) IsRemote() bool { return false }

// SnapshotCells captures the visible VT100 cells for zero-lag blitting into the framebuffer.
func (m *Multiplexer) SnapshotCells(paneID string, dst []vt.Cell) (vt.Snapshot, error) {
	return m.SnapshotCellsAt(paneID, 0, dst)
}

// SnapshotCellsAt captures VT100 cells scrolled back by scrollOffset lines into scrollback history.
func (m *Multiplexer) SnapshotCellsAt(paneID string, scrollOffset int, dst []vt.Cell) (vt.Snapshot, error) {
	sess, err := m.session(paneID)
	if err != nil {
		return vt.Snapshot{}, err
	}
	return sess.snapshotCellsAt(scrollOffset, dst), nil
}

func (s *paneSession) snapshotCells(dst []vt.Cell) vt.Snapshot { return s.term.Snapshot(dst) }

func (s *paneSession) snapshotCellsAt(scrollOffset int, dst []vt.Cell) vt.Snapshot {
	return s.term.SnapshotAt(scrollOffset, dst)
}

// SnapshotHistory returns the full scrollback + visible screen lines for copy mode.
func (m *Multiplexer) SnapshotHistory(paneID string) (PaneHistory, error) {
	sess, err := m.session(paneID)
	if err != nil {
		return PaneHistory{}, err
	}
	return sess.snapshotHistory(), nil
}

func (s *paneSession) snapshotHistory() PaneHistory {
	lines, cols, rows, curX, curY, sb := s.term.HistoryLines()
	return PaneHistory{
		Lines:      lines,
		Cols:       cols,
		Rows:       rows,
		CurX:       curX,
		CurY:       curY,
		Scrollback: sb,
	}
}

// SnapshotText captures trimmed plain text from a live pane.
func (m *Multiplexer) SnapshotText(paneID string) (string, error) {
	sess, err := m.session(paneID)
	if err != nil {
		return "", err
	}
	return sess.snapshotText(), nil
}

func (s *paneSession) snapshotText() string { return s.term.PlainText() }

// RecentLines returns the last n non-empty lines for compact Feed/Focus cards.
func (m *Multiplexer) RecentLines(paneID string, n int) ([]string, error) {
	sess, err := m.session(paneID)
	if err != nil {
		return nil, err
	}
	return sess.recentLines(n), nil
}

func (s *paneSession) recentLines(n int) []string { return s.term.RecentLines(n) }

// Get returns immutable PaneInfo for one pane.
func (m *Multiplexer) Get(paneID string) (PaneInfo, bool) {
	sess, err := m.session(paneID)
	if err != nil {
		return PaneInfo{}, false
	}
	return sess.info(), true
}

// List returns immutable PaneInfo snapshots for all managed panes in creation order.
func (m *Multiplexer) List() []PaneInfo {
	m.mu.RLock()
	sessions := make([]*paneSession, 0, len(m.order))
	for _, id := range m.order {
		if s, ok := m.panes[id]; ok {
			sessions = append(sessions, s)
		}
	}
	m.mu.RUnlock()

	out := make([]PaneInfo, len(sessions))
	for i, s := range sessions {
		out[i] = s.info()
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].StartedAt.Before(out[j].StartedAt)
	})
	return out
}

func (m *Multiplexer) session(paneID string) (*paneSession, error) {
	m.mu.RLock()
	sess, ok := m.panes[paneID]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("pane %q not found", paneID)
	}
	return sess, nil
}

func (s *paneSession) readLoop(ptmx *os.File, onDirty func(string)) {
	defer s.reading.end()
	buf := make([]byte, 32*1024)
	for {
		n, err := s.reading.next(ptmx, buf, func(chunk []byte) {
			_, _ = s.term.Write(chunk)
			s.noteKeyRequest()
			s.noteOutput(chunk)
			s.input.noteOutput(time.Now())
		})
		if n > 0 {
			onDirty(s.paneID())
		}
		if err != nil {
			return
		}
	}
}

func (s *paneSession) waitLoop(onExit func(*paneSession)) {
	err := s.cmd.Wait()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = 1
		}
	}
	s.drainOutput(code)
	s.mu.Lock()
	ptmx := s.detachLocked()
	cleanupDir := s.cleanupDir
	s.cleanupDir = ""
	s.mu.Unlock()
	if ptmx != nil {
		_ = ptmx.Close()
	}
	if cleanupDir != "" {
		_ = os.RemoveAll(cleanupDir)
	}
	onExit(s)
}

// drainOutput notes how the program ended and reads the rest of what it wrote. Until then the
// pane counts as alive: who sees it exited sees its whole screen. A stopped pane has no
// terminal to read any more.
func (s *paneSession) drainOutput(code int) {
	s.mu.Lock()
	s.exitCode = code
	open := s.ptmx != nil
	s.mu.Unlock()
	if open {
		s.reading.drain()
	}
}

// detachLocked transfers responsibility for closing the PTY to the caller.
func (s *paneSession) detachLocked() *os.File {
	ptmx := s.ptmx
	s.alive = false
	s.ptmx = nil
	return ptmx
}

func (m *Multiplexer) onSessionExit(sess *paneSession) {
	m.fireDirty(sess.paneID())
	m.notifyStateChange(sess)
}

func (m *Multiplexer) monitorLoop(stop <-chan struct{}) {
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			m.mu.RLock()
			cb := m.onStateChange
			sessions := make([]*paneSession, 0, len(m.panes))
			for _, s := range m.panes {
				sessions = append(sessions, s)
			}
			m.mu.RUnlock()
			if cb == nil {
				continue
			}
			for _, sess := range sessions {
				info, text, changed, notify := sess.pollStateChange()
				if notify {
					cb(info, text)
					if changed {
						m.fireDirty(sess.paneID())
					}
				}
			}
		}
	}
}

func (m *Multiplexer) notifyStateChange(sess *paneSession) {
	m.mu.RLock()
	cb := m.onStateChange
	m.mu.RUnlock()
	if cb == nil {
		return
	}
	cb(sess.captureStateChange())
}

func (s *paneSession) recordState(info PaneInfo) (changed, notify bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed = info.Status != s.lastStatus
	notify = changed || info.Epoch != s.lastScanEp
	s.lastStatus, s.lastScanEp = info.Status, info.Epoch
	return changed, notify
}

func (s *paneSession) pollStateChange() (info PaneInfo, text string, changed, notify bool) {
	info = s.info()
	changed, notify = s.recordState(info)
	if notify {
		text = s.snapshotText()
	}
	return
}

func (s *paneSession) captureStateChange() (PaneInfo, string) {
	info := s.info()
	s.recordState(info)
	return info, s.snapshotText()
}

func (m *Multiplexer) fireDirty(paneID string) {
	m.mu.RLock()
	fn := m.onDirty
	m.mu.RUnlock()
	if fn != nil {
		fn(paneID)
	}
}

func (s *paneSession) info() PaneInfo {
	s.mu.RLock()
	alive := s.alive
	needsInput := s.needsInput
	repainting := time.Now().Before(s.repaintUntil)
	lastOut := s.lastOutput
	title := s.title
	harness := s.harness
	model := s.model
	command := s.command
	cwd := s.cwd
	taskID := s.taskID
	laneID := s.laneID
	projectID := s.projectID
	exitCode := s.exitCode
	cols := s.cols
	rows := s.rows
	startedAt := s.startedAt
	id := s.id
	pid := s.pid
	s.mu.RUnlock()

	status := "idle"
	if !alive {
		status = "exited"
	} else if needsInput {
		status = "needs_input"
	} else {
		since := time.Since(lastOut)
		if since < 1200*time.Millisecond {
			status = "running"
		} else if since < 2500*time.Millisecond && !repainting && !detectIdlePrompt(s.term.RecentLines(3)) {
			status = "running"
		}
	}
	box, unsent := s.input.export()
	return PaneInfo{
		Box:        box,
		Unsent:     unsent,
		Typed:      s.input.everTyped(),
		Shell:      s.shellState(),
		ID:         id,
		Title:      title,
		Harness:    harness,
		Model:      model,
		Command:    command,
		Cwd:        cwd,
		TaskID:     taskID,
		LaneID:     laneID,
		ProjectID:  projectID,
		Status:     status,
		Alive:      alive,
		ExitCode:   exitCode,
		Cols:       cols,
		Rows:       rows,
		PID:        pid,
		StartedAt:  startedAt,
		LastOutput: lastOut,
		Epoch:      s.term.Epoch(),
	}
}

func detectNeedsInput(chunk []byte) bool {
	s := strings.ToLower(string(chunk))
	return strings.Contains(s, "[y/n]") ||
		strings.Contains(s, "(y/n)") ||
		strings.Contains(s, "approve?") ||
		strings.Contains(s, "allow?") ||
		strings.Contains(s, "continue?") ||
		strings.Contains(s, "do you want to") ||
		strings.Contains(s, "press enter to")
}

func detectIdlePrompt(lines []string) bool {
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "❯") || strings.HasPrefix(t, "›") ||
			strings.HasSuffix(t, "$") || strings.HasSuffix(t, "%") ||
			strings.HasSuffix(t, ">") || strings.Contains(t, "? for shortcuts") {
			return true
		}
		break
	}
	return false
}
