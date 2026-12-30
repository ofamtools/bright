package mux

import (
	"strings"
	"testing"
	"time"
)

func TestIdleHookedAgentIgnoresPeriodicPTYRepaintsAndTracksTermStatus(t *testing.T) {
	sess := newPaneSession(SpawnOptions{ID: "pane-codex", Harness: "codex"}, "codex", nil, nil, "")
	sess.promptTaken()
	if info := sess.info(); info.Status != "running" {
		t.Fatalf("after promptTaken: status = %q, want running", info.Status)
	}

	sess.turnEnded()
	if info := sess.info(); info.Status != "idle" {
		t.Fatalf("after turnEnded: status = %q, want idle", info.Status)
	}

	// Simulate an idle TUI agent clock repainting its status bar every second.
	_, _ = sess.term.Write([]byte("› \r\n12:34:56 · 80% context left\r\n"))
	sess.noteOutput([]byte("12:34:56 · 80% context left\r\n"))
	info := sess.info()
	if info.Status != "idle" {
		t.Fatalf("idle hooked agent status after clock repaint = %q, want idle", info.Status)
	}
	if info.TermStatus != "active" {
		t.Fatalf("termStatus right after PTY repaint = %q, want active", info.TermStatus)
	}

	// Simulate typing before submit into the idle agent's input box.
	sess.input.feed([]byte("draft prompt"), time.Now(), scene{dialog: func() bool { return false }})
	sess.noteOutput([]byte("draft prompt"))
	info = sess.info()
	if info.Status != "idle" {
		t.Fatalf("idle hooked agent status while typing = %q, want idle", info.Status)
	}
	if info.TermStatus != "active" {
		t.Fatalf("termStatus while typing = %q, want active", info.TermStatus)
	}

	// Once PTY output ages past termActiveWindow, termStatus settles to quiet while runStatus stays idle.
	sess.mu.Lock()
	sess.lastOutput = time.Now().UTC().Add(-2 * time.Second)
	sess.mu.Unlock()
	info = sess.info()
	if info.Status != "idle" || info.TermStatus != "quiet" {
		t.Fatalf("settled idle pane = status:%q termStatus:%q, want idle/quiet", info.Status, info.TermStatus)
	}
}

func TestFreshHookBackedAgentAtInputBoxStaysIdleAcrossClockRepaints(t *testing.T) {
	sess := newPaneSession(SpawnOptions{ID: "pane-fresh", Harness: "codex"}, "codex", nil, nil, "")
	rule := strings.Repeat("─", 40) + "\r\n"
	_, _ = sess.term.Write([]byte(rule + "› \r\n" + rule + "12:00:01 · ready\r\n"))
	sess.noteOutput([]byte("12:00:01 · ready\r\n"))

	info := sess.info()
	if info.Status != "idle" {
		t.Fatalf("fresh hook-backed agent at input box status = %q, want idle", info.Status)
	}
	if info.TermStatus != "active" {
		t.Fatalf("fresh hook-backed agent termStatus = %q, want active", info.TermStatus)
	}
}

func TestTypingInIdleHooklessAgentDoesNotFlipToRunning(t *testing.T) {
	sess := newPaneSession(SpawnOptions{ID: "pane-omp", Harness: "omp"}, "omp", nil, nil, "")
	past := time.Now().UTC().Add(-5 * time.Second)
	sess.mu.Lock()
	sess.lastOutput = past
	sess.workOutput = past
	sess.mu.Unlock()

	if info := sess.info(); info.Status != "idle" || info.TermStatus != "quiet" {
		t.Fatalf("initial settled omp pane = status:%q termStatus:%q, want idle/quiet", info.Status, info.TermStatus)
	}

	// User types characters without pressing Enter; PTY echoes them immediately.
	sess.input.feed([]byte("explain this"), time.Now(), scene{dialog: func() bool { return false }})
	sess.noteOutput([]byte("explain this"))

	info := sess.info()
	if info.Status != "idle" {
		t.Fatalf("hookless agent status while typing = %q, want idle", info.Status)
	}
	if info.TermStatus != "active" {
		t.Fatalf("hookless agent termStatus while typing = %q, want active", info.TermStatus)
	}

	// Once the user submits with Enter, output from the program counts as running work.
	sess.input.feed([]byte("\r"), time.Now(), scene{dialog: func() bool { return false }})
	sess.noteOutput([]byte("Thinking...\r\n"))
	if info := sess.info(); info.Status != "running" {
		t.Fatalf("hookless agent status after Enter + response = %q, want running", info.Status)
	}
}

