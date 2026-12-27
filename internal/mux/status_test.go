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
		return p.Shell == ShellPrompt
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
