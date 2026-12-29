package notice

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/render"
)

func TestTextHeightAndDraw(t *testing.T) {
	if got := Text("   ", ToneRose); got != "" {
		t.Fatalf("empty msg text = %q, want empty", got)
	}
	if Height("") != 0 || Height("Editing an empty record") != 1 {
		t.Fatalf("unexpected Height values")
	}
	if got := Text("Editing an empty record", ToneRose); !strings.Contains(got, "⚠") || !strings.Contains(got, "Editing an empty record") {
		t.Fatalf("rose text = %q", got)
	}
	if got := Text("Pre-set from active filter: project", ToneAmber); !strings.Contains(got, "✦") {
		t.Fatalf("amber text = %q", got)
	}

	sc := render.NewScreen(60, 5)
	pal := render.DefaultPalette()
	if next := Draw(sc, 1, 1, 50, "", ToneRose, pal); next != 1 {
		t.Fatalf("empty Draw returned y=%d, want 1", next)
	}
	if next := Draw(sc, 1, 1, 50, "Editing an empty record", ToneRose, pal); next != 2 {
		t.Fatalf("rose Draw returned y=%d, want 2", next)
	}
	var line strings.Builder
	for x := 1; x < 51; x++ {
		if r := sc.CellAt(x, 1).Rune; r != 0 {
			line.WriteRune(r)
		}
	}
	if !strings.Contains(line.String(), "Editing an empty record") {
		t.Fatalf("drawn banner missing text: %q", line.String())
	}
}
