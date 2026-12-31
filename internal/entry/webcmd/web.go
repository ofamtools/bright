package webcmd

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/entry/launch"
	"ofam.dev/mabuchii/internal/entry/webcmd/sharecmd"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/web"

	mdweb "github.com/ofamtools/o-mdweb"
)

const (
	defaultMDWebPort     = 4173
	defaultDashboardPort = 7420
)

const webUsage = `Usage:
  mabu web [<PATH|URL>] [--no-open] [--json]
  mabu web open [<PATH|URL>] [--no-open] [--json]
  mabu web url [<PATH>] [--auth] [--json]
  mabu web token [--copy] [--json]
  mabu web share [--ttl 30m] [--password PW] [--provider auto|cloudflared|tailscale|lan] [--copy] [--detach] [--stop] [--status] [--json]
  mabu web serve [<PATH>] [--addr ADDR] [--host HOST] [--port PORT] [--open] [--sort ORDER] [--index PATH]
  mabu web actions [--file PATH]

Subcommands:
  open [<PATH|URL>] Open the Mabuchii Web UI, a local Web URL, or a file/dir authenticated in the browser
  url [<PATH>]      Print the daemon Web UI URL or local file/directory URL (use --auth to append ?token=)
  token             Show the active Web auth token, Web URL, and LAN URL (--copy copies token to clipboard)
  share             Start/stop an ephemeral HTTPS share tunnel for bidirectional file upload/download
  serve [<PATH>]    Run a standalone Mabuchii Web UI server, or a standalone mdweb server for PATH
  actions           Stream live mdweb user action events from the running daemon as JSON lines
  help              Show this help

Flags:
  --no-open         Print URL without launching the browser (open)
  --auth            Append ?token=<active-token> for ready-to-open browser auth (url)
  --copy            Copy auth token (token) or share URL + password (share) to clipboard
  --json            Output JSON (open, url, token, share)
  --ttl DUR         Share tunnel lifetime, e.g. 30m or 1h (share; defaults to web.share_ttl_min)
  --password PW     Explicit transfer password (share; generates short-lived code if omitted)
  --provider NAME   Share provider: auto, cloudflared, tailscale, lan (share)
  --detach          Keep share tunnel running in the daemon after printing info (share)
  --stop            Stop the active share tunnel (share)
  --status          Show current share tunnel status (share)
  --addr, -a ADDR   Listen address for serve (cannot be combined with --host/--port)
  --host HOST       Bind host for serve (default: 127.0.0.1)
  --port PORT       TCP port for serve (default: 4173 with PATH, 7420 for dashboard; 0 picks a free port)
  --open            Open the served URL in the default browser (serve)
  --sort ORDER      Directory listing sort order: name, created-desc, modified-desc (serve)
  --index PATH      Persistent mdweb index JSON path (serve)
  --file PATH       Filter action events to a specific file path (actions)`

type webCmdSpec struct {
	sub          string
	path         string
	noOpen       bool
	open         bool
	auth         bool
	copyClip     bool
	jsonOut      bool
	detach       bool
	stopShare    bool
	statusShare  bool
	ttlMinutes   int
	password     string
	provider     string
	addr         string
	host         string
	hostExplicit bool
	port         int
	portExplicit bool
	sortOrder    string
	indexPath    string
	fileFilter   string
}