func TestHookNeedsInputResumesRunningWhenDialogAnswered(t *testing.T) {
	sess := newPaneSession(SpawnOptions{ID: "pane-perm", Harness: "claude"}, "claude", nil, nil, "")
	sess.promptTaken()
	sess.setAgentStatus("needs_input")
	if info := sess.info(); info.Status != "needs_input" {
		t.Fatalf("after PermissionRequest: status = %q, want needs_input", info.Status)
	}

	// Simulate user answering the permission dialog and tool resuming work.
	time.Sleep(5 * time.Millisecond)
	sess.input.feed([]byte("\r"), time.Now(), scene{dialog: func() bool { return true }})
	time.Sleep(5 * time.Millisecond)
	sess.noteOutput([]byte("Running tool...\r\n"))

	if info := sess.info(); info.Status != "running" {
		t.Fatalf("after answering permission dialog mid-turn: status = %q, want running", info.Status)
	}
}

func TestInteractiveShellTypingStaysIdleAndCommandRuns(t *testing.T) {
	m := newMux(t)
	spec := HarnessSpec{ID: "shell", Title: "Interactive Shell", Binary: "sh"}
	info, err := m.Spawn(SpawnOptions{
		ID:          "pane-sh-split",
		Title:       "sh",
		Harness:     "shell",
		HarnessSpec: &spec,
		Env:         []string{"PS1=$ "},
	})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "shell at prompt", func() bool {
		p, _ := m.Get(info.ID)
		text, _ := m.SnapshotText(info.ID) // before the prompt is drawn, ctrl+c would end the shell
		return p.Shell == ShellPrompt && strings.Contains(text, "$")
	})

	// Typing at the shell prompt makes termStatus active but keeps runStatus idle.
	if err := m.Write(info.ID, []byte("echo hello")); err != nil {
		t.Fatal(err)
	}
	waitText(t, m, info.ID, "echo hello")
	p, _ := m.Get(info.ID)
	if p.Status != "idle" {
		t.Fatalf("typing at shell prompt: status = %q, want idle", p.Status)
	}
	if p.TermStatus != "active" {
		t.Fatalf("typing at shell prompt: termStatus = %q, want active", p.TermStatus)
	}

	// Clear line and run a real foreground command: runStatus becomes running.
	if err := m.Write(info.ID, []byte{0x03}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	if err := m.Write(info.ID, []byte("sleep 5\r")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "shell running foreground command", func() bool {
		cur, _ := m.Get(info.ID)
		return cur.Shell == ShellProgram && cur.Status == "running"
	})
}

func TestHandoffPreservesHookedAgentState(t *testing.T) {
	sess := newPaneSession(SpawnOptions{ID: "pane-ho", Harness: "codex"}, "codex", nil, nil, "")
	sess.promptTaken()
	sess.turnEnded()
	hp, keep, err := sess.exportForUpgrade()
	if err != nil {
		t.Fatalf("exportForUpgrade: %v", err)
	}
	if keep != nil {
		_ = keep.Close()
	}
	adopted := newAdoptedPaneSession(hp, nil)
	adopted.mu.Lock()
	adopted.alive = true
	adopted.mu.Unlock()
	adopted.noteOutput([]byte("12:00:05 status bar repaint\r\n"))

	if info := adopted.info(); info.Status != "idle" || info.TermStatus != "active" {
		t.Fatalf("adopted idle hooked pane after repaint = status:%q termStatus:%q, want idle/active", info.Status, info.TermStatus)
	}
}

var noDialog = scene{dialog: func() bool { return false }}

// ago moves all that a pane remembers into the past, as if the time had gone by.
func (s *paneSession) ago(d time.Duration) {
	s.mu.Lock()
	for _, at := range []*time.Time{&s.lastOutput, &s.workOutput, &s.agentStatusAt} {
		*at = at.Add(-d)
	}
	s.mu.Unlock()
	s.input.ago(d)
}

