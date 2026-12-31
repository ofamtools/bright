package branches

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// repo makes a graph by hand: main with a long run, a branch that stands on another one, one that
// was merged, and unsaved work. extra commits go on the branch at the end.
func repo(t *testing.T, extra int) *domain.CommitGraph {
	t.Helper()
	start := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	data := domain.GraphData{Main: "main", Tags: map[string]string{"v1": "m40"}}
	add := func(hash string, parents ...string) {
		at := start.Add(time.Duration(len(data.Commits)) * time.Hour)
		data.Commits = append(data.Commits, domain.GraphCommit{Commit: domain.Commit{Hash: hash, Subject: "work " + hash, At: at}, Parents: parents})
	}
	add("m0")
	last := "m0"
	main := func(n int, more ...string) {
		hash := fmt.Sprintf("m%d", n)
		add(hash, append([]string{last}, more...)...)
		last = hash
	}
	for i := 1; i <= 5; i++ {
		main(i)
	}
	add("p1", "m5")
	add("p2", "p1")
	main(6, "p2")
	for i := 7; i <= 80; i++ { // a run that is long enough to be folded
		main(i)
	}
	add("a1", "m80")
	add("a2", "a1")
	add("b1", "a2")
	for i := 81; i <= 90; i++ {
		main(i)
	}
	for i := 3; i <= 40; i++ {
		add(fmt.Sprintf("a%d", i), fmt.Sprintf("a%d", i-1))
	}
	add("b2", "b1")
	tip := "a40"
	for i := range extra {
		next := fmt.Sprintf("x%d", i)
		add(next, tip)
		tip = next
	}
	branch := func(name, hash string) domain.GraphBranch {
		i := slices.IndexFunc(data.Commits, func(c domain.GraphCommit) bool { return c.Commit.Hash == hash })
		return domain.GraphBranch{Name: name, Hash: hash, At: data.Commits[i].Commit.At}
	}
	origin := branch("origin/main", "m90")
	origin.Remote = true
	data.Branches = []domain.GraphBranch{branch("feat/b", "b2"), branch("feat/a", tip), origin, branch("main", "m82"), branch("fix/p", "p2")}
	data.Folders = []domain.GraphFolder{{Path: "/r", Branch: "feat/a", Head: tip, Unsaved: true}, {Path: "/r/main", Branch: "main", Head: "m82", Unsaved: true}}
	g, err := domain.NewCommitGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func walker(t *testing.T, newestLeft bool, room int) *Walker {
	w := NewWalker(repo(t, 0), Options{Folder: "/r", NewestLeft: newestLeft, Comparisons: domain.ParseComparisons("")})
	w.Resize(room, 20)
	return w
}

func hash(w *Walker) string { return w.graph.Commit(w.Cursor()).Hash }

// bothWays runs a test with the oldest left, and mirrored.
func bothWays(t *testing.T, test func(t *testing.T, newestLeft bool)) {
	t.Run(domain.OldestLeft, func(t *testing.T) { test(t, false) })
	t.Run(domain.NewestLeft, func(t *testing.T) { test(t, true) })
}

// The owner's rule: what you move is what moves on the screen. The picture stands still, and scrolls
// only when the cursor would come too close to an edge.
func TestMotionsFollowTheScreen(t *testing.T) {
	bothWays(t, func(t *testing.T, newestLeft bool) {
		w := walker(t, newestLeft, 90)
		rng := rand.New(rand.NewPCG(1, 2))
		pinned := false
		for i := range 3000 {
			stop, _ := w.Layout().Of(w.Cursor())
			before, layout, was := w.x, w.Layout(), w.Cursor()
			side, down := 0, 0
			switch rng.IntN(7) {
			case 0, 1:
				side = 1 + rng.IntN(9)
				w.Side(side)
			case 2, 3:
				side = -1 - rng.IntN(9)
				w.Side(side)
			case 4:
				side = 1 - 2*rng.IntN(2)
				w.Jump(side)
			case 5:
				down = 1 - 2*rng.IntN(2)
				w.Down(down)
			case 6:
				side = 1 - 2*rng.IntN(2)
				w.End(side)
			}
			if !pinned && i == 500 {
				w.Pin()
				pinned = true
			}
			now, ok := w.Layout().Of(w.Cursor())
			if !ok || w.Layout() != layout {
				t.Fatalf("move %d made another picture", i)
			}
			if w.Cursor() != was && side != 0 && sign(now.X-stop.X) != sign(side) {
				t.Fatalf("move %d: side %d went from column %d to %d", i, side, stop.X, now.X)
			}
			if w.Cursor() == was && w.Note() == "" {
				t.Fatalf("move %d did nothing and did not say so", i)
			}
			col := now.X - w.x
			if col < 0 || col+now.W > w.room {
				t.Fatalf("move %d: the cursor is out of sight, at column %d", i, col)
			}
			if old := now.X - before; w.x != before && old >= 11 && old+now.W <= w.room-11 {
				t.Fatalf("move %d scrolled from %d to %d, but the cursor was in sight at %d", i, before, w.x, old)
			}
		}
	})
}

func TestDownAndUpIsTheSameDot(t *testing.T) {
	bothWays(t, func(t *testing.T, newestLeft bool) {
		w := walker(t, newestLeft, 90)
		w.GoTo(w.graph.Find("a12"))
		w.Down(1)
		if hash(w) == "a12" {
			t.Fatal("down stayed where it was")
		}
		w.Down(-1)
		if hash(w) != "a12" {
			t.Errorf("down and up went from a12 to %s", hash(w))
		}
	})
}

// Opening a fold moves only what is newer. The cursor goes to the first commit in it.
func TestAFoldOpensInPlace(t *testing.T) {
	bothWays(t, func(t *testing.T, newestLeft bool) {
		w := walker(t, newestLeft, 90)
		w.End(w.later(-1))
		fold := slices.IndexFunc(w.Layout().Line(0), Stop.Fold)
		if fold < 0 {
			t.Fatal("the long run of main is not folded")
		}
		at := w.Layout().Line(0)[fold]
		w.GoTo(w.graph.Find("m1"))
		w.cursor = at.Node
		w.scroll()
		if s := w.Selected(); s.Fold != at.Last-at.First+1 || len(s.Range.Commits) != s.Fold {
			t.Fatalf("a fold of %d commits selects %d", at.Last-at.First+1, len(s.Range.Commits))
		}
		older := w.graph.Find("m3")
		column := func(node int) int { s, _ := w.Layout().Of(node); return s.X - w.x }
		before, apartBefore := column(older), column(w.Lines().Shown[0].Dots[at.First])-column(older)
		stops := len(w.Layout().Line(0))
		w.Fold()
		if len(w.Layout().Line(0)) <= stops || w.Cursor() != w.Lines().Shown[0].Dots[at.First] {
			t.Fatal("the fold did not open")
		}
		if got := column(w.Cursor()) - column(older); !newestLeft && got != apartBefore {
			t.Errorf("what is older moved: %d columns between, before %d", got, apartBefore)
		}
		if col := column(older); w.x > 0 && col != before && column(w.Cursor()) > 11 && column(w.Cursor()) < w.room-11 {
			t.Errorf("the older side went from column %d to %d", before, col)
		}
		w.Fold()
		if len(w.Layout().Line(0)) != stops {
			t.Error("the run did not fold again")
		}
	})
}

func TestFlipKeepsTheCursorAndTheRange(t *testing.T) {
	w := walker(t, false, 90)
	w.Choose(1)
	x, cursor, chosen := w.x, w.Cursor(), w.Chosen()
	was := w.Selected()
	col := w.onScreen()
	w.Flip()
	if got := w.Selected(); w.Cursor() != cursor || w.Chosen() != chosen || !slices.Equal(got.Range.Commits, was.Range.Commits) {
		t.Error("a flip changed the range")
	}
	if got := w.onScreen(); got != w.room-1-col {
		t.Errorf("the cursor was at column %d and is at %d, not at its mirror", col, got)
	}
	w.Flip()
	if w.x != x || w.Cursor() != cursor {
		t.Errorf("flipped twice: scrolled %d, before %d", w.x, x)
	}
}

func TestTheFiveComparisons(t *testing.T) {
	w := walker(t, false, 90)
	want := []struct {
		pin     string
		commits int
		other   int
	}{{"m80", 40, 0}, {"m82", 40, 2}, {"m82", 2, 40}, {"m90", 40, 10}, {"m90", 10, 40}}
	for i, c := range want {
		w.Choose(1)
		r := w.Selected().Range
		if w.Chosen() != i || w.graph.Commit(w.Pins()[0]).Hash != c.pin || hash(w) != "a40" || len(r.Commits) != c.commits || r.Other != c.other {
			t.Errorf("comparison %d is %d: pin %s, cursor %s, %d commits, %d on the other side; want %+v", i, w.Chosen(), w.graph.Commit(w.Pins()[0]).Hash, hash(w), len(r.Commits), r.Other, c)
		}
		if slices.Contains(r.Commits, w.Pins()[0]) && !w.turned {
			t.Error("the commit with the pin is in the range")
		}
	}
	w.Turn()
	if w.Chosen() != 3 {
		t.Errorf("turned, origin/main has more is %d, want 3", w.Chosen())
	}
	w.Choose(1)
	w.Choose(1)
	w.Side(-1)
	if w.Chosen() != none || len(w.Selected().Range.Commits) != 39 {
		t.Error("the cursor moved, but the name of the comparison stayed")
	}
}

// A newer graph comes while you look: the cursor, the pin and the picture stay.
func TestNewCommitsKeepYourPlace(t *testing.T) {
	bothWays(t, func(t *testing.T, newestLeft bool) {
		w := walker(t, newestLeft, 90)
		w.GoTo(w.graph.Find("a10"))
		w.Pin()
		w.Side(w.later(3))
		cursor, col := hash(w), w.onScreen()
		w.SetGraph(repo(t, 3))
		if hash(w) != cursor || w.graph.Commit(w.Pins()[0]).Hash != "a10" || w.onScreen() != col {
			t.Errorf("cursor %s at column %d with pin %s, before %s at %d", hash(w), w.onScreen(), w.graph.Commit(w.Pins()[0]).Hash, cursor, col)
		}
		if n := len(w.Selected().Range.Commits); n != 3 {
			t.Errorf("the range has %d commits, want 3", n)
		}
	})
}

func TestAnEmptyLineSaysWhereItsCommitsAre(t *testing.T) {
	bothWays(t, func(t *testing.T, newestLeft bool) {
		w := walker(t, newestLeft, 40)
		w.All()
		line := func(name string) string {
			c := page.Canvas{Screen: render.NewScreen(60, 24), Palette: render.DefaultPalette()}
			at := plan{names: 17, tree: render.Rect{W: 60, H: 21}, shown: 20}
			newPicture(c, w, nil, nil, at).draw()
			for y := range 24 {
				var row []rune
				for x := range 60 {
					row = append(row, max(' ', c.Screen.CellAt(x, y).Rune))
				}
				if rest, ok := strings.CutPrefix(string(row), name+" "); ok {
					return strings.Trim(rest, " │") // without the lines that go past
				}
			}
			t.Fatalf("no line %s", name)
			return ""
		}
		older, newer := "◂ older", "newer ▸"
		if newestLeft {
			older, newer = "older ▸", "◂ newer"
		}
		if got := line("fix/p"); got != older {
			t.Errorf("at HEAD the merged branch says %q, want %q", got, older)
		}
		if got := line("feat/a"); !strings.Contains(got, "[●]") || strings.Contains(got, "older") {
			t.Errorf("a line with commits has no hint: %q", got)
		}
		w.GoTo(0)
		if got := line("feat/a"); got != newer {
			t.Errorf("at the first commit the new branch says %q, want %q", got, newer)
		}
	})
}

type stubSnap struct {
	page.Snapshot
	now time.Time
}

func (stubSnap) Flag(_ string, fallback bool) bool { return fallback }

func (s stubSnap) Now() time.Time { return s.now }

func (s stubSnap) Record(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }

func TestDeclarativePageDrawLoadedAndCommitClick(t *testing.T) {
	p := newPage()
	snap := stubSnap{now: time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)}
	pal := render.DefaultPalette()

	p.Do(page.Settle{W: 120, H: 36}, snap)
	p.Do(page.ShowGraph{
		RepoID: "repo-1", Repo: "bright", Place: 1, Repos: 2, Folder: "/r",
		Graph: repo(t, 0), Lines: 8, Comparisons: domain.ParseComparisons(""),
	}, snap)
	// Choose a comparison and drop a second pin to lock commits + files lists.
	p.Do(page.Command{Name: "compare", N: 1}, snap)
	p.Do(page.Command{Name: "pin"}, snap)

	scr := render.NewScreen(120, 36)
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 120, H: 36}, Palette: pal, Live: true}, snap)

	var commitHits int
	for y := range 36 {
		if hz, ok := scr.HitAt(4, y); ok && hz.Kind == "commit" {
			commitHits++
			if commitHits == 2 {
				p.Do(page.Click{Kind: hz.Kind, ID: hz.ID, Index: hz.Index, Sub: hz.Sub}, snap)
			}
		}
	}
	if commitHits < 2 {
		t.Fatalf("expected multiple declarative commit hit zones on locked commits list, got %d", commitHits)
	}
	if p.commits.At(len(p.selection.Range.Commits)) != 1 {
		t.Fatalf("clicking 2nd commit row selected index %d, want 1", p.commits.At(len(p.selection.Range.Commits)))
	}
	// Open diff panel and verify it renders cleanly too.
	p.Do(page.Command{Name: "open"}, snap)
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 120, H: 36}, Palette: pal, Live: true}, snap)
}

