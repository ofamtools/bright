package mcp

import (
	"context"
	"encoding/json"
	"testing"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/store"
)

func TestMCPToolsParityAndCall(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(":memory:")
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)
	srv := NewServer(cat, disp)

	// tools/list must expose 100% of catalog actions
	raw, ok := srv.HandleLine(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if !ok {
		t.Fatal("expected response")
	}
	var resp struct {
		Result struct {
			Tools []ToolDefinition `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Result.Tools) != len(cat.All()) {
		t.Fatalf("MCP tool count %d != catalog action count %d", len(resp.Result.Tools), len(cat.All()))
	}

	// tools/call creates a task through the unified dispatcher
	callRaw, ok := srv.HandleLine(ctx, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task.create","arguments":{"title":"Created via MCP"}}}`))
	if !ok {
		t.Fatal("expected call response")
	}
	if string(callRaw) == "" {
		t.Fatal("empty response")
	}
}
