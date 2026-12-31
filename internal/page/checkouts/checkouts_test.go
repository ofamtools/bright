package checkouts

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type data struct {
	page.Snapshot
	now    time.Time
	search string
	dots   []domain.DotSpec
}

func (data) Flag(_ string, fallback bool) bool { return fallback }

func (data) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }

func (d data) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	if len(d.dots) > 0 {
		return d.dots, render.DotRenderOptions{Style: domain.DotStyleBlocks, ByType: true, FocusIdx: -1}
	}
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (data) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (d data) Now() time.Time                             { return d.now }
func (d data) Search() string                             { return d.search }
func (d data) Starred(domain.Record) bool                 { return false }
func (d data) TaskTitle(id string) string                 { return "about " + id }
func (d data) ProjectMark(domain.Record) page.ProjectMark { return page.ProjectMark{} }
func (d data) Record(ref domain.Ref) (domain.Record, bool) {
	return domain.Record{Kind: ref.Kind, ID: ref.ID}, true
}

func frameOf(p page.Page, s data, w, h int) []string {
	p.Do(page.Settle{W: w, H: h}, s)
	screen := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true, Tabbed: true}, s)
	lines := make([]string, h)
	for y := range lines {
		var b strings.Builder
		for x := range w {
			if c := screen.CellAt(x, y); c.Rune != 0 {
				b.WriteRune(c.Rune)
			} else {
				b.WriteByte(' ')
			}
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return lines
}

func at(t *testing.T, lines []string, mark, text string) int {
	t.Helper()
	for _, line := range lines {
		if strings.Contains(line, mark) {
			if i := strings.Index(line, text); i >= 0 {
				return len([]rune(line[:i]))
			}
		}
	}
	t.Fatalf("no line with %q and %q in\n%s", mark, text, strings.Join(lines, "\n"))
	return 0
}

func sample(now time.Time) page.ShowRepos {
	ago := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	tree := func(id, branch string, more func(*domain.WorkTree)) domain.WorkTree {
		t := domain.WorkTree{ID: id, RepoID: "r", Repo: "shop", Branch: branch, Path: "/x/" + id, Since: ago(5), ChangedAt: ago(2)}
		more(&t)
		return t
	}
	return page.ShowRepos{Repos: []domain.WorkRepo{{
		ID: "r", Name: "shop", Path: "/x/shop", Branch: "main",
		Release: domain.ReleaseTurn{PaneID: "p", Pane: "claude", PaneOpen: true, Since: ago(0)},
		Lanes:   []domain.WorkLane{{ID: "l", Title: "New cart", Status: "running"}}, Tasks: []string{"t"},
		Trees: []domain.WorkTree{
			tree("w-main", "main", func(t *domain.WorkTree) { t.Main = true }),
			tree("w-now", "feat/now", func(t *domain.WorkTree) {
				t.TaskID, t.Edits, t.Ahead = "t", 4, 3
				t.Panes = []domain.WorkPane{{ID: "p", Name: "claude", Status: "running"}, {ID: "q", Name: "codex", Status: "idle"}}
				t.Lanes = []domain.WorkLane{{ID: "l", Title: "New cart", Status: "running"}, {ID: "m", Title: "Old part", Status: "done"}}
			}),
			tree("w-done", "feat/waits", func(t *domain.WorkTree) { t.Done, t.TaskID = true, "u" }),
			tree("w-merged", "feat/left", func(t *domain.WorkTree) { t.Done, t.Merged, t.MergedInto = true, true, "origin/main" }),
			tree("w-gone", "feat/gone", func(t *domain.WorkTree) { t.Done, t.Merged, t.Removed = true, true, true }),
			tree("w-old", "feat/ancient", func(t *domain.WorkTree) { t.Merged, t.Removed, t.ChangedAt = true, true, ago(90) }),
		},
	}, {ID: "s", Name: "vault", Branch: "main"}}}
}

func TestWorktreesShowDoneAndMergedApart(t *testing.T) {
	s := data{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	p := &Trees{}
	if text := strings.Join(frameOf(p, s, 80, 24), "\n"); !strings.Contains(text, "Reading the repos") {
		t.Fatalf("before the first answer:\n%s", text)
	}
	p.Do(sample(s.now), s)
	p.Do(page.Select{Index: 1}, s)
	for _, w := range []int{60, 80, 132, 180} {
		lines := frameOf(p, s, w, 34)
		text := strings.Join(lines, "\n")
		for _, want := range []string{"All 5", "4 worktrees on disk · 1 done", "◇ waiting", "◆ main", "NOT DONE", "4 uncommitted files", "about t", "claude, codex", "New cart (running) · Old part (done)"} {
			if !strings.Contains(text, want) {
				t.Errorf("%d columns: no %q in\n%s", w, want, text)
			}
		}
		for head, cell := range map[string]string{"DONE": "✔", "MERGED": "◇"} {
			if a, b := at(t, lines, "WORKTREE  ", head), at(t, lines, "feat/waits", cell); a != b {
				t.Errorf("%d columns: %s is at %d, its cell at %d", w, head, a, b)
			}
		}
		if strings.Contains(text, "ancient") {
			t.Errorf("%d columns: a worktree removed days ago is shown", w)
		}
	}

	names := func() string {
		var out []string
		for _, r := range p.rows(s) {
			out = append(out, r.Branch)
		}
		return strings.Join(out, " ")
	}
	for _, want := range []string{"feat/waits", "feat/left", "feat/left", "feat/now", "feat/now", "main feat/now feat/waits feat/left feat/gone"} {
		p.Do(page.Column{Step: 1}, s)
		if got := names(); got != want {
			t.Errorf("view %d has %q, want %q", p.view, got, want)
		}
	}
	p.Do(page.Command{Name: "all_removed"}, s)
	if got := names(); !strings.HasSuffix(got, "feat/ancient") {
		t.Errorf("after o: %s", got)
	}
	s.search = "cart"
	if got := names(); got != "feat/now" {
		t.Errorf("a search for a lane finds %q", got)
	}
}

func TestKeysOpenAndNeverChange(t *testing.T) {
	s := data{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	trees, repos := &Trees{}, &Repos{folded: map[string]bool{}}
	for _, p := range []page.Page{trees, repos} {
		p.Do(page.Settle{W: 132, H: 34}, s)
		p.Do(sample(s.now), s)
	}
	trees.Do(page.Select{Index: 1}, s)
	repos.Do(page.Select{Index: 2}, s) // below the repo and its main checkout
	for _, p := range []page.Page{trees, repos} {
		want := map[string]page.Effect{
			"open":  page.Open{Ref: domain.Ref{Kind: "worktree", ID: "w-now"}},
			"agent": page.Attach{Pane: "p", OnAgents: true},
			"lane":  page.Open{Ref: domain.Ref{Kind: "lane", ID: "l"}},
		}
		for name, effect := range want {
			if out := p.Do(page.Command{Name: name}, s); !reflect.DeepEqual(out, []page.Effect{effect}) {
				t.Errorf("%T %s gives %v", p, name, out)
			}
		}
	}
	// x changes a worktree elsewhere in Mabuchii: here it is taken, and only says something (d lives in minor.page.*).
	treeSpec, repoSpec := Specs()
	for _, spec := range []page.Spec{treeSpec, repoSpec} {
		taken := 0
		for _, k := range spec.Keys {
			if k.Name == "x" {
				taken++
				out := trees.Do(k.Intent, s)
				if _, ok := out[0].(page.Status); len(out) != 1 || !ok {
					t.Errorf("%s gives %v", k.Name, out)
				}
			}
		}
		if taken != 1 {
			t.Errorf("%d of x is taken, want 1", taken)
		}
	}
}

func TestReposFoldAndCount(t *testing.T) {
	s := data{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	p := &Repos{folded: map[string]bool{}}
	p.Do(sample(s.now), s)
	for _, w := range []int{60, 80, 132, 180} {
		lines := frameOf(p, s, w, 34)
		text := strings.Join(lines, "\n")
		for _, want := range []string{"2 repos · 4 worktrees on disk · 2 agents at work", "▾ shop", "├ ", "└ ", "Release claude has just taken it", "New cart (running)"} {
			if !strings.Contains(text, want) {
				t.Errorf("%d columns: no %q in\n%s", w, want, text)
			}
		}
		if taken := strings.Contains(text, "now claude") && strings.Contains(text, "free"); taken != (w > 60) {
			t.Errorf("%d columns: the release turns are shown: %v", w, taken)
		}
		if a, b := at(t, lines, "AGENTS", "AGENTS")+5, at(t, lines, "▾ shop", "2"); a != b {
			t.Errorf("%d columns: the number of agents ends at %d, its head at %d", w, b, a)
		}
	}
	size := func() int { return p.Facts(s).Cursor.Size }
	all := size()
	p.Do(page.Select{Index: 3}, s)
	p.Do(page.Column{Step: -1}, s) // to the repo
	if on := p.Facts(s).Focused.Ref(); on.ID != "r" || size() != all {
		t.Errorf("h goes to %v with %d lines", on, size())
	}
	p.Do(page.Column{Step: -1}, s) // folds it
	if size() != 2 {
		t.Errorf("folded there are %d lines", size())
	}
	p.Do(page.Command{Name: "repo", N: 1}, s)
	if on := p.Facts(s).Focused.Ref(); on.ID != "s" {
		t.Errorf("tab goes to %v", on)
	}
}

func TestAMainFolderThatIsStuckSaysWhy(t *testing.T) {
	s := data{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	shown := sample(s.now)
	shown.Repos[0].Trees[0].Behind, shown.Repos[0].Trees[0].NotMovedOn = 437, "3 unsaved files"
	repos := &Repos{folded: map[string]bool{}}
	repos.Do(shown, s)
	if text := strings.Join(frameOf(repos, s, 180, 34), "\n"); !strings.Contains(text, "not moved on: 3 unsaved files") || !strings.Contains(text, "↓437") {
		t.Error(text)
	}
}

func TestACleanWorktreeShowsWhatIsNotMerged(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	commits := []domain.SavedCommit{{Hash: "abc1234", Subject: "One form", At: now.Add(-time.Hour)}}
	for _, tc := range []struct {
		name, problem string
		w             int
		says          string
		commits       bool
	}{
		{"wide", "", 120, "Nothing in this worktree is dirty.", true},
		{"narrow", "", 80, "Nothing in this worktree is dirty.", false},
		{"unreadable", "no such folder", 120, "Could not be read: no such folder", false},
	} {
		s := data{now: now}
		p := &Dirty{}
		tree := domain.DirtyTree{WorktreeID: "wt-1", Branch: "feat/form", Problem: tc.problem, Commits: commits, CommitsN: 1}
		p.Do(page.ShowDirty{Board: domain.DirtyBoard{Trees: []domain.DirtyTree{tree}, ReadAt: now}}, s)
		p.openTree("wt-1", "", s)
		p.Do(page.ShowDiff{Worktree: "wt-1", Commits: commits}, s)
		lines := frameOf(p, s, tc.w, 30)
		text := strings.Join(lines, "\n")
		if !strings.Contains(lines[3], tc.says) {
			t.Errorf("%s: want %q on line 3:\n%s", tc.name, tc.says, text)
		}
		if got := strings.Contains(lines[5], "COMMITTED, NOT MERGED  1 commit") && strings.Contains(lines[6], "abc1234  One form"); got != tc.commits {
			t.Errorf("%s: commits shown %v, want %v:\n%s", tc.name, got, tc.commits, text)
		}
		for _, not := range []string{"DIRTY", "THIS FILE", "│"} {
			if strings.Contains(text, not) {
				t.Errorf("%s: %q is shown without a file:\n%s", tc.name, not, text)
			}
		}
	}
}

// A worktree that enter went to stays wanted until its line is there: before the first read, and
// while a search hides every line, which the shell then clears.
func TestARevealedWorktreeIsWantedUntilItIsListed(t *testing.T) {
	s := data{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	hidden := s
	hidden.search = "zzzz"
	tree := page.Reveal{Record: domain.Record{Kind: "worktree", ID: "w-now"}}
	for _, p := range []page.Page{&Trees{}, &Repos{}} {
		p.Do(tree, s)
		if got := p.Facts(s).Extra["worktree"]; got != "w-now" {
			t.Errorf("%T: before the read it wants %q", p, got)
		}
		p.Do(sample(s.now), s)
		if f := p.Facts(s); f.Focused.ID != "w-now" || f.Extra["worktree"] != "" {
			t.Errorf("%T: after the read the focus is on %q, and it wants %q", p, f.Focused.ID, f.Extra["worktree"])
		}
	}
	for _, p := range []page.Page{&Trees{}, &Repos{}} {
		p.Do(sample(s.now), s)
		p.Do(tree, hidden)
		if f := p.Facts(hidden); f.HasFocused {
			t.Errorf("%T: a hidden worktree has the focus: %q", p, f.Focused.ID)
		}
		p.Do(tree, s)
		if f := p.Facts(s); f.Focused.ID != "w-now" {
			t.Errorf("%T: without the search the focus is on %q", p, f.Focused.ID)
		}
	}
}

// A strip with more types than the panel has rows says how many are left out, and leaves the hint alone.
func TestDetailDotsStayInsideThePanel(t *testing.T) {
	s := data{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	for name, p := range map[string]page.Page{"repos": &Repos{}, "worktrees": &Trees{}} {
		s.dots = nil
		p.Do(sample(s.now), s)
		without := frameOf(p, s, 132, 34)
		for _, kind := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel", "india", "juliet"} {
			s.dots = append(s.dots, domain.DotSpec{Kind: kind, Ref: domain.Ref{Kind: kind, ID: kind}, Glyph: "◆", Color: "cyan"})
		}
		with := frameOf(p, s, 132, 34)
		text := strings.Join(with, "\n")
		if !strings.Contains(text, "Alpha") || !strings.Contains(text, " more") || strings.Contains(text, "Juliet") {
			t.Errorf("%s: the strip is not cut to its panel:\n%s", name, text)
		}
		hint := ""
		for _, line := range without {
			if strings.TrimSpace(line) != "" {
				hint = line
			}
		}
		if !strings.Contains(text, hint) {
			t.Errorf("%s: the hint %q is gone:\n%s", name, hint, text)
		}
	}
}

func TestDirtyFactsExposeFocusedFileRecord(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	s := data{now: now}
	src := domain.FileSource{Kind: domain.FilesDirty, ID: "w-now", Dir: "/repo/shop"}
	tree := domain.DirtyTree{
		WorktreeID: "w-now", RepoID: "r", Repo: "shop", Branch: "feat/pay", Path: "/repo/shop",
		List: domain.NewFileList(src, []domain.ChangedFile{
			{Path: "pkg/cart.go", Letter: domain.LetterModified, Added: 4, Removed: 1},
		}, 1, nil),
	}
	p := &Dirty{}
	p.Do(page.ShowDirty{Board: domain.DirtyBoard{Trees: []domain.DirtyTree{tree}, ReadAt: now}}, s)
	p.Do(page.Settle{W: 120, H: 30}, s)

	// Row 0 is the worktree header -> worktree record.
	if f := p.Facts(s); !f.HasFocused || f.Focused.Ref() != (domain.Ref{Kind: "worktree", ID: "w-now"}) || f.Extra["file"] != "" {
		t.Fatalf("worktree row focused = %v extra=%v", f.Focused.Ref(), f.Extra)
	}
	// Row 1 is the changed file -> file record, keeping Extra["file"] intact.
	p.Do(page.Select{Index: 1}, s)
	f := p.Facts(s)
	if !f.HasFocused || f.Focused.Kind != "file" || f.Extra["file"] != "pkg/cart.go" {
		t.Fatalf("file row focused = %v (has=%v) extra=%v", f.Focused.Ref(), f.HasFocused, f.Extra)
	}
	if f.Focused.StringProp("path") != "/repo/shop/pkg/cart.go" || f.Focused.StringProp("dirname") != "/repo/shop/pkg" || f.Focused.Title() != "cart.go" || f.Focused.StringProp("gitStatus") != "M" {
		t.Fatalf("file record props = %v", f.Focused.Props)
	}

	// Single-worktree view also exposes the file record.
	p.openTree("w-now", "pkg/cart.go", s)
	f = p.Facts(s)
	if !f.HasFocused || f.Focused.Kind != "file" || f.Extra["file"] != "pkg/cart.go" || f.Focused.StringProp("path") != "/repo/shop/pkg/cart.go" {
		t.Fatalf("oneTree file row focused = %v props=%v extra=%v", f.Focused.Ref(), f.Focused.Props, f.Extra)
	}
}

func TestCheckoutsFactsNewKind(t *testing.T) {
	treesSpec, reposSpec := Specs()
	s := data{}
	if got := treesSpec.New().Facts(s).NewKind; got != "worktree" {
		t.Fatalf("worktrees NewKind = %q, want worktree", got)
	}
	if got := reposSpec.New().Facts(s).NewKind; got != "repo" {
		t.Fatalf("repos NewKind = %q, want repo", got)
	}
	if got := DirtySpec().New().Facts(s).NewKind; got != "worktree" {
		t.Fatalf("dirty NewKind = %q, want worktree", got)
	}
}
