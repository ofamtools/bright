package daemon

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/pipeline"
	"bright/internal/store"
)

// While a release runs, an update waits for it as one run. With the setting off it comes at once.
func TestAnUpdateDuringARelease(t *testing.T) {
	for _, wait := range []bool{true, false} {
		dir := shortDir(t)
		st, err := store.Open(filepath.Join(dir, "b.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		put := func(kind, id string, props map[string]any) {
			if _, err := st.Upsert(t.Context(), kind, id, props); err != nil {
				t.Fatal(err)
			}
		}
		pipe := func(id, runs string, steps ...map[string]any) {
			put("pipeline", id, map[string]any{"title": id, "runs": runs, "useWorktree": false, "steps": steps})
		}
		pipe("out", "one", map[string]any{"id": "a", "name": "Work", "kind": "shell", "command": "sleep 20"},
			map[string]any{"id": "b", "name": "Number", "kind": "record", "action": "branch.next_tag"})
		pipe("renew", "alone", map[string]any{"id": "c", "name": "Renew", "kind": "shell", "command": "true"})
		put("setting", domain.WaitForReleaseSetting, map[string]any{"value": wait})
		put("setting", domain.UpdatePipelineSetting, map[string]any{"value": "renew"})

		sock := filepath.Join(dir, "b.sock")
		srv := NewServer(st, sock)
		replaced := false
		srv.SetExecFunc(func(string, []string, []string) error { replaced = true; return nil })
		ended := make(chan struct{})
		go func() { defer close(ended); _ = srv.Start(t.Context()) }()
		t.Cleanup(srv.Stop)
		var c *Client
		for end := time.Now().Add(10 * time.Second); c == nil; time.Sleep(10 * time.Millisecond) {
			if c, err = Dial(sock); err != nil {
				c = nil
			}
			if time.Now().After(end) {
				t.Fatal(err)
			}
		}
		if _, err := c.Start(t.Context(), pipeline.RunRequest{PipelineID: "out", RunID: "out-1", NoWait: true}); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			asks, err := Dial(sock) // as each window does
			if err != nil {
				t.Fatal(err)
			}
			resp, err := asks.UpgradeAfterRelease("/bin/ls")
			_ = asks.Detach()
			if err != nil || strings.Contains(resp.Later, "follows after the release") != wait {
				t.Fatalf("wait %v: %+v, %v", wait, resp, err)
			}
			if !wait {
				break
			}
		}
		if !wait {
			<-ended
			if !replaced {
				t.Error("the daemon was not replaced at once")
			}
			continue
		}
		now, err := c.Status()
		if err != nil || now.Later == "" || now.ReleaseAtWork != "out" {
			t.Errorf("the status says %q and %q, %v", now.Later, now.ReleaseAtWork, err)
		}
		runs, _ := st.List(t.Context(), domain.Query{Kind: "run", Filters: map[string]string{"pipelineId": "renew"}})
		if len(runs) != 1 || runs[0].StringProp("status") != "queued" {
			t.Fatalf("the update has %d runs: %v", len(runs), runs)
		}
		c.Cancel("out-1") // the release ends
		if run, err := c.Start(t.Context(), pipeline.RunRequest{PipelineID: "renew", RunID: runs[0].ID}); err != nil || run.StringProp("status") != "passed" {
			t.Errorf("after the release: %v, %v", run.Props, err)
		}
	}
}
