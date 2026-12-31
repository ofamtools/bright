package daemon

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"ofam.dev/mabuchii/internal/watch"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/queue"
	"ofam.dev/mabuchii/internal/scheduler"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/web"
	"ofam.dev/mabuchii/internal/workers"
)

// Server is the detached background multiplexer, pipeline, scheduler, and signal-capture host.
// Strictly encapsulated: zero exported fields.
type Server struct {
	mu          sync.RWMutex
	sockPath    string
	dbPath      string
	startedAt   time.Time
	generation  int
	store       *store.Store
	catalog     *catalog.Catalog
	mux         *mux.Multiplexer
	pipeline    *pipeline.Engine
	scheduler   *scheduler.Engine
	signals     *signals.Extractor
	settler     *signals.Settler
	dispatcher  *dispatch.Dispatcher
	webSrv      *web.Server
	git         *gitWatch
	courier     *dispatch.Courier
	agentTasks  *workers.AgentTaskExtractor
	tidy        *historyTidy
	usage       *usageRefresher
	subWatch    *subagentWatch
	sources     *watch.Watcher    // reads the pull requests
	readGitHub  bool              // see AllowGitHub
	postHooks   bool              // see AllowPostUpdateHooks
	postRun     *postUpdateRunner // runs post-update hooks & pipelines.json sync
	queues      *queue.Keeper
	listener    net.Listener
	subs        map[chan pushEvent]struct{}
	appSubs     map[chan pushEvent]struct{} // the open windows
	storePush   *storeCoalescer
	stopCh      chan struct{}
	stopOnce    sync.Once
	stopping    atomic.Bool
	stopped     chan struct{} // closed when Stop or an upgrade is through
	work        work
	data        dataState       // why they are not ready
	ready       func(serveConn) // hands over the calls that came before
	upgrading   atomic.Bool
	upgradeDone chan error
	handoffPath string
	handedOver  []*os.File // kept, because the garbage collector would close them
	checking    atomic.Bool
	failed      error  // of the exec; the listener is there again then
	notUpgraded string // why the last upgrade did not happen
	execFn      func(argv0 string, argv []string, envv []string) error
}

// NewServer constructs a detached mabu daemon Server bound to st and sockPath.
func NewServer(st *store.Store, sockPath string) *Server {
	return newServer(st, sockPath, mux.New(nil))
}

func newServer(st *store.Store, sockPath string, m *mux.Multiplexer) *Server {
	cat := catalog.NewDefault()
	m.SetPaneIDSource(st.NewPaneID)
	mux.SetHostEnv(m, st.Path(), sockPath)
	pipe := pipeline.NewEngine(st, m, nil)
	sched := scheduler.NewEngine(st, nil)
	sigs := signals.NewExtractor(st)
	disp := dispatch.New(st, cat, m, pipe)
	disp.SetSignals(sigs)
	disp.SetScheduler(sched)
	sched.SetInvoker(func(ctx context.Context, actionID string, args map[string]any) (any, error) {
		return disp.Execute(ctx, actionID, args)
	})

	s := &Server{
		sockPath:    sockPath,
		dbPath:      st.Path(),
		startedAt:   time.Now().UTC(),
		generation:  1,
		store:       st,
		catalog:     cat,
		mux:         m,
		pipeline:    pipe,
		scheduler:   sched,
		signals:     sigs,
		settler:     signals.NewSettler(sigs),
		dispatcher:  disp,
		subs:        make(map[chan pushEvent]struct{}),
		appSubs:     make(map[chan pushEvent]struct{}),
		stopCh:      make(chan struct{}),
		stopped:     make(chan struct{}),
		upgradeDone: make(chan error, 1),
	}

	disp.SetWebInfo(func() (string, string) {
		s.mu.RLock()
		ws := s.webSrv
		s.mu.RUnlock()
		if ws == nil {
			return "", ""
		}
		return ws.URL(), ws.AuthToken()
	})
	s.storePush = newStoreCoalescer(s.storeBroadcastCoalesceWindow(), func() {
		s.broadcast(pushEvent{Event: "store"})
	})
	m.SetDirtyCallback(func(paneID string) {
		s.broadcast(pushEvent{Event: "dirty", PaneID: paneID})
	})
	m.SetStateChangeCallback(s.onPaneStateChange)
	sched.SetTickCallback(s.broadcastStore)
	st.Subscribe(func(ev domain.Event) {
		if ev.Ref.Kind == "setting" && ev.Ref.ID == SettingStoreBroadcastCoalesceMs {
			s.syncStoreCoalesceWindow()
		}
		s.broadcastStore()
	})
	return s
}

