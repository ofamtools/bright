package mux

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// slowReader holds up the read loop of each pane at its first output, as a busy machine does.
func slowReader(m *Multiplexer) {
	var seen sync.Map
	m.SetDirtyCallback(func(id string) {
		if text, _ := m.SnapshotText(id); strings.TrimSpace(text) == "" {
			return // the start of the pane, not output
		}
		if _, again := seen.LoadOrStore(id, true); !again {
			time.Sleep(time.Second)
		}
	})
}

// wantLastWords looks once: who sees a pane exited has to see all of its output.
func wantLastWords(t *testing.T, m *Multiplexer, id string) {
	t.Helper()
	eventually(t, "exit of "+id, exited(m, id))
	if text := screenText(t, m, id); !strings.Contains(text, "last words") {
		t.Errorf("%s ended without its last words:\n%s", id, strings.TrimSpace(text))
	}
	if info, _ := m.Get(id); info.ExitCode != 7 {
		t.Errorf("exit code of %s = %d, want 7", id, info.ExitCode)
	}
}

func TestExitedPaneShowsAllItsOutput(t *testing.T) {
	m := newMux(t)
	slowReader(m)
	var ids []string
	for i := range 30 {
		for name, command := range map[string]string{
			"short": "echo last words; exit 7",
			"later": "echo first; sleep 0.1; echo last words; exit 7",
			"long":  "i=0; while [ $i -lt 400 ]; do echo line $i; i=$((i+1)); done; echo last words; exit 7",
		} {
			id := fmt.Sprintf("%s-%d", name, i)
			spawn(t, m, id, command)
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		wantLastWords(t, m, id)
	}
}

func TestAdoptedPaneShowsAllItsOutput(t *testing.T) {
	m := newMux(t)
	slowReader(m)
	cmd := exec.Command("sh", "-c", "echo first; sleep 0.3; echo last words; exit 7")
	file, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := dupInheritFD(file)
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if err := m.AdoptFromUpgrade([]HandoffPane{{ID: "adopted", FD: fd, PID: cmd.Process.Pid, Alive: true, Cols: 80, Rows: 20}}); err != nil {
		t.Fatal(err)
	}
	wantLastWords(t, m, "adopted")
}

// On a Mac a program does not end before its terminal was read, and its end cuts its children
// off from the terminal. On Linux neither is so, and a pipe is like that everywhere.
func TestOutputLeftAtTheExitIsRead(t *testing.T) {
	for _, c := range []struct {
		name, command string
		least, most   time.Duration
	}{
		{"nobody else", "echo last words; exit 7", 0, quietAfterExit + 4*time.Second},
		{"quiet child", "sleep 60 & echo last words; exit 7", quietAfterExit - 25*time.Millisecond, longestDrain},
		{"writing child", `(if command -v perl >/dev/null 2>&1; then exec perl -e '$|=1; while(1){print "last words\n"; select(undef,undef,undef,0.01)}'; else while :; do echo last words; sleep 0.01; done; fi) & exit 7`, longestDrain - 100*time.Millisecond, longestDrain + 5*time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newMux(t)
			out, in, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", c.command)
			cmd.Stdout = in
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
			_ = in.Close()
			sess := newPaneSession(SpawnOptions{ID: "p", Cols: 80, Rows: 20}, c.command, cmd, out, "")
			m.mu.Lock()
			m.panes["p"] = sess
			m.mu.Unlock()
			start := time.Now()
			go sess.waitLoop(m.onSessionExit)
			time.Sleep(200 * time.Millisecond) // the read loop does not get to run before the end
			go sess.readLoop(out, m.fireDirty)
			wantLastWords(t, m, "p")
			if took := time.Since(start); took < c.least || took > c.most {
				t.Errorf("the pane ended after %v, want %v to %v", took, c.least, c.most)
			}
		})
	}
}

// A child that holds the terminal open must not keep the pane alive, and closing the pane
// still ends it.
func TestChildWithTheTerminalDoesNotKeepThePaneAlive(t *testing.T) {
	for name, child := range map[string]string{
		"quiet":   "sleep 60",
		"writing": "while :; do echo more; sleep 0.01; done",
	} {
		t.Run(name, func(t *testing.T) {
			m := newMux(t)
			file := filepath.Join(t.TempDir(), "pid")
			start := time.Now()
			spawn(t, m, "parent", "trap '' HUP; ("+child+") & echo $! >'"+file+"'; exit 7")
			eventually(t, "exit", exited(m, "parent"))
			if took := time.Since(start); took > longestDrain+3*time.Second {
				t.Errorf("the pane counted as alive for %v", took)
			}
			text, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(text)))
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Close("parent"); err != nil {
				t.Fatal(err)
			}
			eventually(t, "end of the child", func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
		})
	}
}
