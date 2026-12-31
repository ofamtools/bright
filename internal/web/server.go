package web

import (
	"cmp"
	"context"
	"crypto/tls"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/web/webshare"

	mdweb "github.com/ofamtools/o-mdweb"
	"github.com/ofamtools/o-mdweb/webauth"
	"github.com/ofamtools/o-mdweb/webtls"
)

//go:embed ui.html
var uiHTML []byte

// DefaultAddr is the preferred loopback address for the Mabuchii local web UI.
const DefaultAddr = "127.0.0.1:7420"

// DefaultLANAddr is the default wildcard bind address when web.listen_lan is enabled.
const DefaultLANAddr = "0.0.0.0:7420"

// Server hosts the live local Mabuchii Web UI and JSON/SSE API over the shared
// SQLite store, live multiplexer, and universal catalog dispatcher.
// Strictly encapsulated: zero exported fields.
type Server struct {
	mu             sync.RWMutex
	store          *store.Store
	catalog        *catalog.Catalog
	actionPolicy   *webauth.ActionPolicy
	mux            mux.Backend
	dispatcher     *dispatch.Dispatcher
	wantAddr       string
	url            string
	lanURL         string
	tlsActive      bool
	tlsOverride    *bool
	token          string
	tokenPath      string
	preserveToken  bool
	ownsTokenFile  bool
	attachmentsDir string
	listener       net.Listener
	httpSrv        *http.Server
	mdWeb          *mdweb.Handler
	share          *webshare.Manager
	subs           map[chan domain.Event]struct{}
	stopCh         chan struct{}
	stopOnce       sync.Once
}

// DocumentIndexPath returns where the index of viewed documents is kept for the
// database at dbPath: beside it, or only in memory when the database has no file.
func DocumentIndexPath(dbPath string) string {
	if dbPath == "" || dbPath == ":memory:" {
		return "memory"
	}
	return filepath.Join(filepath.Dir(dbPath), "mdweb-index.json")
}

// NewServer constructs a local Web UI server backed by st, cat, m, and disp.
func NewServer(st *store.Store, cat *catalog.Catalog, m mux.Backend, disp *dispatch.Dispatcher, addr string) *Server {
	dbPath := ""
	if st != nil {
		dbPath = st.Path()
	}
	md := mdweb.NewHandler(mdweb.Config{
		BasePath:             "/md",
		AllowAnyLocalFile:    true,
		IndexPath:            DocumentIndexPath(dbPath),
		IndexRefreshInterval: mdweb.DefaultIndexRefreshInterval,
		CLIOpenHint:          "mabu web open <file>",
	})
	tok, _ := webauth.GenerateAuthToken()
	var policy *webauth.ActionPolicy
	if cat != nil {
		policy = buildActionPolicy(cat)
	} else {
		policy = defaultActionPolicy()
	}
	s := &Server{
		store:        st,
		catalog:      cat,
		actionPolicy: policy,
		mux:          m,
		dispatcher:   disp,
		wantAddr:     strings.TrimSpace(addr),
		token:        tok,
		tokenPath:    webauth.AuthTokenPath(dbPath),
		mdWeb:        md,
		share:        webshare.NewManager(),
		subs:         make(map[chan domain.Event]struct{}),
		stopCh:       make(chan struct{}),
	}
	if st != nil {
		st.Subscribe(func(ev domain.Event) {
			s.broadcast(ev)
		})
	}
	return s
}

// SetTLSEnabled explicitly overrides web.tls_enabled for this Server before Start.
func (s *Server) SetTLSEnabled(on bool) {
	s.mu.Lock()
	s.tlsOverride = &on
	s.mu.Unlock()
}

// SetPreserveToken marks this server as a secondary/auxiliary Web server so Start
// reuses any existing valid token file on disk without overwriting it, and Stop
// never removes another server's token file.
func (s *Server) SetPreserveToken(on bool) {
	s.mu.Lock()
	s.preserveToken = on
	s.mu.Unlock()
}

