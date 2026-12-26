package mux

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const shiftEnter = "\x1b[57414;2u" // as Ghostty sends it

func waitForText(t *testing.T, m *Multiplexer, id, want string) {
	t.Helper()
	var text string
	for range 100 {
		if text, _ = m.SnapshotText(id); strings.Contains(text, want) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no %q in:\n%s", want, text)
}

// The shell must not get the keys that a program asked for and died without taking back.
func TestShellNeverGetsTheKeysOfADeadProgram(t *testing.T) {
	m := New(nil)
	defer m.StopAll()
	pane, err := m.Spawn(SpawnOptions{ID: "p", Harness: "shell", Command: "/bin/bash --norc --noprofile -i"})
	if err != nil {
		t.Fatal(err)
	}
	press := func(keys string) {
		t.Helper()
		if err := m.WriteKeys(pane.ID, []byte(keys)); err != nil {
			t.Fatal(err)
		}
	}
	press(`bash -c 'printf "\033[>5uready\n"; stty raw; exec cat -v'` + "\r")
	waitForText(t, m, pane.ID, "\nready")
	press("one" + shiftEnter + "two\x1b[200~a\x1bb\x1b[201~")
	waitForText(t, m, pane.ID, "one^[[13;2utwo^[[200~a^[b^[[201~")
	if info, _ := m.Get(pane.ID); info.Box != BoxTyped {
		t.Fatalf("shift+enter made the box %s", info.Box)
	}

	sess, _ := m.session(pane.ID)
	if err := syscall.Kill(-sess.front(), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if sess.front() == sess.programPID() {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	press("stty sane; echo so$((40+2))" + shiftEnter)
	waitForText(t, m, pane.ID, "so42")
}

// A program does not ask again after an upgrade from a Bright that kept no record.
func TestKeyboardOfAPaneFromAnOlderBright(t *testing.T) {
	claude := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\nstty raw\necho ready\ncat -v\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := New(nil)
	pane, err := old.Spawn(SpawnOptions{ID: "p", Harness: "shell", Command: claude})
	if err != nil {
		t.Fatal(err)
	}
	waitForText(t, old, pane.ID, "ready")
	old.StopMonitorOnly()
	handed, files, err := old.ExportForUpgrade()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	defer old.StopAll()
	handed[0].TermState.Keyboard = nil

	m := New(nil)
	defer m.StopAll()
	if err := m.AdoptFromUpgrade(handed); err != nil {
		t.Fatal(err)
	}
	sess, _ := m.session(pane.ID)
	for range 100 {
		if kitty, _, _ := sess.term.Keyboard(); kitty != 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st := sess.term.ExportState(); st.Keyboard == nil || len(st.Keyboard.Main) != 1 || st.Keyboard.Main[0] != knownKeyboards["claude"].Main[0] {
		t.Fatalf("the keyboard is %+v", st.Keyboard)
	}
}
