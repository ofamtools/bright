package vt

import (
	"strings"
	"testing"
)

func TestExportAndRestoreStateLossless(t *testing.T) {
	term := New(40, 6)
	// Emit colored text, scrollback, title, cursor move, and switch to alt screen.
	_, _ = term.Write([]byte("\x1b]2;Agent Shell\x07"))
	for i := 0; i < 10; i++ {
		_, _ = term.Write([]byte("\x1b[1;38;2;255;120;40mLine " + string(rune('A'+i)) + "\x1b[0m\r\n"))
	}
	_, _ = term.Write([]byte("PROMPT> "))
	origSnap := term.Snapshot(nil)
	origText := term.PlainText()

	st := term.ExportState()
	restored := Restore(st)

	gotSnap := restored.Snapshot(nil)
	gotText := restored.PlainText()

	if gotText != origText {
		t.Fatalf("restored PlainText mismatch:\ngot:  %q\nwant: %q", gotText, origText)
	}
	if gotSnap.Cols != origSnap.Cols || gotSnap.Rows != origSnap.Rows {
		t.Fatalf("dimensions mismatch: got %dx%d want %dx%d", gotSnap.Cols, gotSnap.Rows, origSnap.Cols, origSnap.Rows)
	}
	if gotSnap.CursorX != origSnap.CursorX || gotSnap.CursorY != origSnap.CursorY || gotSnap.CursorVisible != origSnap.CursorVisible {
		t.Fatalf("cursor mismatch: got (%d,%d,vis=%v) want (%d,%d,vis=%v)",
			gotSnap.CursorX, gotSnap.CursorY, gotSnap.CursorVisible,
			origSnap.CursorX, origSnap.CursorY, origSnap.CursorVisible)
	}
	if gotSnap.Title != "Agent Shell" {
		t.Fatalf("title = %q, want %q", gotSnap.Title, "Agent Shell")
	}
	if gotSnap.Epoch != origSnap.Epoch {
		t.Fatalf("epoch = %d, want %d", gotSnap.Epoch, origSnap.Epoch)
	}
	if len(gotSnap.Cells) != len(origSnap.Cells) {
		t.Fatalf("cell len mismatch: %d vs %d", len(gotSnap.Cells), len(origSnap.Cells))
	}
	for i := range origSnap.Cells {
		if gotSnap.Cells[i] != origSnap.Cells[i] {
			t.Fatalf("cell[%d] mismatch: got %+v want %+v", i, gotSnap.Cells[i], origSnap.Cells[i])
		}
	}
	if !strings.Contains(gotText, "PROMPT>") {
		t.Fatalf("expected restored screen to contain PROMPT>, got %q", gotText)
	}

	// Verify alternate screen state also round-trips cleanly.
	_, _ = term.Write([]byte("\x1b[?1049h\x1b[2J\x1b[HALT SCREEN VIEW"))
	altState := term.ExportState()
	altRestored := Restore(altState)
	if !strings.Contains(altRestored.PlainText(), "ALT SCREEN VIEW") {
		t.Fatalf("expected alt screen text preserved, got %q", altRestored.PlainText())
	}
	// Leaving alt screen restores the primary screen that was preserved underneath!
	_, _ = altRestored.Write([]byte("\x1b[?1049l"))
	if !strings.Contains(altRestored.PlainText(), "PROMPT>") {
		t.Fatalf("expected primary screen preserved underneath alt screen, got %q", altRestored.PlainText())
	}
}
