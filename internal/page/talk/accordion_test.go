package talk

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
)

func renderTalkLines(lines []Line, w int, pal render.Palette) string {
	scr := render.NewScreen(w, max(1, len(lines)+1))
	scr.BeginFrame(pal.Bg)
	for i, l := range lines {
		l.Draw(scr, 2, i, w-4, pal.Cyan, pal)
	}
	var rows []string
	for y := range len(lines) {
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

func TestBodyRendersContinuedHighlightPillAndStripsMarker(t *testing.T) {
	now := time.Now()
	child := domain.Record{
		Kind:      "turn",
		ID:        "t-child-2",
		CreatedAt: now.Add(-1 * time.Minute),
		Props: map[string]any{
			domain.TurnParentIDProp:   "t-root",
			domain.TurnPhaseProp:      domain.TurnPhaseEnd,
			domain.TurnReplyIndexProp: 2,
			"prompt":                  domain.FormatContinuedPrompt("Fix the build pipeline"),
			"response":                "All checks are green.",
			"status":                  "done",
		},
	}
	pal := render.DefaultPalette()
	lines := Body(Exchange{turn: child}, Look{Now: now, Style: view.WithComponents}, 80, pal)
	out := renderTalkLines(lines, 80, pal)

	if strings.Contains(out, domain.TurnContinuedPrefix) {
		t.Fatalf("expected raw ==CONTINUED== marker stripped from body:\n%s", out)
	}
	if !strings.Contains(out, "CONTINUED") {
		t.Fatalf("expected highlighted CONTINUED badge pill:\n%s", out)
	}
	if !strings.Contains(out, "end") {
		t.Fatalf("expected end phase badge:\n%s", out)
	}
	if !strings.Contains(out, "Fix the build pipeline") || !strings.Contains(out, "All checks are green.") {
		t.Fatalf("expected stripped prompt and response:\n%s", out)
	}
}

func TestAccordionBodyCollapsesIntermediatesAndExpandsOnToggle(t *testing.T) {
	now := time.Now()
	root := domain.Record{
		Kind:      "turn",
		ID:        "t-root",
		CreatedAt: now.Add(-5 * time.Minute),
		Props: map[string]any{
			domain.TurnPhaseProp: domain.TurnPhaseStart,
			"prompt":             "Refactor the turn renderer",
			"response":           "Scanning files first.",
			"status":             "done",
		},
	}
	mid := domain.Record{
		Kind:      "turn",
		ID:        "t-mid",
		CreatedAt: now.Add(-3 * time.Minute),
		Props: map[string]any{
			domain.TurnParentIDProp:   "t-root",
			domain.TurnPhaseProp:      domain.TurnPhaseUpdate,
			domain.TurnReplyIndexProp: 1,
			"prompt":                  domain.FormatContinuedPrompt("Refactor the turn renderer"),
			"response":                "Running targeted tests now.",
			"status":                  "done",
		},
	}
	end := domain.Record{
		Kind:      "turn",
		ID:        "t-end",
		CreatedAt: now.Add(-1 * time.Minute),
		Props: map[string]any{
			domain.TurnParentIDProp:   "t-root",
			domain.TurnPhaseProp:      domain.TurnPhaseEnd,
			domain.TurnReplyIndexProp: 2,
			"prompt":                  domain.FormatContinuedPrompt("Refactor the turn renderer"),
			"response":                "All 42 tests passed.",
			"status":                  "done",
		},
	}
	chain := []Exchange{{turn: root}, {turn: mid}, {turn: end}}
	pal := render.DefaultPalette()

	collapsed := AccordionBody(chain, nil, Look{Now: now, Style: view.WithComponents}, 84, pal)
	outCollapsed := renderTalkLines(collapsed, 84, pal)
	if strings.Count(outCollapsed, "Refactor the turn renderer") != 1 {
		t.Fatalf("expected original prompt rendered once:\n%s", outCollapsed)
	}
	if strings.Contains(outCollapsed, domain.TurnContinuedPrefix) {
		t.Fatalf("expected no ==CONTINUED== text in accordion view:\n%s", outCollapsed)
	}
	if !strings.Contains(outCollapsed, AccordionCollapsedGlyph+" Update 1") || !strings.Contains(outCollapsed, AccordionCollapsedGlyph+" Update 2") {
		t.Fatalf("expected collapsed ▶ Update headers:\n%s", outCollapsed)
	}
	if !strings.Contains(outCollapsed, "All 42 tests passed.") {
		t.Fatalf("expected final turn_end response expanded below accordions:\n%s", outCollapsed)
	}

	var hitIDs []string
	for _, l := range collapsed {
		if kind, id := l.Hit(); kind == "accordion" {
			hitIDs = append(hitIDs, id)
		}
	}
	if strings.Join(hitIDs, ",") != "t-root,t-mid" {
		t.Fatalf("accordion hit IDs = %v, want [t-root t-mid]", hitIDs)
	}

	expanded := AccordionBody(chain, map[string]bool{"t-mid": true}, Look{Now: now, Style: view.WithComponents}, 84, pal)
	outExpanded := renderTalkLines(expanded, 84, pal)
	if !strings.Contains(outExpanded, AccordionCollapsedGlyph+" Update 1") {
		t.Fatalf("expected Update 1 to stay collapsed:\n%s", outExpanded)
	}
	if !strings.Contains(outExpanded, AccordionExpandedGlyph+" Update 2") {
		t.Fatalf("expected Update 2 expanded with ▼ header:\n%s", outExpanded)
	}
	if !strings.Contains(outExpanded, "Running tests") && !strings.Contains(outExpanded, "Running targeted tests now.") {
		t.Fatalf("expected expanded Update 2 body rendered:\n%s", outExpanded)
	}
}
