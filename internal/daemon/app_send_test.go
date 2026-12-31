package daemon

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/cli"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mcp"
	"ofam.dev/mabuchii/internal/store"
)

func TestDaemonAppSendRelay(t *testing.T) {
	t.Setenv("MABUCHII_NO_WEB", "1")
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "bright.db")
	sockPath := filepath.Join(dir, "mabuchii.sock")

	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	srv := NewServer(st, sockPath)
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Start(ctx) }()
	defer func() {
		cancel()
		srv.Stop()
		<-errCh
	}()

	var cliClient *Client
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, derr := Dial(sockPath)
		if derr == nil {
			cliClient = c
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if cliClient == nil {
		t.Fatalf("daemon did not listen on %s", sockPath)
	}
	defer cliClient.Detach()

	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, cliClient, cliClient)
	runner := cli.NewRunner(cat, disp, mcp.NewServer(cat, disp))

	// With only a plain CLI client connected (no TUI registered), app.send must error.
	var out bytes.Buffer
	if err := runner.Execute(context.Background(), []string{"app", "send", "g", "3"}, nil, &out); err == nil || !strings.Contains(err.Error(), "no running mabuchii TUI") {
		t.Fatalf("expected no-TUI error, got err=%v out=%q", err, out.String())
	}

	// Attach a simulated interactive TUI client and register its app-key receiver.
	tuiClient, err := Dial(sockPath)
	if err != nil {
		t.Fatalf("dial tui client: %v", err)
	}
	defer tuiClient.Detach()

	gotCh := make(chan []keymap.Key, 4)
	tuiClient.SetAppKeyCallback(func(keys []keymap.Key) {
		gotCh <- keys
	})

	// Positional CLI keys: `mabu app send g 4`
	out.Reset()
	if err := runner.Execute(context.Background(), []string{"app", "send", "g", "4"}, nil, &out); err != nil {
		t.Fatalf("mabu app send g 4: %v", err)
	}
	select {
	case keys := <-gotCh:
		if len(keys) != 2 || keys[0].Name != "g" || keys[1].Name != "4" {
			t.Fatalf("unexpected received keys: %+v", keys)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for relayed keys")
	}

	// Literal text + named key via MCP tool call: `app.send`
	mcpSrv := mcp.NewServer(cat, disp)
	if _, err := mcpSrv.CallTool(context.Background(), "app.send", map[string]any{
		"text": "hi",
		"keys": []any{"enter"},
	}); err != nil {
		t.Fatalf("mcp app.send: %v", err)
	}
	select {
	case keys := <-gotCh:
		if len(keys) != 3 || keys[0].Name != "h" || keys[1].Name != "i" || keys[2].Name != "enter" {
			t.Fatalf("unexpected mcp received keys: %+v", keys)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for mcp relayed keys")
	}
}