// SetHandoffPath overrides $MABUCHII_DAEMON_HANDOFF for deterministic tests.
func (s *Server) SetHandoffPath(path string) {
	s.mu.Lock()
	s.handoffPath = path
	s.mu.Unlock()
}

// SetExecFunc overrides syscall.Exec during in-place upgrades for tests.
func (s *Server) SetExecFunc(fn func(argv0 string, argv []string, envv []string) error) {
	s.mu.Lock()
	s.execFn = fn
	s.mu.Unlock()
}

// Start binds (or adopts on exec upgrade) the Unix domain socket, restores any
// handed-off live PTY sessions, starts the background scheduler, and serves
// connections until Stop() is called, an in-place upgrade replaces the process,
// or ctx is cancelled.
func (s *Server) Start(ctx context.Context) error {
	s.mu.RLock()
	ln := s.listener // only after a failed upgrade
	s.mu.RUnlock()
	// Restore inherited live PTYs BEFORE accepting any client connections so the
	// first attaching client immediately sees every live pane and screen buffer.
	handoff, notes := s.takePanes(s.takeHandoffPath())
	if handoff != nil {
		s.mu.Lock()
		s.generation = handoff.Generation + 1
		if !handoff.StartedAt.IsZero() {
			s.startedAt = handoff.StartedAt
		}
		s.mu.Unlock()
		var more []string
		var err error
		if ln, more, err = s.listenAgain(ctx, handoff.UnixFD); err != nil {
			return err
		}
		notes = append(notes, more...)
	}
	if ln == nil {
		var err error
		if len(s.mux.List()) > 0 { // after a failed upgrade that lost the socket
			ln, _, err = s.listenAgain(ctx, -1)
		} else {
			ln, err = s.listen()
		}
		if err != nil {
			return err
		}
	}
	_ = os.WriteFile(PIDPath(s.sockPath), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)

	s.tellTakeOver(ctx, notes)
	if err := s.repairSavedStatuses(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "mabuchii daemon: repair saved statuses: %v\n", err)
	}

	watch, tidy := s.startGitWatch(), s.startHistoryTidy()
	usage := s.startUsageRefresher()
	subWatch := s.startSubagentWatch()
	s.mu.Lock()
	s.listener = ln
	s.git, s.tidy, s.usage, s.subWatch = watch, tidy, usage, subWatch
	s.sources = s.startSourceWatch()
	s.mu.Unlock()

	s.dispatcher.Releases().Start(s.pipeline.Active) // before a run goes on that makes one
	s.pipeline.FinishCommits()
	s.pipeline.AgainAfterRestart()
	s.scheduler.Start()
	s.startQueues()
	s.startCourier()
	s.settler.Watch()
	if domain.Env("NO_WEB") != "1" {
		ws := web.NewServer(s.store, s.catalog, s.mux, s.dispatcher, domain.Env("WEB_ADDR"))
		if web.AuthTokenPath(s.dbPath) == "" && s.sockPath != "" {
			ws.SetTokenPath(web.AuthTokenPath(s.sockPath))
		}
		if _, werr := ws.Start(); werr == nil {
			s.mu.Lock()
			s.webSrv = ws
			s.mu.Unlock()
		}
	}
	if pu := s.startPostUpdateHooks(ctx); pu != nil {
		s.mu.Lock()
		s.postRun = pu
		s.mu.Unlock()
	}

	go func() {
		select {
		case <-ctx.Done():
			if !s.upgrading.Load() {
				s.Stop()
			}
		case <-s.stopCh:
		}
	}()

	if s.ready != nil {
		s.ready(s.handleConn)
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.upgrading.Load() {
				// Wait for execUpgrade to replace this process (or report an error in tests)
				// without closing inherited PTYs or unlinking the socket.
				return <-s.upgradeDone
			}
			if s.stopping.Load() {
				<-s.stopped // the caller closes the store and ends the process
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			continue
		}
		go s.handleConn(conn, conn)
	}
}

