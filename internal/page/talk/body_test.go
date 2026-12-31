package talk

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
)

func TestBodyRendersPromptAndResponseMarkdownWithDistinctLabelsAndIndent(t *testing.T) {
	now := time.Now()
	turn := domain.Record{
		Kind:      "turn",
		ID:        "turn-md-1",
		CreatedAt: now.Add(-5 * time.Minute),
		Props: map[string]any{
			"prompt":   "Check **bold prompt** and `code_sym`",
			"response": "Here is **bold reply**:\n- item one",
			"status":   "done",
		},
	}
	pal := render.DefaultPalette()
	lines := Body(Exchange{turn: turn}, Look{Now: now, Style: view.WithComponents}, 80, pal)

	scr := render.NewScreen(80, len(lines)+2)
	scr.BeginFrame(pal.Bg)
	for i, l := range lines {
		l.Draw(scr, 2, i, 76, pal.Cyan, pal)
	}
	var rendered []string
	for y := range len(lines) {
		var row strings.Builder
		for x := range 80 {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			row.WriteRune(r)
		}
		rendered = append(rendered, strings.TrimRight(row.String(), " "))
	}
	joined := strings.Join(rendered, "\n")

	// Distinct speaker pills at column 2 (x=2) with blank lines separating body.
	if len(lines) < 6 || lines[0].badge != " You " {
		t.Fatalf("expected distinct You badge header, got %+v", lines)
	}
	if lines[1].text != "" || lines[1].badge != "" || lines[1].md != nil {
		t.Fatalf("expected blank whitespace line after You label, got %+v", lines[1])
	}
	// Prompt rendered via markdown (no raw ** asterisks) and indented by bodyIndent.
	if strings.Contains(joined, "**bold prompt**") || !strings.Contains(joined, "bold prompt") {
		t.Fatalf("expected prompt rendered as markdown without raw **:\n%s", joined)
	}
	// Agent pill present with indented markdown response.
	foundAgent := false
	for i, l := range lines {
		if l.badge == " Agent " {
			foundAgent = true
			if i == 0 || lines[i-1].text != "" || lines[i-1].md != nil {
				t.Fatalf("expected blank whitespace line before Agent label")
			}
			if i+1 >= len(lines) || lines[i+1].text != "" || lines[i+1].md != nil {
				t.Fatalf("expected blank whitespace line after Agent label")
			}
		}
	}
	if !foundAgent {
		t.Fatalf("missing Agent badge pill:\n%s", joined)
	}
	if strings.Contains(joined, "**bold reply**") || !strings.Contains(joined, "bold reply") {
		t.Fatalf("expected agent response rendered as markdown:\n%s", joined)
	}
}

func TestCommandReceiptIsLiteralAndOnlyForSuccess(t *testing.T) {
	for _, status := range []string{"working", "failed", "done"} {
		turn := domain.Record{Kind: "turn", ID: "clear", Props: map[string]any{"prompt": "/clear", "status": status, "harness": "claude"}}
		lines := Body(Exchange{turn: turn}, Look{Now: time.Now(), Style: view.WithComponents}, 80, render.DefaultPalette())
		last := lines[len(lines)-1]
		if last.md != nil || strings.Contains(last.text, "*screen cleared*") != (status == "done") ||
			strings.Contains(last.text, "still working") != (status == "working") {
			t.Fatalf("%s: got %+v", status, last)
		}
	}
}
