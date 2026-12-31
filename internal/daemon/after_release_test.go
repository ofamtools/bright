package daemon

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// atRelease is a daemon with a release at work, the run out-1, and its client. The pipeline renew
// updates Mabuchii.
func atRelease(t *testing.T, settings map[string]bool, exec func()) (st *store.Store, sock string, c *Client, ended chan struct{}) {
	t.Helper()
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
	pipe("other", "any", map[string]any{"id": "d", "name": "Other", "kind": "shell", "command": "sleep 20"})
	pipe("renew", "alone", map[string]any{"id": "c", "name": "Renew", "kind": "shell", "command": "true"})
	for id, on := range settings {
		put("setting", id, map[string]any{"value": on})
	}
	put("setting", domain.UpdatePipelineSetting, map[string]any{"value": "renew"})

	sock = filepath.Join(dir, "b.sock")
	srv := NewServer(st, sock)
	if exec != nil {
		srv.SetExecFunc(func(string, []string, []string) error { exec(); return nil })
	}
	ended = make(chan struct{})
	go func() { defer close(ended); _ = srv.Start(t.Context()) }()
	t.Cleanup(srv.Stop)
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
	return st, sock, c, ended
}

func asksToUpdate(t *testing.T, sock string) UpgradeResponse {
	t.Helper()
	asks, err := Dial(sock) // as each window does
	if err != nil {
		t.Fatal(err)
	}
	defer asks.Detach()
	resp, err := asks.UpgradeAfterRelease("/bin/ls")
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func updates(t *testing.T, st *store.Store) []domain.Record {
	t.Helper()
	runs, err := st.List(t.Context(), domain.Query{Kind: "run", Filters: map[string]string{"pipelineId": "renew"}})
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

// While a release runs, an update waits for it as one run. With the setting off it comes at once.
func TestAnUpdateDuringARelease(t *testing.T) {
	for _, wait := range []bool{true, false} {
		replaced := false
		st, sock, c, ended := atRelease(t, map[string]bool{domain.WaitForReleaseSetting: wait}, func() { replaced = true })
		for range 2 {
			if resp := asksToUpdate(t, sock); strings.Contains(resp.Later, "follows after the release") != wait {
				t.Fatalf("wait %v: %+v", wait, resp)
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
		runs := updates(t, st)
		if len(runs) != 1 || runs[0].StringProp("status") != "queued" {
			t.Fatalf("the update has %d runs: %v", len(runs), runs)
		}
		c.Cancel("out-1") // the release ends
		if run, err := c.Start(t.Context(), pipeline.RunRequest{PipelineID: "renew", RunID: runs[0].ID}); err != nil || run.StringProp("status") != "passed" {
			t.Errorf("after the release: %v, %v", run.Props, err)
		}
	}
}

// With the setting for all pipelines the update waits also for the others, and the status says so
// until the last one is done.
func TestAnUpdateThatWaitsForAllPipelines(t *testing.T) {
	st, sock, c, _ := atRelease(t, map[string]bool{domain.WaitForReleaseSetting: true, waitForAllSetting: true}, func() {})
	if _, err := c.Start(t.Context(), pipeline.RunRequest{PipelineID: "other", RunID: "other-1", NoWait: true}); err != nil {
		t.Fatal(err)
	}
	later := func(want string) {
		t.Helper()
		if now, err := c.Status(); err != nil || now.Later != want {
			t.Fatalf("the status says %q, want %q (%v)", now.Later, want, err)
		}
	}
	later("")
	if resp := asksToUpdate(t, sock); resp.Later != followsAfterAll {
		t.Fatalf("the answer is %+v", resp)
	}
	later(followsAfterAll)
	c.Cancel("out-1")
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if now, err := c.Status(); err == nil && now.ReleaseAtWork == "" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the release does not end")
		}
	}
	later(followsAfterAll) // the other one is still at work
	if resp := asksToUpdate(t, sock); resp.Later != followsAfterAll {
		t.Fatalf("asked after the release, the answer is %+v", resp)
	}
	runs := updates(t, st)
	if len(runs) != 1 {
		t.Fatalf("the update has %d runs", len(runs))
	}
	c.Cancel("other-1")
	if run, err := c.Start(t.Context(), pipeline.RunRequest{PipelineID: "renew", RunID: runs[0].ID}); err != nil || run.StringProp("status") != "passed" {
		t.Errorf("after all of them: %v, %v", run.Props, err)
	}
	later("")
}

// A daemon that is what is installed already has nothing to wait for, also while a release runs.
func TestNoUpdateWaitsWhenTheDaemonIsCurrent(t *testing.T) {
	was := buildinfo.Version
	buildinfo.Version = "v9.0.1"
	t.Cleanup(func() { buildinfo.Version = was })
	t.Cleanup(buildinfo.SetProbeHook(func(context.Context, string) (buildinfo.Info, error) { return buildinfo.Current(), nil }))
	st, sock, _, _ := atRelease(t, map[string]bool{domain.WaitForReleaseSetting: true}, nil)
	if resp := asksToUpdate(t, sock); !resp.AlreadyCurrent || resp.Later != "" {
		t.Errorf("the answer is %+v", resp)
	}
	if runs := updates(t, st); len(runs) != 0 {
		t.Errorf("an update waits: %v", runs)
	}
}
