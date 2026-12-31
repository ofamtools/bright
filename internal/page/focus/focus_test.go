package focus

import (
	"iter"
	"reflect"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type data struct {
	page.Snapshot // the methods that this page does not use
	records       []domain.Record
	live          []domain.Record
	dot           domain.DotSpec
	dots          []domain.DotSpec
	dotOpts       render.DotRenderOptions
}

func (d data) TaskTree() []domain.Record         { return slices.Collect(d.Records("task")) }
func (d data) Flag(_ string, fallback bool) bool { return fallback }
func (d data) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range d.records {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}
func (d data) Current(ref domain.Ref) (domain.Record, bool) {
	i := slices.IndexFunc(d.records, func(r domain.Record) bool { return r.Ref() == ref })
	if i < 0 {
		return domain.Record{}, false
	}
	return d.records[i], true
}
func (d data) LivePanes() iter.Seq[domain.Record] { return slices.Values(d.live) }
func (d data) TaskTitle(id string) string         { return id }
func (d data) PaneTitle(id string) string         { return id }
func (d data) ProjectMark(rec domain.Record) page.ProjectMark {
	return page.ProjectMark{Title: rec.StringProp("projectId"), Assigned: true}
}
func (d data) FocusedDot() (domain.DotSpec, bool) { return d.dot, !d.dot.Ref.IsZero() }
func (d data) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return d.dots, d.dotOpts
}
func (d data) Style(kind string) (string, string) { return "◆", "cyan" }
func (d data) Starred(domain.Record) bool         { return false }
func (d data) Now() time.Time                     { return time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC) }
func (d data) Pages() iter.Seq2[string, string]   { return func(func(string, string) bool) {} }

func rec(kind, id string, props map[string]any) domain.Record {
	r := domain.Record{Kind: kind, ID: id, UpdatedAt: time.Unix(1, 0), Props: map[string]any{"title": id}}
	for k, v := range props {
		r.Props[k] = v
	}
	return r
}

type props = map[string]any

func sample() data {
	return data{
		records: []domain.Record{
			rec("summary_report", "z-task", props{"projectId": "p", "taskId": "z"}),
			rec("summary_report", "read", props{"projectId": "p", "taskId": "a", "read": true}),
			rec("summary_report", "unread", props{"projectId": "p", "taskId": "a", "paneId": "p1"}),
			rec("summary_report", "ignored", props{"projectId": "p", "sourceKind": "Pane", "sourceId": "p9"}),
			rec("service", "off", props{"status": "stopped", "paneId": "p1"}),
			rec("service", "svc", props{"status": "running", "paneId": "p1"}),
			rec("decision", "q", props{"status": "open"}),
			rec("decision", "q-ignored", props{"status": "open"}),
			rec("task", "t1", nil), rec("task", "t2", nil), rec("task", "t3", nil), rec("task", "t4", nil), rec("task", "t5", nil),
			rec("pane", "saved", props{"title": "stored"}),
			rec("link", "l", nil),
			rec("setting", "summary.ignored_sources", props{"value": "pane:P9, question:q-ignored"}),
		},
		live: []domain.Record{rec("pane", "saved", nil), rec("pane", "new", nil)},
	}
}

func views() (full, preview page.Page) {
	f, p := Specs()
	return f.New(), p.New()
}

func do(p page.Page, s page.Snapshot, commands ...string) (out []page.Effect) {
	for _, c := range commands {
		out = p.Do(page.Command{Name: c}, s)
	}
	return out
}

func ids(all []item) (out []string) {
	for _, it := range all {
		out = append(out, it.record.ID)
	}
	return out
}

