package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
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

	// Explicit `bright action run <id> [--k v | k=v | k:=json ...]`
	if args[0] == "action" && len(args) >= 3 && args[1] == "run" {
		actionID := args[2]
		spec, _ := r.dispatcher.ResolveActionSpec(ctx, actionID)
		parsed, extraProps, asJSON, err := parseFlagsWithExtras(spec, args[3:])
		if err != nil {
			return err
		}
		if err := readStdin(spec, parsed, stdin); err != nil {
			return err
		}
		res, err := executeWithExtraProps(ctx, r.dispatcher.Execute, actionID, parsed, extraProps)
		if err != nil {
			return err
		}
		return writeResult(stdout, res, asJSON)
	}

	// Catalog-driven `bright <noun> <verb> [--flag value | key=val | key:=json ...]`
	noun := args[0]
	if len(args) == 1 || args[1] == "--help" || args[1] == "-h" {
		r.printHelp(stdout, noun)
		return nil
	}
	verb := args[1]
	if len(args) == 3 && (args[2] == "--help" || args[2] == "-h") {
		r.printHelp(stdout, noun)
		return nil
	}
	spec, ok := r.dispatcher.FindActionByNounVerb(ctx, noun, verb)
	if !ok {
		return fmt.Errorf("unknown command %q %q (run `bright help` to inspect catalog)", noun, verb)
	}

	parsed, extraProps, asJSON, err := parseFlagsWithExtras(spec, args[2:])
	if err != nil {
		return err
	}
	if err := readStdin(spec, parsed, stdin); err != nil {
		return err
	}
	res, err := executeWithExtraProps(ctx, r.dispatcher.Execute, spec.ID, parsed, extraProps)
	if err != nil {
		return err
	}
	return writeResult(stdout, res, asJSON)
}

// readStdin fills in a parameter that was given as -.
func readStdin(spec catalog.ActionSpec, args map[string]any, stdin io.Reader) error {
	for _, p := range spec.Params {
		if p.Stdin && args[p.Name] == "-" {
			raw, err := io.ReadAll(stdin)
			if err != nil {
				return err
			}
			args[p.Name] = string(raw)
		}
	}
	return nil
}

func executeWithExtraProps(
	ctx context.Context,
	invoke func(context.Context, string, map[string]any) (dispatch.Result, error),
	actionID string,
	args map[string]any,
	extraProps map[string]any,
) (dispatch.Result, error) {
	if actionID == "record.set" && len(extraProps) > 0 {
		var res dispatch.Result
		var warnings []string
		hasResult := false
		if keyStr := strings.TrimSpace(fmt.Sprint(args["key"])); args["key"] != nil && keyStr != "" {
			var err error
			res, err = invoke(ctx, actionID, args)
			if err != nil {
				return dispatch.Result{}, err
			}
			warnings = append(warnings, res.Warnings...)
			hasResult = true
		}
		for _, k := range slices.Sorted(maps.Keys(extraProps)) {
			callArgs := map[string]any{
				"kind":  args["kind"],
				"id":    args["id"],
				"key":   k,
				"value": extraProps[k],
			}
			var err error
			res, err = invoke(ctx, actionID, callArgs)
			if err != nil {
				return dispatch.Result{}, err
			}
			warnings = append(warnings, res.Warnings...)
			hasResult = true
		}
		if hasResult {
			res.Warnings = warnings
			return res, nil
		}
	}

	res, err := invoke(ctx, actionID, args)
	if err != nil {
		return res, err
	}
	if actionID == "task.create" && len(extraProps) > 0 {
		if rec, ok := res.Data.(domain.Record); ok {
			warnings := append([]string(nil), res.Warnings...)
			for _, k := range slices.Sorted(maps.Keys(extraProps)) {
				setRes, setErr := invoke(ctx, "record.set", map[string]any{
					"kind":  rec.Kind,
					"id":    rec.ID,
					"key":   k,
					"value": extraProps[k],
				})
				if setErr != nil {
					return res, setErr
				}
				if updated, ok := setRes.Data.(domain.Record); ok {
					res.Data = updated
				}
				warnings = append(warnings, setRes.Warnings...)
			}
			res.Warnings = warnings
		}
	}
	return res, nil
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
			return fmt.Errorf("usage: bright mcp call <tool-name> [json | --param value | key=val | key:=json ...]")
		}
		toolName := args[1]
		spec, _ := r.dispatcher.ResolveActionSpec(ctx, toolName)
		argMap := map[string]any{}
		var extraProps map[string]any
		rest := args[2:]
		if len(rest) > 0 && strings.HasPrefix(strings.TrimSpace(rest[0]), "{") {
			if err := json.Unmarshal([]byte(rest[0]), &argMap); err != nil {
				return fmt.Errorf("parse json args: %w", err)
			}
			rest = rest[1:]
		}
		if len(rest) > 0 {
			parsed, extras, _, err := parseFlagsWithExtras(spec, rest)
			if err != nil {
				return err
			}
			mergeMCPArgs(argMap, parsed)
			extraProps = extras
		}
		res, err := executeWithExtraProps(ctx, r.mcpServer.CallTool, toolName, argMap, extraProps)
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
	fmt.Fprintln(w, "  bright turns texts ID                All that the agent wrote for a turn, from its own file")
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
				case p.Stdin:
					hint = " (- reads standard input)"
				case p.Name == "props":
					hint = " (repeat --prop key=val, --field key=val, or pass key=val / key:=json)"
				}
				fmt.Fprintf(w, "      --%s%s\n", p.Name, hint)
			}
		}

	}
}

