package mux

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"bright/internal/vt"
)

// HandoffPane describes one multiplexed PTY pane passed across a zero-loss
// in-place daemon exec upgrade. For live panes, FD is a dup'd PTY master file
// descriptor that stays open across the exec, so child processes never receive SIGHUP.
type HandoffPane struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	Harness        string    `json:"harness"`
	Model          string    `json:"model"`
	Command        string    `json:"command"`
	Cwd            string    `json:"cwd"`
	TaskID         string    `json:"taskId"`
	LaneID         string    `json:"laneId,omitempty"`
	ProjectID      string    `json:"projectId,omitempty"`
	FD             int       `json:"fd"`
	PID            int       `json:"pid"`
	Alive          bool      `json:"alive"`
	Leaving        bool      `json:"leaving,omitempty"` // it was stopped, and a program of it is not gone yet
	ExitCode       int       `json:"exitCode"`
	Cols           int       `json:"cols"`
	Rows           int       `json:"rows"`
	StartedAt      time.Time `json:"startedAt"`
	LastOutput     time.Time `json:"lastOutput"`
	WorkOutput     time.Time `json:"workOutput,omitempty"`
	NeedsInput     bool      `json:"needsInput,omitempty"`
	LastStatus     string    `json:"lastStatus,omitempty"`
	LastTermStatus string    `json:"lastTermStatus,omitempty"`
	LastScanEp     uint64    `json:"lastScanEp,omitempty"`
	AgentHooked    bool      `json:"agentHooked,omitempty"`
	ReportsPrompts bool      `json:"reportsPrompts,omitempty"`
	AgentStatus    string    `json:"agentStatus,omitempty"`
	AgentStatusAt  time.Time `json:"agentStatusAt,omitempty"`
	InTurn         bool      `json:"inTurn,omitempty"`
	TurnOver       bool      `json:"turnOver,omitempty"`
	EverSubmitted  bool      `json:"everSubmitted,omitempty"`
	SubmittedAt    time.Time `json:"submittedAt,omitempty"`
	HasOverrideCmd bool      `json:"hasOverrideCmd,omitempty"`
	HasInitialTask bool      `json:"hasInitialTask,omitempty"`
	Box            BoxState  `json:"box,omitempty"`
	Unsent         string    `json:"unsent,omitempty"`
	Exact          bool      `json:"exact,omitempty"`   // Unsent is the whole text, to the last letter
	Typed          bool      `json:"typed,omitempty"`   // somebody typed into it since it started
	Told           string    `json:"told,omitempty"`    // the list of what is off limits that its agent knows
	KeysFor        int       `json:"keysFor,omitempty"` // the process group that chose the keyboard mode
	TermState      vt.State  `json:"termState"`
}