func TestCompareRenameAndFocusBranch(t *testing.T) {
	p := newPage()
	snap := stubSnap{now: time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)}
	if got := p.Facts(snap).Badge.Text; got != "⑃ Compare" {
		t.Fatalf("badge = %q, want %q", got, "⑃ Compare")
	}
	p.Do(page.Settle{W: 120, H: 36}, snap)
	p.Do(page.ShowGraph{
		RepoID: "repo-1", Repo: "bright", Place: 1, Repos: 1, Folder: "/r",
		Graph: repo(t, 0), Lines: 8, Comparisons: domain.ParseComparisons(""),
		FocusBranch: "feat/b", FocusSeq: 1,
	}, snap)
	if hash(p.walk) != "b2" {
		t.Fatalf("FocusBranch(feat/b) landed on %q, want b2", hash(p.walk))
	}
	// Remote branch on main line also resolves cleanly.
	p.Do(page.ShowGraph{
		RepoID: "repo-1", Repo: "bright", Place: 1, Repos: 1, Folder: "/r",
		Graph: repo(t, 0), Lines: 8, Comparisons: domain.ParseComparisons(""),
		FocusBranch: "origin/main", FocusSeq: 2,
	}, snap)
	if hash(p.walk) != "m90" {
		t.Fatalf("FocusBranch(origin/main) landed on %q, want m90", hash(p.walk))
	}
}

