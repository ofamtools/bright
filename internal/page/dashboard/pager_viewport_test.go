package dashboard

import (
	"fmt"
	"iter"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/mabuchii/internal/render"
)

type pagerSnap struct {
	page.Snapshot
	flags    map[string]bool
	settings map[string]string
	recs     []domain.Record
	live     []domain.Record
}

func (pagerSnap) Now() time.Time               { return time.Unix(1000, 0) }
func (pagerSnap) Search() string               { return "" }
func (pagerSnap) Version() int64               { return 1 }
func (pagerSnap) Epoch() int64                 { return 1 }
func (pagerSnap) Schemas() []domain.NounSchema { return nil }
func (pagerSnap) FilterMode(string) domain.FilterModeSpec {
	return domain.FilterModeSpec{}
}
func (pagerSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }
func (pagerSnap) Starred(domain.Record) bool         { return false }
func (pagerSnap) Style(string) (string, string)      { return "•", "cyan" }
func (pagerSnap) TaskTitle(string) string            { return "" }
func (pagerSnap) PaneTitle(id string) string         { return id }
func (pagerSnap) Label(ref domain.Ref) string        { return ref.ID }
func (pagerSnap) RecentLines(string, int) []string   { return nil }
func (pagerSnap) LinkedTasks(domain.Ref) []string    { return nil }
func (pagerSnap) TrackedTasks(domain.Ref) []string   { return nil }
func (pagerSnap) Relations(string) []domain.Relation { return nil }
func (pagerSnap) Projects(domain.Ref) []domain.Record {
	return nil
}
func (pagerSnap) Steps(domain.Record) []page.Step { return nil }
func (pagerSnap) Run(domain.Record) page.RunInfo  { return page.RunInfo{} }
func (s pagerSnap) TaskTree() []domain.Record {
	var out []domain.Record
	for _, r := range s.recs {
		if r.Kind == "task" {
			out = append(out, r)
		}
	}
	return out
}
func (pagerSnap) ProjectMark(domain.Record) page.ProjectMark {
	return page.ProjectMark{}
}
func (pagerSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{}
}
func (s pagerSnap) Flag(name string, fallback bool) bool {
	if v, ok := s.flags[name]; ok {
		return v
	}
	if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: name}); ok {
		if b, ok := rec.Props["value"].(bool); ok {
			return b
		}
	}
	return fallback
}
func (s pagerSnap) Record(ref domain.Ref) (domain.Record, bool) {
	if ref.Kind == "setting" {
		if v, ok := s.settings[ref.ID]; ok {
			return domain.Record{Kind: "setting", ID: ref.ID, Props: map[string]any{"value": v}}, true
		}
		if v, ok := s.flags[ref.ID]; ok {
			return domain.Record{Kind: "setting", ID: ref.ID, Props: map[string]any{"value": v}}, true
		}
	}
	for _, r := range s.recs {
		if r.Ref() == ref {
			return r, true
		}
	}
	return domain.Record{}, false
}
func (s pagerSnap) Current(ref domain.Ref) (domain.Record, bool) { return s.Record(ref) }
func (s pagerSnap) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range s.recs {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}
func (s pagerSnap) LivePanes() iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range s.live {
			if !yield(r) {
				return
			}
		}
	}
}
func (s pagerSnap) PaneAlive(id string) bool {
	for _, r := range s.live {
		if r.ID == id {
			return true
		}
	}
	return false
}
func (pagerSnap) Related(domain.Ref, string) iter.Seq[domain.Record] {
	return func(func(domain.Record) bool) {}
}
func (pagerSnap) RelatedIn(domain.Ref, string) iter.Seq[domain.Record] {
	return func(func(domain.Record) bool) {}
}

type asyncPagerSnap struct {
	pagerSnap
	jobs *[]func()
}

func (s asyncPagerSnap) BackgroundProjection(fn func(page.Snapshot)) bool {
	frozen := s.pagerSnap
	*s.jobs = append(*s.jobs, func() { fn(frozen) })
	return true
}
func (asyncPagerSnap) BackgroundEnabled() bool    { return true }
func (asyncPagerSnap) ProjectionRevision() string { return "rev-1" }

