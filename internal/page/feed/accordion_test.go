package feed

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/page/talk"
	"ofam.dev/mabuchii/internal/render"
)

func modalScreenText(scr *render.Screen, w, h int) string {
	var rows []string
	for y := range h {
		var row strings.Builder
		for x := range w {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			row.WriteRune(r)
		}
		rows = append(rows, strings.TrimRight(row.String(), " "))
	}
	return strings.Join(rows, "\n")
}

func TestModalAccordionToggleAndRowClick(t *testing.T) {
	now := time.Now()
	t1 := domain.Record{
		Kind:      "turn",
		ID:        "t1",
		CreatedAt: now.Add(-4 * time.Minute),
		Props: map[string]any{
			"paneId":             "p1",
			domain.TurnPhaseProp: domain.TurnPhaseStart,
			"prompt":             "Build the split continuation feature",
			"response":           "First progress update.",
			"status":             "done",
		},
	}
	t2 := domain.Record{
		Kind:      "turn",
		ID:        "t2",
		CreatedAt: now.Add(-2 * time.Minute),
		Props: map[string]any{
			"paneId":                  "p1",
			domain.TurnParentIDProp:   "t1",
			domain.TurnPhaseProp:      domain.TurnPhaseUpdate,
			domain.TurnReplyIndexProp: 1,
			"prompt":                  domain.FormatContinuedPrompt("Build the split continuation feature"),
			"response":                "Second progress update with details.",
			"status":                  "done",
		},
	}
	t3 := domain.Record{
		Kind:      "turn",
		ID:        "t3",
		CreatedAt: now.Add(-1 * time.Minute),
		Props: map[string]any{
			"paneId":                  "p1",
			domain.TurnParentIDProp:   "t1",
			domain.TurnPhaseProp:      domain.TurnPhaseEnd,
			domain.TurnReplyIndexProp: 2,
			"prompt":                  domain.FormatContinuedPrompt("Build the split continuation feature"),
			"response":                "Final answer ready.",
			"status":                  "done",
		},
	}
	snap := fakeSnap{
		records: map[string][]domain.Record{
			"pane": {{Kind: "pane", ID: "p1", Props: map[string]any{"title": "Worker Pane", "runStatus": "idle"}}},
			"turn": {t1, t2, t3},
		},
	}

	_, modalSpec := Specs(composer.New())
	card := modalSpec.New().(*Card)
	card.Do(page.Show{Record: t3}, snap)

	draw := func(s page.Snapshot) (*render.Screen, string) {
		scr := render.NewScreen(100, 32)
		pal := render.DefaultPalette()
		scr.BeginFrame(pal.Bg)
		card.Do(page.Settle{W: 100, H: 32}, s)
		card.Draw(page.Canvas{Screen: scr, Area: render.Rect{X: 0, Y: 0, W: 100, H: 32}, Palette: pal, Live: true}, s)
		return scr, modalScreenText(scr, 100, 32)
	}

	// Default Paged view renders CONTINUED badge pill, stripped prompt, and clickable Accordion toggle pill.
	scr, text := draw(snap)
	if !strings.Contains(text, "CONTINUED") || strings.Contains(text, domain.TurnContinuedPrefix) {
		t.Fatalf("expected CONTINUED badge without raw marker in Paged view:\n%s", text)
	}
	if !strings.Contains(text, talk.AccordionCollapsedGlyph+" Accordion") {
		t.Fatalf("expected clickable Accordion toggle pill in modal header:\n%s", text)
	}
	foundToggle := false
	for y := range 32 {
		for x := range 100 {
			for _, z := range scr.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "accordion_toggle" {
					foundToggle = true
				}
			}
		}
	}
	if !foundToggle {
		t.Fatalf("expected modal accordion_toggle hit zone:\n%s", text)
	}

	// Click toggle pill -> switches into Accordion Thread View with ▶ Update rows and final answer below.
	card.Do(page.Click{Kind: "accordion_toggle", ID: t3.ID}, snap)
	scr, text = draw(snap)
	if !strings.Contains(text, talk.AccordionExpandedGlyph+" Paged") {
		t.Fatalf("expected toggle pill to flip to Paged:\n%s", text)
	}
	if !strings.Contains(text, talk.AccordionCollapsedGlyph+" Update 1") ||
		!strings.Contains(text, talk.AccordionCollapsedGlyph+" Update 2") ||
		!strings.Contains(text, "Final answer ready.") {
		t.Fatalf("expected collapsed ▶ Update rows and final answer:\n%s", text)
	}

	foundRowHit := false
	for y := range 32 {
		for x := range 100 {
			for _, z := range scr.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "accordion" && z.ID == "t2" {
					foundRowHit = true
				}
			}
		}
	}
	if !foundRowHit {
		t.Fatalf("expected clickable modal accordion hit zone for t2:\n%s", text)
	}

	// Click Update 2 row -> expands Update 2 while Update 1 remains collapsed.
	card.Do(page.Click{Kind: "accordion", ID: "t2"}, snap)
	_, text = draw(snap)
	if !strings.Contains(text, talk.AccordionCollapsedGlyph+" Update 1") ||
		!strings.Contains(text, talk.AccordionExpandedGlyph+" Update 2") ||
		!strings.Contains(text, "Second progress update with details.") {
		t.Fatalf("expected Update 2 expanded after click:\n%s", text)
	}

	// Setting turns.thread_accordion_view=true enables Accordion view automatically on open.
	snapOn := fakeSnap{
		records: snap.records,
		flags:   map[string]bool{domain.TurnThreadAccordionSetting: true},
	}
	card.Do(page.Show{Record: t3}, snapOn)
	_, text = draw(snapOn)
	if !strings.Contains(text, talk.AccordionCollapsedGlyph+" Update 1") || !strings.Contains(text, talk.AccordionExpandedGlyph+" Paged") {
		t.Fatalf("expected setting turns.thread_accordion_view=true to open in Accordion view:\n%s", text)
	}
}