// A request to jump counts once, also when it leads nowhere, and it wins over the place from before
// an update.
func TestAJumpCountsOnceAndWinsOverTheKeptPlace(t *testing.T) {
	snap := stubSnap{now: time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)}
	show := func(p *Page, branch string, seq int) {
		p.Do(page.ShowGraph{
			RepoID: "repo-1", Repo: "bright", Place: 1, Repos: 1, Folder: "/r",
			Graph: repo(t, 0), Lines: 8, Comparisons: domain.ParseComparisons(""),
			FocusBranch: branch, FocusSeq: seq,
		}, snap)
	}
	open := func(kept json.RawMessage) *Page {
		p := newPage()
		p.Do(page.Settle{W: 120, H: 36}, snap)
		if kept != nil {
			p.Resume(kept, snap)
		}
		return p
	}

	p := open(nil)
	show(p, "feat/gone", 1)
	was := hash(p.walk)
	show(p, "feat/b", 1) // the same request, on a later graph that has the branch
	if got := hash(p.walk); got != was {
		t.Fatalf("a request that led nowhere moved the cursor later, from %q to %q", was, got)
	}

	show(p, "origin/main", 2)
	kept, err := json.Marshal(p.Keep(snap))
	if err != nil {
		t.Fatal(err)
	}
	p = open(kept)
	show(p, "", 0)
	if got := hash(p.walk); got != "m90" {
		t.Fatalf("after an update the cursor is on %q, want m90", got)
	}
	p = open(kept)
	show(p, "feat/b", 1)
	if got := hash(p.walk); got != "b2" {
		t.Fatalf("the kept place won over the jump: on %q, want b2", got)
	}
}

