package dispatch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
)

// daemon is a Mabuchii that begins and finds the panes of the one before it.
func (r *laundryRig) daemon() {
	r.eng = pipeline.NewEngine(r.st, r.desk, nil)
	d := New(r.st, catalog.NewDefault(), r.desk, r.eng)
	r.eng.SetInvoker(func(ctx context.Context, action string, args map[string]any) (any, error) {
		res, err := d.Execute(ctx, action, args)
		return res.Data, err
	})
	r.d = d
}

func (r *laundryRig) stop() {
	r.t.Helper()
	if !r.eng.Stop(5 * time.Second) {
		r.t.Fatal("it did not stop")
	}
}

func (r *laundryRig) run(id string) domain.Record {
	r.t.Helper()
	run, err := r.st.RunNow(r.t.Context(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	return run
}

// follow waits for the end of a run, under any ID.
func (r *laundryRig) follow(pipe, id string) <-chan domain.Record {
	ended := make(chan domain.Record, 1)
	go func() {
		run, _ := r.eng.Start(context.Background(), pipeline.RunRequest{PipelineID: pipe, RunID: id})
		ended <- run
	}()
	return ended
}

// TestAnAgentOutlivesARestart has an agent at work in the second step when Mabuchii begins anew. A step
// of another run waits for that run.
func TestAnAgentOutlivesARestart(t *testing.T) {
	for _, c := range []struct {
		name  string
		while func(*laundryRig, askedAgent) // while no Mabuchii is there
		after func(*laundryRig, askedAgent)
		anew  bool
	}{
		{name: "it answers after that", after: func(r *laundryRig, a askedAgent) { r.must(a, map[string]any{"answer": "clean"}) }},
		{name: "it answered while nobody waited, and is gone", while: func(r *laundryRig, a askedAgent) {
			r.must(a, map[string]any{"answer": "clean"})
			r.desk.close(a.pane)
		}},
		{name: "it is gone", anew: true, while: func(r *laundryRig, a askedAgent) { r.desk.close(a.pane) }, after: func(r *laundryRig, a askedAgent) {
			r.must(r.next("fold"), map[string]any{"answer": "clean"})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newLaundryRig(t)
			r.daemon()
			pipe := func(id string, steps ...map[string]any) {
				if _, err := r.st.Create(t.Context(), "pipeline", id, map[string]any{"title": id, "cwd": r.repo, "useWorktree": false, "afterRestart": "again", "restartTimes": 1, "steps": steps}); err != nil {
					t.Fatal(err)
				}
			}
			shell := func(id, command string) map[string]any {
				return map[string]any{"id": id, "name": id, "kind": "shell", "command": command}
			}
			pipe("towels",
				shell("sort", `echo sorted >> ../sorted; printf '{"pile":"white"}'`),
				map[string]any{"id": "fold", "name": "Fold", "kind": "agent", "prompt": "Fold.", "commitAfterStep": true, "requireCleanTree": true, "answers": map[string]any{"clean": map[string]any{"go": "on"}}},
				shell("store", "echo {{sort.pile}} is {{fold.answer}}"))
			pipe("house",
				shell("open", "echo opened >> ../opened"),
				map[string]any{"id": "wash", "name": "wash", "kind": "record", "action": "pipeline.run", "args": map[string]any{"id": "towels"}},
				shell("close", "echo closed"))
			r.follow("house", "house-run")
			a := r.next("fold")
			began := pipeline.ParseStepLogs(r.run(a.run))[1].StartedAt
			for range 2 { // more often than a run may begin anew
				if err := os.WriteFile(filepath.Join(r.repo, "towel"), []byte(time.Now().String()), 0o600); err != nil {
					t.Fatal(err)
				}
				r.stop()
				if c.while != nil {
					c.while(r, a)
					c.while = nil
				}
				if c.anew {
					r.git("add", "towel")
					r.git("commit", "-q", "-m", "towel")
				}
				r.daemon()
				r.eng.AgainAfterRestart()
				if !c.anew && c.after != nil {
					r.until(r.run(a.run).ID, func(log pipeline.StepResult) bool {
						return log.ID == "fold" && log.PaneID == a.pane && log.Token == a.token && log.Status == "running" && log.Attempts == 1 && log.StartedAt.Equal(began)
					})
					continue
				}
				break
			}
			ended := r.follow("house", "house-run")
			if c.after != nil {
				c.after(r, a)
			}
			house := r.end(ended, "passed")
			if house.ID == "house-run" || house.StringProp("goesOnFrom") == "" {
				t.Errorf("the run that ended is %v", house.Props)
			}
			towels := r.run(a.run)
			if c.anew { // the other run began anew too, and with it this one
				towels = r.byPipeline("towels", "passed")
			}
			logs := pipeline.ParseStepLogs(towels)
			if towels.StringProp("startedByRunId") != house.ID || towels.StringProp("status") != "passed" || strings.TrimSpace(logs[2].Output) != "white is clean" {
				t.Errorf("it ended as %s with %+v", towels.StringProp("status"), logs)
			}
			times := map[bool]int{false: 1, true: 2}[c.anew]
			for _, file := range []string{"sorted", "opened"} {
				raw, _ := os.ReadFile(filepath.Join(r.repo, "..", file))
				if got := strings.Count(string(raw), "\n"); got != times {
					t.Errorf("%s %d times, not %d", file, got, times)
				}
			}
			if !c.anew {
				if left := r.git("status", "--porcelain"); left != "" {
					t.Errorf("what the agent did is not committed: %s", left)
				}
			}
		})
	}
}

func (r *laundryRig) byPipeline(id, status string) domain.Record {
	r.t.Helper()
	runs, err := r.st.List(r.t.Context(), domain.Query{Kind: "run", Filters: map[string]string{"pipelineId": id, "status": status}})
	if err != nil || len(runs) != 1 {
		r.t.Fatal(fmt.Errorf("%d runs of %s are %s: %w", len(runs), id, status, err))
	}
	return runs[0]
}
