package mux

import (
	"cmp"
	"strings"
	"time"
)

const (
	termActiveWindow = 1200 * time.Millisecond
	workActiveWindow = 1200 * time.Millisecond
	workSettleWindow = 2500 * time.Millisecond
	interruptSettle  = 2500 * time.Millisecond
	// steadyGap is shorter than the second between two ticks of a clock, and longer than what
	// lies between two pictures of a spinner.
	steadyGap = 700 * time.Millisecond
)

// SetAgentStatus records a lifecycle status reported by the pane's agent hook
// ("running", "idle", "needs_input"; "done"/"failed" map to "idle", "working" to "running").
func (m *Multiplexer) SetAgentStatus(paneID, status string) {
	if sess, err := m.session(paneID); err == nil {
		sess.setAgentStatus(status)
	}
}

func (s *paneSession) promptTaken() {
	now := time.Now()
	s.mu.Lock()
	s.agentHooked = true
	s.reportsPrompts = true
	s.agentStatus = "running"
	s.agentStatusAt = now
	s.needsInput = false
	s.mu.Unlock()
	s.input.promptTaken()
}

func (s *paneSession) turnEnded() {
	now := time.Now()
	s.mu.Lock()
	s.agentHooked = true
	s.agentStatus = "idle"
	s.agentStatusAt = now
	s.needsInput = false
	s.mu.Unlock()
	s.input.turnEnded()
}

func (s *paneSession) setAgentStatus(raw string) {
	status := normalizeAgentStatus(raw)
	if status == "" {
		return
	}
	now := time.Now()
	s.mu.Lock()
	s.agentHooked = true
	s.agentStatus = status
	s.agentStatusAt = now
	if status != "needs_input" {
		s.needsInput = false
	}
	s.mu.Unlock()
	switch status {
	case "running":
		s.input.noteRunning()
	case "idle":
		s.input.turnEnded()
	}
}

// advanceAgentStatus replaces the status that a caller saw, and reports false if a hook was faster.
func (s *paneSession) advanceAgentStatus(from string, fromAt time.Time, next string, nextAt time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.agentHooked || s.agentStatus != from || !s.agentStatusAt.Equal(fromAt) {
		return false
	}
	s.agentStatus, s.agentStatusAt = next, nextAt
	return true
}

// reportedStatus is what the hooks said last.
func (s *paneSession) reportedStatus() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cmp.Or(s.agentStatus, "idle")
}

// SessionEnded notes that the pane's tool is gone. In a shell another command can follow it, and
// what the tool said last does not hold for that one.
func (m *Multiplexer) SessionEnded(paneID string) {
	if sess, err := m.session(paneID); err == nil {
		sess.turnEnded()
		if sess.isShell() {
			sess.clearAgentHook()
		}
	}
}

func (s *paneSession) clearAgentHook() {
	s.mu.Lock()
	s.agentHooked = false
	s.reportsPrompts = false
	s.agentStatus = ""
	s.agentStatusAt = time.Time{}
	s.mu.Unlock()
}