func TestFilters(t *testing.T) {
	s := sample()
	for f, want := range map[filter][]string{
		showAll:      {"unread", "read", "z-task", "svc", "q", "t1", "t2", "t3", "t4", "saved", "new", "l"},
		showUnread:   {"unread", "z-task", "svc"},
		showRead:     {"read"},
		showServices: {"svc"},
		showIgnored:  {"ignored"},
	} {
		if got := ids(items(f, s)); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", f.name(), got, want)
		}
	}
	quiet := data{records: []domain.Record{rec("task", "t1", nil)}}
	if got := ids(items(showUnread, quiet)); !slices.Equal(got, []string{"t1"}) {
		t.Errorf("with nothing unread: %v, want the recent work", got)
	}
}

func TestIgnoredTypes(t *testing.T) {
	got := ignoredSources(data{records: []domain.Record{rec("setting", "summary.ignored_types", props{"value": " Pane,,turn"})}})
	if !got.has("pane", "x") || !got.has("TURN", "") || got.has("task", "x") || got.has("", "") {
		t.Fatalf("ignored: %v", got)
	}
}

func TestLivePaneShowsItsStoredRecord(t *testing.T) {
	for _, it := range items(showAll, sample()) {
		if it.record.ID == "saved" && it.record.Title() != "stored" {
			t.Fatalf("title %q", it.record.Title())
		}
	}
}

func TestFilterStartsAtTheTop(t *testing.T) {
	s := sample()
	p, _ := views()
	p.Do(page.Select{Index: 7}, s)
	do(p, s, "filter")
	if f := p.Facts(s); f.Cursor.At != 0 || f.Cursor.Size != 3 {
		t.Fatalf("cursor %+v", f.Cursor)
	}
}

func TestCursorStaysOnScreen(t *testing.T) {
	s := sample()
	p := &Page{}
	const h = 24
	for i := range items(showAll, s) {
		p.Do(page.Select{Index: i}, s)
		p.Do(page.Settle{W: 80, H: h}, s)
		lines, all := 0, items(showAll, s)
		for row := p.cursor.Top(); row <= i; row++ {
			lines += height(all, row, row == p.cursor.Top())
		}
		if lines > h-listTop-listBottom {
			t.Errorf("row %d needs %d lines from the top row %d", i, lines, p.cursor.Top())
		}
	}
}

func TestInsetScrollsTheListOnlyWhileItIsThere(t *testing.T) {
	const w, h = 80, 24
	s, p, all := sample(), &Page{}, items(showAll, sample())
	last := len(all) - 1
	p.Do(page.Select{Index: last}, s)
	p.Do(page.Settle{W: w, H: h}, s)
	top := p.Facts(s).Cursor.ViewTop

	var at render.Rect
	c := page.Canvas{Screen: render.NewScreen(w, h), Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}
	c.Inset = page.NewInset(all[last].record.Ref(),
		func(int, int) (int, int) { return 6, 6 }, func(r render.Rect) { at = r })
	for range 2 { // the shell sends Settle before each Draw
		p.Draw(c, s)
		p.Do(page.Settle{W: w, H: h}, s)
		if at.H != 6 {
			t.Fatalf("inset at %+v, want all 6 lines of it in sight", at)
		}
		if got := p.Facts(s).Cursor.ViewTop; got != top {
			t.Fatalf("top = %d with the inset, want %d as before it", got, top)
		}
	}
}

func TestOpening(t *testing.T) {
	s := sample()
	p, v := views()
	first, _ := s.Current(domain.Ref{Kind: "summary_report", ID: "unread"})
	expect(t, do(p, s, "open"), page.Open{Ref: first.Ref()})
	expect(t, do(p, s, "preview"), page.OpenModal{Kind: "summary", Record: first})

	v.Do(page.Show{Record: first}, s)
	expect(t, do(v, s, "open"), page.Close{}, page.Open{Ref: first.Ref()})
	expect(t, do(v, s, "back"), page.Close{})
	s.dot = domain.DotSpec{Ref: domain.Ref{Kind: "task", ID: "t1"}}
	expect(t, do(v, s, "open"), page.Close{}, page.OpenDot{Ref: s.dot.Ref})
	expect(t, do(v, s, "back"), page.Bound{Action: "dot.clear"})
}