// Start binds the TCP listener (loopback or LAN when web.listen_lan is enabled,
// with optional self-signed TLS when web.tls_enabled is enabled) and serves HTTP(S).
func (s *Server) Start() (string, error) {
	s.mu.Lock()
	if s.listener != nil {
		u := s.url
		s.mu.Unlock()
		return u, nil
	}
	addr := s.wantAddr
	tok := s.token
	tokenPath := s.tokenPath
	preserveToken := s.preserveToken
	tlsOverride := s.tlsOverride
	s.mu.Unlock()

	if addr == "" {
		if s.settingBool(context.Background(), SettingWebListenLAN, false) {
			addr = DefaultLANAddr
		} else {
			addr = DefaultAddr
		}
	}

	ln, err := net.Listen("tcp", addr)
	usedFallbackPort := false
	if err != nil && (addr == DefaultAddr || addr == DefaultLANAddr) {
		fallback := "127.0.0.1:0"
		if addr == DefaultLANAddr {
			fallback = "0.0.0.0:0"
		}
		ln, err = net.Listen("tcp", fallback)
		usedFallbackPort = err == nil
	}
	if err != nil {
		return "", fmt.Errorf("web listen %s: %w", addr, err)
	}

	persistToken := s.settingBool(context.Background(), SettingWebPersistAuthToken, true)
	existingToken := ""
	if tokenPath != "" {
		existingToken = webauth.ReadTokenFile(tokenPath)
	}
	reuseExisting := existingToken != "" && (persistToken || preserveToken || usedFallbackPort)
	ownsTokenFile := existingToken == "" || (!preserveToken && !usedFallbackPort)
	if reuseExisting {
		tok = existingToken
	} else if tok == "" {
		var terr error
		tok, terr = webauth.GenerateAuthToken()
		if terr != nil {
			_ = ln.Close()
			return "", terr
		}
	}

	useTLS := s.settingBool(context.Background(), SettingWebTLSEnabled, false)
	if tlsOverride != nil {
		useTLS = *tlsOverride
	}
	scheme := "http"
	if useTLS {
		dataDir := ""
		if tokenPath != "" {
			dataDir = filepath.Dir(tokenPath)
		} else if s.store != nil {
			if p := strings.TrimSpace(s.store.Path()); p != "" && p != ":memory:" && !strings.HasPrefix(p, "file:") {
				dataDir = filepath.Dir(p)
			}
		}
		tlsCfg, terr := webtls.LoadTLSConfigWithOptions(dataDir, webtls.CertOptions{
			CommonName:   "Mabuchii Local Web UI",
			Organization: "Mabuchii Local",
		})
		if terr != nil {
			_ = ln.Close()
			return "", fmt.Errorf("web tls: %w", terr)
		}
		ln = tls.NewListener(ln, tlsCfg)
		scheme = "https"
	}

	if tokenPath != "" && !reuseExisting {
		if err := webauth.WriteTokenFile(tokenPath, tok); err != nil {
			_ = ln.Close()
			return "", fmt.Errorf("write web auth token: %w", err)
		}
	}

	var handler http.Handler = s.routes()
	if s.mdWeb != nil {
		handler = s.mdWeb.WrapHostDispatch(handler)
	}
	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	rawURL := scheme + "://" + ln.Addr().String()
	u := webtls.LoopbackURL(rawURL)
	lanURL := webtls.LANURL(rawURL)

	s.mu.Lock()
	s.token = tok
	s.ownsTokenFile = ownsTokenFile
	s.listener = ln
	s.httpSrv = httpSrv
	s.url = u
	s.lanURL = lanURL
	s.tlsActive = useTLS
	s.mu.Unlock()

	go func() {
		_ = httpSrv.Serve(ln)
	}()
	return u, nil
}

