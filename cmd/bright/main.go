package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"bright/internal/agenthook"
	"bright/internal/app"
	"bright/internal/buildinfo"
	"bright/internal/catalog"
	"bright/internal/cli"
	"bright/internal/daemon"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/mcp"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/scheduler"
	"bright/internal/setup"
	"bright/internal/store"
	"bright/internal/web"
)

func main() {
	// Agent tools run this on every prompt and answer, so it comes before everything else.
	if len(os.Args) > 1 && os.Args[1] == "hook" {
		agenthook.Run(os.Args[2:], os.Stdin, os.Getenv)
		return
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "bright: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	ctx := context.Background()
	demo := false
	local := false
	dbPath := ""
	sockPath := ""
	var rest []string

	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--demo":
			demo = true
		case args[i] == "--local":
			local = true
		case args[i] == "--db" && i+1 < len(args):
			dbPath = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--db="):
			dbPath = strings.TrimPrefix(args[i], "--db=")
		case args[i] == "--socket" && i+1 < len(args):
			sockPath = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--socket="):
			sockPath = strings.TrimPrefix(args[i], "--socket=")
		default:
			rest = append(rest, args[i])
		}
	}

	if dbPath == "" {
		if demo {
			dbPath = ":memory:"
		} else if envDB := strings.TrimSpace(os.Getenv("BRIGHT_DB")); envDB != "" {
			dbPath = envDB
		} else {
			home, _ := os.UserHomeDir()
			dbPath = filepath.Join(home, ".local", "share", "bright", "bright.db")
		}
	}
	if sockPath == "" {
		sockPath = daemon.DefaultSocketPath(dbPath)
	}

	// Daemon lifecycle subcommands (`bright daemon start|stop|status|restart|upgrade|serve`)
	if len(rest) > 0 && rest[0] == "daemon" {
		return runDaemonCommand(ctx, dbPath, sockPath, rest[1:])
	}

	// Local Web UI (`bright web open|url|serve`)
	if len(rest) > 0 && rest[0] == "web" {
		return runWebCommand(ctx, dbPath, sockPath, rest[1:])
	}

	// Agent skill & setup commands (`bright setup [sync|status|purge]`, `bright skill`)
	if len(rest) > 0 && rest[0] == "skill" {
		fmt.Print(setup.SkillMarkdown)
		return nil
	}
	if len(rest) > 0 && rest[0] == "setup" {
		return runSetupCommand(ctx, dbPath, rest[1:])
	}
	if len(rest) > 0 && rest[0] == "release" {
		return runReleaseCommand(ctx, rest[1:])
	}
	if len(rest) > 0 && rest[0] == "turns" {
		return runTurnsCommand(ctx, dbPath, rest[1:])
	}

	open, seed := opener(rest)
	st, err := open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	if seed {
		if err := store.SeedDefaults(ctx, st); err != nil {
			return err
		}
	}
	if len(rest) > 0 && rest[0] == "prime" {
		fmt.Print(setup.FormatPrimeFor(ctx, st, os.Getenv("BRIGHT_PANE_ID"), os.Getenv("BRIGHT_TASK_ID"), os.Getenv("BRIGHT_PROJECT_ID")))
		return nil
	}
	if demo {
		if err := store.SeedDemo(ctx, st); err != nil {
			return err
		}
	}

	cat := catalog.NewDefault()

	// No subcommands -> launch interactive zero-lag TUI!
	// In normal mode, attach to (or auto-start) the detached bright daemon so
	// quitting/restarting the TUI NEVER kills active agent panes or running pipelines!
	if len(rest) == 0 {
		var m mux.Backend
		var pipe pipeline.Runner
		var sched *scheduler.Engine
		var ownPanes *mux.Multiplexer // set when no daemon holds the panes
		notice := ""

		if demo || local {
			_ = os.Setenv(agenthook.SocketEnv, agenthook.SocketOff)
			localMux := mux.New(nil)
			localMux.SetPaneIDSource(st.NewPaneID)
			m, ownPanes = localMux, localMux
			pipe = pipeline.NewEngine(st, localMux, nil)
			sched = scheduler.NewEngine(st, nil)
		} else {
			_, _ = setup.AutoSync(setup.Options{SkipHooks: !hooksOn(ctx, st)})
			if cur := buildinfo.Current(); cur.Version != "" && cur.Version != "dev" {
				if exePath, eerr := os.Executable(); eerr == nil && exePath != "" {
					if _, _, uerr := daemon.UpgradeIfNeeded(dbPath, sockPath, exePath, cur.Version, cur.Commit); uerr != nil {
						notice = uerr.Error()
					}
				}
			}
			dc, derr := daemon.EnsureRunning(dbPath, sockPath)
			if derr != nil {
				// Graceful fallback if daemon socket cannot be bound (e.g. restricted sandbox).
				localMux := mux.New(nil)
				localMux.SetPaneIDSource(st.NewPaneID)
				m, ownPanes = localMux, localMux
				pipe = pipeline.NewEngine(st, localMux, nil)
				sched = scheduler.NewEngine(st, nil)
			} else {
				m = dc
				pipe = dc
			}
		}

		disp := dispatch.New(st, cat, m, pipe)
		if sched != nil {
			disp.SetScheduler(sched)
			sched.SetInvoker(func(ctx context.Context, actionID string, args map[string]any) (any, error) {
				return disp.Execute(ctx, actionID, args)
			})
		}
		if ownPanes != nil {
			defer disp.StartCourier(ownPanes).Stop()
		}
		ui := app.New(app.Options{
			Store:      st,
			Catalog:    cat,
			Mux:        m,
			Pipeline:   pipe,
			Scheduler:  sched,
			Dispatcher: disp,
			Demo:       demo,
			Notice:     notice,
		})
		err = ui.Run(ctx)
		var re *app.ErrReloadExec
		if errors.As(err, &re) && re.ExePath != "" {
			_ = st.Close()
			if execErr := syscall.Exec(re.ExePath, os.Args, os.Environ()); execErr != nil {
				return fmt.Errorf("reload exec %s: %w", re.ExePath, execErr)
			}
			return nil
		}
		return err
	}

	// Subcommands (CLI & MCP): attach to live daemon if running so `bright pane ...`
	// and `bright pipeline ...` control live panes and runs across processes!
	var m mux.Backend
	var pipe pipeline.Runner
	if !demo && !local && seed {
		if dc, derr := daemon.Dial(sockPath); derr == nil {
			defer dc.Detach()
			m = dc
			pipe = dc
		}
	}
	if pipe == nil {
		pipe = pipeline.NewEngine(st, m, nil)
	}
	sched := scheduler.NewEngine(st, nil)
	disp := dispatch.New(st, cat, m, pipe)
	disp.SetScheduler(sched)
	mcpSrv := mcp.NewServer(cat, disp)

	runner := cli.NewRunner(cat, disp, mcpSrv)
	return runner.Execute(ctx, rest, os.Stdin, os.Stdout)
}