// ClearCloseOnExec clears FD_CLOEXEC on fd so it remains open across syscall.Exec.
func ClearCloseOnExec(fd uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_SETFD, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

// HoldOutput stops the reading of all panes until Resume. What their programs write from now on
// waits in the terminals for the next daemon, so nothing falls between the picture that
// ExportForUpgrade takes and the exec. It returns how many panes are still read after limit.
func (m *Multiplexer) HoldOutput(limit time.Duration) (late int) {
	m.mu.RLock()
	sessions := slices.Collect(maps.Values(m.panes))
	m.mu.RUnlock()
	end := time.Now().Add(limit)
	for _, s := range sessions {
		if !s.holdOutput(time.Until(end)) {
			late++
		}
	}
	return late
}

func (s *paneSession) holdOutput(limit time.Duration) bool { return s.reading.hold(limit) }

func (s *paneSession) releaseOutput() { s.reading.release() }

// Resume goes on after StopMonitorOnly and HoldOutput, because the exec failed.
func (m *Multiplexer) Resume() {
	stop := make(chan struct{})
	m.mu.Lock()
	m.stopCh, m.stopOnce = stop, sync.Once{}
	sessions := slices.Collect(maps.Values(m.panes))
	m.mu.Unlock()
	for _, s := range sessions {
		s.releaseOutput()
	}
	go m.monitorLoop(stop)
}

// ExportForUpgrade snapshots all panes in creation order and duplicates every
// live PTY master FD so the replacement daemon binary launched via syscall.Exec
// can adopt them without killing running processes. ClearCloseOnExec has to come
// right before the exec: until then other programs that start would inherit them.
// The caller must keep returned files referenced until syscall.Exec completes
// (or close them if the upgrade is aborted).
func (m *Multiplexer) ExportForUpgrade() ([]HandoffPane, []*os.File, error) {
	m.mu.RLock()
	sessions := make([]*paneSession, 0, len(m.order))
	for _, id := range m.order {
		if s, ok := m.panes[id]; ok {
			sessions = append(sessions, s)
		}
	}
	m.mu.RUnlock()

	out := make([]HandoffPane, 0, len(sessions))
	keepFiles := make([]*os.File, 0, len(sessions))
	for _, s := range sessions {
		hp, keep, err := s.exportForUpgrade()
		if err != nil {
			for _, f := range keepFiles {
				_ = f.Close()
			}
			return nil, nil, err
		}
		if keep != nil {
			keepFiles = append(keepFiles, keep)
		}
		out = append(out, hp)
	}
	return out, keepFiles, nil
}

func (s *paneSession) exportForUpgrade() (HandoffPane, *os.File, error) {
	s.mu.RLock()
	hp := HandoffPane{
		ID:             s.id,
		Title:          s.title,
		Harness:        s.harness,
		Model:          s.model,
		Command:        s.command,
		Cwd:            s.cwd,
		TaskID:         s.taskID,
		LaneID:         s.laneID,
		ProjectID:      s.projectID,
		FD:             -1,
		PID:            s.pid,
		Alive:          s.alive,
		Leaving:        !s.alive && !s.leaving.done(),
		ExitCode:       s.exitCode,
		Cols:           s.cols,
		Rows:           s.rows,
		StartedAt:      s.startedAt,
		LastOutput:     s.lastOutput,
		WorkOutput:     s.workOutput,
		NeedsInput:     s.needsInput,
		LastStatus:     s.lastStatus,
		LastTermStatus: s.lastTermStatus,
		LastScanEp:     s.lastScanEp,
		AgentHooked:    s.agentHooked,
		ReportsPrompts: s.reportsPrompts,
		AgentStatus:    s.agentStatus,
		AgentStatusAt:  s.agentStatusAt,
		HasOverrideCmd: s.hasOverrideCmd,
		HasInitialTask: s.hasInitialTask,
		Told:           s.told,
	}
	ptmx := s.ptmx
	alive := s.alive
	s.mu.RUnlock()

	hp.TermState = s.term.ExportState()
	hp.KeysFor = s.keys.askedBy()
	hp.Box, hp.Unsent = s.input.export()
	hp.Typed = s.input.everTyped()
	hp.InTurn, hp.TurnOver, hp.EverSubmitted, hp.SubmittedAt = s.input.exportTurn()
	if text, exact := s.input.exact(); exact {
		hp.Unsent, hp.Exact = text, true
	}

	if !alive || ptmx == nil {
		return hp, nil, nil
	}

	dupFD, err := dupInheritFD(ptmx)
	if err != nil {
		return HandoffPane{}, nil, fmt.Errorf("mux export %q: %w", hp.ID, err)
	}
	keep := os.NewFile(uintptr(dupFD), "pty-handoff-"+hp.ID)
	hp.FD = dupFD
	return hp, keep, nil
}

func dupInheritFD(f *os.File) (int, error) {
	var dupFD int
	var dupErr error
	if rc, err := f.SyscallConn(); err == nil {
		cerr := rc.Control(func(fd uintptr) {
			dupFD, dupErr = unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 0)
		})
		if cerr != nil {
			return -1, cerr
		}
	} else {
		dupFD, dupErr = unix.FcntlInt(f.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	}
	if dupErr != nil {
		return -1, dupErr
	}
	return dupFD, nil
}

// AdoptFromUpgrade reattaches inherited PTY master FDs and lossless VT screen
// state exported by ExportForUpgrade before syscall.Exec. It immediately
// re-enables FD_CLOEXEC on each adopted FD so future child processes never
// inherit sibling PTYs.
func (m *Multiplexer) AdoptFromUpgrade(items []HandoffPane) error {
	for _, hp := range items {
		if hp.ID == "" {
			continue
		}
		m.mu.RLock()
		_, exists := m.panes[hp.ID]
		m.mu.RUnlock()
		if exists {
			continue
		}

		var ptmx *os.File
		if hp.Alive && hp.FD >= 0 {
			syscall.CloseOnExec(hp.FD)
			ptmx = os.NewFile(uintptr(hp.FD), "pty-"+hp.ID)
		}
		sess := newAdoptedPaneSession(hp, ptmx)

		m.mu.Lock()
		if _, dup := m.panes[hp.ID]; dup {
			m.mu.Unlock()
			if ptmx != nil {
				_ = ptmx.Close()
			}
			continue
		}
		m.panes[hp.ID] = sess
		m.order = append(m.order, hp.ID)
		m.mu.Unlock()

		if ptmx == nil {
			sess.leftBefore(hp.Leaving)
		} else {
			sess.expectRepaint()
			go func() {
				if hp.TermState.Keyboard == nil {
					sess.recallKeyboard()
				}
				sess.readLoop(ptmx, m.fireDirty)
			}()
			go sess.reapInherited(m.onSessionExit)
			if hp.PID > 0 {
				// Ask full-screen TUIs (Claude Code, Codex, agy, vim) to repaint cleanly.
				_ = syscall.Kill(-hp.PID, syscall.SIGWINCH)
			}
		}
	}
	return nil
}

func newAdoptedPaneSession(hp HandoffPane, ptmx *os.File) *paneSession {
	cols := max(hp.Cols, 1)
	rows := max(hp.Rows, 1)
	st := hp.TermState
	if st.Cols <= 0 {
		st.Cols = cols
	}
	if st.Rows <= 0 {
		st.Rows = rows
	}
	term := vt.Restore(st)

	alive := hp.Alive && ptmx != nil
	workOut := hp.WorkOutput
	if workOut.IsZero() {
		workOut = hp.LastOutput
	}
	sess := &paneSession{
		id:             hp.ID,
		title:          hp.Title,
		harness:        hp.Harness,
		model:          hp.Model,
		command:        hp.Command,
		cwd:            hp.Cwd,
		taskID:         hp.TaskID,
		laneID:         hp.LaneID,
		projectID:      hp.ProjectID,
		pid:            hp.PID,
		ptmx:           ptmx,
		term:           term,
		alive:          alive,
		exitCode:       hp.ExitCode,
		cols:           cols,
		rows:           rows,
		startedAt:      hp.StartedAt,
		lastOutput:     hp.LastOutput,
		workOutput:     workOut,
		needsInput:     hp.NeedsInput,
		lastStatus:     hp.LastStatus,
		lastTermStatus: hp.LastTermStatus,
		lastScanEp:     hp.LastScanEp,
		agentHooked:    hp.AgentHooked,
		reportsPrompts: hp.ReportsPrompts,
		agentStatus:    hp.AgentStatus,
		agentStatusAt:  hp.AgentStatusAt,
		hasOverrideCmd: hp.HasOverrideCmd,
		hasInitialTask: hp.HasInitialTask,
		told:           hp.Told,
		reading:        newReading(),
		input:          newInputBox(hp.Box, hp.Unsent, hp.Exact),
	}
	sess.input.noteTyped(hp.Typed)
	sess.input.restoreTurn(hp.InTurn, hp.TurnOver, hp.EverSubmitted, hp.SubmittedAt)
	sess.keys.adopt(hp.KeysFor)
	sess.term.SetReplyHandler(sess.replyToPTY)
	return sess
}

func (s *paneSession) reapInherited(onExit func(*paneSession)) {
	s.mu.RLock()
	pid := s.pid
	alive := s.alive
	code := s.exitCode // known if the program ended just before the upgrade
	s.mu.RUnlock()
	if !alive {
		return
	}

	finish := func(code int) {
		s.drainOutput(code)
		s.mu.Lock()
		ptmx := s.detachLocked()
		s.mu.Unlock()
		if ptmx != nil {
			_ = ptmx.Close()
		}
		onExit(s)
	}

	if pid <= 0 {
		<-s.reading.done()
		finish(code)
		return
	}

	var ws syscall.WaitStatus
	for {
		_, err := syscall.Wait4(pid, &ws, 0, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if errors.Is(err, syscall.ECHILD) {
			// Process is not a direct child (e.g., in-process test): watch PTY EOF and PID liveness.
			t := time.NewTicker(50 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-s.reading.done():
					finish(code)
					return
				case <-t.C:
					if kerr := syscall.Kill(pid, 0); errors.Is(kerr, syscall.ESRCH) {
						finish(code)
						return
					}
				}
			}
		}
		code = 0
		if err != nil {
			code = -1
		} else if ws.Exited() {
			code = ws.ExitStatus()
		} else if ws.Signaled() {
			code = 128 + int(ws.Signal())
		}
		finish(code)
		return
	}
}