func pagedRecords() ([]domain.Record, []domain.Record) {
	var recs, live []domain.Record
	base := time.Unix(1000, 0)
	for i := range 22 {
		recs = append(recs, domain.Record{
			Kind:      "lane",
			ID:        fmt.Sprintf("lane-%02d", i+1),
			CreatedAt: base.Add(-time.Duration(i) * time.Minute),
			Props:     map[string]any{"title": fmt.Sprintf("Lane item %02d", i+1), "laneStatus": "running"},
		})
	}
	for i := range 12 {
		recs = append(recs, domain.Record{
			Kind:      "agent_task",
			ID:        fmt.Sprintf("at-%02d", i+1),
			CreatedAt: base.Add(-time.Duration(i) * time.Minute),
			Props:     map[string]any{"title": fmt.Sprintf("Agent task %02d", i+1), "status": "running", "summary": "Working"},
		})
		recs = append(recs, domain.Record{
			Kind:      "task",
			ID:        fmt.Sprintf("tsk-%02d", i+1),
			CreatedAt: base.Add(-time.Duration(i) * time.Minute),
			Props:     map[string]any{"title": fmt.Sprintf("Task %02d", i+1), "status": "open"},
		})
	}
	for i := range 8 {
		id := fmt.Sprintf("pane-%02d", i+1)
		p := domain.Record{
			Kind:      "pane",
			ID:        id,
			CreatedAt: base.Add(-time.Duration(i) * time.Minute),
			Props:     map[string]any{"title": fmt.Sprintf("Pane %02d", i+1), "status": "running", "harness": "claude"},
		}
		live = append(live, p)
		recs = append(recs, p, domain.Record{
			Kind:      "turn",
			ID:        fmt.Sprintf("trn-%02d", i+1),
			CreatedAt: base.Add(-time.Duration(i) * time.Minute),
			Props: map[string]any{
				"paneId":   id,
				"harness":  "claude",
				"prompt":   fmt.Sprintf("Prompt for pane %02d", i+1),
				"response": "Line one of answer\nLine two of answer\nLine three of answer",
			},
		})
	}
	return recs, live
}

func renderFrame(p *Page, s page.Snapshot, w, h int) (*render.Screen, string) {
	scr, pal := render.NewScreen(w, h), render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	return scr, screenText(scr, w, h)
}