func runDaemonCommand(ctx context.Context, dbPath, sockPath string, args []string) error {
	sub := "status"
	jsonOut := false
	force := false
	hard := false
	for _, a := range args {
		switch a {
		case "--json":
			jsonOut = true
		case "--force":
			force = true
		case "--hard", "--kill":
			hard = true
		default:
			if !strings.HasPrefix(a, "-") && sub == "status" {
				sub = a
			}
		}
	}

	switch sub {
	case "check": // of a new binary, before an upgrade; it must not touch the database
		if len(args) != 3 || args[1] != "--handoff" {
			return errors.New("usage: bright daemon check --handoff FILE")
		}
		return daemon.CheckHandoff(os.Stdout, args[2])

	case "serve":
		// Detached daemon host: SIGHUP does nothing, so closing parent terminals never kills panes.
		// It is caught, not ignored: programs in panes would inherit that, and what a shell runs
		// would go on after its pane is closed.
		signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
		open := func() (*store.Store, error) {
			st, err := store.Open(dbPath)
			if err != nil {
				return nil, err
			}
			if err := store.SeedDefaults(ctx, st); err != nil {
				_ = st.Close()
				return nil, err
			}
			return st, nil
		}
		sigCtx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
		defer cancel()
		if abs, err := filepath.Abs(sockPath); err == nil {
			_ = os.Setenv(agenthook.SocketEnv, abs) // for the hooks of agents in its panes
		}
		return daemon.Serve(sigCtx, open, sockPath)

	case "start":
		dc, err := daemon.EnsureRunning(dbPath, sockPath)
		if err != nil {
			return err
		}
		defer dc.Detach()
		st, err := dc.Status()
		if err != nil {
			return err
		}
		return printDaemonStatus(st, jsonOut)

	case "status":
		dc, err := daemon.Dial(sockPath)
		if err != nil {
			if jsonOut {
				fmt.Println(`{"running":false}`)
				return nil
			}
			fmt.Printf("bright daemon is not running (socket: %s)\n", sockPath)
			return nil
		}
		defer dc.Detach()
		st, err := dc.Status()
		if err != nil {
			return err
		}
		return printDaemonStatus(st, jsonOut)

	case "stop":
		dc, err := daemon.Dial(sockPath)
		if err != nil {
			fmt.Printf("bright daemon is not running (socket: %s)\n", sockPath)
			return nil
		}
		defer dc.Detach()
		if err := dc.StopDaemon(); err != nil {
			return err
		}
		fmt.Println("bright daemon stopped")
		return nil

	case "restart":
		if hard {
			if dc, err := daemon.Dial(sockPath); err == nil {
				_ = dc.StopDaemon()
				_ = dc.Detach()
				time.Sleep(250 * time.Millisecond)
			}
			dc, err := daemon.EnsureRunning(dbPath, sockPath)
			if err != nil {
				return err
			}
			defer dc.Detach()
			st, err := dc.Status()
			if err != nil {
				return err
			}
			return printDaemonStatus(st, jsonOut)
		}
		exePath, err := buildinfo.ResolveExecutablePath()
		if err != nil {
			return err
		}
		st, err := daemon.ExecUpgrade(dbPath, sockPath, exePath)
		if err != nil {
			return err
		}
		return printDaemonStatus(st, jsonOut)

	case "upgrade":
		_, _ = setup.AutoSync(setup.Options{SkipHooks: !hooksOnIn(ctx, dbPath)})
		exePath, err := buildinfo.ResolveExecutablePath()
		if err != nil {
			return err
		}
		installed, err := buildinfo.ProbeInstalledBinary(ctx, exePath)
		if err != nil {
			installed = buildinfo.Current()
		}
		var restarted bool
		var st daemon.Status
		if force {
			st, err = daemon.ExecUpgrade(dbPath, sockPath, exePath)
			restarted = err == nil
		} else {
			restarted, st, err = daemon.UpgradeIfNeeded(dbPath, sockPath, exePath, installed.Version, installed.Commit)
		}
		if err != nil {
			return err
		}
		if jsonOut {
			b, _ := json.MarshalIndent(map[string]any{
				"restarted": restarted,
				"exePath":   exePath,
				"installed": installed,
				"status":    st,
			}, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		if restarted {
			fmt.Printf("bright daemon upgraded in-place to %s (%s) · %d pane(s) preserved\n", st.Version, st.Commit, st.PaneCount)
		} else {
			fmt.Printf("bright daemon already up to date (%s %s)\n", st.Version, st.Commit)
		}
		return printDaemonStatus(st, false)

	default:
		return fmt.Errorf("unknown daemon subcommand %q (expected: start, stop, status, restart, upgrade, serve)", sub)
	}
}

// hooksOn reads the setting agent.hooks, which is on unless somebody turned it off.
func hooksOn(ctx context.Context, st *store.Store) bool {
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: setup.SettingHooks})
	return err != nil || rec.Props["value"] == nil || rec.BoolProp("value")
}

