package domain

import (
	"testing"
	"time"
)

func TestRankCwdCandidatesProjectFirstMRUThenMFU(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	cands := []CwdCandidate{
		{Path: "/other/frequent", InProject: false, UseCount: 99, LastUsed: now.Add(-1 * time.Hour)},
		{Path: "/other/recent", InProject: false, UseCount: 1, LastUsed: now.Add(-1 * time.Minute)},
		{Path: "/other/mid", InProject: false, UseCount: 20, LastUsed: now.Add(-3 * time.Hour)},

		{Path: "/proj/low", InProject: true, UseCount: 2, LastUsed: now.Add(-5 * time.Hour)},
		{Path: "/proj/most-often", InProject: true, UseCount: 40, LastUsed: now.Add(-2 * time.Hour)},
		{Path: "/proj/most-recent", InProject: true, UseCount: 3, LastUsed: now.Add(-5 * time.Minute)},
		{Path: "/proj/second-often", InProject: true, UseCount: 15, LastUsed: now.Add(-24 * time.Hour)},
	}

	got := RankCwdCandidates(cands)
	want := []string{
		"/proj/most-recent",  // project dir, most recently used first
		"/proj/most-often",   // project dir, most often used after 1st
		"/proj/second-often", // project dir, next most often
		"/proj/low",          // project dir, least often
		"/other/recent",      // non-project dir, most recently used first
		"/other/frequent",    // non-project dir, most often used after 1st
		"/other/mid",         // non-project dir, next most often
	}
	if len(got) != len(want) {
		t.Fatalf("len(got)=%d, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].Path != w {
			t.Errorf("got[%d] = %q, want %q (all=%v)", i, got[i].Path, w, got)
		}
	}
}

func TestBuildCwdCandidatesAggregatesPanesAndProjectDirs(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	projects := []Record{
		{
			ID: "proj-a", Kind: "project",
			Props: map[string]any{
				"title": "Alpha",
				"cwd":   "/repo/a-main",
				"dirs":  []string{"/repo/a-main", "/repo/a-wt1", "/repo/a-wt2"},
			},
		},
		{
			ID: "proj-b", Kind: "project",
			Props: map[string]any{
				"title": "Beta",
				"cwd":   "/repo/b-main",
			},
		},
	}
	panes := []Record{
		{ID: "p1", Kind: "pane", UpdatedAt: now.Add(-10 * time.Minute), Props: map[string]any{"cwd": "/repo/a-wt2", "projectId": "proj-a"}},
		{ID: "p2", Kind: "pane", UpdatedAt: now.Add(-2 * time.Hour), Props: map[string]any{"cwd": "/repo/a-main", "projectId": "proj-a"}},
		{ID: "p3", Kind: "pane", UpdatedAt: now.Add(-3 * time.Hour), Props: map[string]any{"cwd": "/repo/a-main", "projectId": "proj-a"}},
		{ID: "p4", Kind: "pane", UpdatedAt: now.Add(-4 * time.Hour), Props: map[string]any{"cwd": "/repo/a-main", "projectId": "proj-a"}},
		{ID: "p5", Kind: "pane", UpdatedAt: now.Add(-1 * time.Minute), Props: map[string]any{"cwd": "/repo/b-main", "projectId": "proj-b"}},
	}

	got := BuildCwdCandidates("proj-a", projects, nil, panes, nil, nil, nil)
	want := []string{"/repo/a-wt2", "/repo/a-main", "/repo/a-wt1", "/repo/b-main"}
	if len(got) != len(want) {
		t.Fatalf("len(got)=%d, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Path != w {
			t.Errorf("got[%d] = %q, want %q", i, got[i].Path, w)
		}
	}
	if !got[0].InProject || !got[1].InProject || !got[2].InProject || got[3].InProject {
		t.Errorf("InProject flags unexpected: %+v", got)
	}
	if got[1].UseCount != 3 {
		t.Errorf("/repo/a-main UseCount = %d, want 3", got[1].UseCount)
	}
}
