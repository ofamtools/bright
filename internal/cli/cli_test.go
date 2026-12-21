package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/mcp"
	"bright/internal/store"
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

	// Verify `bright mcp list` emits valid JSON for all actions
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
}
