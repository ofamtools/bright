package ciwatch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open :memory:: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("SeedDefaults: %v", err)
	}
	return st
}

type fakeGH struct {
	runs    []WorkflowRun
	jobsRaw string
	logRaw  string
	calls   [][]string
}

func (f *fakeGH) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{}, args...))
	if len(args) >= 2 && args[0] == "run" && args[1] == "list" {
		return json.Marshal(f.runs)
	}
	if len(args) >= 2 && args[0] == "run" && args[1] == "view" {
		for _, a := range args {
			if a == "--log-failed" {
				return []byte(f.logRaw), nil
			}
		}
		return []byte(f.jobsRaw), nil
	}
	return nil, fmt.Errorf("unexpected gh args: %v", args)
}

type spawnCapture struct {
	calls []map[string]any
	st    *store.Store
}

func (s *spawnCapture) spawn(ctx context.Context, args map[string]any) (domain.Record, error) {
	cp := make(map[string]any, len(args))
	for k, v := range args {
		cp[k] = v
	}
	s.calls = append(s.calls, cp)
	paneID := fmt.Sprintf("pane-ci-%d", len(s.calls))
	return s.st.Create(ctx, "pane", paneID, map[string]any{
		"title":     args["title"],
		"laneId":    args["laneId"],
		"runStatus": "working",
		"harness":   "claude",
	})
}

func TestCIWatchSeededScheduleAndSettings(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	sc, err := st.Get(ctx, domain.Ref{Kind: "schedule", ID: ScheduleID})
	if err != nil {
		t.Fatalf("missing built-in schedule %s: %v", ScheduleID, err)
	}
	if got := sc.StringProp("action"); got != "ci.check" {
		t.Errorf("schedule action = %q, want ci.check", got)
	}
	if got := sc.IntProp("everySeconds"); got != 900 {
		t.Errorf("schedule everySeconds = %d, want 900", got)
	}
	if !sc.BoolProp("enabled") {
		t.Errorf("schedule enabled = false, want true")
	}

	for _, id := range []string{
		SettingEnabled, SettingAutoFix, SettingWorkflow,
		SettingIntervalSec, SettingMaxActiveFixes, SettingHarness,
	} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		if err != nil {
			t.Errorf("missing setting %s: %v", id, err)
			continue
		}
		if got := rec.StringProp("category"); got != "automation" {
			t.Errorf("setting %s category = %q, want automation", id, got)
		}
	}

	laneNoun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "lane"})
	if err != nil {
		t.Fatalf("get noun:lane: %v", err)
	}
	schema := laneNoun.NounSchema()
	for _, prop := range []string{"ciRunId", "ciHeadSha"} {
		if _, ok := schema.PropertySpec(prop); !ok {
			t.Errorf("lane schema missing property %q", prop)
		}
	}
}

func TestCIWatchSkipsInProgressQueuedCancelledAndPicksLatestCompleted(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	sp := &spawnCapture{st: st}
	gh := &fakeGH{
		runs: []WorkflowRun{
			{DatabaseID: 105, Status: "queued", Conclusion: "", HeadBranch: "main", HeadSHA: "55555555aaaa", CreatedAt: "2026-12-31T18:50:00Z"},
			{DatabaseID: 104, Status: "in_progress", Conclusion: "", HeadBranch: "main", HeadSHA: "44444444aaaa", CreatedAt: "2026-12-31T18:45:00Z"},
			{DatabaseID: 103, Status: "completed", Conclusion: "cancelled", HeadBranch: "main", HeadSHA: "33333333aaaa", CreatedAt: "2026-12-31T18:40:00Z"},
			{DatabaseID: 102, Status: "completed", Conclusion: "failure", HeadBranch: "feat/unrelated-pr", HeadSHA: "22222222aaaa", CreatedAt: "2026-12-31T18:35:00Z"},
			{DatabaseID: 101, Status: "completed", Conclusion: "success", HeadBranch: "v0.3.443", HeadSHA: "11111111aaaa", CreatedAt: "2026-12-31T18:30:00Z"},
			{DatabaseID: 100, Status: "completed", Conclusion: "failure", HeadBranch: "main", HeadSHA: "00000000aaaa", CreatedAt: "2026-12-31T18:00:00Z"},
		},
	}

	w := NewWatcher(st, nil, gh, sp.spawn)
	res, err := w.Check(ctx, CheckOptions{})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if res.Run == nil || res.Run.DatabaseID != 101 {
		t.Fatalf("picked run = %+v, want DatabaseID=101 (latest completed non-cancelled on main/v*)", res.Run)
	}
	if res.Spawned || len(sp.calls) != 0 {
		t.Fatalf("expected 0 spawns for green latest run, got spawned=%v calls=%d", res.Spawned, len(sp.calls))
	}
	if !strings.HasPrefix(res.Status, "ok: CI green (v0.3.443 11111111)") {
		t.Errorf("status = %q, want ok: CI green (v0.3.443 11111111)", res.Status)
	}
}

