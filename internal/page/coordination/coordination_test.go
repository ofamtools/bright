package coordination

import (
	"fmt"
	"strings"
	"sync/atomic"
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
}

var testSnapVer atomic.Int64

func (data) Version() int64                          { return testSnapVer.Add(1) }
func (data) Epoch() int64                            { return 0 }
func (d data) Search() string                        { return d.search }
func (data) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }

func (data) Flag(_ string, fallback bool) bool { return fallback }

func (data) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (data) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (d data) Now() time.Time             { return d.now }
func (d data) Starred(domain.Record) bool { return false }
func (d data) TaskTitle(id string) string { return id }
func (d data) Record(ref domain.Ref) (domain.Record, bool) {
	return domain.Record{Kind: ref.Kind, ID: ref.ID}, true
}

func frame(p *Page, s page.Snapshot, w, h int) []string {
	p.Do(page.Settle{W: w, H: h}, s)
	screen := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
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

// column is where text starts in the line that holds mark.
func column(t *testing.T, lines []string, mark, text string) int {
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

func TestPageShowsTheBoardAtEveryWidth(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	s := data{now: now}
	items := []domain.WorkItem{
		{Group: domain.WorkNow, LaneID: "l-1", Title: "Coordination board", Status: "running", PaneID: "p-1", Pane: "claude", PaneOpen: true, Releasing: true, TaskID: "task-9", WorktreeID: "w-1", Branch: "feat/coord", Changed: []string{"cart.go", "pay.go"}, ChangedN: 2, WaitingFor: "the queue", UpdatedAt: now.Add(-3 * time.Minute)},
		{Group: domain.WorkNow, PaneID: "p-2", Pane: "codex", PaneOpen: true, WorktreeID: "w-2", Branch: "feat/tweaks", Changed: []string{"cart.go"}, ChangedN: 1, UpdatedAt: now.Add(-time.Hour)},
		{Group: domain.WorkNobody, LaneID: "l-3", Title: "Old import", Status: "running", PaneID: "p-3", Pane: "a very long pane name here", WorktreeID: "w-3", UpdatedAt: now.Add(-50 * time.Hour)},
		{Group: domain.WorkDone, LaneID: "l-4", Title: "Colors", Status: "merged", UpdatedAt: now.Add(-5 * time.Hour)},
	}
	domain.MarkOverlaps(items)
	p := &Page{}
	if text := strings.Join(frame(p, s, 80, 24), "\n"); !strings.Contains(text, "Reading the repos") {
		t.Fatalf("before the first answer:\n%s", text)
	}
	p.Do(page.ShowBoards{Boards: []domain.WorkBoard{
		{RepoID: "r-1", Repo: "bright", Items: items, Release: domain.ReleaseTurn{PaneID: "p-3", Pane: "old agent", Since: now.Add(-4 * time.Minute), Version: "v1"}},
		{RepoID: "r-2", Repo: "shop", Items: items[3:]},
	}}, s)
	for _, w := range []int{80, 132, 180} {
		lines := frame(p, s, w, 34)
		text := strings.Join(lines, "\n")
		for _, want := range []string{
			"bright 2", "shop 0", "old agent (pane closed) has had it for 4m, to release v1", "WORKING NOW", "OPEN, BUT NO AGENT ON IT", "DONE IN THE LAST DAY",
			"releasing", "no lane yet", "Waits for the queue", "codex: cart.go", "task: task-9",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("%d columns: no %q in\n%s", w, want, text)
			}
		}
		for head, cells := range map[string][2]string{"AGE": {"3m", "2d"}, "STATUS": {"releasing", "running"}} {
			at := column(t, lines, "WHO", head)
			if a, b := column(t, lines, "releasing", cells[0]), column(t, lines, "Old import", cells[1]); a != at || b != at {
				t.Errorf("%d columns: %s is at %d, its cells at %d and %d", w, head, at, a, b)
			}
		}
		if branch := strings.Contains(text, "BRANCH"); branch != (w > 100) {
			t.Errorf("%d columns: branch column shown = %v", w, branch)
		}
	}

	// The cursor stays on its line when the boards are read again.
	p.Do(page.Select{Index: 2}, s)
	p.Do(page.ShowBoards{Boards: []domain.WorkBoard{{RepoID: "r-1", Repo: "bright", Items: items[1:]}}}, s)
	if ref := p.Facts(s).Focused.Ref(); ref.ID != "l-3" {
		t.Errorf("after a refresh the cursor is on %s", ref)
	}
	if out := p.Do(page.Command{Name: "open"}, s); len(out) != 1 || out[0].(page.Open).Ref.ID != "l-3" {
		t.Errorf("enter gives %v", out)
	}
}

func TestPageShowsTheTreeAndAllFinishedWork(t *testing.T) {
	s := data{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	items := []domain.WorkItem{
		{Group: domain.WorkPlanned, LaneID: "p", Title: "Table scopes"},
		{Group: domain.WorkPlanned, LaneID: "c", Title: "Cursor", ParentID: "p", Depth: 1},
		{Group: domain.WorkPlanned, LaneID: "x", Title: "Colors", Parent: "Big plan"},
	}
	for i := range 11 {
		items = append(items, domain.WorkItem{Group: domain.WorkDone, LaneID: fmt.Sprint("d", i), Title: fmt.Sprintf("Finished %02d", i)})
	}
	p := &Page{}
	p.Do(page.ShowBoards{Boards: []domain.WorkBoard{{RepoID: "r", Repo: "shop", Items: items}, {RepoID: domain.NoRepo, Repo: "No repo", Items: items[:3]}}}, s)
	lines := frame(p, s, 180, 40)
	if a, b := column(t, lines, "Table scopes", "Table"), column(t, lines, "Cursor", "Cursor"); b != a+3 {
		t.Errorf("the parent starts at %d, its child at %d", a, b)
	}
	has := func(when string, want ...string) {
		t.Helper()
		text := strings.Join(frame(p, s, 180, 40), "\n")
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("%s: no %q in\n%s", when, w, text)
			}
		}
	}
	has("at first", "Colors  in Big plan", "DONE IN THE LAST DAY (8 OF 11)  o shows all", "Finished 07", "No repo 3")
	p.Do(page.Command{Name: "all_done"}, s)
	has("after o", "DONE IN THE LAST DAY  o shows fewer", "Finished 10")
	p.Do(page.Select{Index: 13}, s)
	p.Do(page.Command{Name: "all_done"}, s)
	if n := p.Facts(s).Cursor.Size; n != 11 {
		t.Errorf("after o again there are %d lines", n)
	}
	p.Do(page.Column{Step: 1}, s)
	has("in the last tab", "No known repo.")
}

