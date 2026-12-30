package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/mcp"
	"ofam.dev/mabuchii/internal/store"
)

func TestCLICatalogParity(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)
	mcpSrv := mcp.NewServer(cat, disp)
	runner := NewRunner(cat, disp, mcpSrv)

	// Create task via catalog-driven CLI subcommand
	var out bytes.Buffer
	if err := runner.Execute(ctx, []string{"task", "create", "--title", "CLI Parity Task", "--json"}, nil, &out); err != nil {
		t.Fatalf("task create: %v", err)
	}
	var res dispatch.Result
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal json output: %v (raw=%s)", err, out.String())
	}
	if !strings.Contains(res.Message, "Created task") {
		t.Fatalf("unexpected message: %s", res.Message)
	}

	// Verify `mabu mcp list` emits valid JSON for all actions
	out.Reset()
	if err := runner.Execute(ctx, []string{"mcp", "list"}, nil, &out); err != nil {
		t.Fatalf("mcp list: %v", err)
	}
	var tools []mcp.ToolDefinition
	if err := json.Unmarshal(out.Bytes(), &tools); err != nil {
		t.Fatalf("unmarshal mcp tools: %v", err)
	}
	if len(tools) != len(cat.All()) {
		t.Fatalf("want %d tools, got %d", len(cat.All()), len(tools))
	}

	// Verify `mabu help` banner uses the mabu CLI branding
	out.Reset()
	if err := runner.Execute(ctx, []string{"help"}, nil, &out); err != nil {
		t.Fatalf("help: %v", err)
	}
	if !strings.Contains(out.String(), "mabu — multi-agent TUI") || !strings.Contains(out.String(), "mabu [--demo]") {
		t.Fatalf("help unexpected output: %q", out.String())
	}

	// Verify version, --version, -v, and about subcommands
	for _, args := range [][]string{{"version"}, {"--version"}, {"-v"}} {
		out.Reset()
		if err := runner.Execute(ctx, args, nil, &out); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(out.String(), "mabuchii ") {
			t.Fatalf("%v unexpected output: %q", args, out.String())
		}
	}
	out.Reset()
	if err := runner.Execute(ctx, []string{"about"}, nil, &out); err != nil {
		t.Fatalf("about: %v", err)
	}
	if !strings.Contains(out.String(), "Agent Harnesses:") || !strings.Contains(out.String(), "https://github.com/ofamtools/mabuchii") {
		t.Fatalf("about unexpected output: %q", out.String())
	}

	// Verify soft warnings appear in both text and JSON CLI output (without failing).
	out.Reset()
	if err := runner.Execute(ctx, []string{"record", "create", "--kind", "lane", "--id", "lane-cli-warn", "--title", "Warn Lane"}, nil, &out); err != nil {
		t.Fatalf("lane create text: %v", err)
	}
	if !strings.Contains(out.String(), "warning:") || !strings.Contains(out.String(), "orchestratorPaneId") {
		t.Fatalf("expected soft warning in CLI text output, got: %q", out.String())
	}

	out.Reset()
	if err := runner.Execute(ctx, []string{"record", "create", "--kind", "lane", "--id", "lane-cli-warn-json", "--title", "Warn Lane JSON", "--json"}, nil, &out); err != nil {
		t.Fatalf("lane create json: %v", err)
	}
	var laneRes dispatch.Result
	if err := json.Unmarshal(out.Bytes(), &laneRes); err != nil {
		t.Fatalf("unmarshal lane json: %v", err)
	}
	if len(laneRes.Warnings) < 2 {
		t.Fatalf("expected >=2 soft warnings in JSON result, got %v", laneRes.Warnings)
	}
}