func TestPreviewActions(t *testing.T) {
	s := sample()
	_, v := views()
	run := func(action string, args map[string]any) page.Run { return page.Run{Action: action, Args: args} }
	show := func(kind, id string) { v.Do(page.Show{Record: rec(kind, id, nil)}, s) }

	show("summary_report", "unread")
	expect(t, do(v, s, "read"), run("summary.toggle_read", props{"id": "unread"}))
	expect(t, do(v, s, "ignore"), run("summary.dont_care", props{"id": "unread", "scope": "type"}), page.Close{})
	expect(t, do(v, s, "stop"), run("service.stop", props{"id": "svc"}))
	expect(t, do(v, s, "ask"), run("service.ask_stop", props{"id": "svc"}))
	expect(t, do(v, s, "visit"))

	show("service", "off")
	expect(t, do(v, s, "visit"), run("service.open", props{"id": "off"}))
	expect(t, do(v, s, "stop"), run("service.stop", props{"id": "off"}))
	expect(t, do(v, s, "read"))
	expect(t, do(v, s, "ignore"), run("summary.dont_care", props{"sourceKind": "service", "scope": "type"}), page.Close{})
}

func TestPreviewOfAMissingRecord(t *testing.T) {
	s := sample()
	_, v := views()
	v.Do(page.Show{Record: rec("task", "gone", nil)}, s)
	if got := v.Facts(s).Focused.ID; got != "unread" {
		t.Fatalf("previews %q, want the page's focused item", got)
	}
	expect(t, v.Do(page.Settle{W: 60, H: 20}, data{}), page.Close{})
}

func TestPreviewScrollStopsAtTheEnd(t *testing.T) {
	long := rec("task", "long", props{"body": "1\n2\n3\n4\n5\n6\n7\n8\n9\n10"})
	s := data{records: []domain.Record{long}}
	v := &Preview{page: &Page{}}
	v.Do(page.Show{Record: long}, s)
	v.Do(page.Command{Name: "scroll", N: -1}, s)
	if v.scroll != 0 {
		t.Fatalf("scroll %d above the start", v.scroll)
	}
	v.Do(page.Command{Name: "scroll", N: 99}, s)
	v.Do(page.Settle{W: 40, H: 14}, s) // room for 6 of the 10 lines
	if v.scroll != 4 {
		t.Fatalf("scroll %d, want 4", v.scroll)
	}
}

func expect(t *testing.T, got []page.Effect, want ...page.Effect) {
	t.Helper()
	if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Errorf("effects %+v, want %+v", got, want)
	}
}

func TestFocusViewportAndJumpRootSections(t *testing.T) {
	s := sample()
	p, _ := views()
	// Items in showAll:
	// 0..2: STATUS UPDATES · p (unread, read, z-task)
	// 3: RUNNING SERVICES (svc)
	// 4: NEEDS YOUR INPUT (q)
	// 5..8: RECENT TASKS (t1..t4)
	// 9..10: LIVE PANES (saved, new)
	// 11: LINKS (l)
	p.Do(page.Select{Index: 11}, s)
	p.Do(page.Settle{W: 80, H: 18}, s)
	f := p.Facts(s)
	if !f.Cursor.HasViewport || f.Cursor.ViewTop <= 0 || f.Cursor.ViewBottom != 11 || f.Cursor.ViewTop > f.Cursor.At {
		t.Fatalf("scrolled focus viewport = (%d..%d at=%d has=%v)", f.Cursor.ViewTop, f.Cursor.ViewBottom, f.Cursor.At, f.Cursor.HasViewport)
	}

	// JumpRoot across sections: 0 -> 3 -> 4 -> 5 -> 9 -> 11 (clamps).
	p.Do(page.Select{Index: 0}, s)
	for _, want := range []int{3, 4, 5, 9, 11, 11} {
		p.Do(page.JumpRoot{Delta: 1}, s)
		if got := p.Facts(s).Cursor.At; got != want {
			t.Fatalf("} landed at %d, want %d", got, want)
		}
	}
	// From mid-section (row 7 = t3), { lands on section start 5 (t1), then 2{ lands on 3 (svc).
	p.Do(page.Select{Index: 7}, s)
	p.Do(page.JumpRoot{Delta: -1}, s)
	if got := p.Facts(s).Cursor.At; got != 5 {
		t.Fatalf("{ from row 7 = %d, want 5", got)
	}
	p.Do(page.JumpRoot{Delta: -2}, s)
	if got := p.Facts(s).Cursor.At; got != 3 {
		t.Fatalf("2{ from row 5 = %d, want 3", got)
	}
	// Clamp at start.
	p.Do(page.JumpRoot{Delta: -5}, s)
	if got := p.Facts(s).Cursor.At; got != 0 {
		t.Fatalf("5{ = %d, want 0", got)
	}
}

