// Package grid adapts ofam.dev/o-tui/grid for Mabuchii pages using page.Canvas.
package grid

import (
	"ofam.dev/mabuchii/internal/page"
	ogrid "ofam.dev/o-tui/grid"
)

const (
	MinWidth   = ogrid.MinWidth
	EvenWidth  = ogrid.EvenWidth
	PlainWidth = ogrid.PlainWidth
	Step       = ogrid.Step

	Cell   = ogrid.Cell
	Row    = ogrid.Row
	Column = ogrid.Column

	Gutter = ogrid.Gutter
)

type (
	Fit   = ogrid.Fit
	View  = ogrid.View
	Head  = ogrid.Head
	Value = ogrid.Value
	Line  = ogrid.Line
)

func NextScope(scope string) string                  { return ogrid.NextScope(scope) }
func ScopeLabel(scope string) string                 { return ogrid.ScopeLabel(scope) }
func Offset(widths []int, body, col, offset int) int { return ogrid.Offset(widths, body, col, offset) }
func Visible(widths []int, body, start int) View     { return ogrid.Visible(widths, body, start) }
func OneLine(text string) string                     { return ogrid.OneLine(text) }
func Wrap(text string, w, lines int) []string        { return ogrid.Wrap(text, w, lines) }
func Clamp(v, lo, hi int) int                        { return ogrid.Clamp(v, lo, hi) }

// Look is a table on the screen: where it is, which columns are in view and what has the focus.
type Look struct {
	X, W    int
	View    View
	Row     int
	Col     int
	Scope   string
	Focused bool
}

// Header draws the names of the columns.
func (l Look) Header(c page.Canvas, y int, head func(col int) Head) {
	if c.Screen == nil {
		return
	}
	ogrid.Look(l).Header(c.Screen.Core(), c.Palette, y, head)
}

// Line draws a row.
func (l Look) Line(c page.Canvas, y int, row Line, value func(col int) Value) {
	if c.Screen == nil {
		return
	}
	ogrid.Look(l).Line(c.Screen.Core(), c.Palette, y, row, value)
}
