package topics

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

type snap struct {
	page.Snapshot
	records []domain.Record
	rels    []domain.Relation
	flags   map[string]bool
	now     time.Time
}

func (s snap) Epoch() int64                            { return 1 }
func (s snap) Version() int64                          { return 1 }
func (s snap) Now() time.Time                          { return s.now }
func (s snap) PaneTitle(id string) string              { return "Pane " + id }
func (s snap) PaneAlive(string) bool                   { return true }
func (s snap) Starred(r domain.Record) bool            { return r.BoolProp("starred") }
func (s snap) Style(string) (string, string)           { return "◈", "teal" }
func (s snap) FilterMode(string) domain.FilterModeSpec { return domain.FilterModeSpec{ID: "all"} }
func (s snap) Relations(edge string) []domain.Relation {
	if edge == "" {
		return s.rels
	}
	var out []domain.Relation
	for _, r := range s.rels {
		if r.Edge == edge {
			out = append(out, r)
		}
	}
	return out
}
func (s snap) Find(kind, _ string) []domain.Record {
	var out []domain.Record
	for _, r := range s.records {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}
func (s snap) Label(ref domain.Ref) string        { return ref.ID }
func (s snap) Latest(string, int) []domain.Record { return nil }
func (s snap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{}
}
func (s snap) Flag(k string, fallback bool) bool {
	if v, ok := s.flags[k]; ok {
		return v
	}
	return fallback
}
func (s snap) Current(ref domain.Ref) (domain.Record, bool) {
	for _, r := range s.records {
		if r.Ref() == ref {
			return r, true
		}
	}
	return domain.Record{}, false
}
func (s snap) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range s.records {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}
func (s snap) LivePanes() iter.Seq[domain.Record] { return slices.Values([]domain.Record(nil)) }

func plainText(sc *render.Screen) string {
	w, h := sc.Size()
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
	return b.String()
}

func TestPopulatedTopicsTreeContentAndResume(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	s := snap{
		now: now,
		records: []domain.Record{
			{Kind: "topic", ID: "top-1", Props: map[string]any{"title": "Architecture", "description": "Declarative views plan", "otherNames": "arch", "color": "cyan"}},
			{Kind: "topic", ID: "top-2", Props: map[string]any{"title": "Tags Page", "parentId": "top-1", "description": "Two-pane tag editor"}},
			{Kind: "pane", ID: "pane-1", Props: map[string]any{"title": "Worker"}},
			{Kind: "turn", ID: "turn-1", CreatedAt: now.Add(-5 * time.Minute), Props: map[string]any{"paneId": "pane-1", "prompt": "Migrate tags page", "response": "Done with golden parity"}},
		},
		rels: []domain.Relation{
			{From: domain.Ref{Kind: "turn", ID: "turn-1"}, Edge: domain.TopicEdge, To: domain.Ref{Kind: "topic", ID: "top-1"}},
		},
	}

	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 30}, s)
	pal := render.DefaultPalette()
	sc := render.NewScreen(120, 30)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 120, H: 30}, Palette: pal, Live: true}, s)
	txt := plainText(sc)

	for _, want := range []string{"Topics", "Architecture", "Tags Page", "ABOUT", "Declarative views plan", "Also", "arch", "Parts", "1 pane", "CONVERSATION", "1 of 1", "Migrate tags page"} {
		if !strings.Contains(txt, want) {
			t.Errorf("missing %q in rendered topics page:\n%s", want, txt)
		}
	}

	// Enter goes to content side; esc returns to topics side.
	p.Do(page.Command{Name: "open"}, s)
	if f := p.Facts(s); f.Extra["side"] != sideContent || f.Extra["stop"] != stopTalk {
		t.Fatalf("after open got facts extra=%+v", f.Extra)
	}

	// Keep/Resume preserves topic, side, stop, mine.
	p.Do(page.Command{Name: "mine"}, s)
	raw, err := json.Marshal(p.(page.Keeper).Keep(s))
	if err != nil {
		t.Fatal(err)
	}
	p2 := Spec().New()
	p2.Do(page.Settle{W: 120, H: 30}, s)
	p2.(page.Keeper).Resume(raw, s)
	if f := p2.Facts(s); f.Extra["side"] != sideContent || f.Focused.ID != "turn-1" {
		t.Fatalf("after Resume got side=%q focused=%q", f.Extra["side"], f.Focused.ID)
	}

	p2.Do(page.Command{Name: "topics"}, s)
	if f := p2.Facts(s); f.Extra["side"] != sideTopics || f.Focused.ID != "top-1" {
		t.Fatalf("after esc got side=%q focused=%q", f.Extra["side"], f.Focused.ID)
	}
}