func TestPreviewReadlineScrollAndDeleteKey(t *testing.T) {
	_, previewSpec := Specs()
	hasKey := func(name, when string, wantCmd string, wantN int) bool {
		for _, k := range previewSpec.Keys {
			c, ok := k.Intent.(page.Command)
			if k.Name == name && k.When == when && ok && c.Name == wantCmd && c.N == wantN {
				return true
			}
		}
		return false
	}
	if !hasKey("ctrl+n", "", "scroll", 1) {
		t.Fatal("previewKeys missing ctrl+n -> scroll +1")
	}
	if !hasKey("ctrl+p", "", "scroll", -1) {
		t.Fatal("previewKeys missing ctrl+p -> scroll -1")
	}
	if !hasKey("d", "hasRecord", "delete", 0) {
		t.Fatal("previewKeys missing d (When: hasRecord) -> delete")
	}

	s := sample()
	v := previewSpec.New()
	v.Do(page.Show{Record: rec("summary_report", "unread", nil)}, s)
	if f := v.Facts(s); f.Extra["hasRecord"] != "true" {
		t.Fatalf("preview Facts missing hasRecord=true: %+v", f.Extra)
	}
	expect(t, v.Do(page.Command{Name: "delete"}, s), page.Bound{Action: "record.delete"})
}