func parseFlags(spec catalog.ActionSpec, args []string) (map[string]any, bool, error) {
	out, _, asJSON, err := parseFlagsWithExtras(spec, args)
	return out, asJSON, err
}

func parseFlagsWithExtras(spec catalog.ActionSpec, args []string) (map[string]any, map[string]any, bool, error) {
	out := map[string]any{}
	overrides := map[string]any{}
	asJSON := false
	multiple := map[string]bool{}
	paramTypes := map[string]string{}
	declared := map[string]bool{}
	for _, p := range spec.Params {
		multiple[p.Name] = p.Multiple
		paramTypes[p.Name] = p.Type
		declared[p.Name] = true
	}
	var rawPositional []string
	var literalPositional []string
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			literalPositional = append(literalPositional, args[i+1:]...)
			break
		}
		if tok == "--json" {
			asJSON = true
			continue
		}
		if !strings.HasPrefix(tok, "--") {
			rawPositional = append(rawPositional, tok)
			continue
		}
		key, value, hasValue := strings.Cut(tok[2:], "=")
		if camel := camelCase(key); declared[camel] {
			key = camel // --task-id is taskId
		}
		if !hasValue && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			next := args[i+1]
			if paramTypes[key] != "bool" || next == "true" || next == "false" {
				i++
				value = next
				hasValue = true
			}
		}
		if multiple[key] {
			if !hasValue {
				return nil, nil, false, fmt.Errorf("--%s requires a value", key)
			}
			items, _ := out[key].([]string)
			out[key] = append(items, value)
			continue
		}
		switch key {
		case "prop", "field":
			eq := strings.IndexByte(value, '=')
			if eq <= 0 {
				return nil, nil, false, fmt.Errorf("--%s requires key=value", key)
			}
			if value[eq-1] == ':' {
				name, v, ok, err := parseTypedArgToken(value)
				if err != nil {
					return nil, nil, false, err
				}
				if !ok {
					return nil, nil, false, fmt.Errorf("--%s requires key=value", key)
				}
				overrides[name] = v
				continue
			}
			name := value[:eq]
			raw := value[eq+1:]
			if strings.TrimSpace(name) == "" {
				return nil, nil, false, fmt.Errorf("--%s requires key=value", key)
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

	typedProps, parsedPositional, err := ParseTypedCLIArgs(rawPositional)
	if err != nil {
		return nil, nil, false, err
	}
	positional := append(parsedPositional, literalPositional...)

	aliases := buildParamAliases(spec.Params, declared)
	isTopLevel := func(k string) bool {
		if declared[k] || aliases[k] != "" {
			return true
		}
		if spec.ID == "record.create" && (k == "projectId" || k == "projects") {
			return true
		}
		if spec.ID == "task.create" && k == "todayDate" {
			return true
		}
		return false
	}

	var extraProps map[string]any
	switch {
	case spec.ID == "record.set":
		extraProps = map[string]any{}
		if rawProps, ok := out["props"]; ok {
			base, err := parsePropsObject(rawProps)
			if err != nil {
				return nil, nil, false, err
			}
			maps.Copy(extraProps, base)
			delete(out, "props")
		}
		maps.Copy(extraProps, overrides)
		for k, v := range typedProps {
			if k == "kind" || k == "id" || k == "key" || k == "value" {
				out[k] = v
			} else {
				extraProps[k] = v
			}
		}
		if len(positional) >= 2 && out["kind"] == nil && out["id"] == nil {
			out["kind"] = positional[0]
			out["id"] = positional[1]
			positional = positional[2:]
		}
		normalizeParams(spec.Params, out, positional)
		if len(extraProps) == 1 && out["key"] == nil && out["value"] == nil {
			for k, v := range extraProps {
				out["key"] = k
				out["value"] = v
			}
			extraProps = nil
		}

	case spec.ID == "task.create":
		extraProps = map[string]any{}
		if rawProps, ok := out["props"]; ok {
			base, err := parsePropsObject(rawProps)
			if err != nil {
				return nil, nil, false, err
			}
			delete(out, "props")
			for k, v := range base {
				if isTopLevel(k) {
					if _, set := out[k]; !set {
						out[k] = v
					}
				} else {
					extraProps[k] = v
				}
			}
		}
		for k, v := range overrides {
			if isTopLevel(k) {
				out[k] = v
			} else {
				extraProps[k] = v
			}
		}
		for k, v := range typedProps {
			if isTopLevel(k) {
				out[k] = v
			} else {
				extraProps[k] = v
			}
		}
		normalizeParams(spec.Params, out, positional)

	default:
		propsOverrides := maps.Clone(overrides)
		hasPropsParam := declared["props"]
		for k, v := range typedProps {
			if hasPropsParam {
				if k == "props" {
					if m, ok := v.(map[string]any); ok {
						maps.Copy(propsOverrides, m)
					} else {
						out["props"] = v
					}
				} else if isTopLevel(k) {
					out[k] = v
				} else {
					propsOverrides[k] = v
				}
			} else {
				out[k] = v
			}
		}
		if len(propsOverrides) > 0 {
			props, err := parsePropsObject(out["props"])
			if err != nil {
				return nil, nil, false, err
			}
			maps.Copy(props, propsOverrides)
			out["props"] = props
		}
		normalizeParams(spec.Params, out, positional)
	}

	return out, extraProps, asJSON, nil
}

// camelCase turns task-id into taskId.
func camelCase(flag string) string {
	words := strings.Split(flag, "-")
	for i, w := range words[1:] {
		if w != "" {
			words[i+1] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, "")
}

func buildParamAliases(params []catalog.ParamSpec, declared map[string]bool) map[string]string {
	aliases := map[string]string{}
	for _, p := range params {
		var names []string
		switch {
		case p.Exact:
		case strings.HasSuffix(p.Name, "Id"):
			names = []string{strings.TrimSuffix(p.Name, "Id")}
		case p.Name == "title":
			names = []string{"name", "label"}
		case p.Name == "name":
			names = []string{"title", "label"}
		}
		for _, alias := range names {
			if !declared[alias] {
				aliases[alias] = p.Name
			}
		}
	}
	return aliases
}

func normalizeParams(params []catalog.ParamSpec, out map[string]any, positional []string) {
	declared := map[string]bool{}
	for _, p := range params {
		declared[p.Name] = true
	}
	var primary string
	var required, refs []string
	var multiParam string
	multiCount := 0
	for _, p := range params {
		if p.Multiple {
			multiParam = p.Name
			multiCount++
		}
		var aliases []string
		switch {
		case p.Exact:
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
			refs = append(refs, p.Name)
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
	if primary == "" && len(required) == 0 && len(refs) == 1 && multiCount == 0 {
		primary = refs[0]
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
			fmt.Fprintf(w, "%-16s %-14s %-12s %s\n", rec.ID, rec.Kind, cmp.Or(rec.StringProp("status"), rec.StringProp("state")), rec.Title())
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
	if table, ok := res.Data.(interface{ Table() string }); ok {
		fmt.Fprintln(w, table.Table())
	}
	if _, err := fmt.Fprintln(w, res.Message); err != nil {
		return err
	}
	writeWarnings(w, res.Warnings)
	return nil
}