// Stop gracefully shuts down the daemon listener, scheduler, subscribers, and live PTYs.
// It is a no-op once an in-place exec upgrade has begun so inherited PTYs are never killed.
func (s *Server) Stop() {
	if s.upgrading.Load() {
		return
	}
	s.stopOnce.Do(func() {
		defer close(s.stopped)
		s.flushPanesToStore()
		s.stopping.Store(true)
		s.storePush.stop()
		close(s.stopCh)
		s.stopWork()

		s.mu.Lock()
		ln := s.listener
		ws := s.webSrv
		s.listener = nil
		s.webSrv = nil
		for ch := range s.subs {
			close(ch)
			delete(s.subs, ch)
		}
		for ch := range s.appSubs {
			close(ch)
			delete(s.appSubs, ch)
		}
		s.mu.Unlock()

		if ws != nil {
			shutCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = ws.Stop(shutCtx)
			cancel()
		}
		if ln != nil {
			_ = ln.Close()
		}
		s.mux.SetDirtyCallback(nil)
		s.mux.SetStateChangeCallback(nil)
		s.mux.StopAll()
		_ = os.Remove(s.sockPath)
		_ = os.Remove(PIDPath(s.sockPath))
	})
}

func (s *Server) broadcast(ev pushEvent) {
	s.mu.RLock()
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
			// Keep the newest event by dropping one stale queued event when full.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
	s.mu.RUnlock()
}

// handleConn answers what comes from calls. That is conn, or more when a part was read before.
func (s *Server) handleConn(conn net.Conn, calls io.Reader) {
	defer conn.Close()
	reader := bufio.NewReaderSize(calls, 64*1024)
	enc := json.NewEncoder(conn)

	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return
		}
		var req rpcReq
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(rpcResp{Error: "invalid json: " + err.Error()})
			continue
		}
		if req.Method == "subscribe" {
			s.serveSubscriber(conn, enc)
			return
		}
		if req.Method == "subscribe_app" {
			s.serveAppKeySubscriber(conn, enc)
			return
		}
		if req.Method == "daemon.upgrade" {
			s.handleUpgradeConn(conn, enc, req)
			return
		}
		if !s.work.begin() {
			// The client asks again when the connection ends, but only once. So it ends when
			// this daemon does: the next one has the same socket.
			<-s.stopped
			return
		}
		if err := s.reply(enc, req); err != nil {
			return
		}
		if req.Method == "daemon.stop" {
			go func() {
				time.Sleep(40 * time.Millisecond)
				s.Stop()
			}()
			return
		}
	}
}

func (s *Server) serveSubscriber(conn net.Conn, enc *json.Encoder) {
	ch := make(chan pushEvent, 32)
	s.mu.Lock()
	if s.stopping.Load() {
		s.mu.Unlock()
		return
	}
	s.subs[ch] = struct{}{}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}()

	// Push immediate initial pane list and live subagents so the attaching client has 0-RTT live state.
	_ = enc.Encode(pushEvent{Event: "panes", Panes: s.mux.List()})
	if s.signals != nil {
		_ = enc.Encode(pushEvent{Event: "subagents", Subagents: s.signals.ActiveSubagents()})
	}

	for ev := range ch {
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if err := enc.Encode(ev); err != nil {
			return
		}
	}
}

