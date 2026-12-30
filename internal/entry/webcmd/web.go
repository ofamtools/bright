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
  bright web [<PATH>] [--no-open] [--json]
  bright web open [<PATH>] [--no-open] [--json]
  bright web url [<PATH>] [--json]
  bright web serve [<PATH>] [--addr ADDR] [--host HOST] [--port PORT] [--open] [--sort ORDER] [--index PATH]
  bright web actions [--file PATH]

Subcommands:
  open [<PATH>]     Open the Bright Web UI or a local file/directory in the browser (default)
  url [<PATH>]      Print the daemon Web UI URL or local file/directory URL without opening
  serve [<PATH>]    Run a standalone Bright Web UI server, or a standalone mdweb server for PATH
  actions           Stream live mdweb user action events from the running daemon as JSON lines
  help              Show this help

Flags:
  --no-open         Print URL without launching the browser (open)
  --json            Output JSON (open, url)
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
	jsonOut      bool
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
	case "open", "url", "serve", "actions":
		spec.sub = args[0]
		rest = args[1:]
	default:
		// Smart shorthand: `bright web <PATH> [flags]` behaves like `bright web open <PATH> [flags]`.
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
				return webCmdSpec{}, fmt.Errorf("unknown flag %q for bright web open", name)
			}

		case "url":
			switch name {
			case "--json":
				v, err := parseBool()
				if err != nil {
					return webCmdSpec{}, err
				}
				spec.jsonOut = v
			default:
				return webCmdSpec{}, fmt.Errorf("unknown flag %q for bright web url", name)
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
				return webCmdSpec{}, fmt.Errorf("unknown flag %q for bright web serve", name)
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
				return webCmdSpec{}, fmt.Errorf("unknown flag %q for bright web actions", name)
			}
		}
	}

	switch spec.sub {
	case "actions":
		if len(positionals) > 0 {
			return webCmdSpec{}, fmt.Errorf("unexpected argument %q for bright web actions", positionals[0])
		}
	case "open", "url", "serve":
		if len(positionals) > 1 {
			return webCmdSpec{}, fmt.Errorf("unexpected extra argument %q for bright web %s", positionals[1], spec.sub)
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

func runWebOpenOrURL(dbPath, sockPath string, spec webCmdSpec, stdout io.Writer) error {
	var absPath string
	var isDir bool
	if spec.path != "" {
		var err error
		absPath, isDir, err = statWebPath(spec.path)
		if err != nil {
			return err
		}
	}

	dc, err := daemon.EnsureRunning(dbPath, sockPath)
	if err != nil {
		return fmt.Errorf("connect bright daemon: %w", err)
	}
	defer dc.Detach()
	st, err := dc.Status()
	if err != nil {
		return err
	}
	if st.WebURL == "" {
		return errors.New("daemon is running without Web UI (run `bright daemon upgrade` first, or `bright web serve --open`)")
	}

	targetURL := buildWebTargetURL(st.WebURL, absPath, isDir)
	opened := false
	if spec.sub == "open" && !spec.noOpen {
		tok := cmp.Or(web.ReadAuthToken(dbPath), web.ReadAuthToken(sockPath))
		if err := web.OpenBrowser(web.WithAuthToken(targetURL, tok)); err != nil {
			return fmt.Errorf("open browser for %s: %w", targetURL, err)
		}
		opened = true
	}

	if spec.jsonOut {
		payload := map[string]any{"url": targetURL}
		if absPath != "" {
			payload["file"] = absPath
		}
		if spec.sub == "open" {
			payload["opened"] = opened
		}
		b, _ := json.MarshalIndent(payload, "", "  ")
		_, err = fmt.Fprintln(stdout, string(b))
		return err
	}
	_, err = fmt.Fprintln(stdout, targetURL)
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
		CLIOpenHint:          "bright web open <file>",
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
	_, _ = fmt.Fprintf(stdout, "bright web serving %s at %s (Ctrl-C to stop)\n", absTarget, viewURL)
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
	u, err := srv.Start()
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "bright web serving at %s (Ctrl-C to stop)\n", u)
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
		return fmt.Errorf("bright daemon not running on %s: %w", sockPath, err)
	}
	defer dc.Detach()
	st, err := dc.Status()
	if err != nil {
		return err
	}
	if st.WebURL == "" {
		return errors.New("daemon is running without Web UI (run `bright daemon upgrade` first)")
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
