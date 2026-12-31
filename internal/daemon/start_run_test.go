package daemon

import (
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// A start waits on a connection of its own, and goes on waiting over a restart of the daemon.
func TestAStartThroughTheDaemon(t *testing.T) {
	dir := shortDir(t)
	st, err := store.Open(filepath.Join(dir, "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// It lasts longer than the test, so that the cancel and the restart always come while it is at work.
	steps := []map[string]any{{"id": "g", "name": "Look", "kind": "shell", "command": "sleep 20; echo {{what}}"}}
	if _, err := st.Create(t.Context(), "pipeline", "p", map[string]any{"title": "Look", "useWorktree": false, "steps": steps}); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "b.sock")
	serve := func() *Server {
		srv := NewServer(st, sock)
		go func() { _ = srv.Start(t.Context()) }()
		t.Cleanup(srv.Stop)
		return srv
	}
	srv := serve()
	c := &Client{sockPath: sock}
	t.Setenv("MABUCHII_RUN_ID", "")

	type answer struct {
		run domain.Record
		err error
	}
	start := func(id string) <-chan answer { // twice: it is there at once, and the second one waits for its end
		req := pipeline.RunRequest{PipelineID: "p", RunID: id, Values: map[string]any{"what": "it"}, NoWait: true}
		run, err := c.Start(t.Context(), req)
		if err != nil || run.ID != id || run.StringProp("status") != "running" {
			t.Fatalf("%v, %v", run, err)
		}
		req.NoWait = false
		got := make(chan answer, 1)
		go func() {
			run, err := c.Start(t.Context(), req)
			got <- answer{run, err}
		}()
		return got
	}

	one := start("run-one")
	if !c.Cancel("run-one") {
		t.Error("the daemon did not take the cancel")
	}
	if got := <-one; got.err != nil || got.run.ID != "run-one" || got.run.StringProp("status") != "cancelled" {
		t.Errorf("the wait gave %v, %v", got.run, got.err)
	}

	two := start("run-two")
	srv.Stop()
	serve()
	if got := <-two; got.err == nil || !strings.Contains(got.err.Error(), pipeline.ErrLeftBehind.Error()) {
		t.Errorf("after the restart it gave %v, %v", got.run, got.err)
	}
	if runs, _ := st.List(t.Context(), domain.Query{Kind: "run"}); len(runs) != 2 {
		t.Errorf("there are %d runs", len(runs))
	}
}
