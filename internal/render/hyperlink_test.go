package render

import (
	"bytes"
	"strings"
	"testing"

	"ofam.dev/o-term/vt"
)

func TestScreenBlitVTAndFlushOSC8(t *testing.T) {
	p1 := vt.New(20, 2)
	_, _ = p1.Write([]byte("a \x1b]8;id=1;https://one.example\x1b\\ONE\x1b]8;;\x1b\\ b"))
	p2 := vt.New(20, 2)
	_, _ = p2.Write([]byte("\x1b]8;id=1;https://two.example\x1b\\TWO\x1b]8;;\x1b\\"))

	scr := NewScreen(50, 4)
	pal := DefaultPalette()
	scr.BeginFrame(pal.Bg)
	scr.BlitVT(Rect{X: 0, Y: 0, W: 20, H: 2}, p1.Snapshot(nil), pal.Text, pal.Bg, false)
	scr.BlitVT(Rect{X: 25, Y: 0, W: 20, H: 2}, p2.Snapshot(nil), pal.Text, pal.Bg, false)

	// Verify both panes preserve their distinct links without ID collision.
	if l, ok := scr.LinkAt(2, 0); !ok || l.URI != "https://one.example" || l.Params != "id=1" {
		t.Fatalf("pane 1 link = %+v ok=%v", l, ok)
	}
	if l, ok := scr.LinkAt(25, 0); !ok || l.URI != "https://two.example" || l.Params != "id=1" {
		t.Fatalf("pane 2 link = %+v ok=%v", l, ok)
	}

	var out bytes.Buffer
	if _, _, err := scr.Flush(&out); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	wire := out.String()
	if !strings.Contains(wire, "\x1b]8;id=1;https://one.example\x1b\\ONE\x1b]8;;\x1b\\") {
		t.Fatalf("missing pane 1 OSC 8 span in flush output: %q", wire)
	}
	if !strings.Contains(wire, "\x1b]8;id=1;https://two.example\x1b\\TWO\x1b]8;;\x1b\\") {
		t.Fatalf("missing pane 2 OSC 8 span in flush output: %q", wire)
	}

	// Second identical frame emits 0 changed cells.
	out.Reset()
	scr.BeginFrame(pal.Bg)
	scr.BlitVT(Rect{X: 0, Y: 0, W: 20, H: 2}, p1.Snapshot(nil), pal.Text, pal.Bg, false)
	scr.BlitVT(Rect{X: 25, Y: 0, W: 20, H: 2}, p2.Snapshot(nil), pal.Text, pal.Bg, false)
	changed, _, err := scr.Flush(&out)
	if err != nil || changed != 0 {
		t.Fatalf("expected 0 changed cells on identical frame, got changed=%d err=%v", changed, err)
	}

	// Changing only the URL on the same text must repaint with the new URL.
	out.Reset()
	scr.BeginFrame(pal.Bg)
	scr.DrawLink(0, 0, 20, "ONE", vt.Link{URI: "https://updated.example"}, pal.Text, pal.Bg, 0)
	changed, _, err = scr.Flush(&out)
	if err != nil || changed == 0 || !strings.Contains(out.String(), "\x1b]8;;https://updated.example\x1b\\") {
		t.Fatalf("expected updated link repaint, changed=%d out=%q err=%v", changed, out.String(), err)
	}

	// Opt-out SetLinksEnabled(false) suppresses all OSC 8 output.
	out.Reset()
	scr.SetLinksEnabled(false)
	scr.BeginFrame(pal.Bg)
	scr.DrawLink(0, 0, 20, "NO-OSC8", vt.Link{URI: "https://hidden.example"}, pal.Text, pal.Bg, 0)
	if _, _, err := scr.Flush(&out); err != nil {
		t.Fatalf("Flush disabled: %v", err)
	}
	if strings.Contains(out.String(), "\x1b]8;") {
		t.Fatalf("expected no OSC 8 when links disabled, got %q", out.String())
	}
}
