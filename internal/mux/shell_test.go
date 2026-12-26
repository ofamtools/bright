package mux

import (
	"testing"
	"time"
)

// A shell that shows the conversation of an agent asks nothing itself.
func TestShellThatShowsAQuestionTakesTextAndSeesRecalledLines(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	m := New(nil)
	defer m.StopAll()
	info, err := m.Spawn(SpawnOptions{Title: "sh", Harness: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				text, _ := m.SnapshotText(info.ID)
				t.Fatalf("never %s:\n%s", what, text)
			}
		}
	}
	shell := func(want ShellState) func() bool {
		return func() bool { p, _ := m.Get(info.ID); return p.Shell == want }
	}
	until("at the prompt", shell(ShellPrompt))
	sess, _ := m.session(info.ID)
	if err := m.Write(info.ID, []byte("printf ' ❯ 1. Yes\\n   2. No\\n'\r")); err != nil {
		t.Fatal(err)
	}
	until("ready with the question on screen", func() bool { return sess.questionShown() && m.Ready(info.ID) })
	empty, _ := m.SnapshotText(info.ID)
	if err := m.Write(info.ID, []byte("\x1b[A")); err != nil {
		t.Fatal(err)
	}
	if m.BoxEmpty(info.ID) {
		t.Fatal("a recalled line counts as empty")
	}
	until("showing the recalled line", func() bool { text, _ := m.SnapshotText(info.ID); return text != empty })
	before, _ := m.SnapshotText(info.ID)
	_ = m.Write(info.ID, []byte{0x03})
	// The terminal throws away what is typed until the shell has handled the ctrl+c.
	until("at a new prompt", func() bool { text, _ := m.SnapshotText(info.ID); return text != before })
	_ = m.Write(info.ID, []byte("sleep 5\r"))
	until("a program", shell(ShellProgram))
}
