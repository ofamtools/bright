package bypane

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func drawWithTerm(p page.Page, s page.Snapshot, w, h int) (string, []page.Terminal) {
	p.Do(page.Settle{W: w, H: h}, s)
	scr := render.NewScreen(w, h)
	var terms []page.Terminal
	p.Draw(page.Canvas{
		Screen:   scr,
		Area:     render.Rect{W: w, H: h},
		Palette:  render.DefaultPalette(),
		Live:     true,
		Terminal: func(t page.Terminal) { terms = append(terms, t) },
	}, s)
	var out strings.Builder
	for y := range h {
		for x := range w {
			if c := scr.CellAt(x, y); c.Rune != 0 {
				out.WriteRune(c.Rune)
			} else {
				out.WriteByte(' ')
			}
		}
		out.WriteByte('\n')
	}
	return out.String(), terms
}

func TestTerminalDrawerToggleAttachZoomAndOptOut(t *testing.T) {
	d := &data{recs: map[string][]domain.Record{}, reads: new(int)}
	d.pane("pane-1", "Alpha", "running")
	d.pane("pane-2", "Beta", "idle")
	d.add("pane", "pane-closed", -2*time.Minute, map[string]any{"title": "Old", "runStatus": "exited"})
	d.add("turn", "turn-old", -2*time.Minute, map[string]any{"paneId": "pane-closed", "prompt": "Hi", "response": "Done"})

	p := Spec().New()
	_, terms := drawWithTerm(p, d, 132, 40)
	if len(terms) != 0 {
		t.Fatalf("drawer should be closed initially, got %+v", terms)
	}

	// Open drawer with v -> focuses terminal and requests live pane-1 viewport.
	p.Do(ToggleDrawer(), d)
	scr, terms := drawWithTerm(p, d, 132, 40)
	if len(terms) != 1 || terms[0].Pane != "pane-1" || !terms[0].Focused || terms[0].Area.H < 4 {
		t.Fatalf("expected focused terminal viewport for pane-1, got %+v", terms)
	}
	if f := p.Facts(d); f.Extra["side"] != sideTerminal || f.Extra["drawer"] != "open" {
		t.Fatalf("facts after toggle = %+v", f.Extra)
	}
	if !strings.Contains(scr, "TERMINAL · Alpha") {
		t.Fatalf("drawer header missing:\n%s", scr)
	}

	// enter inside drawer attaches in-place (OnAgents: false).
	effects := p.Do(page.Command{Name: "open"}, d)
	if !slices.ContainsFunc(effects, func(e page.Effect) bool {
		a, ok := e.(page.Attach)
		return ok && a.Pane == "pane-1" && !a.OnAgents
	}) {
		t.Fatalf("enter in drawer should attach in-place, got %+v", effects)
	}

	// z zooms drawer to full right-column height.
	p.Do(Zoom(), d)
	_, zoomed := drawWithTerm(p, d, 132, 40)
	if len(zoomed) != 1 || zoomed[0].Area.H <= terms[0].Area.H {
		t.Fatalf("zoomed terminal height %+v should exceed split %+v", zoomed, terms)
	}

	// esc returns focus to panes while keeping drawer open; choosing pane-2 updates drawer pane.
	p.Do(page.Command{Name: "panes"}, d)
	p.Do(page.Select{Index: 2}, d)
	_, switched := drawWithTerm(p, d, 132, 40)
	if len(switched) != 1 || switched[0].Pane != "pane-2" || switched[0].Focused {
		t.Fatalf("switching pane should update unfocused drawer to pane-2, got %+v", switched)
	}

	// Closed pane renders notice instead of requesting a live terminal.
	p.Do(page.Select{Index: 3}, d)
	scrClosed, closedTerms := drawWithTerm(p, d, 132, 40)
	if len(closedTerms) != 0 || !strings.Contains(scrClosed, "This pane is closed") {
		t.Fatalf("closed pane drawer got terms=%+v screen:\n%s", closedTerms, scrClosed)
	}

	// Opt-out setting disables drawer cleanly.
	d.unset = domain.ByPaneTerminalDrawerSetting
	p.Do(page.Settle{W: 132, H: 40}, d)
	if f := p.Facts(d); f.Extra["drawer"] != "" || f.Extra["side"] == sideTerminal {
		t.Fatalf("opt-out should close drawer, facts=%+v", f.Extra)
	}
}

// With the terminal over the whole right side, the open topic and the focus wait for it to go.
func TestZoomingTheDrawerKeepsTheOpenTopic(t *testing.T) {
	d := talkShop()
	p := open(d, 132, 44)
	p.readTopic("topi-form")
	p.Do(ToggleDrawer(), d)
	p.Do(Zoom(), d)
	drawWithTerm(p, d, 132, 44)
	if p.topic != "topi-form" || p.chip != "topi-form" {
		t.Fatalf("topic %q, chip %q", p.topic, p.chip)
	}
	p.Do(Zoom(), d)
	if scr, _ := drawWithTerm(p, d, 132, 44); !strings.Contains(scr, "▾ ◈ Checkout form") {
		t.Fatalf("the topic is not open any more:\n%s", scr)
	}
}
