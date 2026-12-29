package coordination

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestBoardGivesEachLaneOneLineAndIssuesTheirStage(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	add := func(kind, id string, props map[string]any) {
		t.Helper()
		if _, err := st.Upsert(t.Context(), kind, id, props); err != nil {
			t.Fatal(err)
		}
	}
	add("repo", "r", map[string]any{"title": "shop", "path": "/shop"})
	for id, run := range map[string]string{"p-work": "running", "p-gone": "exited"} {
		add("pane", id, map[string]any{"title": id, "runStatus": run, "cwd": "/shop"})
	}
	for _, l := range [][3]string{{"l-work", "running", "p-work"}, {"l-left", "running", "p-gone"}, {"l-merged", "merged", "p-work"}, {"l-parked", "parked", "p-gone"}} {
		add("lane", l[0], map[string]any{"title": l[0], "laneStatus": l[1], "paneId": l[2], "repoId": "r"})
		// Nobody closed the stages of the finished lanes.
		add("stage_log", "s-"+l[0], map[string]any{"title": "stage of " + l[0], "logKind": "stage", "state": "active", "stage": "testing", "paneId": l[2], "laneId": l[0], "repo": "shop"})
	}
	add("stage_log", "s-loose", map[string]any{"title": "no lane", "logKind": "stage", "state": "active", "stage": "gating", "paneId": "p-gone", "repo": "shop"})
	add("stage_log", "s-issue", map[string]any{"title": "flaky", "logKind": "issue", "state": "open", "stage": "testing", "severity": "error", "repo": "shop"})

	recs, err := Load(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	repo, _ := recs.Repo("r")
	var got []string
	for _, it := range recs.Board(t.Context(), repo).Items {
		got = append(got, string(it.Group)+" "+it.LaneID+" "+it.StageLogID+" "+it.Parent)
	}
	slices.Sort(got)
	want := []string{
		string(domain.WorkStage("testing")) + " l-work s-l-work ",
		string(domain.WorkStage("gating")) + "  s-loose ",
		string(domain.WorkIssues) + "  s-issue testing",
		string(domain.WorkNobody) + " l-left  ",
		string(domain.WorkDone) + " l-merged  ",
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("board:\n got %q\nwant %q", got, want)
	}
}
