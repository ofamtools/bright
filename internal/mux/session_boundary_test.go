package mux

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Contract for task-3225cf4e (AC-4). Locked in step 2: do not edit.
//
// Moving pane state behind paneSession methods must not change what a Multiplexer
// does. Real PTYs are driven through exported methods only. Run with -race: every test
// passes before the refactor except TestResizeDuringStopIsRaceFree, which is red under
// -race because Resize uses the PTY after releasing the lock that guards its closing.
// The static red test is archtest.TestRepositoryKeepsPrivateFieldsPrivate.

// eventually polls because PTY output and process exit are asynchronous.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func spawn(t *testing.T, m *Multiplexer, id, command string) PaneInfo {
	t.Helper()
	info, err := m.Spawn(SpawnOptions{ID: id, Title: "Pane " + id, Command: command, TaskID: "task-1", Cwd: t.TempDir(), Cols: 80, Rows: 20})
	if err != nil {
		t.Fatalf("spawn %s: %v", id, err)
	}
	return info
}

func newMux(t *testing.T) *Multiplexer {
	t.Helper()
	m := New(nil)
	t.Cleanup(m.StopAll)
	return m
}

func screenText(t *testing.T, m *Multiplexer, id string) string {
	t.Helper()
	txt, err := m.SnapshotText(id)
	if err != nil {
		t.Fatalf("snapshot %s: %v", id, err)
	}
	return txt
}

func waitText(t *testing.T, m *Multiplexer, id, want string) {
	t.Helper()
	eventually(t, fmt.Sprintf("%q on the screen", want), func() bool { return strings.Contains(screenText(t, m, id), want) })
}

func exited(m *Multiplexer, id string) func() bool {
	return func() bool {
		info, ok := m.Get(id)
		return ok && !info.Alive && info.Status == "exited"
	}
}

func TestPaneIsUsableBeforeItsFirstByte(t *testing.T) {
	m := newMux(t)
	info := spawn(t, m, "quiet", "sleep 30")
	if !info.Alive || info.Status != "running" || info.ID != "quiet" || info.Title != "Pane quiet" ||
		info.TaskID != "task-1" || info.Cols != 80 || info.Rows != 20 || info.StartedAt.IsZero() {
		t.Errorf("spawn returned %+v", info)
	}
	snap, err := m.SnapshotCells("quiet", nil)
	if err != nil || snap.Cols != 80 || snap.Rows != 20 || len(snap.Cells) != 80*20 {
		t.Errorf("snapshot is %dx%d with %d cells, err=%v", snap.Cols, snap.Rows, len(snap.Cells), err)
	}
	if txt := screenText(t, m, "quiet"); strings.TrimSpace(txt) != "" {
		t.Errorf("a silent pane shows %q", txt)
	}
}

func TestPaneInputReachesTheProcess(t *testing.T) {
	m := newMux(t)
	spawn(t, m, "echo", `stty -echo; echo ready; while read -r l; do echo "got:$l"; done`)
	waitText(t, m, "echo", "ready")
	if err := m.Write("echo", []byte("raw\r")); err != nil {
		t.Fatal(err)
	}
	waitText(t, m, "echo", "got:raw")
	if err := m.SendLine("echo", "line", true); err != nil {
		t.Fatal(err)
	}
	waitText(t, m, "echo", "got:line")

	lines, err := m.RecentLines("echo", 2)
	if err != nil || len(lines) != 2 || lines[0] != "got:raw" || lines[1] != "got:line" {
		t.Errorf("recent lines = %q, err=%v", lines, err)
	}
	snap, err := m.SnapshotCells("echo", nil)
	if err != nil {
		t.Fatal(err)
	}
	var row strings.Builder
	for _, c := range snap.Cells[:len("ready")] {
		row.WriteRune(c.Rune)
	}
	if row.String() != "ready" {
		t.Errorf("first row starts with %q", row.String())
	}
}

func TestPaneAnswersTerminalQueries(t *testing.T) {
	m := newMux(t)
	// The program asks for the cursor position and prints the six reply bytes.
	spawn(t, m, "dsr", `stty raw -echo; printf '\033[6n'; r=$(dd bs=1 count=6 2>/dev/null | od -An -tx1 | tr -d ' \n'); echo "reply=$r"; sleep 30`)
	waitText(t, m, "dsr", "reply=1b5b313b3152")
}

