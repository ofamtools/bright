package mux

import (
	"strings"
	"unicode"

	"ofam.dev/o-term/vt"
)

const (
	// ruleCells is how many line characters make a row the edge of an input box.
	ruleCells = 10
	// belowBox is how many rows of hints a tool draws under its box.
	belowBox = 8
)

type boxOnScreen struct {
	text  string
	plain bool // some of it has the normal colour, as typed text has; a hint can be grey
}

// readBox finds the input box on the screen. Claude Code and Antigravity draw a line, a prompt
// sign with the text, and a line. Codex does too, or it shades the box, with an empty shaded
// row in place of each line. A question of the tool takes the place of the box. The text comes without white space, because the tool wraps it. Dim text
// is a hint of the tool and nobody typed it.
func readBox(snap vt.Snapshot) (box boxOnScreen, found bool) {
	row := func(y int) []vt.Cell { return snap.Cells[y*snap.Cols : (y+1)*snap.Cols] }
	bottom, below := -1, 0
	for y := min(snap.Rows, len(snap.Cells)/max(1, snap.Cols)) - 1; y >= 0; y-- {
		switch {
		case !isRule(row(y)) && !isShade(row(y)):
			if bottom < 0 && len(typedCells(row(y), true)) > 0 {
				if below++; below > belowBox {
					return boxOnScreen{}, false
				}
			}
			continue
		case bottom < 0:
			bottom = y
			continue
		}
		if y+1 == bottom {
			bottom = y
			continue
		}
		if hasPickRowBetween(row, y, bottom) {
			return boxOnScreen{}, false
		}
		var b strings.Builder
		first := typedCells(row(y+1), true)
		if isRule(row(y)) != isRule(row(bottom)) || len(first) == 0 || !strings.ContainsRune("❯›>", first[0].Rune) {
			// A ruled strip below the input box (e.g. Antigravity's background task drawer)
			// is not the input box itself: treat it as below-box chrome and keep scanning up.
			for i := y + 1; i < bottom; i++ {
				if len(typedCells(row(i), true)) > 0 {
					below++
				}
			}
			if below > belowBox {
				return boxOnScreen{}, false
			}
			bottom = y
			continue
		}
		if !isRule(row(y)) && (first[0].Attrs&vt.AttrDim != 0 || row(y + 1)[0].BG != row(y)[0].BG) {
			return boxOnScreen{}, false // Codex shades sent prompts as well, with a dim sign
		}
		for i := y + 1; i < bottom; i++ {
			cells := typedCells(row(i), false)
			if i == y+1 && len(cells) > 0 && strings.ContainsRune("❯›>", cells[0].Rune) {
				cells = cells[1:]
				// The caret stands on the first letter of a hint, and that letter is not dim.
				if len(cells) == 1 && cells[0].Attrs&vt.AttrReverse != 0 && len(typedCells(row(i), true)) > 2 {
					cells = nil
				}
			}
			for _, c := range cells {
				b.WriteRune(c.Rune)
				box.plain = box.plain || c.FG == 0
			}
		}
		box.text = b.String()
		return box, true
	}
	return boxOnScreen{}, false
}

func hasPickRowBetween(row func(int) []vt.Cell, top, bottom int) bool {
	for i := top + 1; i < bottom; i++ {
		if pickRow.MatchString(cellText(row(i))) {
			return true
		}
	}
	return false
}

func isRule(cells []vt.Cell) bool {
	n := 0
	for _, c := range cells {
		if c.Rune == '─' {
			n++
		}
	}
	return n >= ruleCells
}

// isShade reports whether a row is empty and has its own background from side to side.
func isShade(cells []vt.Cell) bool {
	for _, c := range cells {
		if c.BG == 0 || c.BG != cells[0].BG || c.Rune != 0 && c.Rune != ' ' {
			return false
		}
	}
	return len(cells) > 0
}

// typedCells leaves out white space and side borders, and hints unless they are wanted.
func typedCells(cells []vt.Cell, hints bool) []vt.Cell {
	var out []vt.Cell
	for _, c := range cells {
		if c.Width == 0 || c.Rune == 0 || c.Rune == '│' || unicode.IsSpace(c.Rune) || !hints && c.Attrs&vt.AttrDim != 0 {
			continue
		}
		out = append(out, c)
	}
	return out
}

func cellText(cells []vt.Cell) string {
	var b strings.Builder
	for _, c := range cells {
		if c.Width > 0 {
			b.WriteRune(max(c.Rune, ' '))
		}
	}
	return b.String()
}

func withoutSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}
