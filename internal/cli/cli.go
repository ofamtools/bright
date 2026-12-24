package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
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
		asJSON := slices.Contains(args[1:], "--json")
		res, err := r.dispatcher.Execute(ctx, "app.version", nil)
		if err != nil {
			return err
		}
		return writeResult(stdout, res, asJSON)
	}
	if args[0] == "about" {
		asJSON := slices.Contains(args[1:], "--json")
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
		spec, _ := r.dispatcher.ResolveActionSpec(ctx, actionID)
		parsed, asJSON, err := parseFlags(spec, args[3:])
		if err != nil {
			return err
		}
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
	spec, ok := r.dispatcher.FindActionByNounVerb(ctx, noun, verb)
	if !ok {
		return fmt.Errorf("unknown command %q %q (run `bright help` to inspect catalog)", noun, verb)
	}

	parsed, asJSON, err := parseFlags(spec, args[2:])
	if err != nil {
		return err
	}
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
		b, _ := json.MarshalIndent(r.mcpServer.ToolsContext(ctx), "", "  ")
		_, err := fmt.Fprintln(stdout, string(b))
		return err
	case "call":
		if len(args) < 2 {
			return fmt.Errorf("usage: bright mcp call <tool-name> [--param value ...]")
		}
		toolName := args[1]
		argMap := map[string]any{}
		if len(args) >= 3 && !strings.HasPrefix(strings.TrimSpace(args[2]), "{") {
			spec, _ := r.dispatcher.ResolveActionSpec(ctx, toolName)
			parsed, _, err := parseFlags(spec, args[2:])
			if err != nil {
				return err
			}
			argMap = parsed
		} else if len(args) >= 3 {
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
	fmt.Fprintln(w, "  bright web open|url|serve            Open or serve the live local Web UI dashboard")
	fmt.Fprintln(w, "  bright setup [sync|status|purge]     Install/sync the bright agent skill & guidance")
	fmt.Fprintln(w, "  bright skill | bright prime          Print agent playbook or live pane/task context")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Catalog Actions:")
	for _, spec := range r.dispatcher.AllActionSpecs(context.Background()) {
		if nounFilter != "" && spec.Noun != nounFilter {
			continue
		}
		key := spec.DefaultKey
		if key == "" {
			key = "-"
		}
		fmt.Fprintf(w, "  %-13s %-16s  %-8s  [%-18s]  %s\n", spec.Noun, spec.Verb, key, spec.Mode, spec.Title)
		if nounFilter != "" {
			for _, p := range spec.Params {
				hint := ""
				switch {
				case p.Multiple:
					hint = " (repeat for each item)"
				case p.Type == "ref":
					hint = " (ID or label)"
				case p.Name == "props":
					hint = " (repeat --prop key=val or --field key=val)"
				}
				fmt.Fprintf(w, "      --%s%s\n", p.Name, hint)
			}
		}

	}
}

func parseFlags(spec catalog.ActionSpec, args []string) (map[string]any, bool, error) {
	out := map[string]any{}
	overrides := map[string]any{}
	asJSON := false
	multiple := map[string]bool{}
	for _, p := range spec.Params {
		multiple[p.Name] = p.Multiple
	}
	var positional []string
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--json" {
			asJSON = true
			continue
		}
		if !strings.HasPrefix(tok, "--") {
			positional = append(positional, tok)
			continue
		}
		key, value, hasValue := strings.Cut(tok[2:], "=")
		if !hasValue && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			i++
			value = args[i]
			hasValue = true
		}
		if multiple[key] {
			if !hasValue {
				return nil, false, fmt.Errorf("--%s requires a value", key)
			}
			items, _ := out[key].([]string)
			out[key] = append(items, value)
			continue
		}
		switch key {
		case "prop", "field":
			name, raw, ok := strings.Cut(value, "=")
			if !ok || strings.TrimSpace(name) == "" {
				return nil, false, fmt.Errorf("--%s requires key=value", key)
			}
			var v any = raw
			if raw == "true" || raw == "false" {
				v = raw == "true"
			} else if n, err := strconv.Atoi(raw); err == nil {
				v = n
			}
			overrides[name] = v
		default:
			if hasValue {
				out[key] = value
			} else {
				out[key] = true
			}
		}
	}
	if len(overrides) > 0 {
		props := map[string]any{}
		if raw, ok := out["props"]; ok {
			if err := json.Unmarshal([]byte(fmt.Sprint(raw)), &props); err != nil || props == nil {
				return nil, false, fmt.Errorf("--props requires an object")
			}
		}
		for k, v := range overrides {
			props[k] = v
		}
		out["props"] = props
	}
	normalizeParams(spec.Params, out, positional)
	return out, asJSON, nil
}

func normalizeParams(params []catalog.ParamSpec, out map[string]any, positional []string) {
	declared := map[string]bool{}
	for _, p := range params {
		declared[p.Name] = true
	}
	var primary string
	var required []string
	var multiParam string
	multiCount := 0
	for _, p := range params {
		if p.Multiple {
			multiParam = p.Name
			multiCount++
		}
		var aliases []string
		switch {
		case strings.HasSuffix(p.Name, "Id"):
			aliases = []string{strings.TrimSuffix(p.Name, "Id")}
		case p.Name == "title":
			aliases = []string{"name", "label"}
		case p.Name == "name":
			aliases = []string{"title", "label"}
		}
		for _, alias := range aliases {
			if declared[alias] {
				continue
			}
			if val, ok := out[alias]; ok {
				if _, set := out[p.Name]; !set {
					out[p.Name] = val
				}
				delete(out, alias)
			}
		}
		if !p.Required {
			continue
		}
		if p.Type == "ref" {
			if p.Name == "id" || p.Name == "runId" || p.Name == "mode" {
				primary = p.Name
			}
		} else {
			required = append(required, p.Name)
		}
	}
	if primary == "" && len(required) == 1 {
		primary = required[0]
	}
	if primary == "" && multiCount == 1 && len(positional) > 0 {
		if _, set := out[multiParam]; !set {
			out[multiParam] = positional
		}
	} else if _, set := out[primary]; primary != "" && !set && len(positional) > 0 {
		out[primary] = positional[0]
	}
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

func writeWarnings(w io.Writer, warnings []string) {
	for _, msg := range warnings {
		if strings.TrimSpace(msg) != "" {
			fmt.Fprintf(w, "warning: %s\n", msg)
		}
	}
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
		writeWarnings(w, res.Warnings)
		return nil
	}
	if rec, ok := res.Data.(domain.Record); ok {
		fmt.Fprintf(w, "%s  %s\n", rec.Ref(), rec.Title())
		writeWarnings(w, res.Warnings)
		return nil
	}
	if _, err := fmt.Fprintln(w, res.Message); err != nil {
		return err
	}
	writeWarnings(w, res.Warnings)
	return nil
}
