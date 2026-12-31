package agenttasks

import (
	"encoding/json"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

var now = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

type snap struct {
	page.Snapshot
	records []domain.Record
	search  string
	version int64
}

func (s snap) Epoch() int64                                { return 0 }
func (s snap) Version() int64                              { return s.version }
func (s snap) Now() time.Time                              { return now }
func (s snap) Search() string                              { return s.search }
func (s snap) PaneTitle(id string) string                  { return "Pane " + id }
func (s snap) Starred(r domain.Record) bool                { return r.BoolProp("starred") }
func (s snap) Flag(_ string, fallback bool) bool           { return fallback }
func (s snap) FilterMode(string) domain.FilterModeSpec     { return domain.ResolveFilterMode(nil, "") }
func (s snap) ProjectMark(domain.Record) page.ProjectMark  { return page.ProjectMark{} }
func (s snap) Records(kind string) iter.Seq[domain.Record] { return s.of(kind) }
func (s snap) Current(ref domain.Ref) (domain.Record, bool) {
	if ref.Kind == "pane" && ref.ID == "a" {
		return domain.Record{Kind: "pane", ID: "a"}, true
	}
	return domain.Record{}, false
}

func (s snap) of(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range s.records {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}

const prompt = "Good morning. Please keep the sidebar open. Thank you."

func tasksSnap() snap {
	rec := func(id, status, request string, hour int, props map[string]any) domain.Record {
		at := time.Date(2026, 12, 30, hour, 0, 0, 0, time.UTC).Format(time.RFC3339)
		all := map[string]any{"title": id, "request": request, "agentStatus": status, "paneId": "a", "lastTurnId": "turn-" + id,
			"evidence": []domain.AgentTaskEvidence{domain.NewAgentTaskEvidence("turn-"+id, "a", at, prompt, "", "keep the sidebar open")},
			"updates": []domain.AgentTaskUpdate{
				{At: at, TurnID: "turn-" + id, PaneID: "a", Status: domain.AgentTaskWorking, Summary: "Began with " + id},
				{At: at, TurnID: "later-" + id, PaneID: "a", Status: domain.AgentTaskStatus(status), Summary: "Went on with " + id},
			}}
		for k, v := range props {
			all[k] = v
		}
		return domain.Record{Kind: recordKind, ID: id, Props: all}
	}
	return snap{version: 1, records: []domain.Record{
		rec("side", "handed_in", "Sidebar stays open", 11, map[string]any{"unread": true}),
		rec("keys", "working", "Fewer keys", 10, map[string]any{"starred": true}),
		rec("ask", "needs_you", "Pick a colour", 9, nil),
		rec("old", "done", "Older thing", 8, nil),
		rec("gone", "working", "Archived thing", 7, map[string]any{"archived": true}),
	}}
}

func open(s snap, w, h int) *Page {
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: w, H: h}, s)
	return p
}

