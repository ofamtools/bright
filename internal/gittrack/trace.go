package gittrack

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// Git can report each command it runs on a socket (its trace2 events). Mabuchii's panes get the
// variables that turn this on, so every git command run in a pane is heard, whatever tool ran
// it. Git needs no hook and no setting for it, and works on silently when nobody listens.
const (
	TraceEnv     = "GIT_TRACE2_EVENT"
	TraceEnvVars = "GIT_TRACE2_ENV_VARS"
	tracePrefix  = "af_unix:stream:"
	traceSuffix  = "-git.sock"
)

var tracedVars = []string{
	"MABUCHII_PANE_ID", "MABUCHII_LANE_ID", "MABUCHII_TASK_ID", "MABUCHII_RUN_ID",
	"MAB_PANE_ID", "MAB_LANE_ID", "MAB_TASK_ID", "MAB_RUN_ID",
}

const (
	maxTraceLine  = 64 << 10 // longer lines are skipped; git's own events are far shorter
	maxTraceConns = 256
	maxTraceAge   = 30 * time.Minute // a commit can wait this long in an editor
	maxSocketPath = 103              // the limit of a unix socket address on macOS
)

// Command is a finished git command.
type Command struct {
	Name string            // the command git ran, such as "commit", or "worktree/reset" for one it started itself
	Argv []string          // the command line; empty when it was too long
	Dir  string            // the worktree it ran in
	Exit int               // exit code
	Env  map[string]string // the Mabuchii variables of the pane
}

// parseTrace reads the events of one git process and calls done when it exits. It reads to the
// end in any case: git must never wait for us.
func parseTrace(r io.Reader, done func(Command)) {
	br := bufio.NewReaderSize(r, maxTraceLine)
	cmd := Command{Env: map[string]string{}}
	for {
		line, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = br.ReadSlice('\n')
			}
			line = nil
		}
		if len(line) > 0 && cmd.read(line) {
			done(cmd)
			_, _ = io.Copy(io.Discard, br)
			return
		}
		if err != nil {
			return
		}
	}
}