func (b *inputBox) ago(d time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, at := range []*time.Time{&b.lastKey, &b.submittedAt, &b.answeredAt, &b.passiveAt, &b.own, &b.interruptedAt} {
		if !at.IsZero() {
			*at = at.Add(-d)
		}
	}
}

func wantStatus(t *testing.T, s *paneSession, when, want string) {
	t.Helper()
	if got := s.info().Status; got != want {
		t.Fatalf("%s: status = %q, want %q", when, got, want)
	}
}

// Codex with only its notify program, or `bright agent event`, says when a turn ends and never
// when one begins.
func TestToolThatOnlyReportsTheEndRunsAgainAfterAPrompt(t *testing.T) {
	sess := newPaneSession(SpawnOptions{ID: "p", Harness: "codex"}, "codex", nil, nil, "")
	sess.setAgentStatus("done")
	sess.ago(5 * time.Second)
	sess.noteOutput([]byte("12:00:01"))
	wantStatus(t, sess, "clock", "idle")
	sess.input.feed([]byte("\r"), time.Now(), noDialog)
	sess.noteOutput([]byte("12:00:02"))
	wantStatus(t, sess, "enter in an empty box", "idle")
	sess.input.feed([]byte("next"), time.Now(), noDialog)
	sess.ago(3 * time.Second)
	wantStatus(t, sess, "typed, not sent", "idle")

	sess.input.feed([]byte("\r"), time.Now(), noDialog)
	sess.noteOutput([]byte("Working"))
	wantStatus(t, sess, "sent", "running")
	if sess.ready() {
		t.Fatal("a message would go to an agent that works")
	}
	sess.ago(10 * time.Second) // a long silent thought, then more
	wantStatus(t, sess, "silent", "idle")
	sess.noteOutput([]byte("more"))
	wantStatus(t, sess, "goes on", "running")

	hp, _, err := sess.exportForUpgrade()
	if err != nil {
		t.Fatal(err)
	}
	adopted := newAdoptedPaneSession(hp, nil)
	adopted.mu.Lock()
	adopted.alive = true
	adopted.mu.Unlock()
	wantStatus(t, adopted, "after an upgrade", "running")

	sess.setAgentStatus("done")
	sess.noteOutput([]byte("12:00:20"))
	wantStatus(t, sess, "done again", "idle")
}

func TestCommandOfAToolThatReportsPromptsRunsUntilItsOutputEnds(t *testing.T) {
	sess := newPaneSession(SpawnOptions{ID: "p", Harness: "claude"}, "claude", nil, nil, "")
	sess.promptTaken()
	sess.turnEnded()
	sess.ago(time.Minute)
	sess.input.feed([]byte("/compact"), time.Now(), noDialog)
	sess.input.feed([]byte("\r"), time.Now(), noDialog)
	sess.noteOutput([]byte("Compacting"))
	wantStatus(t, sess, "command sent", "running")
	sess.ago(5 * time.Second)
	sess.noteOutput([]byte("Compacting"))
	wantStatus(t, sess, "command goes on", "running")
	sess.ago(900 * time.Millisecond)
	wantStatus(t, sess, "command over", "idle")
	sess.noteOutput([]byte("12:00:01"))
	wantStatus(t, sess, "clock after the command", "idle")
}

func TestTypingAndScrollingDoNotHideThatAHooklessAgentWorks(t *testing.T) {
	const scroll, focus = "\x1b[<64;10;5M", "\x1b[I"
	for _, keys := range []string{"next prompt", scroll, focus} {
		sess := newPaneSession(SpawnOptions{ID: "p", Harness: "omp"}, "omp", nil, nil, "")
		sess.ago(10 * time.Second)
		sess.noteOutput([]byte("streams"))
		for range 10 {
			sess.ago(300 * time.Millisecond)
			sess.input.feed([]byte(keys), time.Now(), noDialog)
			sess.noteOutput([]byte("streams"))
		}
		wantStatus(t, sess, "at work", "running")

		sess.ago(10 * time.Second)
		sess.input.feed([]byte(keys), time.Now(), noDialog)
		sess.noteOutput([]byte("redraw"))
		wantStatus(t, sess, "at rest", "idle")
	}
}

