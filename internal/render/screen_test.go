package render

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestScreenMinimalDiffAndSyncOutput(t *testing.T) {
	scr := NewScreen(120, 40)
	pal := DefaultPalette()

	var out bytes.Buffer
	scr.BeginFrame(pal.Bg)
	scr.DrawText(2, 1, 40, "mabuchii zero-lag", pal.Accent, pal.Bg, 0)
	changed1, bytes1, err := scr.Flush(&out)
	if err != nil {
		t.Fatalf("flush 1: %v", err)
	}
	if changed1 != 120*40 {
		t.Fatalf("first frame should paint all cells, got %d", changed1)
	}
	if !strings.HasPrefix(out.String(), "\x1b[?2026h") || !strings.HasSuffix(out.String(), "\x1b[?2026l") {
		t.Fatalf("missing Mode 2026 sync markers")
	}

	// Second frame changes only 1 character -> diff should be tiny!
	out.Reset()
	scr.BeginFrame(pal.Bg)
	scr.DrawText(2, 1, 40, "mabuchii zero-laX", pal.Accent, pal.Bg, 0)
	changed2, bytes2, err := scr.Flush(&out)
	if err != nil {
		t.Fatalf("flush 2: %v", err)
	}
	if changed2 != 1 {
		t.Fatalf("expected exactly 1 changed cell, got %d", changed2)
	}
	if bytes2 >= bytes1/10 {
		t.Fatalf("expected tiny delta bytes, got %d vs full %d", bytes2, bytes1)
	}
}

func TestScreenZeroLag220x60Budget(t *testing.T) {
	scr := NewScreen(220, 60)
	pal := DefaultPalette()
	var sink bytes.Buffer

	// Warm up first frame
	scr.BeginFrame(pal.Bg)
	scr.DrawBox(Rect{X: 0, Y: 1, W: 160, H: 57}, pal.Border, pal.Surface, true)
	_, _, _ = scr.Flush(&sink)

	// Measure incremental frame update (typical live agent tick)
	start := time.Now()
	const frames = 60
	for i := 0; i < frames; i++ {
		sink.Reset()
		scr.BeginFrame(pal.Bg)
		scr.DrawBox(Rect{X: 0, Y: 1, W: 160, H: 57}, pal.Border, pal.Surface, true)
		scr.DrawText(4, 3+i%40, 120, "agent streaming output tick...", pal.Text, pal.Surface, 0)
		_, _, _ = scr.Flush(&sink)
	}
	perFrame := time.Since(start) / frames
	if perFrame > 5*time.Millisecond {
		t.Fatalf("frame too slow: %v/frame (budget <5ms)", perFrame)
	}
}

func BenchmarkScreenDiff220x60(b *testing.B) {
	scr := NewScreen(220, 60)
	pal := DefaultPalette()
	var sink bytes.Buffer
	scr.BeginFrame(pal.Bg)
	_, _, _ = scr.Flush(&sink)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink.Reset()
		scr.BeginFrame(pal.Bg)
		scr.DrawText(4, 5, 80, "Step 1: diff frame", pal.Text, pal.Bg, 0)
		_, _, _ = scr.Flush(&sink)
	}
}
