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

func TestTerminalModernInkAndAgySequences(t *testing.T) {
	term := New(40, 6)

	// 1. CSI b (REP) repeats preceding graphic rune accurately
	_, _ = term.Write([]byte("A \x1b[5bB"))
	if line := term.PlainText(); line != "A      B" {
		t.Fatalf("expected REP to produce 'A      B', got %q", line)
	}

	// 2. CSI < u (Kitty keyboard pop) must NOT teleport cursor to saved position!
	_, _ = term.Write([]byte("\x1b[2;10H\x1b[s\x1b[3;1Hhello\x1b[<u world"))
	if !strings.Contains(term.PlainText(), "hello world") {
		t.Fatalf("expected CSI < u not to trigger cursor restore, got %q", term.PlainText())
	}

	// 3. Colon SGR subparams (4:3 underline, 38:2::r:g:b) must NOT reset styles!
	_, _ = term.Write([]byte("\x1b[4;1H\x1b[1;4:3;38:2::10:20:30mX\x1b[0m"))
	snap := term.Snapshot(nil)
	cell := snap.Cells[3*40+0]
	if cell.Rune != 'X' || cell.FG != RGB(10, 20, 30) || (cell.Attrs&AttrUnderline) == 0 || (cell.Attrs&AttrBold) == 0 {
		t.Fatalf("expected bold underlined RGB(10,20,30) X, got %+v", cell)
	}

	// 4. DCS / APC string sequences must be consumed cleanly without leaking onto screen!
	_, _ = term.Write([]byte("\x1b[5;1Hok\x1bP+q544e\x1b\\\x1b_Gi=1;AAAA\x1b\\!"))
	if !strings.Contains(term.PlainText(), "ok!") {
		t.Fatalf("expected DCS/APC consumed cleanly leaving 'ok!', got %q", term.PlainText())
	}

	// 5. Wide-char overwrite clears orphaned continuation cell cleanly!
	_, _ = term.Write([]byte("\x1b[6;1H中Z\x1b[6;1HAB"))
	snap = term.Snapshot(nil)
	c0, c1, c2 := snap.Cells[5*40+0], snap.Cells[5*40+1], snap.Cells[5*40+2]
	if c0.Rune != 'A' || c0.Width != 1 || c1.Rune != 'B' || c1.Width != 1 || c2.Rune != 'Z' {
		t.Fatalf("expected clean wide-char overwrite A B Z, got %+v %+v %+v", c0, c1, c2)
	}

	// 6. DEC Mode 2026 synchronized output freezes Snapshot until ?2026l!
	_, _ = term.Write([]byte("\x1b[?2026h\x1b[1;1HTEARING"))
	midSnap := term.Snapshot(nil)
	if midSnap.Cells[0].Rune == 'T' {
		t.Fatalf("expected synchronized output (?2026h) to hide mid-frame tearing")
	}
	_, _ = term.Write([]byte("\x1b[?2026l"))
	doneSnap := term.Snapshot(nil)
	if doneSnap.Cells[0].Rune != 'T' {
		t.Fatalf("expected ?2026l to publish completed frame, got %q", doneSnap.Cells[0].Rune)
	}
}
