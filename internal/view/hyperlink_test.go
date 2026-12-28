package view

import (
	"bytes"
	"strings"
	"testing"

	"bright/internal/render"
)

func TestMarkdownDrawsOSC8Hyperlinks(t *testing.T) {
	pal := render.DefaultPalette()
	scr := render.NewScreen(80, 10)
	scr.BeginFrame(pal.Bg)

	text := "Read [Bright Guide](https://bright.dev/guide) or https://example.com/a, and `https://code.example`."
	lines := Markdown(text, 60, pal, pal.Text)
	if len(lines) == 0 {
		t.Fatal("expected rendered markdown lines")
	}
	for i, l := range lines {
		l.Draw(scr, 0, i, 60, pal.Bg, pal)
	}

	var out bytes.Buffer
	if _, _, err := scr.Flush(&out); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	wire := out.String()
	if !strings.Contains(wire, "\x1b]8;;https://bright.dev/guide\x1b\\") {
		t.Fatalf("missing Markdown link OSC 8 in flush: %q", wire)
	}
	if !strings.Contains(wire, "\x1b]8;;https://example.com/a\x1b\\") {
		t.Fatalf("missing bare URL OSC 8 in flush: %q", wire)
	}
	if strings.Contains(wire, "\x1b]8;;https://code.example\x1b\\") {
		t.Fatalf("code-quoted URL must not emit OSC 8: %q", wire)
	}
	// Trailing comma on bare URL must not be part of the URI.
	if strings.Contains(wire, "https://example.com/a,") {
		t.Fatalf("trailing punctuation leaked into OSC 8 URI: %q", wire)
	}
}