// read takes one event and reports whether the command has finished.
func (c *Command) read(line []byte) bool {
	rest, ok := bytes.CutPrefix(line, []byte(`{"event":"`))
	if !ok {
		return false
	}
	name, _, _ := bytes.Cut(rest, []byte(`"`))
	switch string(name) {
	case "start", "def_param", "def_repo", "cmd_name", "exit":
	default:
		return false // most events: not even decoded
	}
	var ev struct {
		Argv      []string `json:"argv"`
		Param     string   `json:"param"`
		Value     string   `json:"value"`
		Worktree  string   `json:"worktree"`
		Name      string   `json:"name"`
		Hierarchy string   `json:"hierarchy"`
		Code      int      `json:"code"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return false
	}
	switch string(name) {
	case "start":
		c.Argv = ev.Argv
	case "def_param":
		if slices.Contains(tracedVars, ev.Param) {
			c.Env[ev.Param] = ev.Value
		}
	case "def_repo":
		if c.Dir == "" || c.Name == "clone" || c.Name == "init" {
			c.Dir = ev.Worktree
		}
	case "cmd_name":
		c.Name = ev.Name
		if ev.Hierarchy != "" {
			c.Name = ev.Hierarchy
		}
	case "exit":
		c.Exit = ev.Code
		return true
	}
	return false
}

// verb is the command without the ones that started it.
func (c Command) verb() string { return c.Name[strings.LastIndex(c.Name, "/")+1:] }

// args are the words after the verb.
func (c Command) args() []string {
	if i := slices.Index(c.Argv, c.verb()); i >= 0 {
		return c.Argv[i+1:]
	}
	return nil
}

// changesRecords reports whether the command can change what we track.
func (c Command) changesRecords() bool {
	if c.Exit != 0 || c.Dir == "" {
		return false
	}
	switch c.verb() {
	case "commit", "merge", "rebase", "push", "pull", "fetch", "switch", "checkout", "reset", "clone", "init", "cherry-pick", "revert", "am":
		return true
	case "worktree":
		return slices.ContainsFunc(c.args(), func(a string) bool {
			return slices.Contains([]string{"add", "remove", "move", "prune", "repair"}, a)
		})
	case "branch":
		return branchWrites(c.args())
	}
	return false
}

// branchWrites tells `git branch -d x` and `git branch x` from the listings that shell prompts
// run all the time.
func branchWrites(args []string) bool {
	names := 0
	for _, a := range args {
		switch {
		case slices.Contains([]string{"--delete", "--move", "--copy", "--force"}, a):
			return true
		case strings.HasPrefix(a, "--"):
			return false
		case strings.HasPrefix(a, "-"):
			if strings.ContainsAny(a, "dDmMcCf") {
				return true
			}
			return false
		default:
			names++
		}
	}
	return names > 0
}

// startsTracking reports whether the command shows that someone works in the repo.
func (c Command) startsTracking() bool { return c.verb() == "commit" || c.addsWorktree() }

func (c Command) addsWorktree() bool {
	return c.verb() == "worktree" && slices.Contains(c.args(), "add")
}

// touch is what the command says about the pane that ran it.
func (c Command) touch() Touch {
	env := func(suffix string) string {
		return domain.EnvFrom(func(name string) string { return c.Env[name] }, suffix)
	}
	t := Touch{
		Pane: env("PANE_ID"), Lane: env("LANE_ID"), Task: env("TASK_ID"), Run: env("RUN_ID"),
		Dir: c.Dir, Made: strings.HasPrefix(c.Name, "worktree/"),
	}
	if c.addsWorktree() {
		for _, a := range c.args() {
			if !strings.HasPrefix(a, "-") {
				t.Adds = append(t.Adds, filepath.Base(a))
			}
		}
	}
	return t
}

// Listener hears the git commands of all panes.
type Listener struct {
	mu    sync.Mutex
	ln    net.Listener
	conns map[net.Conn]bool
	done  func(Command)
}

// TraceSocketPath is where the daemon with this socket listens for git. It does not change
// between restarts, so panes that are already open keep working after an upgrade.
func TraceSocketPath(daemonSocket string) string {
	if abs, err := filepath.Abs(daemonSocket); err == nil {
		daemonSocket = abs
	}
	path := strings.TrimSuffix(daemonSocket, ".sock") + traceSuffix
	if len(path) <= maxSocketPath {
		return path
	}
	return filepath.Join("/tmp", fmt.Sprintf("mabuchii-%d", os.Getuid()), shortHash(path)+traceSuffix)
}

// Listen opens the socket, for this user only.
func Listen(path string, done func(Command)) (*Listener, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if strings.HasPrefix(dir, "/tmp/mabuchii-") {
		// Anyone can make this folder first. Use it only when it is ours alone.
		fi, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); !fi.IsDir() || fi.Mode().Perm() != 0o700 || !ok || int(st.Uid) != os.Getuid() {
			return nil, fmt.Errorf("%s is not a private folder", dir)
		}
	}
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSocket != 0 {
		_ = os.Remove(path) // left by a daemon that crashed or was replaced
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	l := &Listener{ln: ln, conns: map[net.Conn]bool{}, done: done}
	go l.accept()
	return l, nil
}

func (l *Listener) accept() {
	for {
		conn, err := l.ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		l.mu.Lock()
		full := len(l.conns) >= maxTraceConns
		if !full {
			l.conns[conn] = true
		}
		l.mu.Unlock()
		if full {
			_ = conn.Close() // git drops the trace and carries on; the timer catches up
			continue
		}
		go l.serve(conn)
	}
}

func (l *Listener) serve(conn net.Conn) {
	defer func() {
		_ = conn.Close()
		l.mu.Lock()
		delete(l.conns, conn)
		l.mu.Unlock()
	}()
	_ = conn.SetReadDeadline(time.Now().Add(maxTraceAge))
	parseTrace(conn, l.done)
}

// Close stops listening and removes the socket.
func (l *Listener) Close() {
	_ = l.ln.Close()
	l.mu.Lock()
	defer l.mu.Unlock()
	for conn := range l.conns {
		_ = conn.Close()
	}
}

// PaneEnv returns the variables that make git report to socket. It returns nothing when env
// already sends git's trace somewhere else.
func PaneEnv(env []string, socket string) []string {
	if socket == "" {
		return nil
	}
	target, vars := "", ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, TraceEnv+"="); ok {
			target = v
		} else if v, ok := strings.CutPrefix(kv, TraceEnvVars+"="); ok {
			vars = v
		}
	}
	// A Mabuchii started inside a pane of another Mabuchii inherits that one's socket.
	inherited := strings.HasPrefix(target, tracePrefix) && strings.HasSuffix(target, traceSuffix)
	if target != "" && !inherited {
		return nil
	}
	names := splitNames(vars)
	for _, name := range tracedVars {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return []string{TraceEnv + "=" + tracePrefix + socket, TraceEnvVars + "=" + strings.Join(names, ",")}
}

func splitNames(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' })
}