type dotted struct{ data }

func (dotted) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return []domain.DotSpec{linked}, render.DotRenderOptions{Style: domain.DotStyleBlocks, FocusIdx: 0}
}
func (dotted) FocusedDot() (domain.DotSpec, bool) { return linked, true }

var linked = domain.DotSpec{Ref: domain.Ref{Kind: "task", ID: "t"}, Kind: "task", Glyph: "o", Color: "sky", Label: "Linked task"}

// The dot in focus says what it is on a line of its own.
func TestDotInFocusHidesNoLine(t *testing.T) {
	s := dotted{data{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}}
	p := &Page{}
	p.Do(page.ShowBoards{Boards: []domain.WorkBoard{{RepoID: "r", Repo: "shop", Items: []domain.WorkItem{{Group: domain.WorkNow, LaneID: "l", Title: "Cart", WaitingFor: "the queue"}}}}}, s)
	text := strings.Join(frame(p, s, 132, 34), "\n")
	for _, want := range []string{"Linked task", "Waits for the queue"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
}

func TestCoordinationLiveSearchFiltersItems(t *testing.T) {
	s := data{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	p := &Page{}
	p.Do(page.ShowBoards{Boards: []domain.WorkBoard{{RepoID: "r", Repo: "shop", Items: []domain.WorkItem{
		{Group: domain.WorkNow, LaneID: "l1", Title: "Checkout flow", Branch: "feat/checkout"},
		{Group: domain.WorkNow, LaneID: "l2", Title: "Billing webhook", Branch: "fix/stripe"},
	}}}}, s)
	f := p.Facts(s)
	if f.ModeFor != "*" || f.NewKind != "lane" || f.Cursor.Size != 2 {
		t.Fatalf("initial facts: modeFor=%q newKind=%q size=%d", f.ModeFor, f.NewKind, f.Cursor.Size)
	}
	s.search = "stripe"
	if f = p.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "l2" {
		t.Fatalf("filtered facts: size=%d focused=%q, want 1 and l2", f.Cursor.Size, f.Focused.ID)
	}
	s.search = ""
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "substring"), "checkout")
	if rows, ok := p.Found(s, matcher); !ok || len(rows) != 1 || rows[0] != 0 {
		t.Fatalf("Found(checkout) = %v, %v; want [0], true", rows, ok)
	}
}