func TestResizeReachesGridAndKernel(t *testing.T) {
	m := newMux(t)
	spawn(t, m, "size", `stty -echo; echo ready; while read -r l; do echo "$l=$(stty size)"; done`)
	waitText(t, m, "size", "ready")
	check := func(tag string, cols, rows int) {
		t.Helper()
		info, _ := m.Get("size")
		snap, err := m.SnapshotCells("size", nil)
		if err != nil || info.Cols != cols || info.Rows != rows || snap.Cols != cols || snap.Rows != rows {
			t.Errorf("%s: info %dx%d, grid %dx%d, want %dx%d, err=%v", tag, info.Cols, info.Rows, snap.Cols, snap.Rows, cols, rows, err)
		}
		if err := m.Write("size", []byte(tag+"\r")); err != nil {
			t.Fatal(err)
		}
		waitText(t, m, "size", fmt.Sprintf("%s=%d %d", tag, rows, cols))
	}
	resize := func(cols, rows int) {
		t.Helper()
		if err := m.Resize("size", cols, rows); err != nil {
			t.Fatalf("resize %dx%d: %v", cols, rows, err)
		}
	}
	resize(100, 30)
	check("grown", 100, 30)
	resize(100, 30)
	check("same", 100, 30)
	resize(9, 30)
	resize(100, 3)
	check("toosmall", 100, 30)
	resize(10, 4)
	info, _ := m.Get("size")
	if info.Cols != 10 || info.Rows != 4 {
		t.Errorf("10x4 is the smallest size, got %dx%d", info.Cols, info.Rows)
	}
}

func TestPaneStateChangesAreReported(t *testing.T) {
	m := newMux(t)
	type change struct {
		info PaneInfo
		text string
	}
	var mu sync.Mutex
	var seen []change
	dirty := map[string]int{}
	// Callbacks call back into the Multiplexer, so neither lock may be held around them.
	m.SetStateChangeCallback(func(info PaneInfo, text string) {
		_, _ = m.Get(info.ID)
		_ = m.List()
		mu.Lock()
		seen = append(seen, change{info, text})
		mu.Unlock()
	})
	m.SetDirtyCallback(func(id string) {
		_, _ = m.Get(id)
		_, _ = m.SnapshotText(id)
		mu.Lock()
		dirty[id]++
		mu.Unlock()
	})
	reported := func(ok func(change) bool) func() bool {
		return func() bool {
			mu.Lock()
			defer mu.Unlock()
			for _, c := range seen {
				if ok(c) {
					return true
				}
			}
			return false
		}
	}

	spawn(t, m, "ask", `stty -echo; printf 'Deploy? [y/n]'; read -r l; echo; echo "answer:$l"; exit 3`)
	eventually(t, "needs_input with its text", reported(func(c change) bool {
		return c.info.ID == "ask" && c.info.Status == "needs_input" && c.info.Alive && strings.Contains(c.text, "Deploy?")
	}))
	if info, _ := m.Get("ask"); info.Status != "needs_input" {
		t.Errorf("status = %q while the pane waits for an answer", info.Status)
	}
	if err := m.Write("ask", []byte("y\r")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "exit with its code", reported(func(c change) bool {
		return c.info.ID == "ask" && c.info.Status == "exited" && !c.info.Alive && c.info.ExitCode == 3
	}))
	waitText(t, m, "ask", "answer:y")
	mu.Lock()
	defer mu.Unlock()
	if dirty["ask"] == 0 {
		t.Error("output and exit never marked the pane dirty")
	}
}

func TestIdlePromptIsDetected(t *testing.T) {
	m := newMux(t)
	spawn(t, m, "idle", `printf 'host$ '; sleep 30`)
	waitText(t, m, "idle", "host$")
	eventually(t, "idle", func() bool {
		info, _ := m.Get("idle")
		return info.Alive && info.Status == "idle"
	})
}

func TestExitedPaneKeepsItsScreenAndRefusesInput(t *testing.T) {
	m := newMux(t)
	spawn(t, m, "gone", "echo last words; exit 7")
	eventually(t, "exit", exited(m, "gone"))
	waitText(t, m, "gone", "last words")
	if info, _ := m.Get("gone"); info.ExitCode != 7 {
		t.Errorf("exit code = %d, want 7", info.ExitCode)
	}
	if err := m.Write("gone", []byte("x")); err == nil || err.Error() != "pane is not running" {
		t.Errorf("write to an exited pane: %v", err)
	}
	if err := m.SendLine("gone", "x", true); err == nil {
		t.Error("SendLine to an exited pane must fail")
	}
	if err := m.Resize("gone", 60, 12); err != nil {
		t.Errorf("resize of an exited pane: %v", err)
	}
	for range 2 {
		if err := m.Stop("gone"); err != nil {
			t.Errorf("stop of an exited pane: %v", err)
		}
	}
	if err := m.Close("gone"); err != nil || len(m.List()) != 0 {
		t.Errorf("close: err=%v, %d panes left", err, len(m.List()))
	}
}