// In the search style a matcher lets every row through, but the jump still has to find the text.
func TestFindJumpsToTheMatchInBothSearchStyles(t *testing.T) {
	substring := domain.ResolveFilterMode(nil, "substring")
	for _, mode := range []domain.FilterModeSpec{substring, substring.KeepingRows()} {
		w := walker(t, false, 100)
		w.StartFind()
		if !w.FindWithMatcher(domain.CompileFilterMode(mode, "work m40")) || hash(w) != "m40" {
			t.Errorf("%s went to %s, want m40", mode.ID, hash(w))
		}
		if w.FindWithMatcher(domain.CompileFilterMode(mode, "no such text")) {
			t.Errorf("%s found a text that is nowhere", mode.ID)
		}
	}
}

func TestNoFoldDisablesAutoFoldAndObeysScrolloff(t *testing.T) {
	w := NewWalker(repo(t, 0), Options{
		Folder: "/r", NoFold: true, Scrolloff: 3, HasScrolloff: true,
		Comparisons: domain.ParseComparisons(""),
	})
	w.Resize(80, 14)
	if slices.ContainsFunc(w.Layout().Line(0), Stop.Fold) {
		t.Fatal("NoFold=true should not auto-collapse long runs into [·N·] fold pills")
	}
	// Walking left obeys ui.scrolloff=3: keeps 3*gap columns ahead of cursor smoothly.
	l := w.Layout()
	stops := l.Line(0)
	mid := stops[len(stops)/2]
	sx := l.ScrolledWith(mid.X, 60, 3, mid)
	want := mid.X - 3*l.Gap()
	if sx != want {
		t.Fatalf("ScrolledWith(scrolloff=3) = %d, want %d (exact 3-dot margin)", sx, want)
	}
	if sx0 := l.ScrolledWith(mid.X, 60, 0, mid); sx0 != mid.X {
		t.Fatalf("ScrolledWith(scrolloff=0) = %d, want %d", sx0, mid.X)
	}
}

