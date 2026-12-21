package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"bright/internal/buildinfo"
	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/mcp"
	"bright/internal/mux"
)

// Runner dispatches CLI subcommands directly from the universal Catalog —
// zero hand-wired duplicate CLI command trees. Strictly encapsulated.
type Runner struct {
	catalog    *catalog.Catalog
	dispatcher *dispatch.Dispatcher
	mcpServer  *mcp.Server
}

// NewRunner constructs a catalog-driven CLI Runner.
func NewRunner(cat *catalog.Catalog, disp *dispatch.Dispatcher, mcpSrv *mcp.Server) *Runner {
	return &Runner{
		catalog:    cat,
		dispatcher: disp,
		mcpServer:  mcpSrv,
	}
}

// Execute runs CLI args (excluding argv[0]) and writes formatted output to stdout.
func (r *Runner) Execute(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		filter := ""
		if len(args) > 1 {
			filter = args[1]
		}
		r.printHelp(stdout, filter)
		return nil
	}

	// Top-level version & about shortcuts (backed by the exact same catalog actions!)
	if args[0] == "version" || args[0] == "--version" || args[0] == "-v" {
		_, asJSON := parseFlags(args[1:])
		res, err := r.dispatcher.Execute(ctx, "app.version", nil)
		if err != nil {
			return err
		}
		return writeResult(stdout, res, asJSON)
	}
	if args[0] == "about" {
		_, asJSON := parseFlags(args[1:])
		res, err := r.dispatcher.Execute(ctx, "app.about", nil)
		if err != nil {
			return err
		}
		if asJSON {
			return writeResult(stdout, res, true)
		}
		return writeAbout(stdout, res)
	}

	// MCP gateway subcommands
	if args[0] == "mcp" {
		return r.runMCP(ctx, args[1:], stdin, stdout)
	}

	// Explicit `bright action run <id> [--k v ...]`
	if args[0] == "action" && len(args) >= 3 && args[1] == "run" {
		actionID := args[2]
		parsed, asJSON := parseFlags(args[3:])
		res, err := r.dispatcher.Execute(ctx, actionID, parsed)
		if err != nil {
			return err
		}
		return writeResult(stdout, res, asJSON)
	}

	// Catalog-driven `bright <noun> <verb> [--flag value ...]`
	noun := args[0]
	if len(args) == 1 || args[1] == "--help" || args[1] == "-h" {
		r.printHelp(stdout, noun)
		return nil
	}
	verb := args[1]
	spec, ok := r.catalog.FindByNounVerb(noun, verb)
	if !ok {
		return fmt.Errorf("unknown command %q %q (run `bright help` to inspect catalog)", noun, verb)
	}

	parsed, asJSON := parseFlags(args[2:])
	res, err := r.dispatcher.Execute(ctx, spec.ID, parsed)
	if err != nil {
		return err
	}
	return writeResult(stdout, res, asJSON)
}

func (r *Runner) runMCP(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "serve" {
		return r.mcpServer.ServeStdio(ctx, stdin, stdout)
	}
	switch args[0] {
	case "list":
		b, _ := json.MarshalIndent(r.mcpServer.Tools(), "", "  ")
		_, err := fmt.Fprintln(stdout, string(b))
		return err
	case "call":
		if len(args) < 2 {
			return fmt.Errorf("usage: bright mcp call <tool-name> ['{\"arg\":\"val\"}']")
		}
		toolName := args[1]
		argMap := map[string]any{}
		if len(args) >= 3 && strings.TrimSpace(args[2]) != "" {
			if err := json.Unmarshal([]byte(args[2]), &argMap); err != nil {
				return fmt.Errorf("parse json args: %w", err)
			}
		}
		res, err := r.mcpServer.CallTool(ctx, toolName, argMap)
		if err != nil {
			return err
		}
		b, _ := json.MarshalIndent(res, "", "  ")
		_, err = fmt.Fprintln(stdout, string(b))
		return err
	default:
		return fmt.Errorf("unknown mcp subcommand %q (use serve | list | call)", args[0])
	}
}

