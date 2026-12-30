package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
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

func TestMCPDynamicVerbLiveRefreshAndCall(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)
	srv := NewServer(cat, disp)

	// initialize advertises listChanged: true and Mabuchii server info
	initRaw, ok := srv.HandleLine(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	if !ok || !strings.Contains(string(initRaw), `"listChanged":true`) {
		t.Fatalf("expected initialize listChanged:true, got %s", string(initRaw))
	}
	if !strings.Contains(string(initRaw), `"name":"mabuchii"`) || !strings.Contains(string(initRaw), `mabu web url`) {
		t.Fatalf("expected Mabuchii serverInfo and mabu web url instructions, got %s", string(initRaw))
	}

	listTools := func() map[string]ToolDefinition {
		raw, ok := srv.HandleLine(ctx, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
		if !ok {
			t.Fatal("expected tools/list response")
		}
		var resp struct {
			Result struct {
				Tools []ToolDefinition `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("unmarshal tools/list: %v", err)
		}
		out := make(map[string]ToolDefinition, len(resp.Result.Tools))
		for _, tl := range resp.Result.Tools {
			out[tl.Name] = tl
		}
		return out
	}

	baseTools := listTools()
	if len(baseTools) != len(cat.All()) {
		t.Fatalf("baseline tool count %d != catalog %d", len(baseTools), len(cat.All()))
	}

	// 1. Create a live composed verb via MCP tools/call (record.create) without restarting Server!
	createReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "record.create",
			"arguments": map[string]any{
				"kind": "verb",
				"id":   "task.ship_fast",
				"props": map[string]any{
					"title":       "Ship Fast",
					"actionId":    "task.ship_fast",
					"description": "Create and immediately start a task",
					"params": []map[string]any{
						{"name": "title", "type": "string", "required": true, "description": "Task title"},
						{"name": "priority", "type": "string", "enum": []string{"p0", "p1"}, "default": "p1"},
					},
					"steps": []map[string]any{
						{"kind": "record", "action": "task.create", "args": map[string]any{"title": "$args.title", "priority": "$args.priority"}},
						{"kind": "record", "action": "record.set", "args": map[string]any{"kind": "task", "id": "$last.id", "key": "status", "value": "in_progress"}},
					},
				},
			},
		},
	}
	reqBytes, _ := json.Marshal(createReq)
	if _, ok := srv.HandleLine(ctx, reqBytes); !ok {
		t.Fatal("expected create response")
	}

	// 2. tools/list immediately exposes the new verb with its typed inputSchema!
	toolsAfterCreate := listTools()
	tl, found := toolsAfterCreate["task.ship_fast"]
	if !found {
		t.Fatalf("expected task.ship_fast in live tools/list")
	}
	if !strings.Contains(tl.Description, "Ship Fast") {
		t.Fatalf("unexpected tool description: %q", tl.Description)
	}
	props, _ := tl.InputSchema["properties"].(map[string]any)
	if _, hasTitle := props["title"]; !hasTitle {
		t.Fatalf("expected title param in schema: %+v", tl.InputSchema)
	}

	// 3. tools/call executes the dynamic verb live!
	callRaw, ok := srv.HandleLine(ctx, []byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"task.ship_fast","arguments":{"title":"Live MCP Verb Task","priority":"p0"}}}`))
	if !ok {
		t.Fatal("expected dynamic verb tools/call response")
	}
	if strings.Contains(string(callRaw), `"isError":true`) {
		t.Fatalf("dynamic verb tools/call returned error: %s", string(callRaw))
	}
	tasks, err := st.List(ctx, domain.Query{Kind: "task"})
	if err != nil || len(tasks) != 1 || tasks[0].StringProp("status") != "in_progress" || tasks[0].StringProp("priority") != "p0" {
		t.Fatalf("expected 1 in_progress p0 task created by dynamic verb, got %+v err=%v", tasks, err)
	}

	// 4. Update verb description -> reflected immediately in tools/list!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "verb", ID: "task.ship_fast"}, "description", "Updated live description")
	if got := listTools()["task.ship_fast"].Description; !strings.Contains(got, "Updated live description") {
		t.Fatalf("expected updated description in live tools/list, got %q", got)
	}

	// 5. Disable verb -> immediately removed from tools/list AND tools/call errors!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "verb", ID: "task.ship_fast"}, "enabled", false)
	if _, stillThere := listTools()["task.ship_fast"]; stillThere {
		t.Fatal("expected disabled verb to disappear from tools/list")
	}
	disabledCall, _ := srv.HandleLine(ctx, []byte(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"task.ship_fast","arguments":{"title":"Should fail"}}}`))
	if !strings.Contains(string(disabledCall), `"isError":true`) {
		t.Fatalf("expected disabled verb call to return isError:true, got %s", string(disabledCall))
	}

	// 6. Re-enable then archive -> immediately removed!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "verb", ID: "task.ship_fast"}, "enabled", true)
	if _, present := listTools()["task.ship_fast"]; !present {
		t.Fatal("expected re-enabled verb to reappear in tools/list")
	}
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "verb", ID: "task.ship_fast"}, "archived", true)
	if _, stillThere := listTools()["task.ship_fast"]; stillThere {
		t.Fatal("expected archived verb to disappear from tools/list")
	}

	// 7. Unarchive then opt out via setting:ui.dynamic_verbs=false -> hidden!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "verb", ID: "task.ship_fast"}, "archived", false)
	_, _ = st.Upsert(ctx, "setting", "ui.dynamic_verbs", map[string]any{"title": "Dynamic Verbs", "value": false})
	if _, stillThere := listTools()["task.ship_fast"]; stillThere {
		t.Fatal("expected ui.dynamic_verbs=false to hide dynamic verbs from tools/list")
	}
}

func TestMCPServeStdioEmitsToolsListChanged(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)
	srv := NewServer(cat, disp)

	pr, pw := io.Pipe()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- srv.ServeStdio(ctx, pr, &out)
	}()

	// Send a ping so ServeStdio is actively subscribed and running, then mutate a verb record.
	_, _ = pw.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n"))
	time.Sleep(40 * time.Millisecond)

	_, err = st.Create(ctx, "verb", "custom.notify_test", map[string]any{
		"title":    "Notify Test",
		"actionId": "custom.notify_test",
		"steps":    []map[string]any{{"kind": "shell", "command": "echo ok"}},
	})
	if err != nil {
		t.Fatalf("create verb: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	_ = pw.Close()

	if err := <-done; err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	if !strings.Contains(out.String(), `"method":"notifications/tools/list_changed"`) {
		t.Fatalf("expected notifications/tools/list_changed on stdio, got:\n%s", out.String())
	}
}