func (s *Server) serveAppKeySubscriber(conn net.Conn, enc *json.Encoder) {
	ch := make(chan pushEvent, 64)
	s.mu.Lock()
	if s.stopping.Load() {
		s.mu.Unlock()
		return
	}
	s.appSubs[ch] = struct{}{}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.appSubs, ch)
		s.mu.Unlock()
	}()

	// Acknowledge registration immediately so callers know this TUI can receive what is sent to it.
	if err := enc.Encode(pushEvent{Event: "app_subscribed"}); err != nil {
		return
	}

	for ev := range ch {
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if err := enc.Encode(ev); err != nil {
			return
		}
	}
}

// tellWindows sends an event to every open window, and returns how many got it.
func (s *Server) tellWindows(ev pushEvent) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	delivered := 0
	for ch := range s.appSubs {
		select {
		case ch <- ev:
			delivered++
		default:
		}
	}
	return delivered
}

// countRuns is how many runs the engine is busy with, and how many say so but are left behind.
func (s *Server) countRuns(now time.Time) (active, leftBehind int) {
	followed, _ := s.pipeline.Active()
	runs, _ := s.store.ListOpenRuns(context.Background())
	return len(followed), domain.RunsLeftBehind(runs, followed, now)
}

// reply needs a begin of the work before. The answer is part of the work: a client that does
// not get it asks the next daemon to do the same again.
func (s *Server) reply(enc *json.Encoder, req rpcReq) error {
	defer s.work.end()
	return enc.Encode(s.dispatchRPC(req))
}

