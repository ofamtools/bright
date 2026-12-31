package schedules

import (
	"iter"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type data struct {
	page.Snapshot // the methods that these tests do not reach
	records       []domain.Record
	showServices  bool
	search        string
}

func (d data) Search() string                        { return d.search }
func (data) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }

func (d data) Flag(id string, fallback bool) bool {
	if id == domain.SchedulesShowServicesSetting {
		return d.showServices
	}
	return fallback
}

func (data) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (data) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (d data) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range d.records {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}

func (d data) LivePanes() iter.Seq[domain.Record] { return slices.Values([]domain.Record(nil)) }
func (d data) Starred(domain.Record) bool         { return false }
func (d data) Style(string) (string, string)      { return "◆", "cyan" }
func (d data) PaneTitle(id string) string         { return id }

func TestListsOnlyWhatIsActive(t *testing.T) {
	rec := func(kind, id, prop, val string) domain.Record {
		return domain.Record{Kind: kind, ID: id, Props: map[string]any{prop: val}}
	}
	s := data{records: []domain.Record{
		rec("pomodoro", "p1", "state", "paused"), rec("pomodoro", "p2", "state", "stopped"),
		rec("run", "r1", "status", "done"), rec("run", "r2", "status", "needs_input"),
		rec("service", "s1", "status", "stopped"), rec("service", "s2", "status", "Running"),
		rec("schedule", "c1", "title", "off"),
	}}
	p := Spec().New()
	var got string
	for i := range p.Facts(s).Cursor.Size {
		p.Do(page.Select{Index: i}, s)
		got += p.Facts(s).Focused.ID + " "
	}
	// By default running background services live on their triggering pane's Panes page, not Schedules.
	if got != "c1 r2 p1 " {
		t.Fatalf("default rows are %q, want %q", got, "c1 r2 p1 ")
	}
	if e := p.Do(page.Command{Name: "edit"}, s); e[0].(page.Form).Record.ID != "p1" {
		t.Fatalf("enter must edit the focused row, got %v", e)
	}
	// Opt-in setting restores running background services on Schedules.
	s.showServices = true
	got = ""
	for i := range p.Facts(s).Cursor.Size {
		p.Do(page.Select{Index: i}, s)
		got += p.Facts(s).Focused.ID + " "
	}
	if got != "c1 s2 r2 p1 " {
		t.Fatalf("opt-in rows are %q, want %q", got, "c1 s2 r2 p1 ")
	}
}

