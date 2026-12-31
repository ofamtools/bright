package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// slowData are data that open and move on when the test says so.
type slowData struct {
	path  string
	opens chan error // each try takes one answer
	moves chan error
}

func (d *slowData) Path() string { return d.path }

func (d *slowData) Open(context.Context) (*store.Store, error) { // like SQLite, it does not listen to ctx
	if err := <-d.opens; err != nil {
		return nil, err
	}
	return store.Open(d.path)
}

func (d *slowData) MoveOn(ctx context.Context, _ *store.Store) error {
	select {
	case err := <-d.moves:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// handedOver keeps the garbage collector from closing what the daemon after the exec has, because
// here both are one process.
var handedOver []*os.File

// afterUpgrade starts a daemon that takes over one pane, as after the exec of an upgrade. It
// gives the process of the pane.
func afterUpgrade(t *testing.T) (data *slowData, sock string, pid int, ended chan error) {
	t.Helper()
	t.Setenv("MABUCHII_NO_WEB", "1")
	dir := shortDir(t)
	sock = filepath.Join(dir, "b.sock")
	data = &slowData{path: filepath.Join(dir, "b.db"), opens: make(chan error), moves: make(chan error)}
	st := openStore(t, data.path)
	putStatus(t, st, "pane", "lives", "runStatus", "running", "")
	putStatus(t, st, "turn", "asked", "status", "working", "lives")
	old := NewServer(st, sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	old.takeOver(1, time.Now(), ln, nil, nil)
	pane, err := old.mux.Spawn(mux.SpawnOptions{ID: "lives", Command: "echo ready; exec cat", Cols: 80, Rows: 20})
	if err != nil {
		t.Fatal(err)
	}
	pid = pane.PID
	handoff, files, _, err := old.ExportHandoff()
	if err != nil {
		t.Fatal(err)
	}
	handedOver = append(handedOver, files...)
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	old.mux.StopMonitorOnly()
	old.mux.HoldOutput(time.Second)
	_ = ln.Close()
	_ = st.Close()

	t.Setenv(EnvDaemonHandoff, handoff)
	ended = make(chan error, 1)
	go func() { ended <- Serve(context.Background(), data, sock) }()
	return data, sock, pid, ended
}

// A daemon after an upgrade says what is wrong with its data, and its panes live on.
func TestADaemonWhoseDataAreNotReadySaysSo(t *testing.T) {
	data, sock, pid, ended := afterUpgrade(t)
	hook, err := net.Dial("unix", sock) // it sends and does not wait for an answer
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewEncoder(hook).Encode(rpcReq{Method: "agent.hook", Params: json.RawMessage(`{"event":"Stop","paneId":"lives","state":"done","summary":"kept words"}`)})
	_ = hook.Close()

	c, err := Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Detach()
	is := func(when string, waiting bool, parts ...string) {
		t.Helper()
		st, err := c.Status()
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if st.Waiting != waiting || st.Generation != 2 || countLivePanes(st) != 1 || (st.DataNotReady == "") != (len(parts) == 0) {
			t.Errorf("%s: %+v", when, st)
		}
		for _, part := range parts {
			if !strings.Contains(st.DataNotReady, part) {
				t.Errorf("%s: it says %q, not %q", when, st.DataNotReady, part)
			}
		}
		if err := syscall.Kill(pid, 0); err != nil {
			t.Fatalf("%s: the pane: %v", when, err)
		}
	}
	is("while it opens", true, "opens its data")
	data.opens <- errors.New("no right to read")
	if err := c.Write("lives", []byte("x\n")); err == nil || !strings.Contains(err.Error(), "no right to read") {
		t.Errorf("another call gives %v", err)
	}
	is("not open", true, "no right to read", "panes live on")

	// They open, but another program keeps them from being moved on.
	go func() { data.opens <- nil; data.moves <- errors.New("locked by somebody") }()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if st, err := c.Status(); err != nil || time.Now().After(end) {
			t.Fatalf("it never went on: %+v, %v", st, err)
		} else if !st.Waiting {
			break
		}
	}
	is("not moved on", false, "still of an older version", "locked by somebody")
	if err := c.Write("lives", []byte("typed\n")); err != nil {
		t.Fatal(err)
	}
	waitPaneContains(t, c, "lives", "typed\ntyped", 4*time.Second)

	here := buildinfo.Current()
	go func() { data.moves <- errors.New("still locked") }()
	if again, st, err := UpgradeIfNeeded(data.path, sock, "", here.Version, here.Commit); again || err != nil || !strings.Contains(st.DataNotReady, "still locked") {
		t.Errorf("asked again behind the lock: %v, %q, %v", again, st.DataNotReady, err)
	}
	go func() { data.moves <- nil }()
	if _, st, err := UpgradeIfNeeded(data.path, sock, "", here.Version, here.Commit); err != nil || st.DataNotReady != "" {
		t.Errorf("asked again after it: %q, %v", st.DataNotReady, err)
	}
	is("ready", false)

	if got := getRecord(t, openStore(t, data.path), "pane", "lives"); !strings.Contains(fmt.Sprint(got.Props), "kept words") {
		t.Errorf("what the hook said while the daemon waited is lost: %v", got.Props)
	}
	if err := c.StopDaemon(); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err != nil {
		t.Error(err)
	}
}

func TestADaemonThatWaitsForItsDataCanBeStopped(t *testing.T) {
	_, sock, pid, ended := afterUpgrade(t) // the data never open
	c, err := Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Detach()
	if err := c.StopDaemon(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it does not stop")
	}
	if err := syscall.Kill(pid, 0); err == nil {
		waitProcessGone(t, "lives", pid, syscall.Getpid())
	}
}

func TestADaemonThatSaysNothingIsNotWaitedForForever(t *testing.T) {
	was := firstAnswerWithin
	firstAnswerWithin = 50 * time.Millisecond
	t.Cleanup(func() { firstAnswerWithin = was })
	sock := filepath.Join(shortDir(t), "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if _, err := EnsureRunningWithExe("", sock, "/no/such/program"); !errors.Is(err, ErrNoAnswer) {
		t.Errorf("it says %v", err)
	}
}
