package messages

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type snap struct {
	page.Snapshot
	now  time.Time
	recs map[string]domain.Record
}

func (snap) Flag(_ string, fallback bool) bool { return fallback }

func (s snap) Now() time.Time             { return s.now }
func (s snap) PaneTitle(id string) string { return "Pane " + id }
func (s snap) Record(ref domain.Ref) (domain.Record, bool) {
	r, ok := s.recs[ref.ID]
	return r, ok
}

func TestMessagesDeclarativeDrawAndActions(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	m1 := domain.Record{Kind: "message", ID: "m1", CreatedAt: now.Add(-2 * time.Minute), Props: map[string]any{"paneId": "p1", "from": "Agent", "text": "Ready to release?", "state": domain.MessageWaiting}}
	m2 := domain.Record{Kind: "message", ID: "m2", CreatedAt: now.Add(-time.Minute), Props: map[string]any{"paneId": "p1", "from": "Other", "text": "Second line\n" + strings.Repeat("word ", 40), "state": domain.MessageWaiting}}
	s := snap{now: now, recs: map[string]domain.Record{"m1": m1, "m2": m2}}
	p := Spec(Options{PaneID: "p1", Pane: "Worker", Runs: "Goes to the agent", Messages: []domain.Record{m1, m2}, Unsent: "half", Opened: now.Add(-time.Second)}).New()
	p.Do(page.Settle{W: 90, H: 24}, s)

	sc, pal := render.NewScreen(90, 24), render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 90, H: 24}, Palette: pal, Live: true}, s)
	var b strings.Builder
	for y := range 24 {
		for x := range 90 {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	got := b.String()
	for _, want := range []string{"SEND OR WAIT", "2 messages are waiting for Worker", "Goes to the agent", "[x]", "Ready to release?", "Your unsent text stays: “half”"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	// Click checkbox on row 1 toggles check mark.
	hit, ok := sc.HitAt(4, 5)
	if !ok || hit.Scope != "modal" || hit.Kind != "message" || hit.Index != 1 || hit.Sub != 1 {
		t.Fatalf("checkbox hit = %+v (ok=%v)", hit, ok)
	}
	p.Do(page.Click{Kind: hit.Kind, ID: hit.ID, Index: hit.Index, Sub: hit.Sub}, s)
	fx := p.Do(page.Command{Name: "send"}, s)
	if len(fx) != 1 {
		t.Fatalf("send effects = %#v", fx)
	}
	res := fx[0].(page.Result).Value.(Send)
	if len(res.Messages) != 1 || res.Messages[0].ID != "m1" {
		t.Fatalf("expected only m1 checked after unchecking m2, got %+v", res.Messages)
	}
}

func TestMessageWithoutTextLeavesRoomForTheList(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	m := domain.Record{Kind: "message", ID: "m1", CreatedAt: now, Props: map[string]any{"paneId": "p1", "from": "Agent", "state": domain.MessageWaiting}}
	s := snap{now: now, recs: map[string]domain.Record{"m1": m}}
	p := Spec(Options{PaneID: "p1", Pane: "Worker", Messages: []domain.Record{m}}).New()
	if f := p.Facts(nil); f.Cursor.Size != 1 {
		t.Fatalf("without a snapshot: %+v", f)
	}
	for h := 10; h <= 24; h++ {
		p.Do(page.Settle{W: 90, H: h}, s)
		sc, pal := render.NewScreen(90, h), render.DefaultPalette()
		p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 90, H: h}, Palette: pal, Live: true}, s)
		if hit, ok := sc.HitAt(4, 4); !ok || hit.ID != "m1" {
			t.Errorf("height %d: the message is not listed", h)
		}
		if bg := sc.CellAt(4, 6).BG; bg != pal.Bg {
			t.Errorf("height %d: no box for the text", h)
		}
	}
}