func (s *Server) dispatchRPC(req rpcReq) rpcResp {
	okResp := func(v any) rpcResp {
		b, _ := json.Marshal(v)
		return rpcResp{ID: req.ID, Data: b}
	}
	errResp := func(err error) rpcResp {
		return rpcResp{ID: req.ID, Error: err.Error()}
	}

	switch req.Method {
	case "daemon.ping":
		return okResp(map[string]any{"pong": true, "pid": os.Getpid()})

	case "daemon.status":
		info := buildinfo.Current()
		panes := s.mux.List()
		active, leftBehind := s.countRuns(time.Now())
		s.mu.RLock()
		gen := s.generation
		startedAt := s.startedAt
		ws := s.webSrv
		refused := s.notUpgraded
		s.mu.RUnlock()
		webURL, webLANURL, webShareURL := "", "", ""
		webTLS := false
		if ws != nil {
			webURL = ws.URL()
			webLANURL = ws.LANURL()
			webTLS = ws.TLSEnabled()
			webShareURL = ws.ShareStatus().PublicURL
		}
		release, _ := s.releaseAtWork(context.Background())
		return okResp(Status{
			PID:           os.Getpid(),
			Version:       info.Version,
			Commit:        info.Commit,
			Generation:    gen,
			StartedAt:     startedAt,
			UptimeSec:     int64(time.Since(startedAt).Seconds()),
			SocketPath:    s.sockPath,
			DBPath:        s.dbPath,
			WebURL:        webURL,
			WebLANURL:     webLANURL,
			WebTLSEnabled: webTLS,
			WebShareURL:   webShareURL,
			PaneCount:     len(panes),
			Panes:         panes,
			ActiveRuns:    active,
			LeftBehind:    leftBehind,

			NotUpgraded:  refused,
			DataNotReady: s.data.text(),

			ReleaseAtWork: release,
			Later:         s.followsLater(context.Background()),
		})

	case "daemon.move_data":
		s.data.tryNow()
		return okResp(map[string]any{"dataNotReady": s.data.text()})

	case "daemon.stop":
		s.flushPanesToStore()
		return okResp(map[string]any{"stopping": true})

	case "web.share_start":
		s.mu.RLock()
		ws := s.webSrv
		s.mu.RUnlock()
		if ws == nil {
			return errResp(errors.New("web server is not running"))
		}
		var p struct {
			TTLMinutes int    `json:"ttlMinutes"`
			Password   string `json:"password"`
			Provider   string `json:"provider"`
		}
		_ = json.Unmarshal(req.Params, &p)
		st, err := ws.StartShare(context.Background(), p.TTLMinutes, p.Password, p.Provider)
		if err != nil {
			return errResp(err)
		}
		return okResp(st)

	case "web.share_stop":
		s.mu.RLock()
		ws := s.webSrv
		s.mu.RUnlock()
		if ws == nil {
			return errResp(errors.New("web server is not running"))
		}
		return okResp(ws.StopShare())

	case "web.share_status":
		s.mu.RLock()
		ws := s.webSrv
		s.mu.RUnlock()
		if ws == nil {
			return okResp(map[string]any{"active": false})
		}
		return okResp(ws.ShareStatus())

	case "mux.list":
		return okResp(s.mux.List())

	case "mux.subagents":
		return okResp(s.signals.ActiveSubagents())

	case "mux.get":
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(req.Params, &p)
		info, found := s.mux.Get(p.ID)
		return okResp(map[string]any{"found": found, "pane": info})

	case "mux.spawn":
		var opts mux.SpawnOptions
		if err := json.Unmarshal(req.Params, &opts); err != nil {
			return errResp(err)
		}
		info, err := s.mux.Spawn(opts)
		if err != nil {
			return errResp(err)
		}
		s.broadcast(pushEvent{Event: "panes", Panes: s.mux.List()})
		return okResp(info)

	case "mux.write", "mux.keys":
		var p struct {
			ID      string `json:"id"`
			DataB64 string `json:"dataB64"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return errResp(err)
		}
		raw, err := base64.StdEncoding.DecodeString(p.DataB64)
		if err != nil {
			return errResp(err)
		}
		write := s.mux.Write
		if req.Method == "mux.keys" {
			write = s.mux.WriteKeys
		}
		if err := write(p.ID, raw); err != nil {
			return errResp(err)
		}
		return okResp(map[string]bool{"ok": true})

	case "mux.send_line":
		var p struct {
			ID     string `json:"id"`
			Text   string `json:"text"`
			Submit bool   `json:"submit"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return errResp(err)
		}
		// Older command lines still send with this call.
		ctx := domain.WithOrigin(context.Background(), "Command line")
		if _, err := s.dispatcher.SendToPane(ctx, dispatch.PaneText{PaneID: p.ID, Text: p.Text, NoEnter: !p.Submit}); err != nil {
			return errResp(err)
		}
		return okResp(map[string]bool{"ok": true})

	case "mux.deliver", "mux.attend", "mux.clear_and_deliver":
		sent, err := s.messageRPC(req)
		if err != nil {
			return errResp(err)
		}
		return okResp(map[string]bool{"sent": sent})

	case "mux.resize":
		var p struct {
			ID   string `json:"id"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return errResp(err)
		}
		if err := s.mux.Resize(p.ID, p.Cols, p.Rows); err != nil {
			return errResp(err)
		}
		s.broadcast(pushEvent{Event: "panes", PaneID: p.ID, Panes: s.mux.List()})
		return okResp(map[string]bool{"ok": true})

	case "mux.stop":
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if err := s.mux.Stop(p.ID); err != nil {
			return errResp(err)
		}
		if s.signals.ClearSubagents(p.ID) {
			s.broadcastSubagents()
		}
		panes := s.mux.List()
		s.pruneSignalPanes(panes)
		s.broadcast(pushEvent{Event: "panes", Panes: panes})
		return okResp(map[string]bool{"ok": true})

	case "mux.close":
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if err := s.mux.Close(p.ID); err != nil {
			return errResp(err)
		}
		if s.signals.ClearSubagents(p.ID) {
			s.broadcastSubagents()
		}
		panes := s.mux.List()
		s.pruneSignalPanes(panes)
		s.broadcast(pushEvent{Event: "panes", Panes: panes})
		return okResp(map[string]bool{"ok": true})

	case "mux.snapshot_cells":
		var p struct {
			ID           string `json:"id"`
			ScrollOffset int    `json:"scrollOffset"`
		}
		_ = json.Unmarshal(req.Params, &p)
		snap, err := s.mux.SnapshotCellsAt(p.ID, p.ScrollOffset, nil)
		if err != nil {
			return errResp(err)
		}
		return okResp(snapshotWire{
			Cols:          snap.Cols,
			Rows:          snap.Rows,
			CursorX:       snap.CursorX,
			CursorY:       snap.CursorY,
			CursorVisible: snap.CursorVisible,
			Title:         snap.Title,
			Epoch:         snap.Epoch,
			Scrollback:    snap.Scrollback,
			ScrollOffset:  snap.ScrollOffset,
			CellsB64:      EncodeCells(snap.Cells),
			Links:         snap.Links,
			CellLinksB64:  encodeCellLinks(snap.Cells),
		})

	case "mux.snapshot_history":
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(req.Params, &p)
		hist, err := s.mux.SnapshotHistory(p.ID)
		if err != nil {
			return errResp(err)
		}
		return okResp(hist)

	case "mux.snapshot_text":
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(req.Params, &p)
		txt, err := s.mux.SnapshotText(p.ID)
		if err != nil {
			return errResp(err)
		}
		return okResp(map[string]string{"text": txt})

	case "mux.recent_lines":
		var p struct {
			ID string `json:"id"`
			N  int    `json:"n"`
		}
		_ = json.Unmarshal(req.Params, &p)
		lines, err := s.mux.RecentLines(p.ID, p.N)
		if err != nil {
			return errResp(err)
		}
		return okResp(map[string][]string{"lines": lines})

	case "pipeline.run":
		var p struct {
			PipelineID string `json:"pipelineId"`
			TaskID     string `json:"taskId"`
		}
		_ = json.Unmarshal(req.Params, &p)
		rec, err := s.pipeline.RunForTask(context.Background(), p.PipelineID, p.TaskID)
		if err != nil {
			return errResp(err)
		}
		return okResp(rec)

	case "pipeline.start": // a daemon without it refuses, instead of starting without the values
		var p pipeline.RunRequest
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return errResp(err)
		}
		rec, err := s.pipeline.Start(context.Background(), p)
		if err != nil {
			return errResp(err)
		}
		return okResp(rec)

	case "pipeline.run_async":
		var p struct {
			PipelineID string `json:"pipelineId"`
			TaskID     string `json:"taskId"`
		}
		_ = json.Unmarshal(req.Params, &p)
		s.pipeline.RunAsyncForTask(p.PipelineID, p.TaskID)
		return okResp(map[string]bool{"started": true})

	case "pipeline.advance":
		var p struct {
			RunID string `json:"runId"`
			Note  string `json:"note"`
		}
		_ = json.Unmarshal(req.Params, &p)
		return okResp(map[string]bool{"ok": s.pipeline.Advance(p.RunID, p.Note)})

	case "pipeline.cancel":
		var p struct {
			RunID string `json:"runId"`
		}
		_ = json.Unmarshal(req.Params, &p)
		return okResp(map[string]bool{"ok": s.pipeline.Cancel(p.RunID)})

	case "pipeline.active":
		ids, err := s.pipeline.Active()
		if err != nil {
			return errResp(err)
		}
		return okResp(ids)

	case "pipeline.fresh_agent":
		var p struct{ RunID, StepID, Note string }
		_ = json.Unmarshal(req.Params, &p)
		if err := s.pipeline.FreshAgent(p.RunID, p.StepID, p.Note); err != nil {
			return errResp(err)
		}
		return okResp(nil)

	case "pipeline.pause", "pipeline.resume":
		var p struct {
			RunID string `json:"runId"`
		}
		_ = json.Unmarshal(req.Params, &p)
		set := s.pipeline.Pause
		if req.Method == "pipeline.resume" {
			set = s.pipeline.Resume
		}
		return okResp(map[string]bool{"ok": set(p.RunID)})

	case "app.send":
		var p struct {
			Keys []keymap.Key `json:"keys"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return errResp(err)
		}
		if len(p.Keys) == 0 {
			return errResp(errors.New("keys are required"))
		}
		delivered := s.tellWindows(pushEvent{Event: "app_keys", Keys: p.Keys})
		if delivered == 0 {
			return errResp(errors.New("no running mabuchii TUI connected to daemon"))
		}
		return okResp(map[string]any{"delivered": delivered, "count": len(p.Keys)})

	case "app.page":
		var p struct {
			Page string `json:"page"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return errResp(err)
		}
		return okResp(map[string]int{"delivered": s.tellWindows(pushEvent{Event: "app_page", Text: p.Page})})

	case "app.notice":
		var p struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return errResp(err)
		}
		s.broadcast(pushEvent{Event: "notice", Text: p.Text})
		return okResp(map[string]bool{"ok": true})

	case "agent.hook", "agent.event":
		ev, err := signals.ParseHookPayload(req.Params)
		if err != nil {
			return errResp(err)
		}
		subVer := s.signals.SubagentsVersion()
		res := s.signals.IngestHook(store.Capturing(context.Background()), ev)
		if res.TookPrompt {
			s.mux.PromptTaken(res.PaneID)
		} else if res.EndedSession {
			s.mux.SessionEnded(res.PaneID)
		} else if res.EndedTurn {
			s.mux.TurnEnded(res.PaneID)
		} else if res.State != "" {
			s.mux.SetAgentStatus(res.PaneID, res.State)
		}
		if s.signals.SubagentsVersion() != subVer {
			s.broadcastSubagents()
		}
		s.broadcastStore()
		s.broadcast(pushEvent{Event: "panes", PaneID: res.PaneID, Panes: s.mux.List()})
		return okResp(res)

	default:
		return errResp(fmt.Errorf("unknown daemon method %q", req.Method))
	}
}

func (s *Server) paneRuntimeProps(ctx context.Context, info mux.PaneInfo) (props map[string]any, statusOrMetaChanged, termChanged bool) {
	props = map[string]any{
		"harness":   info.Harness,
		"model":     info.Model,
		"runStatus": info.Status,
		"command":   info.Command,
		"cwd":       info.Cwd,
	}
	if info.TermStatus != "" {
		props["termStatus"] = info.TermStatus
	}
	existing, err := s.store.Get(ctx, domain.Ref{Kind: "pane", ID: info.ID})
	if err != nil {
		// New pane record: seed spawn-time title, taskId, laneId, and projectId.
		props["title"] = info.Title
		props["taskId"] = info.TaskID
		if info.LaneID != "" {
			props["laneId"] = info.LaneID
		}
		if info.ProjectID != "" {
			props["projectId"] = info.ProjectID
		}
		return props, true, info.TermStatus != ""
	}
	// Preserve user-edited title and reassigned taskId/laneId/projectId on existing pane records.
	if strings.TrimSpace(existing.StringProp("title")) == "" && info.Title != "" {
		props["title"] = info.Title
	}
	if _, hasTask := existing.Props["taskId"]; !hasTask && info.TaskID != "" {
		props["taskId"] = info.TaskID
	}
	if _, hasLane := existing.Props["laneId"]; !hasLane && info.LaneID != "" {
		props["laneId"] = info.LaneID
	}
	if _, hasProj := existing.Props["projectId"]; !hasProj && info.ProjectID != "" {
		props["projectId"] = info.ProjectID
	}
	if existing.BoolProp("archived") {
		props["runStatus"] = "archived"
	} else if info.Status != "running" && existing.StringProp("runStatus") == "running" {
		props[domain.LastWorkProp] = time.Now().UTC().Format(time.RFC3339Nano)
	}
	statusOrMetaChanged = existing.StringProp("runStatus") != fmt.Sprint(props["runStatus"]) ||
		existing.StringProp("harness") != info.Harness ||
		existing.StringProp("model") != info.Model ||
		existing.StringProp("command") != info.Command ||
		existing.StringProp("cwd") != info.Cwd
	termChanged = info.TermStatus != "" && existing.StringProp("termStatus") != info.TermStatus
	// Idle PTY repaints or typing echoes may toggle termStatus without running work;
	// keep pane.updatedAt intact unless runStatus/metadata changed or the pane is running.
	if !statusOrMetaChanged && info.Status != "running" {
		props["updatedAt"] = existing.UpdatedAt
	}
	return props, statusOrMetaChanged, termChanged
}

func (s *Server) flushPanesToStore() {
	if s.store == nil || s.mux == nil {
		return
	}
	ctx, cancel := context.WithTimeout(domain.WithBackgroundOrigin(context.Background(), "Daemon"), 2*time.Second)
	defer cancel()
	for _, info := range s.mux.List() {
		props, _, _ := s.paneRuntimeProps(ctx, info)
		if plainText, err := s.mux.SnapshotText(info.ID); err == nil {
			if tail := signals.CleanTerminalCapture(plainText, 24); tail != "" {
				// Preserve structured hook lastOutput if already captured by a hook.
				if existing, gerr := s.store.Get(ctx, domain.Ref{Kind: "pane", ID: info.ID}); gerr != nil ||
					existing.StringProp("captureSource") != "hook" ||
					strings.TrimSpace(existing.StringProp("lastOutput")) == "" {
					props["lastOutput"] = tail
				}
			}
		}
		_, _ = s.store.Upsert(ctx, "pane", info.ID, props)
	}
}

// activeEvery is how often steady output from a running pane moves its "last changed" time.
// Open windows have the exact time of the last output from the daemon while running.
const activeEvery = 5 * time.Second

func (s *Server) onPaneStateChange(info mux.PaneInfo, plainText string) {
	if s.stopping.Load() || !s.work.begin() {
		return
	}
	defer s.work.end()
	ctx := domain.WithBackgroundOrigin(context.Background(), "Daemon")
	props, statusOrMetaChanged, termChanged := s.paneRuntimeProps(ctx, info)
	paneRec, _ := s.store.Upsert(ctx, "pane", info.ID, props)
	if info.Status == "running" && time.Since(paneRec.UpdatedAt) >= activeEvery {
		// Only active running output advances updatedAt; idle PTY repaints never do.
		_, _ = s.store.SetProperty(ctx, paneRec.Ref(), "updatedAt", time.Now().UTC().Format(time.RFC3339Nano))
	}
	taskID := strings.TrimSpace(info.TaskID)
	if taskID == "" {
		taskID = strings.TrimSpace(paneRec.StringProp("taskId"))
	}

	s.updateTurn(ctx, info, plainText)

	if s.signals != nil && !info.Alive && s.signals.ClearSubagents(info.ID) {
		s.broadcastSubagents()
	}
	if s.signals != nil && plainText != "" {
		s.signals.ScanScreen(store.Capturing(ctx), info.ID, taskID, plainText, signals.NewTyping(info.Unsent, info.Box == mux.BoxUnsure))
	}
	if statusOrMetaChanged || termChanged || info.Status == "running" {
		s.broadcast(pushEvent{Event: "panes", PaneID: info.ID, Panes: s.mux.List()})
	}
}
