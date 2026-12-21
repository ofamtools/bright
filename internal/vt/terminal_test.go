package vt

import (
	"strings"
	"testing"
)

func TestTerminalANSIAndTrueColor(t *testing.T) {
	term := New(40, 10)
	_, _ = term.Write([]byte("\x1b[1;38;2;167;139;250mBRIGHT\x1b[0m\r\nline 2"))
	txt := term.PlainText()
	if !strings.Contains(txt, "BRIGHT") || !strings.Contains(txt, "line 2") {
		t.Fatalf("unexpected plain text: %q", txt)
	}
	snap := term.Snapshot(nil)
	if snap.Cells[0].Rune != 'B' || snap.Cells[0].FG != RGB(167, 139, 250) || (snap.Cells[0].Attrs&AttrBold) == 0 {
		t.Fatalf("expected bold violet B, got %+v", snap.Cells[0])
	}
}

func TestTerminalAltScreenAndResize(t *testing.T) {
	term := New(20, 5)
	_, _ = term.Write([]byte("primary"))
	_, _ = term.Write([]byte("\x1b[?1049hALT-SCREEN"))
	if !strings.Contains(term.PlainText(), "ALT-SCREEN") {
		t.Fatalf("expected alt screen content, got %q", term.PlainText())
	}
	_, _ = term.Write([]byte("\x1b[?1049l"))
	if !strings.Contains(term.PlainText(), "primary") {
		t.Fatalf("expected primary restored, got %q", term.PlainText())
	}
	term.Resize(60, 20)
	if !strings.Contains(term.PlainText(), "primary") {
		t.Fatalf("expected content preserved across resize, got %q", term.PlainText())
	}
}

func TestTerminalCapabilityReplies(t *testing.T) {
	term := New(80, 24)
	replies := make(chan string, 8)
	term.SetReplyHandler(func(b []byte) {
		replies <- string(b)
	})
	_, _ = term.Write([]byte("\x1b[6n\x1b[c\x1b[?u\x1b]11;?\x07"))

	got := map[string]bool{}
	for i := 0; i < 4; i++ {
		got[<-replies] = true
	}
	for _, want := range []string{"\x1b[1;1R", "\x1b[?62;22c", "\x1b[?0u", "\x1b]11;rgb:1111/1111/1b1b\x1b\\"} {
		if !got[want] {
			t.Fatalf("missing expected reply %q in %+v", want, got)
		}
	}
}