func TestStopAndCloseKillTheProcess(t *testing.T) {
	pidOf := regexp.MustCompile(`pid=(\d+);`)
	for name, end := range map[string]func(*Multiplexer, string) error{
		"stop":  (*Multiplexer).Stop,
		"close": (*Multiplexer).Close,
	} {
		t.Run(name, func(t *testing.T) {
			m := newMux(t)
			// Ignoring the polite signals forces the SIGKILL fallback.
			spawn(t, m, name, `trap '' HUP TERM; echo "pid=$$;"; while :; do sleep 0.1; done`)
			waitText(t, m, name, ";")
			match := pidOf.FindStringSubmatch(screenText(t, m, name))
			if match == nil {
				t.Fatalf("no pid in %q", screenText(t, m, name))
			}
			pid, _ := strconv.Atoi(match[1])
			if err := end(m, name); err != nil {
				t.Fatal(err)
			}
			if err := m.Write(name, []byte("x")); err == nil {
				t.Error("write succeeded after the pane ended")
			}
			eventually(t, "process death", func() bool { return syscall.Kill(pid, 0) == syscall.ESRCH })

			info, known := m.Get(name)
			if name == "close" && known {
				t.Error("a closed pane is still listed")
			}
			if name == "stop" && (!known || info.Alive || info.Status != "exited") {
				t.Errorf("a stopped pane must stay inspectable as exited: known=%v %+v", known, info)
			}
		})
	}
}

func TestUnknownPaneAndEmptyMultiplexer(t *testing.T) {
	m := New(nil)
	if got := m.List(); len(got) != 0 {
		t.Errorf("empty multiplexer lists %v", got)
	}
	if _, ok := m.Get("nope"); ok {
		t.Error("Get found an unknown pane")
	}
	_, cells := m.SnapshotCells("nope", nil)
	_, text := m.SnapshotText("nope")
	_, lines := m.RecentLines("nope", 3)
	for op, err := range map[string]error{
		"write": m.Write("nope", nil), "send": m.SendLine("nope", "x", true), "resize": m.Resize("nope", 80, 24),
		"stop": m.Stop("nope"), "close": m.Close("nope"), "cells": cells, "text": text, "lines": lines,
	} {
		if err == nil || err.Error() != `pane "nope" not found` {
			t.Errorf("%s: %v", op, err)
		}
	}
	m.StopAll()
	m.StopAll()
}

// Every operation runs against one live pane while it is being stopped and closed.
func TestConcurrentPaneUseIsRaceFree(t *testing.T) {
	m := newMux(t)
	m.SetStateChangeCallback(func(info PaneInfo, _ string) { _, _ = m.Get(info.ID) })
	spawn(t, m, "busy", `while :; do echo tick; sleep 0.01; done`)
	waitText(t, m, "busy", "tick")

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i, op := range []func(n int){
		func(int) { _ = m.Write("busy", []byte("x")) },
		func(int) { _, _ = m.SnapshotCells("busy", nil) },
		func(int) { _, _ = m.SnapshotText("busy") },
		func(int) { _, _ = m.RecentLines("busy", 3) },
		func(int) { _, _ = m.Get("busy") },
		func(int) { _ = m.List() },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := i; ; n++ {
				select {
				case <-stop:
					return
				default:
					op(n)
					time.Sleep(time.Millisecond)
				}
			}
		}()
	}
	time.Sleep(500 * time.Millisecond) // long enough for one monitor tick
	if err := m.Stop("busy"); err != nil {
		t.Error(err)
	}
	eventually(t, "exit", exited(m, "busy"))
	if err := m.Close("busy"); err != nil {
		t.Error(err)
	}
	close(stop)
	wg.Wait()
}

// The PTY must not be closed while a resize is using its file descriptor: the number
// may already belong to another file.
func TestResizeDuringStopIsRaceFree(t *testing.T) {
	m := newMux(t)
	for i := range 40 {
		id := fmt.Sprint("pane-", i)
		spawn(t, m, id, "sleep 30")
		resized := make(chan error, 1)
		go func() { resized <- m.Resize(id, 50, 10) }()
		time.Sleep(time.Duration(i%4) * 50 * time.Microsecond)
		if err := m.Stop(id); err != nil {
			t.Error(err)
		}
		if err := <-resized; err != nil {
			t.Error(err)
		}
	}
}