func TestOnlyAnAnswerEndsNeedsInput(t *testing.T) {
	sess := newPaneSession(SpawnOptions{ID: "p", Harness: "claude"}, "claude", nil, nil, "")
	sess.promptTaken()
	sess.setAgentStatus("needs_input")
	for _, keys := range []string{"\x1b[I", "\x1b[O", "\x1b[<64;10;5M", "\x1b[<0;10;5m", "\x1b[B"} {
		sess.ago(time.Second)
		sess.input.feed([]byte(keys), time.Now(), noDialog)
		sess.noteOutput([]byte("12:00:01"))
		wantStatus(t, sess, "no answer", "needs_input")
	}
	sess.ago(time.Second)
	sess.input.feed([]byte("y"), time.Now(), noDialog)
	sess.noteOutput([]byte("Running tool"))
	wantStatus(t, sess, "answered", "running")

	// ctrl+c is an answer too, but it ends the turn.
	sess.setAgentStatus("needs_input")
	sess.ago(time.Second)
	sess.input.feed([]byte{0x03}, time.Now(), noDialog)
	_, _ = sess.term.Write([]byte("› \r\n"))
	sess.noteOutput([]byte("› "))
	wantStatus(t, sess, "just interrupted", "running")
	sess.ago(5 * time.Second)
	wantStatus(t, sess, "interrupted", "idle")
}

func TestInterruptDoesNotEndTheTurnThatBeganMeanwhile(t *testing.T) {
	sess := newPaneSession(SpawnOptions{ID: "p", Harness: "claude"}, "claude", nil, nil, "")
	sess.promptTaken()
	sess.ago(10 * time.Second)
	seen := sess.agentStatusAt
	sess.input.feed([]byte{0x03}, time.Now(), noDialog)
	intr := sess.input.lastInterrupt()
	sess.promptTaken()
	if sess.advanceAgentStatus("running", seen, "idle", time.Now()) {
		t.Fatal("the interrupt of the turn before replaced the status of the new one")
	}
	sess.input.endInterrupted(intr)
	if !sess.input.inActiveTurn() {
		t.Fatal("the interrupt of the turn before ended the new one")
	}
}

func TestNextCommandOfAShellIsNotIdleAfterItsAgentEnded(t *testing.T) {
	m := newMux(t)
	spec := HarnessSpec{ID: "shell", Title: "Shell", Binary: "sh"}
	info, err := m.Spawn(SpawnOptions{ID: "p", Harness: "shell", HarnessSpec: &spec, Env: []string{"PS1=$ "}})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "prompt", func() bool { p, _ := m.Get(info.ID); return p.Shell == ShellPrompt })
	if err := m.Write(info.ID, []byte("sleep 5\r")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "program", func() bool { p, _ := m.Get(info.ID); return p.Shell == ShellProgram })
	m.PromptTaken(info.ID)
	m.TurnEnded(info.ID)
	if p, _ := m.Get(info.ID); p.Status != "idle" {
		t.Fatalf("agent in a shell after its turn: %s", p.Status)
	}
	m.SessionEnded(info.ID)
	if p, _ := m.Get(info.ID); p.Status != "running" {
		t.Fatalf("command after the agent: %s", p.Status)
	}
}

func TestAgentOutputWithQuestionTextDoesNotMarkNeedsInputWhileBoxIsVisible(t *testing.T) {
	sess := newPaneSession(SpawnOptions{ID: "p", Harness: "antigravity"}, "antigravity", nil, nil, "")
	sess.setAgentStatus("idle")
	sess.ago(10 * time.Second)
	_, _ = sess.term.Write([]byte("────────────────────\r\n> \r\n────────────────────\r\n"))
	sess.input.feed([]byte("check status\r"), time.Now(), noDialog)
	sess.noteOutput([]byte("strings.Contains(s, \"[y/n]\") || strings.Contains(s, \"press enter to\")"))
	wantStatus(t, sess, "agent working with input box visible", "running")
}