func TestCIWatchGreenRunReturnsOKAndSpawnsNothing(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	sp := &spawnCapture{st: st}
	gh := &fakeGH{
		runs: []WorkflowRun{
			{DatabaseID: 200, Status: "completed", Conclusion: "success", HeadBranch: "main", HeadSHA: "abcdef1234567890", CreatedAt: "2026-12-31T18:00:00Z"},
		},
	}

	w := NewWatcher(st, nil, gh, sp.spawn)
	res, err := w.Check(ctx, CheckOptions{})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if res.Spawned || len(sp.calls) != 0 {
		t.Fatalf("expected no spawn on green CI, got spawned=%v calls=%d", res.Spawned, len(sp.calls))
	}
	if res.Status != "ok: CI green (main abcdef12)" {
		t.Errorf("status = %q, want %q", res.Status, "ok: CI green (main abcdef12)")
	}
}

func TestCIWatchFailingRunSpawnsLaneAndFixerAndDeduplicates(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	repo, err := st.Create(ctx, "repo", "repo-mabuchii", map[string]any{
		"title":         "mabuchii",
		"path":          "/tmp/fake-mabuchii",
		"defaultBranch": "main",
		"status":        "active",
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}

	sp := &spawnCapture{st: st}
	gh := &fakeGH{
		runs: []WorkflowRun{
			{
				DatabaseID:   9001,
				Status:       "completed",
				Conclusion:   "failure",
				HeadBranch:   "main",
				HeadSHA:      "deadbeef12345678",
				DisplayTitle: "Merge PR #99",
				CreatedAt:    "2026-12-31T18:55:00Z",
				URL:          "https://github.com/ofamtools/mabuchii/actions/runs/9001",
			},
		},
		jobsRaw: `{"jobs":[
			{"name":"unit-tests","conclusion":"failure","url":"https://example/job/1","steps":[
				{"name":"Checkout","conclusion":"success"},
				{"name":"Run Go tests","conclusion":"failure"}
			]},
			{"name":"lint","conclusion":"success","steps":[{"name":"gofmt","conclusion":"success"}]}
		]}`,
		logRaw: strings.Join([]string{
			"2026-12-31T18:54:00Z ok   ofam.dev/mabuchii/internal/store 0.2s",
			"2026-12-31T18:54:01Z --- FAIL: TestBrokenWidget (0.04s)",
			"2026-12-31T18:54:01Z     widget_test.go:42: got 1, want 2",
			"2026-12-31T18:54:02Z panic: runtime error: invalid memory address",
			"2026-12-31T18:54:02Z FAIL\tofam.dev/mabuchii/internal/app\t0.15s",
		}, "\n"),
	}

	w := NewWatcher(st, nil, gh, sp.spawn)

	// First check: must spawn 1 lane + 1 fixer pane with failed jobs & logs in prompt.
	res, err := w.Check(ctx, CheckOptions{RepoID: repo.ID})
	if err != nil {
		t.Fatalf("first Check: %v", err)
	}
	if !res.Spawned {
		t.Fatalf("expected Spawned=true, got %+v", res)
	}
	if len(sp.calls) != 1 {
		t.Fatalf("spawn calls = %d, want 1", len(sp.calls))
	}
	if res.LaneID == "" || res.PaneID == "" {
		t.Fatalf("expected LaneID and PaneID to be populated, got lane=%q pane=%q", res.LaneID, res.PaneID)
	}
	if len(res.FailedJobs) != 1 || res.FailedJobs[0].Name != "unit-tests" {
		t.Fatalf("FailedJobs = %+v, want [unit-tests]", res.FailedJobs)
	}
	prompt, _ := sp.calls[0]["prompt"].(string)
	for _, want := range []string{"9001", "unit-tests", "Run Go tests", "--- FAIL: TestBrokenWidget", "panic: runtime error", "mabu queue add"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("spawn prompt missing %q\nprompt:\n%s", want, prompt)
		}
	}

	lane, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: res.LaneID})
	if err != nil {
		t.Fatalf("get lane: %v", err)
	}
	if lane.StringProp("ciRunId") != "9001" || lane.StringProp("ciHeadSha") != "deadbeef12345678" {
		t.Errorf("lane CI props = run:%q sha:%q, want 9001 / deadbeef12345678", lane.StringProp("ciRunId"), lane.StringProp("ciHeadSha"))
	}
	if lane.StringProp("paneId") != res.PaneID {
		t.Errorf("lane paneId = %q, want %q", lane.StringProp("paneId"), res.PaneID)
	}

	// Second check on the same failing (runID, headSha): must deduplicate and spawn 0 duplicates.
	res2, err := w.Check(ctx, CheckOptions{RepoID: repo.ID})
	if err != nil {
		t.Fatalf("second Check: %v", err)
	}
	if res2.Spawned || len(sp.calls) != 1 {
		t.Fatalf("second check spawned duplicate: spawned=%v calls=%d", res2.Spawned, len(sp.calls))
	}
	if res2.SkipReason != "already_tracked" || res2.LaneID != res.LaneID {
		t.Errorf("second check skipReason=%q laneId=%q, want already_tracked / %q", res2.SkipReason, res2.LaneID, res.LaneID)
	}

	// Third check with a DIFFERENT failing run while the first fixer pane is still active:
	// must hit ci.watchdog_max_active_fixes (default 1) and spawn 0 duplicates.
	gh.runs[0].DatabaseID = 9002
	gh.runs[0].HeadSHA = "cafebabe87654321"
	res3, err := w.Check(ctx, CheckOptions{RepoID: repo.ID})
	if err != nil {
		t.Fatalf("third Check: %v", err)
	}
	if res3.Spawned || len(sp.calls) != 1 {
		t.Fatalf("third check exceeded max_active_fixes: spawned=%v calls=%d", res3.Spawned, len(sp.calls))
	}
	if res3.SkipReason != "max_active_fixes" {
		t.Errorf("third check skipReason = %q, want max_active_fixes", res3.SkipReason)
	}
}