// Stop gracefully closes the HTTP listener, stops any active share tunnel, and notifies SSE subscribers.
func (s *Server) Stop(ctx context.Context) error {
	var err error
	s.stopOnce.Do(func() {
		close(s.stopCh)
		if s.share != nil {
			s.share.Stop()
		}
		s.mu.Lock()
		srv := s.httpSrv
		ln := s.listener
		md := s.mdWeb
		tokenPath := s.tokenPath
		tok := s.token
		ownsTokenFile := s.ownsTokenFile
		s.httpSrv = nil
		s.listener = nil
		s.url = ""
		s.lanURL = ""
		s.tlsActive = false
		s.ownsTokenFile = false
		for ch := range s.subs {
			close(ch)
			delete(s.subs, ch)
		}
		s.mu.Unlock()
		if ownsTokenFile && !s.settingBool(context.Background(), SettingWebPersistAuthToken, true) {
			webauth.RemoveTokenFileIfMatch(tokenPath, tok)
		}
		if md != nil {
			md.Close()
		}
		if srv != nil {
			err = srv.Shutdown(ctx)
		} else if ln != nil {
			err = ln.Close()
		}
	})
	return err
}

// URL returns the active loopback URL (e.g. "http://127.0.0.1:7420"), or empty if stopped.
func (s *Server) URL() string {
	s.mu.RLock()
	u := s.url
	s.mu.RUnlock()
	return u
}

// LANURL returns the active LAN URL (e.g. "http://192.168.1.42:7420") when bound to LAN, or "".
func (s *Server) LANURL() string {
	s.mu.RLock()
	u := s.lanURL
	s.mu.RUnlock()
	return u
}

// TLSEnabled reports whether this server is serving HTTPS.
func (s *Server) TLSEnabled() bool {
	s.mu.RLock()
	on := s.tlsActive
	s.mu.RUnlock()
	return on
}

// StartShare starts an ephemeral HTTPS share tunnel / transfer session targeting this server.
func (s *Server) StartShare(ctx context.Context, ttlMin int, password, provider string) (webshare.Status, error) {
	if ttlMin <= 0 {
		ttlMin = s.settingInt(ctx, SettingWebShareTTLMin, webshare.DefaultTTLMinutes)
	}
	return s.share.Start(ctx, webshare.StartOptions{
		LocalURL: s.URL(),
		LANURL:   s.LANURL(),
		TTL:      time.Duration(ttlMin) * time.Minute,
		Password: password,
		Provider: provider,
		Store:    s.store,
	})
}

// StopShare stops the active share tunnel session.
func (s *Server) StopShare() webshare.Status { return s.share.Stop() }

// ShareStatus returns the current share tunnel status.
func (s *Server) ShareStatus() webshare.Status { return s.share.Status() }

var execAllowed atomic.Bool

// AllowExec lets OpenBrowser start the real browser. Only main of cmd/mabu calls it.
func AllowExec() { execAllowed.Store(true) }

// OpenBrowser launches targetURL in the OS default browser (no-op when MABUCHII_NO_EXEC=1
// or when AllowExec was not called and MABUCHII_NO_EXEC is not "0").
func OpenBrowser(targetURL string) error {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return errors.New("web URL is empty")
	}
	if env := domain.Env("NO_EXEC"); env == "1" || (env != "0" && !execAllowed.Load()) {
		return nil
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	default:
		cmd = exec.Command("xdg-open", targetURL)
	}
	return cmd.Start()
}

