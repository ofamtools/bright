package vt

import (
	"fmt"
	"testing"
)

func TestStyledHistoryLinesPreservesScrollbackAndScreenColors(t *testing.T) {
	term := New(40, 4)

	// Emit 6 colored lines so the first lines evict into scrollback and later lines remain on screen.
	_, _ = term.Write([]byte("\x1b[1;38;2;255;100;50;48;2;10;20;30mSCROLL_RGB\x1b[0m\r\n"))
	_, _ = term.Write([]byte("\x1b[3;38;5;196mSCROLL_IDX\x1b[0m\r\n"))
	_, _ = term.Write([]byte("\x1b[4;32mSCREEN_A\x1b[0m\r\n"))
	_, _ = term.Write([]byte("\x1b[7;34mSCREEN_B\x1b[0m\r\n"))
	_, _ = term.Write([]byte("WIDE_中_END\r\n"))
	_, _ = term.Write([]byte("\x1b[38;2;12;34;56mBOTTOM\x1b[0m"))

	styled, lines, cols, rows, curX, curY, sb := term.StyledHistoryLines()
	if cols != 40 || rows != 4 {
		t.Fatalf("dims = %dx%d, want 40x4", cols, rows)
	}
	if sb < 2 {
		t.Fatalf("expected at least 2 scrollback lines, got %d", sb)
	}
	if len(styled) != len(lines) || len(styled) != sb+rows {
		t.Fatalf("styled len=%d lines len=%d want %d", len(styled), len(lines), sb+rows)
	}
	if curY != sb+3 || curX != 6 {
		t.Fatalf("cursor = (%d,%d), want (6,%d)", curX, curY, sb+3)
	}

	// Row 0 (in scrollback): truecolor FG + BG + Bold.
	if lines[0] != "SCROLL_RGB" {
		t.Fatalf("line 0 = %q, want SCROLL_RGB", lines[0])
	}
	c0 := styled[0][0]
	wantFG := RGB(255, 100, 50)
	wantBG := RGB(10, 20, 30)
	if c0.Rune != 'S' || c0.FG != wantFG || c0.BG != wantBG || c0.Attrs&AttrBold == 0 {
		t.Fatalf("row 0 cell 0 = %+v, want Rune='S' FG=%v BG=%v Bold", c0, wantFG, wantBG)
	}

	// Row 1 (in scrollback): 256-color indexed FG + Italic.
	c1 := styled[1][0]
	if c1.FG != Indexed(196) || c1.Attrs&AttrItalic == 0 {
		t.Fatalf("row 1 cell 0 = %+v, want Indexed(196) Italic", c1)
	}

	// Row 4 (on screen): wide rune '中' takes 2 cells (Width=2 + Width=0) and RowPlainText collapses continuation.
	if lines[4] != "WIDE_中_END" {
		t.Fatalf("line 4 = %q, want WIDE_中_END", lines[4])
	}
	if styled[4][5].Rune != '中' || styled[4][5].Width != 2 || styled[4][6].Width != 0 {
		t.Fatalf("wide cells = %+v %+v, want lead Width=2 + cont Width=0", styled[4][5], styled[4][6])
	}

	// Row 5 (active screen bottom): truecolor FG.
	if lines[5] != "BOTTOM" {
		t.Fatalf("line 5 = %q, want BOTTOM", lines[5])
	}
	if styled[5][0].FG != RGB(12, 34, 56) {
		t.Fatalf("bottom cell FG = %v, want RGB(12,34,56)", styled[5][0].FG)
	}

	// Deep-copy isolation: mutating returned slice must not mutate Terminal state.
	styled[0][0].Rune = 'X'
	styled[0][0].FG = ColorDefault
	again := term.StyledLines()
	if again[0][0].Rune != 'S' || again[0][0].FG != wantFG {
		t.Fatalf("StyledLines did not deep copy: got %+v", again[0][0])
	}
}

func TestStyledLinesMatchesHistoryLines(t *testing.T) {
	term := New(30, 5)
	for i := 0; i < 12; i++ {
		_, _ = term.Write([]byte(fmt.Sprintf("\x1b[38;5;%dmrow-%02d\x1b[0m\r\n", 16+i, i)))
	}
	histLines, cols, rows, curX, curY, sb := term.HistoryLines()
	styled, styledText, sCols, sRows, sCurX, sCurY, sSB := term.StyledHistoryLines()
	if cols != sCols || rows != sRows || curX != sCurX || curY != sCurY || sb != sSB {
		t.Fatalf("metadata mismatch: HistoryLines=(%d,%d,%d,%d,%d) StyledHistoryLines=(%d,%d,%d,%d,%d)",
			cols, rows, curX, curY, sb, sCols, sRows, sCurX, sCurY, sSB)
	}
	if len(histLines) != len(styledText) || len(styled) != len(histLines) {
		t.Fatalf("length mismatch: hist=%d styledText=%d styled=%d", len(histLines), len(styledText), len(styled))
	}
	for i := range histLines {
		if histLines[i] != styledText[i] {
			t.Fatalf("row %d text mismatch: %q vs %q", i, histLines[i], styledText[i])
		}
	}
}