func TestJumpRootAndViewport(t *testing.T) {
	rec := func(kind, id, prop, val string) domain.Record {
		return domain.Record{Kind: kind, ID: id, Props: map[string]any{prop: val}}
	}
	s := data{showServices: true, records: []domain.Record{
		rec("schedule", "c1", "title", "s1"),
		rec("schedule", "c2", "title", "s2"),
		rec("service", "sv1", "status", "running"),
		rec("service", "sv2", "status", "running"),
		rec("run", "r1", "status", "running"),
		rec("pomodoro", "p1", "state", "focus"),
	}}
	p := Spec().New()
	p.Do(page.Settle{W: 100, H: 14}, s)

	c := p.Facts(s).Cursor
	if !c.HasViewport || c.ViewTop != 0 || c.ViewBottom >= 5 {
		t.Fatalf("schedules initial viewport = [%d,%d] has=%v", c.ViewTop, c.ViewBottom, c.HasViewport)
	}

	// JumpRoot steps across kind headers: 0(c1) -> 2(sv1) -> 4(r1) -> 5(p1) -> back to 4(r1) -> 2(sv1)
	p.Do(page.JumpRoot{Delta: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "sv1" {
		t.Fatalf("JumpRoot(+1) = %q, want sv1", got)
	}
	p.Do(page.JumpRoot{Delta: 2}, s)
	if got := p.Facts(s).Focused.ID; got != "p1" {
		t.Fatalf("JumpRoot(+2) = %q, want p1", got)
	}
	c = p.Facts(s).Cursor
	if c.ViewTop == 0 || c.ViewBottom != 5 {
		t.Fatalf("schedules scrolled viewport = [%d,%d], want top>0 bottom=5", c.ViewTop, c.ViewBottom)
	}
	p.Do(page.JumpRoot{Delta: -1}, s)
	if got := p.Facts(s).Focused.ID; got != "r1" {
		t.Fatalf("JumpRoot(-1) = %q, want r1", got)
	}
}

func TestClickSectionAndRowMovesCursor(t *testing.T) {
	rec := func(kind, id, prop, val string) domain.Record {
		return domain.Record{Kind: kind, ID: id, Props: map[string]any{prop: val}}
	}
	s := data{showServices: true, records: []domain.Record{
		rec("schedule", "c1", "title", "s1"),
		rec("schedule", "c2", "title", "s2"),
		rec("service", "sv1", "status", "running"),
	}}
	p := Spec().New()
	sc := render.NewScreen(100, 24)
	pal := render.DefaultPalette()
	p.Do(page.Settle{W: 100, H: 24}, s)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 24}, Palette: pal, Live: true}, s)

	var rowHit, secHit render.HitZone
	for y := range 24 {
		hz, ok := sc.HitAt(10, y)
		if !ok {
			continue
		}
		if hz.Kind == "row" && hz.Index == 2 {
			rowHit = hz
		}
		if hz.Kind == "section" && hz.ID == "service" {
			secHit = hz
		}
	}
	if rowHit.Kind != "row" || secHit.Kind != "section" {
		t.Fatalf("missing hits: row=%+v sec=%+v", rowHit, secHit)
	}
	p.Do(page.Click{Kind: rowHit.Kind, ID: rowHit.ID, Index: rowHit.Index}, s)
	if got := p.Facts(s).Focused.ID; got != "sv1" {
		t.Fatalf("after clicking row 2: got %q, want sv1", got)
	}
	p.Do(page.Select{Index: 0}, s)
	p.Do(page.Click{Kind: secHit.Kind, ID: secHit.ID, Index: secHit.Index}, s)
	if got := p.Facts(s).Focused.ID; got != "sv1" {
		t.Fatalf("after clicking service section: got %q, want sv1", got)
	}
}

func TestSchedulesFactsNewKindAndLiveSearch(t *testing.T) {
	s := data{showServices: true, records: []domain.Record{
		{Kind: "schedule", ID: "sc-1", Props: map[string]any{"title": "Nightly backup", "action": "backup.run", "enabled": true}},
		{Kind: "schedule", ID: "sc-2", Props: map[string]any{"title": "PR poll", "action": "pr.sync", "enabled": false}},
		{Kind: "service", ID: "sv-1", Props: map[string]any{"title": "Vite dev", "status": "running", "url": "http://localhost:5173"}},
		{Kind: "run", ID: "rn-1", Props: map[string]any{"title": "Release check", "status": "running", "currentStep": "verify"}},
	}}
	p := Spec().New().(*Page)
	f := p.Facts(s)
	if f.NewKind != "schedule" || f.ModeFor != "*" {
		t.Fatalf("Facts = NewKind:%q ModeFor:%q, want schedule and *", f.NewKind, f.ModeFor)
	}
	if f.Cursor.Size != 4 {
		t.Fatalf("unfiltered size = %d, want 4", f.Cursor.Size)
	}

	s.search = "backup"
	if f = p.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "sc-1" {
		t.Fatalf("search %q => size=%d focused=%q, want 1 and sc-1", s.search, f.Cursor.Size, f.Focused.ID)
	}

	s.search = "5173"
	if f = p.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "sv-1" {
		t.Fatalf("search %q => size=%d focused=%q, want 1 and sv-1", s.search, f.Cursor.Size, f.Focused.ID)
	}

	s.search = ""
	if got := p.Facts(s).Cursor.Size; got != 4 {
		t.Fatalf("cleared search size = %d, want 4", got)
	}
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "substring"), "verify")
	found, ok := p.Found(s, matcher)
	if !ok || len(found) != 1 || found[0] != 3 {
		t.Fatalf("Found(verify) = %v, %v; want [3], true", found, ok)
	}
}
