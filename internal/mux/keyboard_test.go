package mux

import (
	"errors"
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
	press("one" + shiftEnter + "two")
	waitForText(t, m, pane.ID, "one^[[13;2utwo")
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

// A program does not ask again after an upgrade from a Bright that kept no record. Not every
// shell gives its place to the last command, so the program can be a child of the one in front.
func TestKeyboardOfAPaneFromAnOlderBright(t *testing.T) {
	claude := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\nstty raw\necho ready\ncat -v\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{claude, claude + "; true"} {
		old := New(nil)
		pane, err := old.Spawn(SpawnOptions{ID: "p", Harness: "shell", Command: command})
		if err != nil {
			t.Fatal(err)
		}
		defer old.StopAll()
		waitForText(t, old, pane.ID, "ready")
		old.StopMonitorOnly()
		handed, files, err := old.ExportForUpgrade()
		if err != nil {
			t.Fatal(err)
		}
		// The exec of an upgrade gives the new Bright descriptors of its own. Here both are one
		// process, and a number that both close can be that of another file by then.
		handed[0].FD, err = dupInheritFD(files[0])
		if err := errors.Join(err, files[0].Close()); err != nil {
			t.Fatal(err)
		}
		handed[0].TermState.Keyboard = nil
		m := New(nil)
		defer m.StopAll()
		if err := m.AdoptFromUpgrade(handed); err != nil {
			t.Fatal(err)
		}
		sess, _ := m.session(pane.ID)
		kitty := 0
		for end := time.Now().Add(5 * time.Second); kitty == 0 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			kitty, _, _ = sess.term.Keyboard()
		}
		if kitty != 5 {
			t.Errorf("%q has the keyboard %d after the upgrade", command, kitty)
		}
	}
}

func TestKnownProgramIsNeverAnArgument(t *testing.T) {
	for _, tc := range []struct{ processes, want string }{
		{"7 claude --resume", "claude"},
		{"7 /bin/sh /usr/local/bin/claude", "claude"},
		{"7 node --no-warnings --enable-source-maps /opt/bin/codex -m x", "codex"},
		{"  7 sh -c /opt/bin/claude\n  7 /bin/sh /opt/bin/claude\n  7 cat -v", "claude"},
		{"7 sh -c claude", ""},
		{"7 cat claude", ""},
		{"7 grep claude /tmp/claude", ""},
		{"7 bash /tmp/run.sh claude", ""},
		{"7 node -r claude x.js", ""},
		{"8 claude\n7 -zsh\n77 nvim", ""},
	} {
		if got := knownProgram(tc.processes, 7); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.processes, got, tc.want)
		}
	}
}
