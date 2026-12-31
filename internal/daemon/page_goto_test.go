package daemon

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/cli"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mcp"
)

// `mabu ui page_goto` reaches the open window, and says so when there is none.
func TestPageGotoReachesTheOpenWindow(t *testing.T) {
	_, agent, st := startTestDaemon(t)
	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, agent, agent)
	runner := cli.NewRunner(cat, disp, mcp.NewServer(cat, disp))
	var out bytes.Buffer
	run := func() error {
		out.Reset()
		return runner.Execute(context.Background(), []string{"ui", "page_goto", "tasks"}, nil, &out)
	}
	if err := run(); err == nil || !strings.Contains(err.Error(), "no window of Mabuchii is open") {
		t.Fatalf("without a window: %v, %q", err, out.String())
	}
	window, err := Dial(agent.sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer window.Detach()
	went := make(chan string, 1)
	window.SetPageCallback(func(page string) { went <- page })
	window.SetAppKeyCallback(func([]keymap.Key) {})
	if err := run(); err != nil || !strings.Contains(out.String(), "Asked the open window to go to tasks") {
		t.Fatalf("with a window: %v, %q", err, out.String())
	}
	select {
	case page := <-went:
		if page != "tasks" {
			t.Fatalf("the window was asked for %q", page)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the window heard nothing")
	}
}
