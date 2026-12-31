package flatbranches

import (
	"encoding/json"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/branches"
	"ofam.dev/mabuchii/internal/render"
)

type stubSnap struct {
	page.Snapshot
	now     time.Time
	search  string
	records map[domain.Ref]domain.Record
	lanes   []domain.Record
	starred map[domain.Ref]bool
}

func (s stubSnap) Now() time.Time                        { return s.now }
func (s stubSnap) Search() string                        { return s.search }
func (stubSnap) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }
func (stubSnap) Flag(_ string, fallback bool) bool       { return fallback }
func (s stubSnap) Starred(rec domain.Record) bool        { return s.starred[rec.Ref()] }
func (s stubSnap) Record(ref domain.Ref) (domain.Record, bool) {
	rec, ok := s.records[ref]
	return rec, ok
}
func (s stubSnap) Records(kind string) iter.Seq[domain.Record] {
	if kind == "lane" {
		return slices.Values(s.lanes)
	}
	return slices.Values([]domain.Record(nil))
}

func sampleGraph(t *testing.T) *domain.CommitGraph {
	t.Helper()
	base := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	data := domain.GraphData{
		Main: "main",
		Commits: []domain.GraphCommit{
			{Commit: domain.Commit{Hash: "1111111aaaa", Author: "alice", At: base, Subject: "initial commit"}},
			{Commit: domain.Commit{Hash: "2222222bbbb", Author: "alice", At: base.Add(time.Hour), Subject: "main tip"}, Parents: []string{"1111111aaaa"}},
			{Commit: domain.Commit{Hash: "3333333cccc", Author: "bob", At: base.Add(2 * time.Hour), Subject: "add flat branches"}, Parents: []string{"2222222bbbb"}},
			{Commit: domain.Commit{Hash: "4444444dddd", Author: "carol", At: base.Add(3 * time.Hour), Subject: "remote fix"}, Parents: []string{"1111111aaaa"}},
		},
		Branches: []domain.GraphBranch{
			{Name: "feat/flat", Hash: "3333333cccc", At: base.Add(2 * time.Hour), Upstream: "origin/feat/flat"},
			{Name: "origin/fix/remote", Hash: "4444444dddd", At: base.Add(3 * time.Hour), Remote: true},
			{Name: "origin/main", Hash: "2222222bbbb", At: base.Add(time.Hour), Remote: true},
			{Name: "main", Hash: "2222222bbbb", At: base.Add(time.Hour)},
		},
		Folders: []domain.GraphFolder{
			{Path: "/repos/bright/.wt-flat", Branch: "feat/flat", Head: "3333333cccc", Unsaved: true},
			{Path: "/repos/bright", Branch: "main", Head: "2222222bbbb"},
		},
	}
	g, err := domain.NewCommitGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func sampleShow(t *testing.T) page.ShowGraph {
	t.Helper()
	return page.ShowGraph{
		RepoID:  "repo-bright",
		Repo:    "bright",
		Place:   1,
		Repos:   2,
		Folder:  "/repos/bright/.wt-flat",
		Graph:   sampleGraph(t),
		Trees:   map[string]string{"feat/flat": "wt-flat", "main": "wt-main"},
		Folders: map[string]string{"feat/flat": "/repos/bright/.wt-flat", "main": "/repos/bright"},
	}
}

func sampleSnap() stubSnap {
	wtFlat := domain.Record{
		ID: "wt-flat", Kind: "worktree",
		Props: map[string]any{"path": "/repos/bright/.wt-flat", "branch": "feat/flat", "dirty": true},
	}
	repoRec := domain.Record{
		ID: "repo-bright", Kind: "repo",
		Props: map[string]any{"title": "bright", "path": "/repos/bright"},
	}
	lane := domain.Record{
		ID: "lane-1", Kind: "lane",
		Props: map[string]any{"title": "Branches UI", "worktreeId": "wt-flat", "repoId": "repo-bright", "branch": "feat/flat"},
	}
	return stubSnap{
		now: time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC),
		records: map[domain.Ref]domain.Record{
			wtFlat.Ref():  wtFlat,
			repoRec.Ref(): repoRec,
		},
		lanes:   []domain.Record{lane},
		starred: map[domain.Ref]bool{wtFlat.Ref(): true},
	}
}