func TestLongConversationStaysAboveTheEmptyLine(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	s := snap{
		now: now,
		records: []domain.Record{
			{Kind: "topic", ID: "top-1", Props: map[string]any{"title": "Architecture", "description": "Views"}},
			{Kind: "pane", ID: "pane-1", Props: map[string]any{"title": "Worker"}},
			{Kind: "turn", ID: "turn-1", CreatedAt: now, Props: map[string]any{"paneId": "pane-1", "prompt": "Go", "response": strings.Repeat("a line of the answer\n\n", 60)}},
		},
		rels: []domain.Relation{
			{From: domain.Ref{Kind: "turn", ID: "turn-1"}, Edge: domain.TopicEdge, To: domain.Ref{Kind: "topic", ID: "top-1"}},
		},
	}
	for _, w := range []int{120, 56} { // both sides, and the content alone
		p := Spec().New().(*Page)
		p.Do(page.Settle{W: w, H: 30}, s)
		p.Do(page.Command{Name: "open"}, s)
		p.Do(page.Settle{W: w, H: 30}, s)
		sc := render.NewScreen(w, 30)
		p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: 30}, Palette: render.DefaultPalette(), Live: true}, s)
		var talk render.HitZone
		for y := range 30 {
			if hz, ok := sc.HitAt(w-6, y); ok && hz.Kind == "stop" && hz.ID == stopTalk {
				talk = hz
			}
		}
		if _, rows := p.talkRoom(); talk.Rect.H != rows+1 { // the heading and the lines
			t.Errorf("width %d: the conversation takes %d lines, want %d", w, talk.Rect.H, rows+1)
		}
		if line := strings.Split(plainText(sc), "\n")[28]; strings.TrimSpace(line) != "" {
			t.Errorf("width %d: the line above the hint is not empty: %q", w, line)
		}
	}
}

func TestMinorModeGuardsEscAndColumnCommand(t *testing.T) {
	if Spec().KeysFirst {
		t.Fatal("topics Spec must not set KeysFirst")
	}
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	s := snap{
		now:     now,
		records: []domain.Record{{Kind: "topic", ID: "top-1", Props: map[string]any{"title": "Architecture"}}},
	}
	p := Spec().New().(*Page)
	p.Do(page.Settle{W: 120, H: 30}, s)

	f := p.Facts(s)
	if f.Guards["side"] != sideTopics || f.Extra["nestedNav"] != "" {
		t.Fatalf("topics side facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	p.Do(page.Command{Name: "inside"}, s)
	f = p.Facts(s)
	if f.Guards["side"] != sideContent || f.Extra["nestedNav"] != "true" {
		t.Fatalf("content side facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	p.Do(page.Command{Name: "column", N: -1}, s)
	if got := p.Facts(s).Guards["side"]; got != sideTopics {
		t.Fatalf("column -1 returned to %q, want %q", got, sideTopics)
	}
	p.Do(page.Command{Name: "inside"}, s)
	p.Do(page.Command{Name: "esc"}, s)
	if got := p.Facts(s).Guards["side"]; got != sideTopics {
		t.Fatalf("esc returned to %q, want %q", got, sideTopics)
	}
}