func TestCIWatchAutoFixDisabledAndDryRunDoNotSpawn(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	sp := &spawnCapture{st: st}
	gh := &fakeGH{
		runs: []WorkflowRun{
			{DatabaseID: 777, Status: "completed", Conclusion: "failure", HeadBranch: "main", HeadSHA: "feedface1111", CreatedAt: "2026-12-31T18:55:00Z"},
		},
		jobsRaw: `{"jobs":[{"name":"build","conclusion":"failure"}]}`,
		logRaw:  "--- FAIL: TestSomething (0.01s)",
	}

	w := NewWatcher(st, nil, gh, sp.spawn)

	// 1. dryRun = true reports failure without spawning.
	resDry, err := w.Check(ctx, CheckOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dryRun Check: %v", err)
	}
	if resDry.Spawned || len(sp.calls) != 0 || resDry.SkipReason != "dry_run" {
		t.Fatalf("dryRun should not spawn: %+v calls=%d", resDry, len(sp.calls))
	}
	if !strings.Contains(resDry.Status, "failing: run 777") {
		t.Errorf("dryRun status = %q, want failing: run 777", resDry.Status)
	}

	// 2. ci.watchdog_auto_fix = false reports failure without spawning.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingAutoFix}, "value", false); err != nil {
		t.Fatalf("disable auto_fix: %v", err)
	}
	resNoFix, err := w.Check(ctx, CheckOptions{})
	if err != nil {
		t.Fatalf("auto_fix=false Check: %v", err)
	}
	if resNoFix.Spawned || len(sp.calls) != 0 || resNoFix.SkipReason != "auto_fix_disabled" {
		t.Fatalf("auto_fix=false should not spawn: %+v calls=%d", resNoFix, len(sp.calls))
	}

	// 3. ci.watchdog_enabled = false skips entirely when not dryRun, and respects interval sync.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingIntervalSec}, "value", 1200); err != nil {
		t.Fatalf("set interval: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingEnabled}, "value", false); err != nil {
		t.Fatalf("disable watchdog: %v", err)
	}
	resDisabled, err := w.Check(ctx, CheckOptions{})
	if err != nil {
		t.Fatalf("enabled=false Check: %v", err)
	}
	if resDisabled.SkipReason != "disabled" || resDisabled.Spawned {
		t.Fatalf("enabled=false should skip as disabled: %+v", resDisabled)
	}
	sc, err := st.Get(ctx, domain.Ref{Kind: "schedule", ID: ScheduleID})
	if err != nil {
		t.Fatalf("get schedule: %v", err)
	}
	if got := sc.IntProp("everySeconds"); got != 1200 {
		t.Errorf("schedule everySeconds = %d, want 1200 (synced from setting)", got)
	}
}