func hooksOnIn(ctx context.Context, dbPath string) bool {
	if _, err := os.Stat(dbPath); err != nil {
		return true
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return true
	}
	defer st.Close()
	return hooksOn(ctx, st)
}

func runSetupCommand(ctx context.Context, dbPath string, args []string) error {
	sub := "sync"
	force := false
	jsonOut := false
	agyHooks := false
	for _, a := range args {
		switch a {
		case "--json":
			jsonOut = true
		case "--force", "-f":
			force = true
		case "--agy-hooks":
			agyHooks = true
		case "sync", "status", "purge":
			sub = a
		case "--help", "-h", "help":
			fmt.Println("Usage: bright setup [sync|status|purge] [--force] [--agy-hooks] [--json]")
			return nil
		}
	}
	var (
		rep setup.Report
		err error
	)
	opts := setup.Options{Force: force, AgyHooks: agyHooks, SkipHooks: !hooksOnIn(ctx, dbPath)}
	switch sub {
	case "sync":
		rep, err = setup.Sync(opts)
	case "status":
		rep = setup.Status(opts)
	case "purge":
		rep, err = setup.Purge(setup.Options{})
	default:
		return fmt.Errorf("unknown setup subcommand %q (expected: sync, status, purge)", sub)
	}
	if err != nil {
		return err
	}
	if jsonOut {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("bright setup %s · synced=%v changed=%v hash=%s\n", sub, rep.Synced, rep.Changed, rep.Hash[:12])
	for _, p := range rep.SkillFiles {
		fmt.Printf("  skill: %s\n", p)
	}
	for _, p := range rep.InstructionFiles {
		fmt.Printf("  rules: %s\n", p)
	}
	for _, p := range rep.SkippedSymlinks {
		fmt.Printf("  skipped symlink: %s\n", p)
	}
	for _, h := range rep.Hooks {
		fmt.Printf("  hooks: %-11s  %-11s  %s\n", h.Tool, h.State, h.File)
		if h.Note != "" {
			fmt.Printf("         %s\n", h.Note)
		}
		if h.Backup != "" {
			fmt.Printf("         backup: %s\n", h.Backup)
		}
	}
	fmt.Printf("  mcp:   %s\n", rep.MCPServeCommand)
	return nil
}

func runWebCommand(ctx context.Context, dbPath, sockPath string, args []string) error {
	sub := "open"
	addr := ""
	openFlag := false
	jsonOut := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "open", "url", "serve":
			sub = args[i]
		case "--addr", "-a":
			if i+1 < len(args) {
				addr = args[i+1]
				i++
			}
		case "--open":
			openFlag = true
		case "--json":
			jsonOut = true
		case "--help", "-h", "help":
			fmt.Println("Usage: bright web [open|url|serve] [--addr 127.0.0.1:7420] [--open] [--json]")
			return nil
		}
	}

	switch sub {
	case "open", "url":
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
		if sub == "open" {
			if err := web.OpenBrowser(st.WebURL); err != nil {
				return fmt.Errorf("open browser for %s: %w", st.WebURL, err)
			}
		}
		if jsonOut {
			b, _ := json.MarshalIndent(map[string]any{"url": st.WebURL, "opened": sub == "open"}, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		fmt.Println(st.WebURL)
		return nil

	case "serve":
		st, err := store.Open(dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		if err := store.SeedDefaults(ctx, st); err != nil {
			return err
		}
		cat := catalog.NewDefault()
		var m mux.Backend
		var pipe pipeline.Runner
		if dc, derr := daemon.Dial(sockPath); derr == nil {
			defer dc.Detach()
			m = dc
			pipe = dc
		} else {
			localMux := mux.New(nil)
			localMux.SetPaneIDSource(st.NewPaneID)
			defer localMux.StopAll()
			m = localMux
			pipe = pipeline.NewEngine(st, localMux, nil)
		}
		disp := dispatch.New(st, cat, m, pipe)
		if localMux, ok := m.(*mux.Multiplexer); ok {
			defer disp.StartCourier(localMux).Stop()
		}
		srv := web.NewServer(st, cat, m, disp, addr)
		u, err := srv.Start()
		if err != nil {
			return err
		}
		fmt.Printf("bright web serving at %s (Ctrl-C to stop)\n", u)
		if openFlag {
			_ = web.OpenBrowser(u)
		}
		sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		go st.WatchOutside(sigCtx, 500*time.Millisecond)
		<-sigCtx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return srv.Stop(shutCtx)

	default:
		return fmt.Errorf("unknown web subcommand %q (expected: open, url, serve)", sub)
	}
}

func printDaemonStatus(st daemon.Status, jsonOut bool) error {
	if jsonOut {
		b, _ := json.MarshalIndent(st, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("bright daemon running · pid=%d · %s (%s) · uptime=%ds\n", st.PID, st.Version, st.Commit, st.UptimeSec)
	fmt.Printf("  socket: %s\n", st.SocketPath)
	fmt.Printf("  db:     %s\n", st.DBPath)
	left := ""
	if st.LeftBehind > 0 {
		left = fmt.Sprintf(" · left behind: %d", st.LeftBehind)
	}
	fmt.Printf("  panes:  %d live · active runs: %d%s\n", st.PaneCount, st.ActiveRuns, left)
	for _, p := range st.Panes {
		fmt.Printf("    ▸ %-12s %-28s [%s] %s\n", p.ID, p.Title, p.Status, p.Harness)
	}
	return nil
}