func draw(p *Page, s snap, w, h int) (*render.Screen, render.Palette, string) {
	pal := render.DefaultPalette()
	sc := render.NewScreen(w, h)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	var b strings.Builder
	for y := range h {
		for x := range w {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return sc, pal, b.String()
}

func ids(p *Page, s snap) (out []string) {
	for _, t := range p.read(s) {
		out = append(out, t.id())
	}
	return out
}

func TestRequestsAreTheListAndTheRestIsNested(t *testing.T) {
	s := tasksSnap()
	p := open(s, 150, 40)
	sc, pal, text := draw(p, s, 150, 40)
	for _, want := range []string{"Fewer keys", "Pick a colour", "1 prompt", "CONTEXT & EVIDENCE", "Good morning.", "AGENT STATUS UPDATES", "handed in", "Began with side", "Went on with side", "Pane a"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
	if n := strings.Count(text, "Sidebar stays open"); n != 1 {
		t.Errorf("the request stands there %d times, want only in the list:\n%s", n, text)
	}
	context, updates := strings.Index(text, "CONTEXT & EVIDENCE"), strings.Index(text, "AGENT STATUS UPDATES")
	if context < 0 || updates < context || strings.Index(text, "is what the agent said last") > strings.Index(text, "Began with side") {
		t.Errorf("the order is wrong:\n%s", text)
	}

	bright, dim := 0, 0
	for y, row := range strings.Split(text, "\n") {
		runes := []rune(row)
		for x := range runes {
			if strings.HasPrefix(string(runes[x:]), "Good") && sc.CellAt(x, y).FG == pal.Muted {
				dim++
			}
			if strings.HasPrefix(string(runes[x:]), "keep") && sc.CellAt(x, y).FG == pal.Text {
				bright++
			}
		}
	}
	if bright != 1 || dim != 1 {
		t.Errorf("only the words of the request should be bright: %d bright, %d dim", bright, dim)
	}
}

func TestACutRequestIsWholeAboveTheDetail(t *testing.T) {
	s := tasksSnap()
	s.records[0].Props["request"] = strings.Repeat("many words ", 12) + "and the end"
	_, _, text := draw(open(s, 150, 40), s, 150, 40)
	if !strings.Contains(text, "and the end") {
		t.Errorf("the end of the request is nowhere:\n%s", text)
	}
}

func TestFiltersSortAndSearch(t *testing.T) {
	s := tasksSnap()
	p := open(s, 120, 40)
	for filter, want := range map[string][]string{
		filterAll: {"side", "keys", "ask", "old"}, filterActive: {"keys"}, filterNeeds: {"ask"}, filterReview: {"side"},
		filterDone: {"old"}, filterUnread: {"side"}, filterStar: {"keys"},
	} {
		p.Do(page.Click{Kind: zoneFilter, ID: filter}, s)
		if got := ids(p, s); !slices.Equal(got, want) {
			t.Errorf("filter %s: %v, want %v", filter, got, want)
		}
	}
	p.Do(page.Click{Kind: zoneFilter, ID: filterAll}, s)
	p.Do(page.Command{Name: "sort"}, s)
	if got := ids(p, s); !slices.Equal(got, []string{"ask", "keys", "side", "old"}) {
		t.Errorf("by status: %v", got)
	}
	for search, want := range map[string][]string{"Fewer": {"keys"}, "Went on with old": {"old"}, "Good morning": {"ask", "keys", "side", "old"}} {
		s.search = search
		if got := ids(p, s); !slices.Equal(got, want) {
			t.Errorf("search %q: %v, want %v", search, got, want)
		}
	}
}

func TestTheCursorGoesThroughWhatIsNested(t *testing.T) {
	s := tasksSnap()
	p := open(s, 120, 40)
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Column{Step: 1}, s)
	p.Do(page.Column{Step: 1}, s)
	p.Do(page.Select{Index: 1}, s)
	if f := p.Facts(s); f.Focused.ID != "keys" || f.Extra["side"] != "updates" || f.Cursor.At != 1 || f.Cursor.Size != 2 {
		t.Fatalf("facts %+v", f)
	}
	if got := p.Do(page.Command{Name: "open_turn"}, s); len(got) != 1 || got[0].(page.Open).Ref.ID != "later-keys" {
		t.Errorf("open turn: %+v", got)
	}
	p.Do(page.Click{Kind: zoneFilter, ID: filterDone}, s)
	p.Do(page.Reveal{Record: s.records[2]}, s)
	if f := p.Facts(s); f.Focused.ID != "ask" || f.Extra["filter"] != filterAll {
		t.Errorf("a record that a filter hides is not shown: %+v", f)
	}
}

func TestWhatTheButtonsDo(t *testing.T) {
	s := tasksSnap()
	p := open(s, 120, 40)
	do := func(name string) page.Effect {
		t.Helper()
		got := p.Do(page.Click{Kind: zoneDo, ID: name}, s)
		if len(got) == 0 {
			t.Fatalf("%s does nothing", name)
		}
		return got[0]
	}
	if e, ok := do("reply").(page.Reply); !ok || e.Record.ID != "a" {
		t.Errorf("reply: %+v", e)
	}
	if e, ok := do("read").(page.Patch); !ok || e.Ref.ID != "side" || e.Props["unread"] != false {
		t.Errorf("read: %+v", e)
	}
	if e, ok := do("edit").(page.Form); !ok || e.Record.ID != "side" {
		t.Errorf("edit: %+v", e)
	}
	if e, ok := do("open_pane").(page.Open); !ok || e.Ref.ID != "a" {
		t.Errorf("open pane: %+v", e)
	}
	for name, action := range map[string]string{"create": "record.create", "delete": "record.delete", "star": "record.toggle_star"} {
		if e, ok := do(name).(page.Bound); !ok || e.Action != action || e.Args["kind"] != recordKind {
			t.Errorf("%s: %+v", name, e)
		}
	}
}

func TestItComesBackAsItWas(t *testing.T) {
	s := tasksSnap()
	p := open(s, 120, 40)
	p.Do(page.Command{Name: "filter", Arg: filterDone}, s)
	p.Do(page.Command{Name: "sort"}, s)
	p.Facts(s)
	raw, err := json.Marshal(p.Keep(s))
	if err != nil {
		t.Fatal(err)
	}
	back := open(s, 120, 40)
	back.Resume(raw, s)
	if f := back.Facts(s); f.Focused.ID != "old" || f.Extra["filter"] != filterDone || f.Extra["sort"] != sortStatus {
		t.Errorf("facts %+v", f)
	}
}

type flagSnap struct {
	snap
	viewAutoRead bool
}

func (f flagSnap) Flag(name string, fallback bool) bool {
	if name == domain.ViewAutoReadSetting {
		return f.viewAutoRead
	}
	return f.snap.Flag(name, fallback)
}

func TestAgentTasksOpenAutoMarksReadAndOptOut(t *testing.T) {
	s := flagSnap{snap: tasksSnap(), viewAutoRead: true}
	p := open(s.snap, 120, 40)

	hasReadPatch := func(effs []page.Effect) bool {
		for _, e := range effs {
			if pt, ok := e.(page.Patch); ok && pt.Ref == (domain.Ref{Kind: recordKind, ID: "side"}) && pt.Props["unread"] == false {
				return true
			}
		}
		return false
	}

	if eff := p.Do(page.Command{Name: "open"}, s); !hasReadPatch(eff) {
		t.Fatalf("open on unread agent_task should mark unread=false, got %#v", eff)
	}
	if eff := p.Do(page.Click{Kind: zoneCard, ID: "side", Double: true}, s); !hasReadPatch(eff) {
		t.Fatalf("double-click on unread agent_task should mark unread=false, got %#v", eff)
	}

	s.viewAutoRead = false
	if eff := p.Do(page.Command{Name: "open"}, s); hasReadPatch(eff) {
		t.Fatalf("ui.view_auto_read=false must not emit read patch, got %#v", eff)
	}
}
