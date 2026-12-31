package view

import (
	"bytes"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/render"
)

func TestMarkdownDrawsOSC8Hyperlinks(t *testing.T) {
	pal := render.DefaultPalette()
	scr := render.NewScreen(80, 10)
	scr.BeginFrame(pal.Bg)

	text := "Read [Mabuchii Guide](https://mabuchii.dev/guide) or https://example.com/a, and `https://code.example`."
	lines := Markdown(text, 60, pal, pal.Text, WithComponents)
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
	if !strings.Contains(wire, "\x1b]8;;https://mabuchii.dev/guide\x1b\\") {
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

// A link that loses its URL from the text has to be clickable, whatever line it stands in.
func TestMarkdownLinksStayClickableInEveryKindOfLine(t *testing.T) {
	pal := render.DefaultPalette()
	const link = "[the guide](https://mabuchii.dev/guide)"
	for _, c := range []struct {
		name, text string
		w          int
		clickable  []string // the linked letters of each line
	}{
		{"quote", "> read " + link + " now", 60, []string{"the guide"}},
		{"heading", "## Read " + link, 60, []string{"the guide"}},
		{"table head", "| " + link + " | b |\n|---|---|\n| 1 | 2 |", 60, []string{"the guide", "", ""}},
		{"table row", "| name | where |\n|---|---|\n| **a** | " + link + " |\n| long name | none |", 60, []string{"", "", "the guide", ""}},
		{"wrapped table row", "| name | " + link + " |", 10, []string{"the", "guide"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			scr := render.NewScreen(80, 10)
			scr.BeginFrame(pal.Bg)
			lines := Markdown(c.text, c.w, pal, pal.Text, WithComponents)
			if len(lines) != len(c.clickable) {
				t.Fatalf("got %d lines, want %d: %+v", len(lines), len(c.clickable), lines)
			}
			for y, l := range lines {
				l.Draw(scr, 0, y, c.w, pal.Bg, pal)
				var got strings.Builder
				for x := 0; x < c.w; x++ {
					if link, ok := scr.LinkAt(x, y); ok && link.URI == "https://mabuchii.dev/guide" {
						got.WriteRune(scr.CellAt(x, y).Rune)
					}
				}
				if strings.TrimSpace(got.String()) != c.clickable[y] {
					t.Errorf("line %d %q: clickable %q, want %q", y, l.Text, got.String(), c.clickable[y])
				}
			}
		})
	}
}
