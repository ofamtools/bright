package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"bright/internal/app"
	"bright/internal/catalog"
	"bright/internal/cli"
	"bright/internal/daemon"
	"bright/internal/dispatch"
	"bright/internal/mcp"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/scheduler"
	"bright/internal/store"
)

func main() {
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

	// Daemon lifecycle subcommands (`bright daemon start|stop|status|restart|serve`)
	if len(rest) > 0 && rest[0] == "daemon" {
		return runDaemonCommand(ctx, dbPath, sockPath, rest[1:])
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	if err := store.SeedDefaults(ctx, st); err != nil {
		return err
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

		if demo || local {
			localMux := mux.New(nil)
			m = localMux
			pipe = pipeline.NewEngine(st, localMux, nil)
			sched = scheduler.NewEngine(st, nil)
		} else {
			dc, derr := daemon.EnsureRunning(dbPath, sockPath)
			if derr != nil {
				// Graceful fallback if daemon socket cannot be bound (e.g. restricted sandbox).
				localMux := mux.New(nil)
				m = localMux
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
		}
		ui := app.New(app.Options{
			Store:      st,
			Catalog:    cat,
			Mux:        m,
			Pipeline:   pipe,
			Scheduler:  sched,
			Dispatcher: disp,
			Demo:       demo,
		})
		return ui.Run(ctx)
	}

	// Subcommands (CLI & MCP): attach to live daemon if running so `bright pane ...`
	// and `bright pipeline ...` control live panes and runs across processes!
	var m mux.Backend
	var pipe pipeline.Runner
	if !demo && !local {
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
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
		} else if !strings.HasPrefix(a, "-") && sub == "status" {
			sub = a
		}
	}

	switch sub {
	case "serve":
		// Detached daemon host: ignore SIGHUP so closing parent terminals never kills panes.
		signal.Ignore(syscall.SIGHUP)
		st, err := store.Open(dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		if err := store.SeedDefaults(ctx, st); err != nil {
			return err
		}
		sigCtx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
		defer cancel()
		srv := daemon.NewServer(st, sockPath)
		return srv.Start(sigCtx)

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

	default:
		return fmt.Errorf("unknown daemon subcommand %q (expected: start, stop, status, restart, serve)", sub)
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
	fmt.Printf("  panes:  %d live · active runs: %d\n", st.PaneCount, st.ActiveRuns)
	for _, p := range st.Panes {
		fmt.Printf("    ▸ %-12s %-28s [%s] %s\n", p.ID, p.Title, p.Status, p.Harness)
	}
	return nil
}
