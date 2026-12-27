package mux

import (
	"testing"
	"time"
)

func TestShellPaneAtPromptNeverTriggersNeedsInput(t *testing.T) {
	sess := newPaneSession(SpawnOptions{ID: "pane-sh", Harness: "shell"}, "zsh -l", nil, nil, "")
	_, _ = sess.term.Write([]byte("Do you want to continue? [y/n]\r\nuser@host ~/proj %\r\n"))
	sess.noteOutput([]byte("Do you want to continue? [y/n]\nuser@host ~/proj %\n"))
	// Simulate elapsed time past the 2.5s running window so info() settles.
	sess.mu.Lock()
	sess.lastOutput = time.Now().UTC().Add(-5 * time.Second)
	sess.mu.Unlock()

	if info := sess.info(); info.Status == "needs_input" {
		t.Fatalf("interactive shell pane at prompt status = %q, want idle", info.Status)
	}
	if sess.asking() {
		t.Fatal("interactive shell pane at prompt reported asking=true")
	}

	// Agent pane with the same prompt output still transitions to needs_input.
	agent := newPaneSession(SpawnOptions{ID: "pane-ag", Harness: "claude"}, "claude", nil, nil, "")
	agent.noteOutput([]byte("Do you want to continue? [y/n]\n"))
	if info := agent.info(); info.Status != "needs_input" {
		t.Fatalf("agent pane status = %q, want needs_input", info.Status)
	}
}
