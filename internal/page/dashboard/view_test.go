package dashboard

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/mabuchii/internal/render"
)

type viewSnap struct {
	page.Snapshot
	flags map[string]bool
}

func (viewSnap) Now() time.Time { return time.Unix(1000, 0) }
func (s viewSnap) Flag(name string, fallback bool) bool {
	if v, ok := s.flags[name]; ok {
		return v
	}
	return fallback
}
func (viewSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func screenText(scr *render.Screen, w, h int) string {
	var b strings.Builder
	for y := range h {
		for x := range w {
			b.WriteRune(max(' ', scr.CellAt(x, y).Rune))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func findHits(scr *render.Screen, w, h int, kind string) map[string]bool {
	out := map[string]bool{}
	for y := range h {
		for x := range w {
			for _, z := range scr.HitsAt(x, y) {
				if z.Kind == kind {
					out[z.ID] = true
				}
			}
		}
	}
	return out
}

func sampleBoard() *board.Board {
	return &board.Board{
		Gauges: []board.Gauge{
			{Section: board.Agents, Filter: board.All, Figure: "2", Label: "need you", Detail: "1 agent · 1 decision", Tone: "amber", Share: 50},
		},
		Sections: []board.Section{
			{
				ID: board.Agents, Title: "Agent tasks", Tone: "teal", Filter: board.All, Add: "+ New agent", Unread: 1,
				Filters: []board.Filter{{ID: board.All, Label: "All", Count: 1}},
				Rows: []board.Row{{
					Record: domain.Record{Kind: "turn", ID: "trn-1"},
					Pane:   "pane-1",
					Title:  "Ship declarative dashboard",
					Status: "running",
					Tone:   "amber",
					Glyph:  "●",
					Unread: true,
					Share:  60,
					Count:  "3/5",
					Prompt: "implement view.json",
					Detail: "Working on inspector",
					Pills:  []board.Pill{{Text: "1 prompt", Tone: "violet"}},
					Body:   []board.Line{{Text: "Details", Tone: "teal", Head: true}, {Text: "Body content line"}},
					Dots:   []domain.DotSpec{{Ref: domain.Ref{Kind: "pr", ID: "pr-1"}, Kind: "pr", Glyph: "o", Label: "PR #42"}},
					Style:  render.DotRenderOptions{Style: domain.DotStyleBlocks, MaxDots: 8, FocusIdx: -1},
				}},
			},
			{
				ID: board.Tasks, Title: "Tasks", Tone: "emerald", Filter: board.All, Add: "+ Add a task",
				Filters: []board.Filter{{ID: board.All, Label: "All", Count: 0}},
				Empty:   "Nothing open",
			},
		},
	}
}

func TestDeclarativeHeaderAndLoadingState(t *testing.T) {
	p := newPage()
	p.view.W, p.view.H = 120, 30
	scr, pal := render.NewScreen(120, 30), render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 120, H: 30}, Palette: pal, Live: true}, viewSnap{})

	got := screenText(scr, 120, 30)
	for _, want := range []string{"◈ Dashboard", "Reading what is going on…", "Inspector"} {
		if !strings.Contains(got, want) {
			t.Errorf("loading frame missing %q:\n%s", want, got)
		}
	}
	doHits := findHits(scr, 120, 30, sheet.ZoneDo)
	if !doHits["noise"] || !doHits["inspector"] {
		t.Errorf("header dash_do hits = %v, want noise and inspector", doHits)
	}
}

func TestDeclarativeResponsiveLayoutsAndInspectorHits(t *testing.T) {
	cases := []struct {
		name     string
		w, h     int
		hidden   bool
		peek     bool
		wantInsp bool
	}{
		{"side", 160, 44, false, false, true},
		{"below", 120, 42, false, false, true},
		{"peek", 100, 28, false, true, true},
		{"full", 160, 44, true, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPage()
			p.view.W, p.view.H, p.view.Hidden, p.view.Peek = tc.w, tc.h, tc.hidden, tc.peek
			p.view.Search = "ship"
			p.view.Board = sampleBoard()
			p.view = p.view.Arranged()

			scr, pal := render.NewScreen(tc.w, tc.h), render.DefaultPalette()
			scr.BeginFrame(pal.Bg)
			p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: tc.w, H: tc.h}, Palette: pal, Live: true}, viewSnap{})

			got := screenText(scr, tc.w, tc.h)
			if !strings.Contains(got, "◈ Dashboard") || !strings.Contains(got, "/ship") {
				t.Errorf("missing header/search in %s:\n%s", tc.name, got)
			}
			cardHits := findHits(scr, tc.w, tc.h, sheet.ZoneCard)
			if !cardHits[board.Agents] || !cardHits[board.Tasks] {
				t.Errorf("missing section card hits in %s: %v", tc.name, cardHits)
			}
			inspHits := findHits(scr, tc.w, tc.h, sheet.ZoneInspector)
			if (len(inspHits) > 0) != tc.wantInsp {
				t.Errorf("%s: inspector hit present=%v, want %v", tc.name, len(inspHits) > 0, tc.wantInsp)
			}
			if tc.wantInsp {
				for _, want := range []string{"Ship declarative dashboard", "Open", "Prompt", "Mark read", "Retry", "Cancel"} {
					if !strings.Contains(got, want) {
						t.Errorf("%s: inspector missing %q:\n%s", tc.name, want, got)
					}
				}
				doHits := findHits(scr, tc.w, tc.h, sheet.ZoneDo)
				for _, cmd := range []string{"open", "prompt", "read", "retry", "cancel"} {
					if !doHits[cmd] {
						t.Errorf("%s: missing inspector dash_do hit %q (got %v)", tc.name, cmd, doHits)
					}
				}
			}
		})
	}
}