func (r *Runner) printHelp(w io.Writer, nounFilter string) {
	fmt.Fprintln(w, "bright — zero-lag multi-agent TUI, terminal multiplexer, extensible data admin & MCP server")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  bright [--demo] [--db path]          Launch interactive TUI dashboard")
	fmt.Fprintln(w, "  bright version | --version | -v      Show version, commit, and build info")
	fmt.Fprintln(w, "  bright about [--json]                Show architecture, DB, and harness status")
	fmt.Fprintln(w, "  bright <noun> <verb> [--param val]   Execute any catalog action via CLI")
	fmt.Fprintln(w, "  bright action run <id> [--param val] Execute any action by full catalog ID")
	fmt.Fprintln(w, "  bright mcp serve|list|call           JSON-RPC 2.0 MCP gateway (100% catalog parity)")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Catalog Actions:")
	for _, spec := range r.catalog.All() {
		if nounFilter != "" && spec.Noun != nounFilter {
			continue
		}
		key := spec.DefaultKey
		if key == "" {
			key = "-"
		}
		fmt.Fprintf(w, "  %-13s %-16s  %-8s  [%-18s]  %s\n", spec.Noun, spec.Verb, key, spec.Mode, spec.Title)
	}
}

func parseFlags(args []string) (map[string]any, bool) {
	out := map[string]any{}
	asJSON := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--json" {
			asJSON = true
			continue
		}
		if strings.HasPrefix(tok, "--") {
			body := strings.TrimPrefix(tok, "--")
			if eq := strings.IndexByte(body, '='); eq > 0 {
				out[body[:eq]] = body[eq+1:]
				continue
			}
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
				out[body] = args[i+1]
				i++
			} else {
				out[body] = true
			}
		}
	}
	return out, asJSON
}

func writeAbout(w io.Writer, res dispatch.Result) error {
	m, ok := res.Data.(map[string]any)
	if !ok {
		_, err := fmt.Fprintln(w, res.Message)
		return err
	}
	info, _ := m["build"].(buildinfo.Info)
	fmt.Fprintf(w, "%s %s\n", info.Name, info.Version)
	fmt.Fprintf(w, "%s\n\n", info.Summary)
	fmt.Fprintf(w, "  Commit:    %s\n", info.Commit)
	fmt.Fprintf(w, "  Built:     %s\n", info.BuildDate)
	fmt.Fprintf(w, "  Runtime:   %s (%s)\n", info.GoVersion, info.Platform)
	fmt.Fprintf(w, "  Repo:      %s\n", info.RepoURL)
	fmt.Fprintf(w, "  Store DB:  %v\n", m["dbPath"])
	fmt.Fprintf(w, "  Catalog:   %v actions · %v nouns · %v records\n", m["actions"], m["nouns"], m["records"])
	if harnesses, ok := m["harnesses"].([]mux.HarnessSpec); ok && len(harnesses) > 0 {
		fmt.Fprintln(w, "\nAgent Harnesses:")
		for _, h := range harnesses {
			st := "missing"
			if h.Installed {
				st = "installed"
			}
			fmt.Fprintf(w, "  %-12s %-8s  %s (%s)\n", h.ID, st, h.Title, h.Binary)
		}
	}
	return nil
}

func writeResult(w io.Writer, res dispatch.Result, asJSON bool) error {
	if asJSON {
		b, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(b))
		return err
	}
	if recs, ok := res.Data.([]domain.Record); ok {
		for _, rec := range recs {
			fmt.Fprintf(w, "%-16s %-14s %-12s %s\n", rec.ID, rec.Kind, rec.StringProp("status"), rec.Title())
		}
		fmt.Fprintf(w, "\n%s\n", res.Message)
		return nil
	}
	if rec, ok := res.Data.(domain.Record); ok {
		fmt.Fprintf(w, "%s  %s\n", rec.Ref(), rec.Title())
		return nil
	}
	_, err := fmt.Fprintln(w, res.Message)
	return err
}
