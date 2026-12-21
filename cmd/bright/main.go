package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bright/internal/app"
	"bright/internal/catalog"
	"bright/internal/cli"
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
	dbPath := ""
	var rest []string

	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--demo":
			demo = true
		case args[i] == "--db" && i+1 < len(args):
			dbPath = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--db="):
			dbPath = strings.TrimPrefix(args[i], "--db=")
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
	var m *mux.Multiplexer
	if len(rest) == 0 {
		m = mux.New(nil)
	}
	pipe := pipeline.NewEngine(st, m, nil)
	sched := scheduler.NewEngine(st, nil)
	disp := dispatch.New(st, cat, m, pipe)
	disp.SetScheduler(sched)
	mcpSrv := mcp.NewServer(cat, disp)

	// No subcommands -> launch interactive zero-lag TUI!
	if len(rest) == 0 {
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

	// Subcommands -> 100% catalog-driven CLI & MCP gateway!
	runner := cli.NewRunner(cat, disp, mcpSrv)
	return runner.Execute(ctx, rest, os.Stdin, os.Stdout)
}