func parseWebArgs(args []string) (webCmdSpec, error) {
	if len(args) == 0 {
		return webCmdSpec{sub: "open"}, nil
	}

	var spec webCmdSpec
	var rest []string
	switch args[0] {
	case "help", "--help", "-h":
		return webCmdSpec{sub: "help"}, nil
	case "open", "url", "token", "share", "serve", "actions":
		spec.sub = args[0]
		rest = args[1:]
	default:
		// Smart shorthand: `mabu web <PATH> [flags]` behaves like `mabu web open <PATH> [flags]`.
		spec.sub = "open"
		rest = args
	}

	var positionals []string
	afterDoubleDash := false
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		if afterDoubleDash {
			positionals = append(positionals, arg)
			continue
		}
		if arg == "--" {
			afterDoubleDash = true
			continue
		}
		if arg == "--help" || arg == "-h" {
			return webCmdSpec{sub: "help"}, nil
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positionals = append(positionals, arg)
			continue
		}

		name, eqVal, hasEq := strings.Cut(arg, "=")
		nextVal := func() (string, error) {
			if hasEq {
				return eqVal, nil
			}
			if i+1 >= len(rest) {
				return "", fmt.Errorf("flag %q requires a value", name)
			}
			i++
			return rest[i], nil
		}
		parseBool := func() (bool, error) {
			if !hasEq {
				return true, nil
			}
			v, err := strconv.ParseBool(eqVal)
			if err != nil {
				return false, fmt.Errorf("invalid boolean value %q for %s", eqVal, name)
			}
			return v, nil
		}

		switch spec.sub {
		case "open":
			switch name {
			case "--no-open":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.noOpen = v
			case "--json":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.jsonOut = v
			default:
				return webCmdSpec{}, fmt.Errorf("unknown flag %q for mabu web open", name)
			}

		case "url":
			switch name {
			case "--auth":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.auth = v
			case "--json":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.jsonOut = v
			default:
				return webCmdSpec{}, fmt.Errorf("unknown flag %q for mabu web url", name)
			}

		case "token":
			switch name {
			case "--copy":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.copyClip = v
			case "--json":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.jsonOut = v
			default:
				return webCmdSpec{}, fmt.Errorf("unknown flag %q for mabu web token", name)
			}

		case "share":
			switch name {
			case "--ttl":
				v, err := nextVal()
				if err != nil {
					return webCmdSpec{}, err
				}
				mins, err := parseTTLMinutes(v)
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.ttlMinutes = mins
			case "--password":
				v, err := nextVal()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.password = v
			case "--provider":
				v, err := nextVal()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.provider = v
			case "--copy":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.copyClip = v
			case "--detach":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.detach = v
			case "--stop":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.stopShare = v
			case "--status":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.statusShare = v
			case "--json":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.jsonOut = v
			default:
				return webCmdSpec{}, fmt.Errorf("unknown flag %q for mabu web share", name)
			}

		case "serve":
			switch name {
			case "--addr", "-a":
				v, err := nextVal()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.addr = v
			case "--host":
				v, err := nextVal()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.host = v
				spec.hostExplicit = true
			case "--port":
				v, err := nextVal()
				if err != nil {
					return webCmdSpec{}, err
				}
				p, err := strconv.Atoi(v)
				if err != nil || p < 0 || p > 65535 {
					return webCmdSpec{}, fmt.Errorf("invalid port %q (expected 0-65535)", v)
				}
				spec.port = p
				spec.portExplicit = true
			case "--open":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.open = v
			case "--sort":
				v, err := nextVal()
				if err != nil {
					return webCmdSpec{}, err
				}
				norm, err := mdweb.ParseDirSort(v)
				if err != nil {
					return webCmdSpec{}, fmt.Errorf("--sort: %w", err)
				}
				spec.sortOrder = norm
			case "--index":
				v, err := nextVal()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.indexPath = v
			default:
				return webCmdSpec{}, fmt.Errorf("unknown flag %q for mabu web serve", name)
			}

		case "actions":
			switch name {
			case "--file":
				v, err := nextVal()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.fileFilter = v
			default:
				return webCmdSpec{}, fmt.Errorf("unknown flag %q for mabu web actions", name)
			}
		}
	}

	switch spec.sub {
	case "actions", "token", "share":
		if len(positionals) > 0 {
			return webCmdSpec{}, fmt.Errorf("unexpected argument %q for mabu web %s", positionals[0], spec.sub)
		}
	case "open", "url", "serve":
		if len(positionals) > 1 {
			return webCmdSpec{}, fmt.Errorf("unexpected extra argument %q for mabu web %s", positionals[1], spec.sub)
		}
		if len(positionals) == 1 {
			spec.path = positionals[0]
		}
	}

	if spec.sub == "serve" && spec.addr != "" && (spec.hostExplicit || spec.portExplicit) {
		return webCmdSpec{}, errors.New("cannot combine --addr with --host or --port")
	}

	return spec, nil
}

