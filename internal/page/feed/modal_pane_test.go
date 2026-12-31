package feed

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/render"
)

// A card opened on a pane shows the turns of that pane, never the pane as a turn without a prompt.
func TestCardOnAPaneShowsItsTurns(t *testing.T) {
	area := render.Rect{W: 110, H: 32}
	at := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	turn := func(id, pane, prompt, response string, after time.Duration) domain.Record {
		return domain.Record{ID: id, Kind: "turn", CreatedAt: at.Add(after), Props: map[string]any{
			"prompt": prompt, "response": response, "paneId": pane, "status": "done",
		}}
	}
	pane := domain.Record{ID: "pane-1", Kind: "pane", Props: map[string]any{"title": "Checkout"}}
	turns := []domain.Record{
		turn("tr-old", "pane-1", "Older question", "Older reply", 0),
		turn("tr-new", "pane-1", "Newest question", "Newest reply", time.Minute),
		turn("tr-other", "pane-2", "Foreign question", "Foreign reply", 2*time.Minute),
	}
	for _, tc := range []struct {
		name   string
		view   int
		turns  []domain.Record
		recent []string
		want   []string // in this order
		absent []string
	}{
		{"answer", viewSummary, turns, nil, []string{"Newest question", "Newest reply"}, []string{"Older question", "Foreign question"}},
		{"turns", viewTurns, turns, nil, []string{"Newest question", "Newest reply", "Older question", "Older reply"}, []string{"Foreign question"}},
		{"answer without turns", viewSummary, nil, []string{"$ make", "all done"}, []string{"RECENT TERMINAL", "$ make", "all done"}, nil},
		{"answer without turns or terminal", viewSummary, nil, nil, []string{"No turns yet — switch to 3 PTY"}, nil},
		{"turns without turns", viewTurns, nil, []string{"$ make"}, []string{"No turns yet — switch to 3 PTY"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeSnap{
				records:  map[string][]domain.Record{"pane": {pane}, "turn": tc.turns},
				recent:   map[string][]string{"pane-1": tc.recent},
				dotFocus: -1,
			}
			_, spec := Specs(composer.New())
			m := spec.New()
			m.Do(page.Show{Record: pane}, s)
			for range tc.view {
				m.Do(CycleView(), s)
			}
			m.Do(page.Settle{W: area.W, H: area.H}, s)
			scr := render.NewScreen(area.W, area.H)
			m.Draw(page.Canvas{Screen: scr, Area: area, Palette: render.DefaultPalette(), Live: true}, s)
			var rows []string
			for y := range area.H {
				rows = append(rows, renderFeedRow(scr, y))
			}
			body := strings.Join(rows, "\n")
			rest := body
			for _, want := range tc.want {
				_, after, ok := strings.Cut(rest, want)
				if !ok {
					t.Fatalf("%q is missing or out of order:\n%s", want, body)
				}
				rest = after
			}
			for _, bad := range append([]string{"(empty prompt)"}, tc.absent...) {
				if strings.Contains(body, bad) {
					t.Errorf("%q must not show:\n%s", bad, body)
				}
			}
		})
	}
}
