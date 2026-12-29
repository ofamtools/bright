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

// The whole frame of an opened card stands on Surface, and its status badge has the colour of the status.
func TestCardFrameStandsOnSurfaceAndStatusKeepsItsColour(t *testing.T) {
	pal, area := render.DefaultPalette(), render.Rect{X: 2, Y: 1, W: 120, H: 32}
	for _, status := range []string{"exited", "cancelled", "done", "failed", "parked", "needs_input"} {
		t.Run(status, func(t *testing.T) {
			rec := domain.Record{
				ID: "tr-1", Kind: "turn", CreatedAt: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
				Props: map[string]any{"prompt": "Ask", "response": "Answer", "status": status, "starStatus": "starred"},
			}
			s := fakeSnap{records: map[string][]domain.Record{"turn": {rec}}, dotFocus: -1}
			_, spec := Specs(composer.New())
			m := spec.New()
			m.Do(page.Show{Record: rec}, s)
			m.Do(page.Settle{W: area.W, H: area.H}, s)
			scr := render.NewScreen(area.W+4, area.H+2)
			m.Draw(page.Canvas{Screen: scr, Area: area, Palette: pal, Live: true}, s)

			badge := " " + strings.ToUpper(status) + " "
			header, right, bottom := area.Y+1, area.X+area.W, area.Y+area.H
			var line []rune
			for x := area.X; x < right; x++ {
				line = append(line, scr.CellAt(x, header).Rune)
			}
			before, _, ok := strings.Cut(string(line), badge)
			if !ok {
				t.Fatalf("no badge %q in header %q", badge, string(line))
			}
			from := area.X + len([]rune(before))
			to := from + len([]rune(badge))
			for x := from; x < to; x++ {
				if got, want := scr.CellAt(x, header).BG, pal.SemanticColor(status); got != want {
					t.Fatalf("badge cell %d has background %v, want %v", x, got, want)
				}
			}

			surface := func(x, y int) {
				t.Helper()
				if c := scr.CellAt(x, y); c.BG != pal.Surface {
					t.Errorf("cell %d,%d (%q) has background %v, want Surface %v", x, y, c.Rune, c.BG, pal.Surface)
				}
			}
			for y := area.Y; y < bottom; y++ { // the borders and the focus bar
				surface(area.X, y)
				surface(area.X+1, y)
				surface(right-1, y)
			}
			for x := area.X; x < right; x++ { // the borders, the header, the divider and the footer
				for _, y := range []int{area.Y, header + 2, bottom - 2, bottom - 1} {
					surface(x, y)
				}
				if x < from || x >= to {
					surface(x, header)
				}
			}
			if c := scr.CellAt(area.X, header); c.Rune != '▌' || c.FG != pal.Focus {
				t.Errorf("focus bar = %q in %v", c.Rune, c.FG)
			}
		})
	}
}

func TestCardModalSummaryRendersStyledYouAgentPillsMarkdownAndScrolls(t *testing.T) {
	pal, area := render.DefaultPalette(), render.Rect{X: 2, Y: 1, W: 110, H: 24}
	resp := "**Shipped in `v0.3.237`**\n\n### All 4 bugs fixed\n- **Dictation:** preserves text\n"
	for i := 0; i < 20; i++ {
		resp += "- Extra detail line to verify vertical scrolling inside 1 Answer\n"
	}
	rec := domain.Record{
		ID: "tr-md", Kind: "turn", CreatedAt: time.Date(2026, 12, 29, 17, 0, 0, 0, time.UTC),
		Props: map[string]any{
			"prompt":   "looks good on by pane, looks like shit in modal",
			"response": resp,
			"status":   "done",
		},
	}
	s := fakeSnap{records: map[string][]domain.Record{"turn": {rec}}, dotFocus: -1}
	_, spec := Specs(composer.New())
	m := spec.New()
	m.Do(page.Show{Record: rec}, s)
	m.Do(page.Settle{W: area.W, H: area.H}, s)
	scr := render.NewScreen(area.W+4, area.H+2)
	m.Draw(page.Canvas{Screen: scr, Area: area, Palette: pal, Live: true}, s)

	// Extract full rendered text and verify You (Cyan pill) + Agent (Emerald pill) + styled Markdown (no raw `**` or `[You]`).
	var lines []string
	foundYouPill, foundAgentPill := false, false
	for y := area.Y; y < area.Y+area.H; y++ {
		var row []rune
		for x := area.X; x < area.X+area.W; x++ {
			c := scr.CellAt(x, y)
			row = append(row, c.Rune)
			if c.BG == pal.Cyan && c.Rune == 'Y' {
				foundYouPill = true
			}
			if c.BG == pal.Emerald && c.Rune == 'A' {
				foundAgentPill = true
			}
		}
		lines = append(lines, string(row))
	}
	body := strings.Join(lines, "\n")
	if !foundYouPill || !foundAgentPill {
		t.Fatalf("expected colored You (cyan) and Agent (emerald) pills in 1 Answer modal:\n%s", body)
	}
	if strings.Contains(body, "[You]") || strings.Contains(body, "**Shipped") || strings.Contains(body, "### All 4") {
		t.Fatalf("expected styled Markdown without raw [You]/markdown syntax:\n%s", body)
	}
	if !strings.Contains(body, "All 4 bugs fixed") {
		t.Fatalf("expected heading text in 1 Answer modal:\n%s", body)
	}

	// Verify j / down scrolls 1 Answer view smoothly.
	m.Do(page.Command{Name: "down"}, s)
	m.Do(page.Command{Name: "down"}, s)
	m.Do(page.Settle{W: area.W, H: area.H}, s)
	scr2 := render.NewScreen(area.W+4, area.H+2)
	m.Draw(page.Canvas{Screen: scr2, Area: area, Palette: pal, Live: true}, s)
	var after []string
	for y := area.Y; y < area.Y+area.H; y++ {
		var row []rune
		for x := area.X; x < area.X+area.W; x++ {
			row = append(row, scr2.CellAt(x, y).Rune)
		}
		after = append(after, string(row))
	}
	if strings.Join(after, "\n") == body {
		t.Fatal("expected j/down to scroll 1 Answer modal content")
	}
}
