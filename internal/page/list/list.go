// Package list re-exports ofam.dev/o-tui/presenter's cursor, scrolloff, and column helpers.
package list

import "ofam.dev/o-tui/presenter"

const DefaultScrolloff = presenter.DefaultScrolloff

type (
	List    = presenter.List
	Kept    = presenter.Kept
	Column  = presenter.Column
	Columns = presenter.Columns
)

func EffectiveScrolloff(visible, scrolloff int) int {
	return presenter.EffectiveScrolloff(visible, scrolloff)
}

func ClampTop(top, cursor, total, visible, scrolloff int) int {
	return presenter.ClampTop(top, cursor, total, visible, scrolloff)
}

func MaxTopPastEnd(total, visible, scrolloff int) int {
	return presenter.MaxTopPastEnd(total, visible, scrolloff)
}

func ClampTopPastEnd(top, cursor, total, visible, scrolloff int) int {
	return presenter.ClampTopPastEnd(top, cursor, total, visible, scrolloff)
}

func ClampTopOpt(top, cursor, total, visible, scrolloff int, pastEnd bool) int {
	return presenter.ClampTopOpt(top, cursor, total, visible, scrolloff, pastEnd)
}

func ClampVariableTop(top, cursor, total, lines, scrolloff int, height func(row int, first bool) int) int {
	return presenter.ClampVariableTop(top, cursor, total, lines, scrolloff, height)
}

func ClampVariableTopPastEnd(top, cursor, total, lines, scrolloff int, height func(row int, first bool) int) int {
	return presenter.ClampVariableTopPastEnd(top, cursor, total, lines, scrolloff, height)
}

func JumpRootIndex(cur, n, delta int, isRoot func(i int) bool) int {
	return presenter.JumpRootIndex(cur, n, delta, isRoot)
}

func FitColumns(x, width int, cols []Column) Columns {
	return presenter.FitColumns(x, width, cols)
}