func TestFocusPageFilterBarContainerFocus(t *testing.T) {
	s := sample()
	p := &Page{}

	// At row 0 with container focus enabled by default, Facts exposes atTop + containerFocus.
	f := p.Facts(s)
	if f.Extra["atTop"] != "true" || f.Extra["containerFocus"] != "true" {
		t.Fatalf("at row 0: Extra = %v, want atTop and containerFocus", f.Extra)
	}
	if f.Guards["filterBarAbove"] != "true" { // the bindings of k and j read the guards
		t.Fatalf("at row 0: Guards = %v, want filterBarAbove", f.Guards)
	}
	if p.Do(page.Command{Name: "focus_filter_bar", N: 3}, s); p.inFilterBar() {
		t.Fatal("3k at the top must stay in the list")
	}

	// Directional motion up onto the filter bar container.
	p.Do(page.Command{Name: "focus_filter_bar"}, s)
	f = p.Facts(s)
	if f.Extra["filterBar"] != "true" || f.Extra["inFilterBar"] != "true" || f.Extra["hubFocus"] != "true" {
		t.Fatalf("container-focused Extra = %v", f.Extra)
	}
	if f.Extra["focused"] == "true" {
		t.Fatalf("list focused guard should be cleared while in filterBar: %v", f.Extra)
	}

	// Enter moves focus INSIDE the filter bar container.
	p.Do(page.Command{Name: "open"}, s)
	f = p.Facts(s)
	if f.Extra["filterInside"] != "true" || f.Extra["filterBar"] == "true" {
		t.Fatalf("after enter: Extra = %v, want filterInside", f.Extra)
	}
	if f.Guards["filterInside"] != "true" || f.Guards["inFilterBar"] != "true" || f.Guards["filterBarAbove"] != "" {
		t.Fatalf("after enter: Guards = %v", f.Guards)
	}

	// Step right with l to select "Unread", then Esc leaves back to outer container.
	p.Do(page.Command{Name: "filter_step", N: 1}, s)
	p.Do(page.Command{Name: "esc"}, s)
	f = p.Facts(s)
	if f.Extra["filterBar"] != "true" || f.Extra["filterInside"] == "true" {
		t.Fatalf("first esc must return to outer container: Extra = %v", f.Extra)
	}

	// Second Esc leaves the container back to the list.
	p.Do(page.Command{Name: "esc"}, s)
	f = p.Facts(s)
	if f.Extra["inFilterBar"] == "true" || f.Extra["focused"] != "true" {
		t.Fatalf("second esc must leave container back to list: Extra = %v", f.Extra)
	}

	// Re-enter filter bar, enter inside, step to Read (index 2), Enter applies and returns to list.
	p.Do(page.Command{Name: "focus_filter_bar"}, s)
	p.Do(page.Command{Name: "open"}, s)
	p.Do(page.Command{Name: "filter_step", N: 2}, s)
	p.Do(page.Command{Name: "open"}, s)
	if p.filter != showRead || p.inFilterBar() {
		t.Fatalf("filter = %s inFilterBar = %v, want read and false", p.filter.name(), p.inFilterBar())
	}

	// Opt-out setting disables directional container entry.
	s.records = append(s.records, rec("setting", "ui.dot_container_focus", props{"value": false}))
	if f := p.Facts(s); f.Extra["containerFocus"] == "true" {
		t.Fatalf("opt-out ui.dot_container_focus=false must clear containerFocus: %v", f.Extra)
	}
}

func TestPreviewDotBarContainerFocusContract(t *testing.T) {
	doc := rec("task", "t1", props{"body": "short body"})
	d1 := domain.DotSpec{Ref: domain.Ref{Kind: "pr", ID: "p1"}, Kind: "pr", Glyph: "⎇", Color: "pink", Status: "open", Label: "PR 1"}
	d2 := domain.DotSpec{Ref: domain.Ref{Kind: "document", ID: "d1"}, Kind: "document", Glyph: "▤", Color: "emerald", Label: "Doc 1"}
	s := data{records: []domain.Record{doc}, dots: []domain.DotSpec{d1, d2}}

	v := &Preview{page: &Page{}}
	v.Do(page.Show{Record: doc}, s)
	v.Do(page.Settle{W: 72, H: 18}, s)

	// Moving down at bottom of body lands on outer dot bar container (not directly into a child dot).
	eff := v.Do(page.Command{Name: "scroll", N: 1}, s)
	if !v.dotBar {
		t.Fatalf("expected outer container focus: dotBar=%v eff=%+v", v.dotBar, eff)
	}

	// Draw in container-focused state: outer chrome uses pal.Focus while unfocused dots stay non-Focus.
	scr := render.NewScreen(80, 20)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	v.Draw(page.Canvas{Screen: scr, Area: render.Rect{X: 2, Y: 1, W: 76, H: 18}, Palette: pal, Live: true}, s)
	foundOuterFocus := false
	for y := 1; y < 19; y++ {
		if cell := scr.CellAt(3, y); cell.Rune == '▌' && cell.FG == pal.Focus && cell.BG == pal.FocusBg {
			foundOuterFocus = true
			break
		}
	}
	if !foundOuterFocus {
		t.Fatal("expected pal.Focus outer highlight bar on container-focused Linked Items strip")
	}

	// Enter moves focus INSIDE the dot bar container.
	eff = v.Do(page.Command{Name: "open"}, s)
	if !v.dotBar || len(eff) == 0 || !reflect.DeepEqual(eff[0], page.Bound{Action: "dot.next"}) {
		t.Fatalf("enter on container-focused dot bar: eff=%+v", eff)
	}

	// Simulate dot focus now active in snapshot; h/l step inside.
	s.dot = d1
	expect(t, v.Do(page.Command{Name: "step_right"}, s), page.Bound{Action: "dot.next"})
	expect(t, v.Do(page.Command{Name: "step_left"}, s), page.Bound{Action: "dot.prev"})

	// First Esc leaves child navigation back to outer container (clears dot focus, keeps dotBar).
	eff = v.Do(page.Command{Name: "back"}, s)
	if !v.dotBar || len(eff) == 0 || !reflect.DeepEqual(eff[0], page.Bound{Action: "dot.clear"}) {
		t.Fatalf("first esc from inside dot bar: dotBar=%v eff=%+v", v.dotBar, eff)
	}

	// Second Esc leaves outer container back to modal body (does NOT close modal).
	s.dot = domain.DotSpec{}
	eff = v.Do(page.Command{Name: "back"}, s)
	if v.dotBar || len(eff) != 0 {
		t.Fatalf("second esc should leave container to body without closing: dotBar=%v eff=%+v", v.dotBar, eff)
	}

	// Third Esc closes the preview modal.
	expect(t, v.Do(page.Command{Name: "back"}, s), page.Close{})

	// Verify opt-out setting ui.dot_container_focus=false disables directional entry into dot bar.
	s.records = append(s.records, rec("setting", "ui.dot_container_focus", props{"value": false}))
	v.Do(page.Show{Record: doc}, s)
	v.Do(page.Settle{W: 72, H: 18}, s)
	v.Do(page.Command{Name: "scroll", N: 1}, s)
	if v.dotBar {
		t.Fatal("ui.dot_container_focus=false must disable directional container focus in Preview")
	}
}