func TestPhoneViewportFitsCardAndKeepsPagerVisible(t *testing.T) {
	recs, live := pagedRecords()
	snap := pagerSnap{
		flags:    map[string]bool{domain.DashboardFitCardsSetting: true, domain.DashboardSmoothSetting: false},
		settings: map[string]string{domain.DashboardTasksModeSetting: domain.DashboardTasks},
		recs:     recs,
		live:     live,
	}

	const w, h = 54, 20 // viewH = 18
	p := newPage()
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)

	if got := p.view.ViewHeight(); got != 18 {
		t.Fatalf("ViewHeight() = %d, want 18", got)
	}
	flowsIdx, ok := p.view.SectionOf(board.Flows)
	if !ok {
		t.Fatalf("missing flows section")
	}
	flowsSec := p.view.Board.Sections[flowsIdx]
	if len(flowsSec.Rows) != 5 {
		t.Fatalf("phone flows rows = %d, want 5 (shortened from 6 to fit viewH=18)", len(flowsSec.Rows))
	}
	if flowsSec.Pages != 5 {
		t.Fatalf("phone flows pages = %d, want 5 (22 items / 5 per page)", flowsSec.Pages)
	}
	agentsIdx, _ := p.view.SectionOf(board.Agents)
	if got := len(p.view.Board.Sections[agentsIdx].Rows); got != 3 {
		t.Fatalf("phone 2-line agents rows = %d, want 3 (shortened so 2-line card fits viewH=18)", got)
	}

	// Simulate clicking Next > on the Flows card (below Agents, Questions, Tasks).
	p.Do(page.Click{Kind: sheet.ZonePage, ID: board.Flows, Index: 1}, snap)
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)

	card, ok := p.view.FocusedCard()
	if !ok {
		t.Fatalf("missing focused card for flows")
	}
	viewH := p.view.ViewHeight()
	if gap := card.Y - p.view.Scroll; gap < 0 || gap > 1 {
		t.Errorf("after Next >: card top offset = %d (card.Y=%d scroll=%d), want 0..1", gap, card.Y, p.view.Scroll)
	}
	if card.Y+card.H > p.view.Scroll+viewH {
		t.Errorf("after Next >: card bottom %d exceeds viewport bottom %d (card.H=%d viewH=%d)", card.Y+card.H, p.view.Scroll+viewH, card.H, viewH)
	}

	scr, text := renderFrame(p, snap, w, h)
	for _, want := range []string{"Lanes & pipelines", "‹ Prev", "Page 2/5", "Next ›"} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered phone frame missing %q:\n%s", want, text)
		}
	}
	if pageHits := findHits(scr, w, h, sheet.ZonePage); !pageHits[board.Flows] {
		t.Errorf("rendered phone frame missing clickable ZonePage hit for %q (got %v):\n%s", board.Flows, pageHits, text)
	}

	// Page to the final partial page (2 rows) via Turn command and confirm framing & pager remain visible.
	p.Do(Turn(3), snap)
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)
	card, _ = p.view.FocusedCard()
	if gap := card.Y - p.view.Scroll; gap < 0 || gap > 1 {
		t.Errorf("on last page: card top offset = %d, want 0..1", gap)
	}
	if card.Y+card.H > p.view.Scroll+viewH {
		t.Errorf("on last page: card bottom %d exceeds viewport bottom %d", card.Y+card.H, p.view.Scroll+viewH)
	}
	scr, text = renderFrame(p, snap, w, h)
	if !strings.Contains(text, "Page 5/5") || !strings.Contains(text, "‹ Prev") {
		t.Errorf("last page phone frame missing pager:\n%s", text)
	}
	if pageHits := findHits(scr, w, h, sheet.ZonePage); !pageHits[board.Flows] {
		t.Errorf("last page phone frame missing clickable Prev hit for %q", board.Flows)
	}

	// Verify 2-line Agents card also frames cleanly with visible pager on phone.
	p.Do(page.Click{Kind: sheet.ZonePage, ID: board.Agents, Index: 1}, snap)
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)
	card, _ = p.view.FocusedCard()
	if card.Y+card.H > p.view.Scroll+viewH {
		t.Errorf("agents card bottom %d exceeds viewport bottom %d", card.Y+card.H, p.view.Scroll+viewH)
	}
	scr, text = renderFrame(p, snap, w, h)
	if !strings.Contains(text, "Page 2/4") || !findHits(scr, w, h, sheet.ZonePage)[board.Agents] {
		t.Errorf("agents phone frame missing pager or hit:\n%s", text)
	}
}

func TestOptOutRestoresFixedPageSizeAndRowScroll(t *testing.T) {
	recs, live := pagedRecords()
	snap := pagerSnap{
		flags:    map[string]bool{domain.DashboardFitCardsSetting: false, domain.DashboardSmoothSetting: false},
		settings: map[string]string{domain.DashboardTasksModeSetting: domain.DashboardTasks},
		recs:     recs,
		live:     live,
	}

	const w, h = 54, 20 // viewH = 18
	p := newPage()
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)

	flowsIdx, _ := p.view.SectionOf(board.Flows)
	if got := len(p.view.Board.Sections[flowsIdx].Rows); got != 6 {
		t.Fatalf("with fit_cards=false: flows rows = %d, want fixed 6", got)
	}
	agentsIdx, _ := p.view.SectionOf(board.Agents)
	if got := len(p.view.Board.Sections[agentsIdx].Rows); got != 6 {
		t.Fatalf("with fit_cards=false: agents rows = %d, want fixed 6", got)
	}

	// Simulate starting below Flows and clicking Next > -> row-only scroll applies margin=min(2+3, 18/4)=4.
	p.target = 200
	p.Do(page.Click{Kind: sheet.ZonePage, ID: board.Flows, Index: 1}, snap)
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)
	card, _ := p.view.FocusedCard()
	wantScroll := card.Y - 4
	if p.view.Scroll != wantScroll {
		t.Errorf("with fit_cards=false: scroll = %d, want %d (card.Y=%d - margin 4)", p.view.Scroll, wantScroll, card.Y)
	}
}

