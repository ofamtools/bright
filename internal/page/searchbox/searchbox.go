// Package searchbox is the `/` search text of a page that keeps its own.
package searchbox

import (
	"bright/internal/page"
	"bright/internal/textedit"
)

type Box struct{ buf *textedit.Buffer }

func New() *Box { return &Box{buf: textedit.New("")} }

// Do reports whether the text was edited, so that the page can go back to its first row.
// Clearing it or pasting into it is not such an edit.
func (b *Box) Do(in page.Search) bool {
	switch {
	case in.Rune != 0:
		b.buf.TypeRune(in.Rune)
		return true
	case in.Paste != "":
		b.buf.InsertText(in.Paste)
		return false
	case in.Op == "clear":
		b.buf.Clear()
		return false
	case in.Op == "newline":
		return false
	}
	return b.buf.ApplyReadline(in.Op)
}

func (b *Box) Text() string { return b.buf.String() }

// Facts describes the box to the shell, which draws it.
func (b *Box) Facts() *page.SearchBox {
	return &page.SearchBox{Text: b.buf.String(), Caret: b.buf.Cursor()}
}
