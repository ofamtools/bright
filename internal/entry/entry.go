package entry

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

	"ofam.dev/mabuchii/internal/agenthook"
	"ofam.dev/mabuchii/internal/app"
	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/cli"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/entry/launch"
	"ofam.dev/mabuchii/internal/entry/webcmd"
	"ofam.dev/mabuchii/internal/mcp"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/scheduler"
	"ofam.dev/mabuchii/internal/setup"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/web"
)

func Main() {
	// Agent tools run this on every prompt and answer, so it comes before everything else.
	if len(os.Args) > 1 && os.Args[1] == "hook" {
		agenthook.Run(os.Args[2:], os.Stdin, os.Getenv)
		return
	}
	// Here and not in run, so that tests that call run never open anything on the real machine.
	dispatch.AllowExec()
	web.AllowExec()
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "mabu: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	resume := app.TakeResume() // before anything starts a process that would inherit it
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
		} else if envDB := domain.Env("DB"); envDB != "" {
			dbPath = envDB
		} else {
			home, _ := os.UserHomeDir()
			dbPath = domain.DefaultDBPath(home)
		}
	}
	if sockPath == "" {
		sockPath = daemon.DefaultSocketPath(dbPath)
	}

	// Daemon lifecycle subcommands (`mabu daemon start|stop|status|restart|upgrade|serve`)
	if len(rest) > 0 && rest[0] == "daemon" {
		return runDaemonCommand(ctx, dbPath, sockPath, rest[1:])
	}

	// Local Web UI & Markdown viewer (`mabu web [<PATH>|open|url|serve|actions]`)
	if len(rest) > 0 && rest[0] == "web" {
		return webcmd.Run(ctx, dbPath, sockPath, rest[1:])
	}

	// Agent skill & setup commands (`mabu setup [sync|status|purge]`, `mabu skill`)
	if len(rest) > 0 && rest[0] == "skill" {
		fmt.Print(setup.SkillFor(ctx, dbPath))
		return nil
	}
	if len(rest) > 0 && rest[0] == "setup" {
		return runSetupCommand(ctx, dbPath, rest[1:])
	}
	if len(rest) > 0 && rest[0] == "release" && launch.AboutThisBuild(rest[1:]) {
		return launch.RunReleaseCommand(ctx, rest[1:])
	}
	if len(rest) > 0 && rest[0] == "turns" {
		return launch.RunTurnsCommand(ctx, dbPath, rest[1:])
	}

	// The daemon comes first: it says who moves the saved data on.
	open, saved := opener(rest)
	var dc *daemon.Client
	notice := ""
	if saved && !demo {
		if len(rest) == 0 && !local {
			dc, notice = launch.DaemonForWindow(dbPath, sockPath)
		} else if c, derr := daemon.Dial(sockPath); derr == nil {
			dc = c
		} else if errors.Is(derr, daemon.ErrNoAnswer) {
			return derr // it can be at work on the data
		}
	}
	if dc != nil && len(rest) > 0 {
		defer dc.Detach()
	}
	if saved {
		open = func(path string) (*store.Store, error) { return launch.OpenSaved(ctx, path, dc) }
	}
	st, err := open(dbPath)
	if local && dc != nil { // it only had to say that it is there
		_ = dc.Detach()
		dc = nil
	}
	if err != nil {
		return err
	}
	defer func() { // last, as others still write while they stop
		if lost := unsavedNotice(st.Close()); lost != "" {
			fmt.Fprintln(os.Stderr, "mabu: "+lost)
		}
	}()

	if len(rest) > 0 && rest[0] == "prime" {
		fmt.Print(setup.FormatPrimeFor(ctx, st, domain.Env("PANE_ID"), domain.Env("TASK_ID"), domain.Env("PROJECT_ID")))
		return nil
	}
	if demo {
		if err := store.SeedDemo(ctx, st); err != nil {
			return err
		}
	}

	cat := catalog.NewDefault()

	// No subcommands -> launch interactive zero-lag TUI!
	// In normal mode, attach to (or auto-start) the detached mabu daemon so
	// quitting/restarting the TUI NEVER kills active agent panes or running pipelines!
	if len(rest) == 0 {
		var m mux.Backend
		var pipe pipeline.Runner
		var sched *scheduler.Engine
		var ownPanes *mux.Multiplexer // set when no daemon holds the panes

		if demo || local {
			_ = os.Setenv(agenthook.MabSocketEnv, agenthook.SocketOff)
			_ = os.Setenv(agenthook.SocketEnv, agenthook.SocketOff)
			localMux := mux.New(nil)
			localMux.SetPaneIDSource(st.NewPaneID)
			if !demo {
				mux.SetHostEnv(localMux, dbPath, "")
			}
			m, ownPanes = localMux, localMux
			engine := pipeline.NewEngine(st, localMux, nil)
			if !demo { // the demo has a database of its own
				engine.WithoutDaemon()
			}
			pipe = engine
			sched = scheduler.NewEngine(st, nil)
		} else {
			if notice == "" || dc == nil { // what agents are told to use, the daemon has to know
				_, _ = setup.AutoSync(setup.Saved(ctx, st))
			}
			if dc == nil {
				// Graceful fallback if daemon socket cannot be bound (e.g. restricted sandbox).
				localMux := mux.New(nil)
				localMux.SetPaneIDSource(st.NewPaneID)
				mux.SetHostEnv(localMux, dbPath, "")
				m, ownPanes = localMux, localMux
				pipe = pipeline.NewEngine(st, localMux, nil).WithoutDaemon()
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
		if recNotice := takeRecoveryNotice(); recNotice != "" {
			if notice != "" {
				notice = recNotice + " · " + notice
			} else {
				notice = recNotice
			}
		}
		ui := app.New(app.Options{
			Store:      st,
			Catalog:    cat,
			Mux:        m,
			Pipeline:   pipe,
			Scheduler:  sched,
			Dispatcher: disp,
			Demo:       demo,
			Resume:     resume,
			Notice:     notice,
		})
		started := time.Now()
		err, panicVal, panicStack := runCatchingPanic(func() error { return ui.Run(ctx) })
		if panicVal != nil {
			if fallback, recEnv, logPath, ok := prepareCrashRecovery(dbPath, started, panicVal, panicStack, os.Environ()); ok {
				_ = st.Close()
				fmt.Fprintf(os.Stderr, "mabu: auto-recovering to %s after crash (%v); log: %s\n", fallback, panicVal, logPath)
				if execErr := syscall.Exec(fallback, os.Args, recEnv); execErr != nil {
					return fmt.Errorf("crash recovery exec %s: %w (original panic: %v)", fallback, execErr, panicVal)
				}
				return nil
			}
			fmt.Fprintf(os.Stderr, "panic: %v\n\n%s", panicVal, panicStack)
			os.Exit(2)
		}
		var re *app.ErrReloadExec
		if errors.As(err, &re) && re.ExePath != "" {
			lost := st.Close()
			env, drop := re.Environ(os.Environ())
			env = withUnsavedNotice(withReloadFallbackEnv(env, re.ExePath), lost)
			if execErr := syscall.Exec(re.ExePath, os.Args, env); execErr != nil {
				drop()
				return fmt.Errorf("reload exec %s: %w", re.ExePath, execErr)
			}
			return nil
		}
		return err
	}

	// Subcommands (CLI & MCP): attach to live daemon if running so `mabu pane ...`
	// and `mabu pipeline ...` control live panes and runs across processes!
	var m mux.Backend
	var pipe pipeline.Runner
	if dc != nil {
		m = dc
		pipe = dc
	}
	if pipe == nil {
		pipe = pipeline.NewEngine(st, m, nil).WithoutDaemon()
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
	case "check": // of a new binary, before an upgrade; it must not change the database
		if len(args) != 3 || args[1] != "--handoff" {
			return errors.New("usage: mabu daemon check --handoff FILE")
		}
		return daemon.CheckHandoff(os.Stdout, args[2], dbPath)

	case "serve":
		// Detached daemon host: SIGHUP does nothing, so closing parent terminals never kills panes.
		// It is caught, not ignored: programs in panes would inherit that, and what a shell runs
		// would go on after its pane is closed.
		signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
		sigCtx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
		defer cancel()
		if absDB, ok := absFileDBPath(dbPath); ok {
			setDualEnv("DB", absDB)
		}
		if strings.TrimSpace(sockPath) != "" {
			if abs, err := filepath.Abs(sockPath); err == nil {
				setDualEnv("SOCKET", abs)
				_ = os.Setenv(agenthook.MabSocketEnv, abs)
				_ = os.Setenv(agenthook.SocketEnv, abs) // for the hooks of agents in its panes
			}
		}
		return daemon.Serve(sigCtx, launch.NewDaemonData(dbPath), sockPath, (*daemon.Server).AllowGitHub, (*daemon.Server).AllowPostUpdateHooks)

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
		if errors.Is(err, daemon.ErrNoAnswer) {
			return err
		}
		if err != nil {
			if jsonOut {
				fmt.Println(`{"running":false}`)
				return nil
			}
			fmt.Printf("mabu daemon is not running (socket: %s)\n", sockPath)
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
		if errors.Is(err, daemon.ErrNoAnswer) {
			return err
		}
		if err != nil {
			fmt.Printf("mabu daemon is not running (socket: %s)\n", sockPath)
			return nil
		}
		defer dc.Detach()
		if err := dc.StopDaemon(); err != nil {
			return err
		}
		fmt.Println("mabu daemon stopped")
		return nil

	case "restart":
		cut := releaseAtWork(sockPath)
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
			sayCutOff(cut)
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
		sayCutOff(cut)
		return printDaemonStatus(st, jsonOut)

	case "upgrade":
		exePath, err := buildinfo.ResolveExecutablePath()
		if err != nil {
			return err
		}
		installed, err := buildinfo.ProbeInstalledBinary(ctx, exePath)
		if err != nil {
			installed = buildinfo.Current()
		}
		cut := releaseAtWork(sockPath)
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
		if restarted {
			sayCutOff(cut)
		}
		if st.Later == "" { // what agents are told to use, the daemon has to know
			_, _ = setup.AutoSync(savedOptions(ctx, dbPath))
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
			fmt.Printf("mabu daemon upgraded in-place to %s (%s) · %d pane(s) preserved\n", st.Version, st.Commit, st.PaneCount)
		} else if st.Later != "" {
			fmt.Printf("%s. At once: mabu daemon upgrade --force\n", st.Later)
		} else if st.DataNotReady != "" {
			fmt.Printf("mabu daemon is %s already (%s), but its data are not\n", st.Version, st.Commit)
		} else {
			fmt.Printf("mabu daemon already up to date (%s %s)\n", st.Version, st.Commit)
		}
		return printDaemonStatus(st, false)

	default:
		return fmt.Errorf("unknown daemon subcommand %q (expected: start, stop, status, restart, upgrade, serve)", sub)
	}
}

func setDualEnv(suffix, val string) {
	for _, kv := range domain.DualEnv(suffix, val) {
		if k, v, ok := strings.Cut(kv, "="); ok {
			_ = os.Setenv(k, v)
		}
	}
}

func absFileDBPath(dbPath string) (string, bool) {
	p := strings.TrimSpace(dbPath)
	if p == "" || p == ":memory:" || strings.HasPrefix(p, "file:") {
		return "", false
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p, true
	}
	return abs, true
}

// savedOptions is what setup takes from the data. Without a database: hooks on, no shortcuts.
func savedOptions(ctx context.Context, dbPath string) setup.Options {
	if _, err := os.Stat(dbPath); err != nil {
		return setup.Options{}
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return setup.Options{}
	}
	defer st.Close()
	return setup.Saved(ctx, st)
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
			fmt.Println("Usage: mabu setup [sync|status|purge] [--force] [--agy-hooks] [--json]")
			return nil
		}
	}
	var (
		rep setup.Report
		err error
	)
	opts := savedOptions(ctx, dbPath)
	opts.Force, opts.AgyHooks = force, agyHooks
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
	fmt.Printf("mabu setup %s · synced=%v changed=%v hash=%s\n", sub, rep.Synced, rep.Changed, rep.Hash[:12])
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
	for _, line := range rep.Shortcuts.Lines() {
		fmt.Printf("  %s\n", line)
	}
	fmt.Printf("  mcp:   %s\n", rep.MCPServeCommand)
	return nil
}

// releaseAtWork names the release that a restart would cut off now, or nothing.
func releaseAtWork(sockPath string) string {
	dc, err := daemon.Dial(sockPath)
	if err != nil {
		return ""
	}
	defer dc.Detach()
	st, _ := dc.Status()
	return st.ReleaseAtWork
}

// sayCutOff says it beside the answer, which can be JSON.
func sayCutOff(release string) {
	if release != "" {
		fmt.Fprintf(os.Stderr, "The restart cut off a release: %s. Its pipeline says whether it begins again (afterRestart)\n", release)
	}
}

func printDaemonStatus(st daemon.Status, jsonOut bool) error {
	if jsonOut {
		b, _ := json.MarshalIndent(st, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("mabu daemon running · pid=%d · %s (%s) · uptime=%ds\n", st.PID, st.Version, st.Commit, st.UptimeSec)
	fmt.Printf("  socket: %s\n", st.SocketPath)
	fmt.Printf("  db:     %s\n", st.DBPath)
	if st.DataNotReady != "" {
		fmt.Printf("  data:   %s\n", st.DataNotReady)
	}
	if st.Later != "" {
		fmt.Printf("  update: %s\n", st.Later)
	}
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
