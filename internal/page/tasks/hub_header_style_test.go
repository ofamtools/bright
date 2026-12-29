package tasks

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestHubHeaderSpacingAndNonDimStyling(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	s := newFakeSnap()
	s.records["task"] = []domain.Record{
		{
			Kind: "task", ID: "t1",
			Props: map[string]any{
				"title":    "Design Spacious Hub",
				"body":     "First detail line about typography and elevated cards.\nSecond detail line.",
				"status":   "in_progress",
				"priority": "p1",
				"level":    1,
			},
		},
	}
	s.records["lane"] = []domain.Record{
		{Kind: "lane", ID: "l1", Props: map[string]any{"title": "Lane One", "laneStatus": "running", "taskId": "t1"}},
	}

	scr := render.NewScreen(140, 36)
	pal := render.DefaultPalette()
	area := render.Rect{X: 0, Y: 0, W: 140, H: 36}
	p.Do(page.Settle{W: 140, H: 36}, s)
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: area, Palette: pal, Live: true}, s)

	// Extract lines of the right hub pane (starting past left split on row 2).
	hubX := 50
	for x := 10; x < 90; x++ {
		if scr.CellAt(x, 2).Rune == '│' {
			hubX = x + 1
			break
		}
	}
	lineText := func(y int) string {
		var b strings.Builder
		for x := hubX; x < 140; x++ {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		return strings.TrimSpace(b.String())
	}

	var rows []string
	for y := 0; y < 12; y++ {
		rows = append(rows, lineText(y))
	}
	titleRow := slices.IndexFunc(rows, func(l string) bool { return strings.Contains(l, "Design Spacious Hub") })
	detailRow := slices.IndexFunc(rows, func(l string) bool { return strings.Contains(l, "First detail line") })
	tabRow := slices.IndexFunc(rows, func(l string) bool { return strings.Contains(l, "Overview") && strings.Contains(l, "Lanes") })

	if titleRow < 0 || detailRow < 0 || tabRow < 0 {
		t.Fatalf("missing expected hub header rows (title=%d detail=%d tab=%d):\n%s", titleRow, detailRow, tabRow, strings.Join(rows, "\n"))
	}
	// 1. Blank whitespace row between Title and Details.
	if detailRow <= titleRow+1 || rows[titleRow+1] != "" {
		t.Errorf("expected blank whitespace row between title (%d) and details (%d):\n%s", titleRow, detailRow, strings.Join(rows, "\n"))
	}
	// 2. Blank whitespace row before Overview tabs.
	if tabRow <= detailRow+1 || rows[tabRow-1] != "" {
		t.Errorf("expected blank whitespace row before Overview tabs (tabRow=%d):\n%s", tabRow, strings.Join(rows, "\n"))
	}
	// 3. Details block uses elevated pal.Surface with accent rail ▎ and crisp pal.Text (not muted).
	foundRail := false
	for x := hubX; x < 140; x++ {
		c := scr.CellAt(x, detailRow)
		if c.Rune == '▎' {
			foundRail = true
			if c.BG != pal.Surface {
				t.Errorf("details rail BG = %v, want pal.Surface (%v)", c.BG, pal.Surface)
			}
			if c.FG == pal.Focus {
				t.Errorf("details rail must never use pal.Focus")
			}
		}
	}
	if !foundRail {
		t.Errorf("expected ▎ accent rail on details callout row %d: %q", detailRow, rows[detailRow])
	}
	// 4. Populated inactive tab "Lanes" uses crisp pal.Text (not pal.Muted / pal.TextDim).
	lanesCol := -1
	for x := hubX; x < 135; x++ {
		if scr.CellAt(x, tabRow).Rune == 'L' && scr.CellAt(x+1, tabRow).Rune == 'a' && scr.CellAt(x+2, tabRow).Rune == 'n' {
			lanesCol = x
			break
		}
	}
	if lanesCol < 0 {
		t.Fatalf("could not find Lanes tab on row %d: %q", tabRow, rows[tabRow])
	}
	if fg := scr.CellAt(lanesCol, tabRow).FG; fg != pal.Text {
		t.Errorf("populated inactive tab Lanes FG = %v, want pal.Text (%v) instead of dimmed", fg, pal.Text)
	}
}