func TestDesktopViewportKeepsDefaultPageSize(t *testing.T) {
	recs, live := pagedRecords()
	snap := pagerSnap{
		flags:    map[string]bool{domain.DashboardFitCardsSetting: true, domain.DashboardSmoothSetting: false},
		settings: map[string]string{domain.DashboardTasksModeSetting: domain.DashboardTasks},
		recs:     recs,
		live:     live,
	}

	const w, h = 140, 48
	p := newPage()
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)

	for _, id := range []string{board.Agents, board.Tasks, board.Flows} {
		idx, ok := p.view.SectionOf(id)
		if !ok {
			t.Fatalf("missing section %q", id)
		}
		if got := len(p.view.Board.Sections[idx].Rows); got != 6 {
			t.Errorf("desktop %s rows = %d, want unchanged default 6", id, got)
		}
	}
}

func TestOversizedPreviewCardFramesTopOnTurn(t *testing.T) {
	recs, live := pagedRecords()
	snap := pagerSnap{
		flags:    map[string]bool{domain.DashboardFitCardsSetting: true, domain.DashboardSmoothSetting: false},
		settings: map[string]string{domain.DashboardTasksModeSetting: domain.DashboardTasks},
		recs:     recs,
		live:     live,
	}

	const w, h = 54, 20 // viewH = 18; Panes with 3-line responses has c.H > 18
	p := newPage()
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)

	p.Do(page.Click{Kind: sheet.ZonePage, ID: board.Panes, Index: 1}, snap)
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)

	card, ok := p.view.FocusedCard()
	if !ok {
		t.Fatalf("missing focused panes card")
	}
	if card.H <= p.view.ViewHeight() {
		t.Fatalf("expected oversized panes card (c.H=%d <= viewH=%d)", card.H, p.view.ViewHeight())
	}
	if gap := card.Y - p.view.Scroll; gap < 0 || gap > 1 {
		t.Errorf("oversized panes card after Next >: top offset = %d (card.Y=%d scroll=%d), want 0..1", gap, card.Y, p.view.Scroll)
	}
}

func TestAsyncProjectionKeepsFrameCardUntilAdopted(t *testing.T) {
	recs, live := pagedRecords()
	base := pagerSnap{
		flags:    map[string]bool{domain.DashboardFitCardsSetting: true, domain.DashboardSmoothSetting: false},
		settings: map[string]string{domain.DashboardTasksModeSetting: domain.DashboardTasks},
		recs:     recs,
		live:     live,
	}
	var jobs []func()
	snap := asyncPagerSnap{pagerSnap: base, jobs: &jobs}

	const w, h = 54, 20
	p := newPage()
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)
	if len(jobs) != 1 {
		t.Fatalf("expected initial background job, got %d", len(jobs))
	}
	jobs[0]()
	jobs = nil
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)

	// Click Next > on Flows; worker has not finished yet during Frame 0.
	p.Do(page.Click{Kind: sheet.ZonePage, ID: board.Flows, Index: 1}, snap)
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)
	if !p.frameCard {
		t.Errorf("expected frameCard to stay armed while async projection is pending")
	}
	if len(jobs) != 1 {
		t.Fatalf("expected turn background job, got %d", len(jobs))
	}

	// Complete the background job and settle Frame 1.
	jobs[0]()
	jobs = nil
	p.Do(page.Settle{W: w, H: h, Scrolloff: 3}, snap)
	if p.frameCard {
		t.Errorf("expected frameCard to clear once board adopted")
	}
	card, _ := p.view.FocusedCard()
	viewH := p.view.ViewHeight()
	if gap := card.Y - p.view.Scroll; gap < 0 || gap > 1 {
		t.Errorf("after async adopt: top offset = %d, want 0..1", gap)
	}
	if card.Y+card.H > p.view.Scroll+viewH {
		t.Errorf("after async adopt: card bottom %d exceeds viewport bottom %d", card.Y+card.H, p.view.Scroll+viewH)
	}
	_, text := renderFrame(p, snap, w, h)
	if !strings.Contains(text, "Page 2/5") || !strings.Contains(text, "Next ›") {
		t.Errorf("after async adopt: pager missing:\n%s", text)
	}
}
