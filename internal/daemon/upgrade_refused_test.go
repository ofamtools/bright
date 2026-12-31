package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/mux"
)

// Whatever is wrong with the new binary, the programs in the panes go on, and the owner reads
// why the daemon is the old one.
func TestFailedUpgradeKeepsThePanes(t *testing.T) {
	t.Setenv("MABUCHII_NO_WEB", "1")
	t.Setenv("MABUCHII_NO_EXEC", "1")
	dir, err := os.MkdirTemp("/tmp", "mabuchii-ref-*") // a socket path has to be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	in := func(name string) string { return filepath.Join(dir, name) }
	db, sock, old, good := in("b.db"), in("b.sock"), in("old"), in("good")
	buildBrightBinary(t, old, "v0.3.6", "aaa1111")
	buildBrightBinary(t, good, "v0.3.7", "bbb2222")
	c, err := EnsureRunningWithExe(db, sock, old)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Detach()
	defer func() { // a stop is not sent again, and an upgrade ended the connection of c
		if last, err := Dial(sock); err == nil {
			_ = last.StopDaemon()
			_ = last.Detach()
		}
		waitSocketDown(sock, 5*time.Second)
	}()
	spawn := func(id, command string) int {
		t.Helper()
		if _, err := c.Spawn(mux.SpawnOptions{ID: id, Harness: "shell", Command: command, Cols: 100, Rows: 24}); err != nil {
			t.Fatal(err)
		}
		return waitMarkerInt(t, c, id, "PID=", 4*time.Second)
	}
	pid := spawn("reads", "echo PID=$$; exec cat")
	spawn("ends", "echo PID=$$; read line; exit 7")

	for i, bad := range []struct{ name, program, reason string }{
		{"broken", "\x00\x01 no program", "exec format error"},
		{"exits", "#!/bin/sh\nexit 0\n", "ended without an answer"},
		{"hangs", "#!/bin/sh\nsleep 600\n", "did not answer within 5s"},
		{"older", "#!/bin/sh\necho \"bright: unknown daemon subcommand \\\"$2\\\"\" >&2\nexit 1\n", "older version"},
		// The check is good, but then the file is replaced: only the exec fails.
		{"replaced", "#!/bin/sh\n" + good + " \"$@\"\nprintf broken > \"$0.new\"; chmod 755 \"$0.new\"; mv \"$0.new\" \"$0\"\n", "exec format error"},
	} {
		if err := os.WriteFile(in(bad.name), []byte(bad.program), 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := ExecUpgrade(db, sock, in(bad.name))
		if err == nil || !strings.Contains(err.Error(), bad.reason) || !strings.Contains(err.Error(), "stays on v0.3.6") {
			t.Errorf("%s: the owner reads %v, want %q", bad.name, err, bad.reason)
		}
		st, err := c.Status()
		if err != nil {
			t.Fatalf("%s: %v", bad.name, err)
		}
		if st.Version != "v0.3.6" || !strings.Contains(st.NotUpgraded, bad.reason) || countLivePanes(st) != 2 {
			t.Fatalf("%s: %+v", bad.name, st)
		}
		if err := syscall.Kill(pid, 0); err != nil {
			t.Fatalf("%s: the program of the pane: %v", bad.name, err)
		}
		if err := c.Write("reads", fmt.Appendf(nil, "still %d\n", i)); err != nil {
			t.Fatalf("%s: %v", bad.name, err)
		}
		waitPaneContains(t, c, "reads", fmt.Sprintf("still %d\nstill %d", i, i), 4*time.Second)
	}

	if err := c.Write("ends", []byte("now\n")); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if p, ok := c.Get("ends"); ok && !p.Alive {
			if p.ExitCode != 7 {
				t.Errorf("a program that ended later has exit code %d, want 7", p.ExitCode)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("the pane did not end")
		}
	}

	st, err := ExecUpgrade(db, sock, good)
	if err != nil || st.Version != "v0.3.7" || st.NotUpgraded != "" || countLivePanes(st) != 1 {
		t.Fatalf("a good binary after that: %v, %+v", err, st)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("the program of the pane: %v", err)
	}
	if left, _ := filepath.Glob(in("mabuchii-handoff-*")); len(left) > 0 {
		t.Errorf("left on the disk: %v", left)
	}
}