func resolveServeAddr(spec webCmdSpec) string {
	if addr := strings.TrimSpace(spec.addr); addr != "" {
		return addr
	}
	host := strings.TrimSpace(spec.host)
	if host == "" {
		host = "127.0.0.1"
	}
	port := defaultDashboardPort
	if spec.path != "" {
		port = defaultMDWebPort
	}
	if spec.portExplicit {
		port = spec.port
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func statWebPath(pathArg string) (absPath string, isDir bool, err error) {
	absPath, err = filepath.Abs(pathArg)
	if err != nil {
		return "", false, fmt.Errorf("resolve path %q: %w", pathArg, err)
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return "", false, fmt.Errorf("stat %q: %w", absPath, err)
	}
	return absPath, info.IsDir(), nil
}

func buildWebTargetURL(baseURL, absPath string, isDir bool) string {
	base := strings.TrimRight(baseURL, "/")
	if absPath == "" {
		return base
	}
	return base + mdweb.PathURL("/md", absPath, isDir)
}

func Run(ctx context.Context, dbPath, sockPath string, args []string) error {
	spec, err := parseWebArgs(args)
	if err != nil {
		return err
	}
	switch spec.sub {
	case "help":
		fmt.Println(webUsage)
		return nil
	case "open", "url":
		return runWebOpenOrURL(dbPath, sockPath, spec, os.Stdout)
	case "token":
		return sharecmd.RunToken(dbPath, sockPath, sharecmd.TokenOptions{CopyClip: spec.copyClip, JSONOut: spec.jsonOut}, os.Stdout)
	case "share":
		return sharecmd.RunShare(ctx, dbPath, sockPath, sharecmd.ShareOptions{
			TTLMinutes: spec.ttlMinutes, Password: spec.password, Provider: spec.provider,
			CopyClip: spec.copyClip, Detach: spec.detach, Stop: spec.stopShare,
			Status: spec.statusShare, JSONOut: spec.jsonOut,
		}, os.Stdout)
	case "serve":
		if spec.path != "" {
			return runWebServePath(ctx, dbPath, spec, os.Stdout)
		}
		return runWebServeDashboard(ctx, dbPath, sockPath, spec, os.Stdout)
	case "actions":
		return runWebActions(ctx, dbPath, sockPath, spec.fileFilter, os.Stdout)
	default:
		return fmt.Errorf("unknown web subcommand %q (expected: open, url, serve, actions)", spec.sub)
	}
}

func isHTTPURL(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func parseTTLMinutes(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		return n, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid --ttl %q (expected duration like 30m or 1h)", raw)
	}
	return max(1, int(d.Round(time.Minute)/time.Minute)), nil
}

func runWebOpenOrURL(dbPath, sockPath string, spec webCmdSpec, stdout io.Writer) error {
	var absPath string
	var isDir bool
	rawURLArg := spec.sub == "open" && isHTTPURL(spec.path)
	if spec.path != "" && !rawURLArg {
		var err error
		absPath, isDir, err = statWebPath(spec.path)
		if err != nil {
			return err
		}
	}

	dc, err := daemon.EnsureRunning(dbPath, sockPath)
	if err != nil {
		return fmt.Errorf("connect mabu daemon: %w", err)
	}
	defer dc.Detach()
	st, err := dc.Status()
	if err != nil {
		return err
	}
	if st.WebURL == "" {
		return errors.New("daemon is running without Web UI (run `mabu daemon upgrade` first, or `mabu web serve --open`)")
	}

	tok := cmp.Or(web.ReadAuthToken(st.DBPath), web.ReadAuthToken(dbPath), web.ReadAuthToken(st.SocketPath), web.ReadAuthToken(sockPath))
	targetURL := buildWebTargetURL(st.WebURL, absPath, isDir)
	if rawURLArg {
		targetURL = dispatch.RetargetLocalWebURL(strings.TrimSpace(spec.path), st.WebURL)
	}
	outURL := targetURL
	if spec.sub == "url" && spec.auth {
		outURL = web.WithAuthToken(targetURL, tok)
	}
	opened := false
	if spec.sub == "open" && !spec.noOpen {
		openTarget := web.AuthenticateLocalURL(targetURL, st.WebURL, tok)
		if !rawURLArg {
			openTarget = web.WithAuthToken(targetURL, tok)
		}
		if err := web.OpenBrowser(openTarget); err != nil {
			return fmt.Errorf("open browser for %s: %w", targetURL, err)
		}
		opened = true
	}

	if spec.jsonOut {
		payload := map[string]any{"url": outURL}
		if absPath != "" {
			payload["file"] = absPath
		}
		if spec.sub == "url" && spec.auth {
			payload["authenticated"] = true
		}
		if spec.sub == "open" {
			payload["opened"] = opened
		}
		b, _ := json.MarshalIndent(payload, "", "  ")
		_, err = fmt.Fprintln(stdout, string(b))
		return err
	}
	_, err = fmt.Fprintln(stdout, outURL)
	return err
}

func runWebServePath(ctx context.Context, dbPath string, spec webCmdSpec, stdout io.Writer) error {
	dirSort, err := mdweb.ParseDirSort(spec.sortOrder)
	if err != nil {
		return fmt.Errorf("--sort: %w", err)
	}
	absTarget, isDir, err := statWebPath(spec.path)
	if err != nil {
		return err
	}

	indexPath := spec.indexPath
	if strings.TrimSpace(indexPath) == "" {
		indexPath = web.DocumentIndexPath(dbPath)
	}
	cfg := mdweb.Config{
		RootDir:              absTarget,
		IndexPath:            indexPath,
		DirSort:              dirSort,
		IndexRefreshInterval: mdweb.DefaultIndexRefreshInterval,
		CLIOpenHint:          "mabu web open <file>",
	}
	if !isDir {
		cfg.RootDir = filepath.Dir(absTarget)
		cfg.DefaultFile = filepath.Base(absTarget)
	}
	h := mdweb.NewHandler(cfg)
	defer h.Close()

	addr := resolveServeAddr(spec)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	defer func() { _ = ln.Close() }()

	viewPath := "/"
	if !isDir {
		if u := mdweb.PathURL("", cfg.DefaultFile, false); strings.HasPrefix(u, "/files/") {
			viewPath = u
		}
	}
	viewURL := "http://" + ln.Addr().String() + viewPath
	_, _ = fmt.Fprintf(stdout, "mabu web serving %s at %s (Ctrl-C to stop)\n", absTarget, viewURL)
	if spec.open {
		browserURL := viewURL
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && tcpAddr.IP != nil && tcpAddr.IP.IsUnspecified() {
			browserURL = "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(tcpAddr.Port)) + viewPath
		}
		_ = web.OpenBrowser(browserURL)
	}

	srv := &http.Server{
		Handler:           h.WrapHostDispatch(h),
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case <-sigCtx.Done():
		h.Close()
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return srv.Shutdown(shutCtx)
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func runWebServeDashboard(ctx context.Context, dbPath, sockPath string, spec webCmdSpec, stdout io.Writer) error {
	dc, derr := daemon.Dial(sockPath)
	if errors.Is(derr, daemon.ErrNoAnswer) {
		return derr
	}
	if derr == nil {
		defer dc.Detach()
	}
	st, err := launch.OpenSaved(ctx, dbPath, dc)
	if err != nil {
		return err
	}
	defer st.Close()
	cat := catalog.NewDefault()
	var m mux.Backend
	var pipe pipeline.Runner
	if derr == nil {
		m = dc
		pipe = dc
	} else {
		localMux := mux.New(nil)
		localMux.SetPaneIDSource(st.NewPaneID)
		defer localMux.StopAll()
		m = localMux
		pipe = pipeline.NewEngine(st, localMux, nil).WithoutDaemon()
	}
	disp := dispatch.New(st, cat, m, pipe)
	if localMux, ok := m.(*mux.Multiplexer); ok {
		defer disp.StartCourier(localMux).Stop()
	}
	srv := web.NewServer(st, cat, m, disp, resolveServeAddr(spec))
	srv.SetPreserveToken(true)
	disp.SetWebInfo(func() (string, string) { return srv.URL(), srv.AuthToken() })
	u, err := srv.Start()
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "mabu web serving at %s (Ctrl-C to stop)\n", u)
	if spec.open {
		_ = web.OpenBrowser(web.WithAuthToken(u, srv.AuthToken()))
	}
	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	go st.WatchOutside(sigCtx, 500*time.Millisecond)
	<-sigCtx.Done()
	shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return srv.Stop(shutCtx)
}

func runWebActions(ctx context.Context, dbPath, sockPath, fileFilter string, stdout io.Writer) error {
	dc, err := daemon.Dial(sockPath)
	if err != nil {
		return fmt.Errorf("mabu daemon not running on %s: %w", sockPath, err)
	}
	defer dc.Detach()
	st, err := dc.Status()
	if err != nil {
		return err
	}
	if st.WebURL == "" {
		return errors.New("daemon is running without Web UI (run `mabu daemon upgrade` first)")
	}
	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	tok := cmp.Or(web.ReadAuthToken(dbPath), web.ReadAuthToken(sockPath))
	return streamWebActions(sigCtx, st.WebURL, tok, fileFilter, stdout)
}

func streamWebActions(ctx context.Context, baseURL, token, fileFilter string, stdout io.Writer) error {
	streamURL := strings.TrimRight(baseURL, "/") + "/md/api/actions/stream"
	if strings.TrimSpace(fileFilter) != "" {
		abs, err := filepath.Abs(fileFilter)
		if err != nil {
			return fmt.Errorf("resolve --file %q: %w", fileFilter, err)
		}
		streamURL += "?file=" + url.QueryEscape(abs)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, streamURL, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("action stream returned HTTP %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	eventType := ""
	for sc.Scan() {
		line := sc.Text()
		if ev, ok := strings.CutPrefix(line, "event:"); ok {
			eventType = strings.TrimSpace(ev)
			continue
		}
		if dataLine, ok := strings.CutPrefix(line, "data:"); ok {
			if eventType == "action" {
				_, _ = fmt.Fprintln(stdout, strings.TrimSpace(dataLine))
			}
			continue
		}
		if line == "" {
			eventType = ""
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}