func (s *paneSession) recordState(info PaneInfo) (changed, notify bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed = info.Status != s.lastStatus
	termChanged := info.TermStatus != s.lastTermStatus
	notify = changed || termChanged || info.Epoch != s.lastScanEp
	s.lastStatus, s.lastTermStatus, s.lastScanEp = info.Status, info.TermStatus, info.Epoch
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

func (s *paneSession) info() PaneInfo {
	s.mu.RLock()
	alive := s.alive
	needsInput := s.needsInput
	repainting := time.Now().Before(s.repaintUntil)
	lastOut := s.lastOutput
	workOut := s.workOutput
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
	altEpoch := s.altEpoch
	agentHooked := s.agentHooked
	reportsPrompts := s.reportsPrompts
	agentStatus := s.agentStatus
	agentStatusAt := s.agentStatusAt
	hasOverrideCmd := s.hasOverrideCmd
	hasInitialTask := s.hasInitialTask
	s.mu.RUnlock()

	now := time.Now()
	termStatus := "quiet"
	if !alive {
		termStatus = "exited"
	} else if now.Sub(lastOut) < termActiveWindow {
		termStatus = "active"
	}

	shell := s.shellState()
	childFront := false
	if alive && pid > 0 {
		if front := s.front(); front != 0 && front != pid {
			childFront = true
		}
	}
	status := s.computeRunStatus(now, alive, needsInput, repainting, lastOut, workOut, harness, command, shell, agentHooked, reportsPrompts, agentStatus, agentStatusAt, hasOverrideCmd, hasInitialTask)

	box, unsent := s.input.export()
	return PaneInfo{
		Box:        box,
		Unsent:     unsent,
		Typed:      s.input.everTyped(),
		ChildFront: childFront,
		AltEpoch:   altEpoch,
		Shell:      shell,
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
		TermStatus: termStatus,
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

func (s *paneSession) computeRunStatus(
	now time.Time,
	alive, needsInput, repainting bool,
	lastOut, workOut time.Time,
	harness, command string,
	shell ShellState,
	agentHooked, reportsPrompts bool,
	agentStatus string,
	agentStatusAt time.Time,
	hasOverrideCmd, hasInitialTask bool,
) string {
	if !alive {
		return "exited"
	}

	// 1. Shell panes (interactive shells vs one-off `sh -c ...` commands).
	if s.isShell() {
		if shell == ShellPrompt {
			// Sitting at the shell prompt: no foreground command is running.
			// Clear any hook state from a child agent that previously ran in this shell.
			if agentHooked {
				s.clearAgentHook()
			}
			return "idle"
		}
		if onlyShell(command) {
			if shell == ShellProgram {
				// A foreground command (or child agent) is running in this interactive shell.
				if agentHooked {
					return s.hookRunStatus(now, needsInput, repainting, reportsPrompts, lastOut, workOut, agentStatus, agentStatusAt)
				}
				if needsInput {
					return "needs_input"
				}
				return "running"
			}
			// Interactive shell without a readable foreground PGID (e.g. unit test without PTY).
			if detectIdlePrompt(s.term.RecentLines(3)) {
				return "idle"
			}
		}
		// Non-interactive shell command (`sh -c ...`): fall back to non-echo work output.
		if needsInput {
			return "needs_input"
		}
		return s.outputRunStatus(now, workOut, repainting, false)
	}

	// 2. Agent panes that have reported lifecycle state via hooks.
	if agentHooked {
		return s.hookRunStatus(now, needsInput, repainting, reportsPrompts, lastOut, workOut, agentStatus, agentStatusAt)
	}

	// 3. Hook-capable interactive agent spawned without an initial prompt and before any
	//    submission: once its input box or idle prompt is visible (and no dialog blocks it),
	//    it is sitting idle awaiting its first prompt — ignore status-line clock repaints.
	if !hasOverrideCmd && !hasInitialTask && hookBackedHarness(harness) && !s.input.hasSubmitted() {
		if (needsInput && !s.hasShownBox()) || s.waitsAtQuestion() {
			return "needs_input"
		}
		if s.hasShownBox() || detectIdlePrompt(s.term.RecentLines(3)) {
			return "idle"
		}
	}

	// 4. Hookless agent / custom CLI (or before first hook arrives): use non-echo work output
	//    so typing in an idle input box never flips idle -> running.
	if needsInput && !s.hasShownBox() {
		return "needs_input"
	}
	return s.outputRunStatus(now, workOut, repainting, true)
}

func (s *paneSession) hookRunStatus(now time.Time, needsInput, repainting, reportsPrompts bool, lastOut, workOut time.Time, agentStatus string, agentStatusAt time.Time) string {
	switch agentStatus {
	case "needs_input":
		// If the user already answered the permission/question dialog and the dialog
		// is no longer on screen, resume running (if mid-turn) or idle.
		if answer := s.input.lastAnswer(); answer.After(agentStatusAt) &&
			lastOut.After(answer) && !needsInput && !s.waitsAtQuestion() {
			next := "idle"
			if s.input.inActiveTurn() {
				next = "running"
			} else if !workOut.After(answer) && now.Sub(answer) < workActiveWindow {
				return "needs_input" // so far only the echo of the answer came
			}
			// The time stays, so that a ctrl+c that was the answer still counts as an interrupt.
			if !s.advanceAgentStatus(agentStatus, agentStatusAt, next, agentStatusAt) {
				return s.reportedStatus()
			}
			if next == "running" {
				return next
			}
			// Nobody said that a turn is on, so only the output tells how long the work goes on.
			s.input.resumeFrom(answer)
			return s.outputRunStatus(now, workOut, repainting, true)
		}
		return "needs_input"

	case "running":
		// A modal permission/trust menu on screen (e.g. for harnesses without PermissionRequest hooks)
		// still surfaces as needs_input until dismissed.
		if s.waitsAtQuestion() {
			return "needs_input"
		}
		// If the user pressed Ctrl+C and the harness did not emit an Interrupt/Stop hook,
		// settle to idle once non-echo output stops and the prompt/input box is back.
		if intr := s.input.lastInterrupt(); !intr.IsZero() && intr.After(agentStatusAt) &&
			now.Sub(intr) >= interruptSettle && now.Sub(workOut) >= interruptSettle &&
			(s.hasShownBox() || detectIdlePrompt(s.term.RecentLines(3))) {
			if !s.advanceAgentStatus(agentStatus, agentStatusAt, "idle", now) {
				return s.reportedStatus()
			}
			s.input.endInterrupted(intr)
			return "idle"
		}
		return "running"

	default: // "idle"
		// An idle agent stays idle regardless of status-line clock repaints or typing echoes,
		// unless a modal menu/question replaces its input box.
		if s.waitsAtQuestion() {
			return "needs_input"
		}
		return s.statusSinceSubmission(now, needsInput, repainting, reportsPrompts, workOut, agentStatusAt)
	}
}

// statusSinceSubmission is for a pane whose tool last said that it is idle. Not every tool says
// when a turn begins, and none says it for a command such as /compact. So after a prompt went in,
// the output tells whether it works, until the tool speaks again.
func (s *paneSession) statusSinceSubmission(now time.Time, needsInput, repainting, reportsPrompts bool, workOut, idleAt time.Time) string {
	sent := s.input.lastSubmission()
	if !sent.After(idleAt) || !workOut.After(sent) {
		return "idle"
	}
	if needsInput && !s.hasShownBox() {
		return "needs_input"
	}
	// This tool reports its prompts and did not report this one: it was a command of the tool.
	// Once the steady output of that ends, what follows is only the clock in the status line.
	if reportsPrompts && now.Sub(sent) >= workSettleWindow && now.Sub(workOut) >= steadyGap {
		if !s.advanceAgentStatus("idle", idleAt, "idle", sent) {
			return s.reportedStatus()
		}
		return "idle"
	}
	return s.outputRunStatus(now, workOut, repainting, true)
}

func (s *paneSession) outputRunStatus(now, workOut time.Time, repainting, checkQuestion bool) string {
	since := now.Sub(workOut)
	if since < workActiveWindow {
		return "running"
	}
	if since < workSettleWindow && !repainting && !detectIdlePrompt(s.term.RecentLines(3)) {
		return "running"
	}
	if checkQuestion && s.waitsAtQuestion() {
		return "needs_input"
	}
	return "idle"
}

func hookBackedHarness(harness string) bool {
	switch strings.ToLower(strings.TrimSpace(harness)) {
	case "claude", "codex", "antigravity", "agy", "gemini":
		return true
	}
	return false
}

func normalizeAgentStatus(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "running", "working":
		return "running"
	case "idle", "done", "failed":
		return "idle"
	case "needs_input":
		return "needs_input"
	default:
		return ""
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
