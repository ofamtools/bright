package mux

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestStoppedIsNotGone: a program that still saves is there, and what it started by itself has a name.
func TestStoppedIsNotGone(t *testing.T) {
	dir := t.TempDir()
	script, ready := filepath.Join(dir, "agent.py"), filepath.Join(dir, "ready")
	src := `import signal,time,subprocess
signal.signal(signal.SIGTERM,signal.SIG_IGN); signal.signal(signal.SIGHUP,signal.SIG_IGN)
subprocess.Popen(["/bin/sleep","61"],start_new_session=True)
open("` + ready + `","w").write("x")
time.sleep(60)
`
	if err := os.WriteFile(script, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(nil)
	defer m.StopAll()
	info, err := m.Spawn(SpawnOptions{ID: "a", Command: "exec /usr/bin/python3 -I " + script, Cols: 80, Rows: 20})
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(9 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			break
		} else if time.Now().After(end) {
			t.Fatal("it does not start")
		}
	}
	kids := m.Offspring("a")
	i := slices.IndexFunc(kids, func(p Program) bool { return strings.Contains(p.String(), "/bin/sleep 61 (process ") })
	if i < 0 {
		t.Fatalf("what it started: %v", kids)
	}
	defer func() { _ = syscall.Kill(kids[i].pid, syscall.SIGKILL) }()
	if err := m.Stop("a"); err != nil {
		t.Fatal(err)
	}
	if now, _ := m.Get("a"); now.Alive || m.Gone("a") {
		t.Fatalf("right after the stop: alive %v, gone %v", now.Alive, m.Gone("a"))
	}
	for end := time.Now().Add(5 * time.Second); !m.Gone("a"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it never goes")
		}
	}
	if err := syscall.Kill(-info.PID, 0); err != syscall.ESRCH {
		t.Errorf("gone, and there: %v", err)
	}
	if left := m.StillRun(kids); len(left) != 1 || left[0] != kids[i] {
		t.Errorf("still at work: %v", left)
	}
}
