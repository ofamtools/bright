package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

const (
	openAgainAfter = time.Second
	// answerWithin is how long a call waits for the data before it is told that they are not open.
	answerWithin = 5 * time.Second
)

// serveConn answers the calls on a connection. Some of them can have been read from it before.
type serveConn func(conn net.Conn, calls io.Reader)

// waiting is a daemon that has its panes and its socket, but no data yet. The panes end with the
// process, so it never gives up. It says what it waits for and can be stopped. All other calls
// wait too, and the Server that follows gets them.
type waiting struct {
	sockPath   string
	dbPath     string
	mux        *mux.Multiplexer
	listener   net.Listener
	generation int
	startedAt  time.Time
	failed     error // of the exec, if this process goes on after one
	stop       context.CancelFunc

	data     dataState
	told     sync.Once
	reason   chan struct{} // closed when there is something to tell
	next     chan struct{} // closed when serve is there, or when this is over
	serve    serveConn
	accepted chan struct{} // closed when the loop has ended
}

// takenOver has what the daemon before this one handed over. It is nil for a first start.
func takenOver(sockPath string) (*waiting, error) {
	path := strings.TrimSpace(os.Getenv(EnvDaemonHandoff))
	if path != "" {
		_ = os.Unsetenv(EnvDaemonHandoff) // no pane may inherit it
	} else if path = strings.TrimSpace(os.Getenv("BRIGHT_DAEMON_HANDOFF")); path != "" {
		_ = os.Unsetenv("BRIGHT_DAEMON_HANDOFF") // bootstrap fallback for v0.3.372 handoff
	}
	if path == "" {
		return nil, nil
	}
	h, err := loadHandoff(path)
	if err != nil {
		return nil, err
	}
	ln, err := adoptUnixListener(h.UnixFD)
	if err != nil {
		return nil, err
	}
	m := mux.New(nil)
	if err := m.AdoptFromUpgrade(h.Panes); err != nil {
		return nil, err
	}
	started := h.StartedAt
	if started.IsZero() {
		started = time.Now().UTC()
	}
	return &waiting{sockPath: sockPath, mux: m, listener: ln, generation: h.Generation + 1, startedAt: started}, nil
}

// open answers until the data are open, or until ctx ends: then it gives no store. late is why
// the data could not be moved on.
func (w *waiting) open(ctx context.Context, data Data, stop context.CancelFunc) (st *store.Store, late string) {
	w.dbPath, w.stop = data.Path(), stop
	w.reason, w.next, w.accepted = make(chan struct{}), make(chan struct{}), make(chan struct{})
	w.data.set("The daemon runs and all panes live on. It opens its data now: " + w.dbPath)
	_ = os.WriteFile(PIDPath(w.sockPath), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
	go w.accept()
	patience := time.AfterFunc(answerWithin, w.tell)
	defer patience.Stop()

	type opened struct {
		st   *store.Store
		late string
		err  error
	}
	for {
		done := make(chan opened, 1)
		go func() { // SQLite can wait longer than the owner who wants to stop this
			st, err := data.Open(ctx)
			if err != nil {
				done <- opened{err: err}
				return
			}
			done <- opened{st: st, late: moveData(ctx, data, st)}
		}()
		var got opened
		select {
		case <-ctx.Done():
			return nil, ""
		case got = <-done:
		}
		if got.err == nil {
			return got.st, got.late
		}
		why := fmt.Sprintf("The daemon runs and all panes live on, but it can not open its data and tries again every second: %v (%s)", got.err, w.dbPath)
		if why != w.data.text() {
			fmt.Fprintln(os.Stderr, "mabuchii daemon:", why)
		}
		w.data.set(why)
		w.tell()
		select {
		case <-ctx.Done():
			return nil, ""
		case <-time.After(openAgainAfter):
		}
	}
}

func (w *waiting) tell() { w.told.Do(func() { close(w.reason) }) }

// server is the daemon with its data. It takes over the calls when it can answer them.
func (w *waiting) server(st *store.Store) *Server {
	s := newServer(st, w.sockPath, w.mux)
	s.takeOver(w.generation, w.startedAt, w.listener, w.failed, w.handOver)
	return s
}

// handOver gives serve all calls that came and still come, and leaves it the socket.
func (w *waiting) handOver(serve serveConn) {
	w.serve = serve
	close(w.next)
	if ln, ok := w.listener.(*net.UnixListener); ok {
		_ = ln.SetDeadline(time.Now()) // ends the loop, but not the socket
		<-w.accepted
		_ = ln.SetDeadline(time.Time{})
	}
}

// end stops the panes, as a daemon does that is stopped.
func (w *waiting) end() {
	close(w.next)
	_ = w.listener.Close()
	w.mux.StopAll()
	_ = os.Remove(w.sockPath)
	_ = os.Remove(PIDPath(w.sockPath))
}

func (w *waiting) accept() {
	defer close(w.accepted)
	for {
		conn, err := w.listener.Accept()
		if err == nil {
			go w.answer(conn)
			continue
		}
		select {
		case <-w.next:
			return
		default:
		}
		if errors.Is(err, net.ErrClosed) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (w *waiting) answer(conn net.Conn) {
	reader, enc := bufio.NewReaderSize(conn, 64*1024), json.NewEncoder(conn)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			_ = conn.Close()
			return
		}
		var req rpcReq
		_ = json.Unmarshal(line, &req)
		if resp, ok := w.reply(req); ok {
			if enc.Encode(resp) != nil {
				_ = conn.Close()
				return
			}
			if req.Method == "daemon.stop" {
				time.AfterFunc(40*time.Millisecond, w.stop)
			}
			continue
		}
		if w.serve == nil { // it is over
			_ = conn.Close()
			return
		}
		w.serve(conn, io.MultiReader(bytes.NewReader(line), reader))
		return
	}
}

// reply is the answer to a call. ok is false when somebody else answers it.
func (w *waiting) reply(req rpcReq) (resp rpcResp, ok bool) {
	select {
	case <-w.next:
		return resp, false
	default:
	}
	var out any
	switch req.Method {
	case "daemon.ping":
		out = map[string]any{"pong": true, "pid": os.Getpid()}
	case "daemon.status":
		out = w.status()
	case "daemon.stop":
		out = map[string]any{"stopping": true}
	case "mux.list":
		out = w.mux.List()
	case "mux.subagents":
		out = []domain.Subagent{}
	case "agent.hook", "agent.event", "subscribe", "subscribe_app": // who sends these does not read an error
		<-w.next
		return resp, false
	default:
		select {
		case <-w.next:
			return resp, false
		case <-w.reason:
			return rpcResp{ID: req.ID, Error: w.data.text()}, true
		}
	}
	data, _ := json.Marshal(out)
	return rpcResp{ID: req.ID, Data: data}, true
}

func (w *waiting) status() Status {
	here, panes := buildinfo.Current(), w.mux.List()
	st := Status{
		PID: os.Getpid(), Version: here.Version, Commit: here.Commit, Generation: w.generation,
		StartedAt: w.startedAt, UptimeSec: int64(time.Since(w.startedAt).Seconds()),
		SocketPath: w.sockPath, DBPath: w.dbPath, PaneCount: len(panes), Panes: panes,
		Waiting: true, DataNotReady: w.data.text(),
	}
	if w.failed != nil {
		st.NotUpgraded = notUpgraded(w.failed)
	}
	return st
}