func screenText(scr *render.Screen, w, h int) string {
	var b strings.Builder
	for y := range h {
		for x := range w {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestFiltersLocalRemoteBothAndSearch(t *testing.T) {
	p := newPage()
	snap := sampleSnap()
	p.Do(page.Settle{W: 120, H: 24}, snap)
	p.Do(sampleShow(t), snap)

	if len(p.rows) != 4 {
		t.Fatalf("both filter rows = %d, want 4", len(p.rows))
	}
	if !p.rows[0].head || p.rows[0].branch.Name != "feat/flat" {
		t.Fatalf("expected feat/flat to be HEAD, got %+v", p.rows[0])
	}
	if p.rows[0].ahead != 1 || p.rows[0].behind != 0 {
		t.Fatalf("expected feat/flat sync +1/0, got +%d -%d", p.rows[0].ahead, p.rows[0].behind)
	}
	if p.rows[0].linkText != "~ Branches UI" {
		t.Fatalf("expected dirty lane link '~ Branches UI', got %q", p.rows[0].linkText)
	}

	// Switch to Local only.
	p.Do(page.Command{Name: "set_filter", Arg: "local"}, snap)
	if len(p.rows) != 2 {
		t.Fatalf("local filter rows = %d, want 2", len(p.rows))
	}
	for _, r := range p.rows {
		if r.branch.Remote {
			t.Errorf("local filter included remote branch %q", r.branch.Name)
		}
	}

	// Cycle to Remote only via f.
	p.Do(page.Command{Name: "filter", N: 1}, snap)
	if p.Facts(snap).Extra["filter"] != "remote" {
		t.Fatalf("expected filter=remote, got %q", p.Facts(snap).Extra["filter"])
	}
	if len(p.rows) != 2 {
		t.Fatalf("remote filter rows = %d, want 2", len(p.rows))
	}
	for _, r := range p.rows {
		if !r.branch.Remote {
			t.Errorf("remote filter included local branch %q", r.branch.Name)
		}
	}

	// Back to Both and search.
	p.Do(page.Command{Name: "set_filter", Arg: "both"}, snap)
	snap.search = "remote fix"
	p.Do(page.Settle{W: 120, H: 24}, snap)
	if len(p.rows) != 1 || p.rows[0].branch.Name != "origin/fix/remote" {
		t.Fatalf("search rows = %+v, want [origin/fix/remote]", p.rows)
	}
}

func TestEnterOpensCompareAndLeavesWorktreesAlone(t *testing.T) {
	p := newPage()
	snap := sampleSnap()
	p.Do(page.Settle{W: 120, H: 24}, snap)
	p.Do(sampleShow(t), snap)

	// Move to second row (origin/fix/remote) and press Enter.
	p.Do(page.Select{Index: 1}, snap)
	effs := p.Do(page.Command{Name: "open"}, snap)
	if len(effs) != 1 {
		t.Fatalf("expected 1 effect on open, got %d", len(effs))
	}
	run, ok := effs[0].(page.Run)
	if !ok || run.Action != "ui.page.branches" {
		t.Fatalf("expected ui.page.branches Run, got %#v", effs[0])
	}
	if run.Args["repoId"] != "repo-bright" || run.Args["branch"] != "origin/fix/remote" {
		t.Fatalf("unexpected open args: %#v", run.Args)
	}

	// Tab steps repo.
	tabEffs := p.Do(page.Command{Name: "tab", N: 1}, snap)
	if len(tabEffs) != 1 {
		t.Fatalf("expected 1 effect on tab, got %d", len(tabEffs))
	}
	if r, ok := tabEffs[0].(page.Run); !ok || r.Action != branches.StepRepo {
		t.Fatalf("expected %s Run, got %#v", branches.StepRepo, tabEffs[0])
	}

	// Destructive keys are read-only guards.
	roEffs := p.Do(page.Command{Name: "only_reads"}, snap)
	if len(roEffs) != 1 {
		t.Fatalf("expected status effect on only_reads, got %#v", roEffs)
	}
	if st, ok := roEffs[0].(page.Status); !ok || !strings.Contains(st.Text, "worktrees are left alone") {
		t.Fatalf("unexpected read-only status: %#v", roEffs[0])
	}
}

func TestDrawRendersColumnsStarGutterAndNoRawIDs(t *testing.T) {
	p := newPage()
	snap := sampleSnap()
	pal := render.DefaultPalette()
	p.Do(page.Settle{W: 120, H: 20}, snap)
	p.Do(sampleShow(t), snap)

	scr := render.NewScreen(120, 20)
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 120, H: 20}, Palette: pal, Live: true}, snap)
	out := screenText(scr, 120, 20)

	for _, want := range []string{"Branches", "bright", "Local 2", "Remote 2", "Both 4", "feat/flat", "origin/fix/remote", "local", "remote", "+1", "+1 -1", "Branches UI", "★"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered screen missing %q:\n%s", want, out)
		}
	}
	for _, rawID := range []string{"wt-flat", "repo-bright", "lane-1"} {
		if strings.Contains(out, rawID) {
			t.Errorf("rendered screen leaked raw internal ID %q:\n%s", rawID, out)
		}
	}
}

func TestKeepAndResumeFilter(t *testing.T) {
	p := newPage()
	snap := sampleSnap()
	p.Do(page.Settle{W: 120, H: 20}, snap)
	p.Do(sampleShow(t), snap)
	p.Do(page.Command{Name: "set_filter", Arg: "remote"}, snap)

	raw, err := json.Marshal(p.Keep(snap))
	if err != nil {
		t.Fatal(err)
	}
	p2 := newPage()
	p2.Do(sampleShow(t), snap)
	p2.Resume(raw, snap)
	if got := p2.Facts(snap).Extra["filter"]; got != "remote" {
		t.Fatalf("resumed filter = %q, want remote", got)
	}
	if got := p2.Facts(snap).ModeFor; got != "*" {
		t.Fatalf("ModeFor = %q, want *", got)
	}
}