func TestClickFilterChipAndListRow(t *testing.T) {
	s := data{records: []domain.Record{
		rec("summary_report", "r-unread", props{"read": false, "projectId": "p1", "taskId": "t1"}),
		rec("summary_report", "r-read", props{"read": true, "projectId": "p1", "taskId": "t1"}),
		rec("service", "svc-1", props{"status": "running", "url": "http://localhost:3000"}),
	}}
	full, _ := Specs()
	p := full.New()
	sc := render.NewScreen(110, 26)
	pal := render.DefaultPalette()
	p.Do(page.Settle{W: 110, H: 26}, s)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 110, H: 26}, Palette: pal, Live: true}, s)

	// Clicking row 2 selects svc-1 and keeps focus out of filter bar.
	var rowHit, tabHit, barHit render.HitZone
	for y := range 26 {
		for x := range 110 {
			hz, ok := sc.HitAt(x, y)
			if !ok {
				continue
			}
			if hz.Kind == "row" && hz.Index == 2 && rowHit.Kind == "" {
				rowHit = hz
			}
			if hz.Kind == "tab" && hz.ID == "services" && tabHit.Kind == "" {
				tabHit = hz
			}
			if hz.Kind == "region" && hz.ID == "filter" && barHit.Kind == "" {
				barHit = hz
			}
		}
	}
	if rowHit.Kind != "row" || tabHit.Kind != "tab" || barHit.Kind != "region" {
		t.Fatalf("missing hits: row=%+v tab=%+v bar=%+v", rowHit, tabHit, barHit)
	}
	p.Do(page.Click{Kind: barHit.Kind, ID: barHit.ID, Index: barHit.Index}, s)
	if p.Facts(s).Extra["inFilterBar"] != "true" {
		t.Fatal("clicking filter region should focus filter bar")
	}
	p.Do(page.Click{Kind: rowHit.Kind, ID: rowHit.ID, Index: rowHit.Index}, s)
	if f := p.Facts(s); f.Extra["inFilterBar"] == "true" || f.Cursor.At != 2 || f.Focused.ID != "svc-1" {
		t.Fatalf("after clicking row 2: %+v", f)
	}
	// Clicking Services filter chip switches filter and resets to svc-1 at index 0.
	p.Do(page.Click{Kind: tabHit.Kind, ID: tabHit.ID, Index: tabHit.Index}, s)
	if f := p.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "svc-1" {
		t.Fatalf("after clicking services chip: size=%d focused=%q", f.Cursor.Size, f.Focused.ID)
	}
}