func (s *Server) broadcast(ev domain.Event) {
	s.mu.RLock()
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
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

func (s *Server) routes() http.Handler {
	muxHTTP := http.NewServeMux()
	if s.mdWeb != nil {
		muxHTTP.Handle("/md", http.RedirectHandler("/md/", http.StatusMovedPermanently))
		muxHTTP.Handle("/md/", s.mdWeb)
		filesAlias := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			target := (&url.URL{Path: "/md" + r.URL.Path, RawQuery: r.URL.RawQuery}).String()
			http.Redirect(w, r, target, http.StatusTemporaryRedirect)
		})
		muxHTTP.Handle("/files", filesAlias)
		muxHTTP.Handle("/files/", filesAlias)
	}
	upload := s.newUploadHandler()
	muxHTTP.HandleFunc("/", s.handleIndex)
	muxHTTP.HandleFunc("/login", s.handleLogin)
	muxHTTP.HandleFunc("/upload", upload.ServePage)
	muxHTTP.HandleFunc("/api/upload", upload.ServeUpload)
	muxHTTP.HandleFunc("/api/upload/auth", upload.ServeAuth)
	muxHTTP.HandleFunc("/api/upload/files", upload.ServeFiles)
	muxHTTP.HandleFunc("/api/upload/download/", upload.ServeDownload)
	muxHTTP.HandleFunc("/api/overview", s.handleOverview)
	muxHTTP.HandleFunc("/api/live", s.handleEvents)
	// A tab from before v0.3.89 kept its connection here for good. This answer makes it stop.
	muxHTTP.HandleFunc("/api/events", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	muxHTTP.HandleFunc("/api/nouns", s.handleNouns)
	muxHTTP.HandleFunc("/api/records", s.handleRecords)
	muxHTTP.HandleFunc("/api/record/", s.handleRecordDetail)
	muxHTTP.HandleFunc("/api/panes", s.handlePanes)
	muxHTTP.HandleFunc("/api/panes/", s.handlePaneSubroute)
	muxHTTP.HandleFunc("/api/action", s.handleAction)
	return s.withSecurity(muxHTTP)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && !strings.HasPrefix(r.URL.Path, "/page/") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(uiHTML)
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	today := time.Now().Format("2006-01-02")
	info := buildinfo.Current()

	tasks, _ := s.store.List(ctx, domain.Query{Kind: "task", Limit: 1000})
	openTasks, todayTasks := 0, len(dispatch.TodayTasks(ctx, s.store, today).Rows(tasks, tasks))
	for _, tk := range tasks {
		if tk.BoolProp("archived") {
			continue
		}
		if tk.StringProp("status") != "done" {
			openTasks++
		}
	}
	pages, _ := s.store.List(ctx, domain.Query{Kind: "page", Limit: 500})
	activePages := 0
	for _, p := range pages {
		if !p.BoolProp("archived") {
			activePages++
		}
	}
	questions, _ := s.store.List(ctx, domain.Query{Kind: "decision", Limit: 500})
	older, _ := s.store.List(ctx, domain.Query{Kind: "question", Limit: 500}) // saved without the noun decision
	questions = append(questions, older...)
	openQuestions, needsAnswer := 0, []string{}
	for _, q := range questions {
		if domain.NeedsAnswer(q) {
			openQuestions++
			needsAnswer = append(needsAnswer, q.ID)
		}
	}
	services, _ := s.store.List(ctx, domain.Query{Kind: "service", Limit: 200})
	runningServices := 0
	for _, sv := range services {
		if !sv.BoolProp("archived") && sv.StringProp("status") == "running" {
			runningServices++
		}
	}
	var livePanes []mux.PaneInfo
	if s.mux != nil {
		livePanes = s.mux.List()
	}
	schemas, _ := s.store.NounSchemas(ctx)
	counts, _ := s.store.CountByKind(ctx)

	writeJSON(w, http.StatusOK, map[string]any{
		"version":         info.Version,
		"commit":          info.Commit,
		"webUrl":          s.URL(),
		"lanUrl":          s.LANURL(),
		"tlsEnabled":      s.TLSEnabled(),
		"shareUrl":        s.ShareStatus().PublicURL,
		"today":           today,
		"livePaneCount":   len(livePanes),
		"openTaskCount":   openTasks,
		"todayTaskCount":  todayTasks,
		"pageCount":       activePages,
		"openQuestions":   openQuestions,
		"needsAnswer":     needsAnswer,
		"runningServices": runningServices,
		"schemas":         schemas,
		"counts":          counts,
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan domain.Event, 32)
	s.mu.Lock()
	select {
	case <-s.stopCh:
		s.mu.Unlock()
		return
	default:
		s.subs[ch] = struct{}{}
	}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}()

	_, _ = fmt.Fprint(w, "event: ready\ndata: {\"ok\":true}\n\n")
	flusher.Flush()

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.stopCh:
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			b, _ := json.Marshal(map[string]any{
				"seq":  ev.Seq,
				"kind": ev.Kind,
				"ref":  ev.Ref.String(),
			})
			_, _ = fmt.Fprintf(w, "event: store\ndata: %s\n\n", b)
			flusher.Flush()
		case <-ping.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleNouns(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	schemas, err := s.store.NounSchemas(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	counts, _ := s.store.CountByKind(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"schemas": schemas,
		"counts":  counts,
	})
}

func (s *Server) handleRecords(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	includeArchived := r.URL.Query().Get("archived") == "1"
	todayOnly := r.URL.Query().Get("today") == "1"
	limit := 250
	if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil && n > 0 && n <= 2000 {
			limit = n
		}
	}
	recs, err := s.store.List(ctx, domain.Query{
		Kind:            kind,
		Search:          search,
		IncludeArchived: includeArchived,
		Limit:           limit,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	inherited := []string{} // the tasks that are on the day only through a parent
	if kind == "task" {
		recs = orderTasksTree(recs)
		date := cmp.Or(strings.TrimSpace(r.URL.Query().Get("date")), time.Now().Format("2006-01-02"))
		day := dispatch.TodayTasks(ctx, s.store, date)
		if todayOnly {
			recs = day.Rows(recs, recs)
		}
		for _, tk := range recs {
			if day.Inherited(tk.ID) {
				inherited = append(inherited, tk.ID)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kind":           kind,
		"records":        recs,
		"inheritedToday": inherited,
	})
}

func (s *Server) handleRecordDetail(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/record/")
	kind, id, ok := strings.Cut(path, "/")
	if !ok || kind == "" || id == "" {
		writeErr(w, http.StatusBadRequest, errors.New("expected /api/record/{kind}/{id}"))
		return
	}
	ctx := r.Context()
	ref := domain.Ref{Kind: kind, ID: id}
	rec, err := s.store.Get(ctx, ref)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	rels, _ := s.store.Related(ctx, ref, "")
	var schema domain.NounSchema
	if schemas, serr := s.store.NounSchemas(ctx); serr == nil {
		for _, sc := range schemas {
			if sc.Kind == kind {
				schema = sc
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"record":    rec,
		"relations": rels,
		"schema":    schema,
	})
}

func (s *Server) handlePanes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var live []mux.PaneInfo
	if s.mux != nil {
		live = s.mux.List()
	}
	saved, _ := s.store.List(ctx, domain.Query{Kind: "pane", Limit: 200})
	writeJSON(w, http.StatusOK, map[string]any{
		"live":  live,
		"saved": saved,
	})
}

func (s *Server) handlePaneSubroute(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/panes/")
	paneID, action, ok := strings.Cut(path, "/")
	if !ok || paneID == "" {
		writeErr(w, http.StatusBadRequest, errors.New("expected /api/panes/{id}/snapshot or /send"))
		return
	}
	switch action {
	case "snapshot":
		s.handlePaneSnapshot(w, r, paneID)
	case "send":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
			return
		}
		if s.isExecAction("pane.send") && !s.allowExecActions(r.Context()) {
			writeErr(w, http.StatusForbidden, fmt.Errorf("action %q is disabled over HTTP; enable setting %q to allow it", "pane.send", SettingWebAllowExecActions))
			return
		}
		var body struct {
			Text   string `json:"text"`
			Submit *bool  `json:"submit"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, decodeErrorStatus(err), err)
			return
		}
		submit := true
		if body.Submit != nil {
			submit = *body.Submit
		}
		res, err := s.dispatcher.Execute(actionhistory.WithSurface(domain.WithOrigin(r.Context(), domain.OriginWebPage), "web"), "pane.send", map[string]any{
			"id":     paneID,
			"text":   body.Text,
			"submit": submit,
		})
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handlePaneSnapshot(w http.ResponseWriter, r *http.Request, paneID string) {
	if s.mux != nil {
		type historySnapper interface {
			SnapshotHistory(paneID string) (mux.PaneHistory, error)
		}
		if hs, ok := s.mux.(historySnapper); ok {
			if hist, err := hs.SnapshotHistory(paneID); err == nil {
				writeJSON(w, http.StatusOK, map[string]any{
					"paneId":     paneID,
					"live":       true,
					"lines":      hist.Lines,
					"scrollback": hist.Scrollback,
					"cols":       hist.Cols,
					"rows":       hist.Rows,
					"text":       strings.Join(hist.Lines, "\n"),
				})
				return
			}
		}
		if txt, err := s.mux.SnapshotText(paneID); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"paneId": paneID,
				"live":   true,
				"lines":  strings.Split(txt, "\n"),
				"text":   txt,
			})
			return
		}
	}
	if rec, err := s.store.Get(r.Context(), domain.Ref{Kind: "pane", ID: paneID}); err == nil {
		txt := rec.StringProp("lastOutput")
		writeJSON(w, http.StatusOK, map[string]any{
			"paneId": paneID,
			"live":   false,
			"lines":  strings.Split(txt, "\n"),
			"text":   txt,
		})
		return
	}
	writeErr(w, http.StatusNotFound, fmt.Errorf("pane %q not found", paneID))
}

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	var req struct {
		Action string         `json:"action"`
		Args   map[string]any `json:"args"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, decodeErrorStatus(err), err)
		return
	}
	if strings.TrimSpace(req.Action) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("action is required"))
		return
	}
	if s.isWebSecuritySettingMutation(req.Action, req.Args) {
		writeErr(w, http.StatusForbidden, errors.New("web.* security settings cannot be modified over HTTP; edit them in the TUI or CLI"))
		return
	}
	if s.isExecAction(req.Action) && !s.allowExecActions(r.Context()) {
		writeErr(w, http.StatusForbidden, fmt.Errorf("action %q is disabled over HTTP; enable setting %q to allow it", req.Action, SettingWebAllowExecActions))
		return
	}
	res, err := s.dispatcher.Execute(actionhistory.WithSurface(domain.WithOrigin(r.Context(), domain.OriginWebPage), "web"), req.Action, req.Args)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func orderTasksTree(all []domain.Record) []domain.Record {
	byID := make(map[string]domain.Record, len(all))
	children := map[string][]domain.Record{}
	for _, tk := range all {
		byID[tk.ID] = tk
	}
	for _, tk := range all {
		pid := tk.StringProp("parentId")
		if pid != "" {
			if _, ok := byID[pid]; !ok {
				pid = ""
			}
		}
		children[pid] = append(children[pid], tk)
	}
	for pid := range children {
		slices.SortFunc(children[pid], func(a, b domain.Record) int {
			if oa, ob := a.IntProp("order"), b.IntProp("order"); oa != ob {
				return cmp.Compare(oa, ob)
			}
			return a.CreatedAt.Compare(b.CreatedAt)
		})
	}
	out := make([]domain.Record, 0, len(all))
	seen := map[string]bool{}
	var walk func(pid string)
	walk = func(pid string) {
		for _, ch := range children[pid] {
			if seen[ch.ID] {
				continue
			}
			seen[ch.ID] = true
			out = append(out, ch)
			walk(ch.ID)
		}
	}
	walk("")
	for _, tk := range all {
		if !seen[tk.ID] {
			out = append(out, tk)
		}
	}
	return out
}