func TestLiveWalkHeaderIncludesCommitFirstLine(t *testing.T) {
	p := newPage()
	snap := stubSnap{now: time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)}
	p.Do(page.Settle{W: 120, H: 36}, snap)
	p.Do(page.ShowGraph{
		RepoID: "repo-1", Repo: "bright", Place: 1, Repos: 1, Folder: "/r",
		Graph: repo(t, 0), Lines: 8, Comparisons: domain.ParseComparisons(""),
	}, snap)
	// Drop a pin and walk left one commit to enter LIVE range mode.
	p.Do(page.Command{Name: "pin"}, snap)
	p.Do(page.Column{Step: -1}, snap)
	wantSubj := domain.FirstLine(domain.OthersText(p.walk.Commit(p.walk.Cursor()).Subject))
	if wantSubj == "" {
		t.Fatal("expected non-empty commit subject at cursor")
	}
	words, _ := p.stateWords(snap.now)
	var b strings.Builder
	for _, wd := range words {
		b.WriteString(wd.Text)
	}
	if !strings.Contains(b.String(), wantSubj) {
		t.Fatalf("LIVE walk header = %q, want it to include commit first line %q", b.String(), wantSubj)
	}
}

func TestBranchesGuardsAndEsc(t *testing.T) {
	sp := Spec()
	if sp.KeysFirst {
		t.Fatal("branches Spec().KeysFirst = true, want false")
	}
	p := sp.New().(*Page)
	snap := stubSnap{now: time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)}
	p.Do(page.Settle{W: 120, H: 36}, snap)
	p.Do(page.ShowGraph{
		RepoID: "repo-1", Repo: "bright", Place: 1, Repos: 1, Folder: "/r",
		Graph: repo(t, 0), Lines: 8, Comparisons: domain.ParseComparisons(""),
	}, snap)
	if f := p.Facts(snap); f.Guards["graph"] != "true" || f.Guards["locked"] != "" || f.Extra["nestedNav"] != "true" {
		t.Fatalf("graph facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	p.Do(page.Command{Name: "pin"}, snap)
	p.Do(page.Command{Name: "left"}, snap)
	p.Do(page.Command{Name: "pin"}, snap)
	if f := p.Facts(snap); f.Guards["locked"] != "true" {
		t.Fatalf("locked facts = guards:%v", f.Guards)
	}
	p.Do(page.Command{Name: "esc"}, snap)
	if f := p.Facts(snap); f.Guards["locked"] != "" {
		t.Fatalf("after esc locked = %q, want empty", f.Guards["locked"])
	}
}

func TestBranchesFileRowFactsExposeFileRecord(t *testing.T) {
	p := newPage()
	snap := stubSnap{now: time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)}
	p.Do(page.Settle{W: 120, H: 36}, snap)
	p.Do(page.ShowGraph{
		RepoID: "repo-1", Repo: "bright", Place: 1, Repos: 1, Folder: "/r",
		Graph: repo(t, 0), Lines: 8, Comparisons: domain.ParseComparisons(""),
	}, snap)
	p.Do(page.Command{Name: "pin"}, snap)
	p.Do(page.Command{Name: "left"}, snap)
	p.Do(page.Command{Name: "pin"}, snap)

	src, err := domain.ParseFileSource(p.Facts(snap).Extra["source"])
	if err != nil {
		t.Fatalf("parse source: %v", err)
	}
	src.Dir = "/r"
	p.Do(page.ShowRange{Files: domain.NewFileList(src, []domain.ChangedFile{
		{Path: "internal/pay.go", Letter: domain.LetterAdded, Added: 12},
	}, 1, nil)}, snap)
	p.Do(page.Command{Name: "tab", N: 1}, snap)

	f := p.Facts(snap)
	if !f.HasFocused || f.Focused.Kind != "file" || f.Extra["file"] != "internal/pay.go" {
		t.Fatalf("branches file row focused = %v (has=%v) extra=%v", f.Focused.Ref(), f.HasFocused, f.Extra)
	}
	if f.Focused.StringProp("path") != "/r/internal/pay.go" || f.Focused.StringProp("dirname") != "/r/internal" || f.Focused.Title() != "pay.go" || f.Focused.StringProp("gitStatus") != "A" {
		t.Fatalf("branches file record props = %v", f.Focused.Props)
	}
}