func TestEmptyWorkspaceWelcomeQuickStartCards(t *testing.T) {
	empty := data{}
	full, _ := Specs()
	p := full.New()
	sc := render.NewScreen(110, 26)
	pal := render.DefaultPalette()
	p.Do(page.Settle{W: 110, H: 26}, empty)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 110, H: 26}, Palette: pal, Live: true}, empty)

	// Facts reports welcome mode at top-left card (col 0, top row).
	f := p.Facts(empty)
	if f.Extra["welcome"] != "true" || f.Extra["atTop"] != "true" || f.Extra["welcomeBottom"] == "true" || f.Extra["across"] != "0" {
		t.Fatalf("empty workspace Facts = %v", f.Extra)
	}

	// All four quick-start cards expose clickable action hit zones.
	hits := map[string]render.HitZone{}
	for y := range 26 {
		for x := range 110 {
			hz, ok := sc.HitAt(x, y)
			if ok && hz.Kind == "action" {
				hits[hz.ID] = hz
			}
		}
	}
	for _, id := range []string{"project", "agent", "task", "demo"} {
		if _, ok := hits[id]; !ok {
			t.Fatalf("missing welcome card hit zone %q; got %v", id, hits)
		}
	}

	// Keyboard navigation across the 2x2 grid + Enter activation.
	expect(t, do(p, empty, "open"), page.Bound{Action: "project.create"})
	p.Do(page.Command{Name: "welcome_step", N: 1}, empty)
	if got := p.Facts(empty).Extra["across"]; got != "1" {
		t.Fatalf("after right step across=%q, want 1", got)
	}
	expect(t, do(p, empty, "open"), page.Bound{Action: "pane.spawn"})
	p.Do(page.Command{Name: "welcome_row", N: 1}, empty)
	if f := p.Facts(empty); f.Extra["welcomeBottom"] != "true" || f.Extra["atTop"] == "true" {
		t.Fatalf("bottom row Facts = %v", f.Extra)
	} else if f.Guards["welcome"] != "true" || f.Guards["welcomeBottom"] != "true" {
		t.Fatalf("bottom row Guards = %v", f.Guards)
	}
	p.Do(page.Command{Name: "welcome_step", N: -1}, empty)
	expect(t, do(p, empty, "open"), page.Bound{Action: "task.create"})

	// Click on the demo card focuses it and returns the CLI quick-start status hint.
	eff := p.Do(page.Click{Kind: "action", ID: "demo"}, empty)
	if len(eff) != 1 {
		t.Fatalf("demo card click effects = %+v", eff)
	}
	st, ok := eff[0].(page.Status)
	if !ok || st.Text == "" {
		t.Fatalf("demo card click expected page.Status, got %+v", eff[0])
	}

	// Filtered-empty state on a populated workspace offers a clickable Show All pill.
	populated := data{records: []domain.Record{rec("task", "t1", nil)}}
	p2 := full.New()
	p2.Do(page.Click{Kind: "tab", ID: "services"}, populated)
	if f := p2.Facts(populated); f.Extra["welcome"] == "true" {
		t.Fatalf("populated workspace with empty Services filter must not show welcome: %v", f.Extra)
	}
	p2.Do(page.Click{Kind: "action", ID: "show_all"}, populated)
	if f := p2.Facts(populated); f.Cursor.Size != 1 || f.Focused.ID != "t1" {
		t.Fatalf("after show_all click: size=%d focused=%q", f.Cursor.Size, f.Focused.ID)
	}
}
