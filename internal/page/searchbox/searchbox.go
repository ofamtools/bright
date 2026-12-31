// Package searchbox is the `/` search text of a page that keeps its own. How it filters is the
// app's filter mode, page.Snapshot.FilterMode.
package searchbox

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/o-edit/textedit"
)

// OpModeChanged tells a page that its search now filters by another mode.
const OpModeChanged = "mode-changed"

// Box holds a page's search text.
type Box struct{ buf *textedit.Buffer }

func New() *Box { return &Box{buf: textedit.New("")} }

// TypeRune edits a filter, ignoring a repeated search opener on an empty
// buffer. At the start, \/ enters one literal slash.
func TypeRune(buf *textedit.Buffer, r rune) bool {
	if r == '/' {
		if buf.Len() == 0 {
			return false
		}
		if buf.Cursor() == 1 && strings.HasPrefix(buf.String(), `\`) {
			buf.ReplaceBeforeCaret(1, "/")
			return true
		}
	}
	buf.TypeRune(r)
	return true
}

// Do reports whether other rows can match now, so that the page can go back to its first row.
// Clearing the text or pasting into it does not count.
func (b *Box) Do(in page.Search) bool {
	switch {
	case in.Rune != 0:
		return TypeRune(b.buf, in.Rune)
	case in.Paste != "":
		b.buf.InsertText(in.Paste)
		return false
	case in.Op == "clear":
		b.buf.Clear()
		return false
	case in.Op == "newline":
		return false
	case in.Op == OpModeChanged:
		return true
	}
	return b.buf.ApplyReadline(in.Op)
}

func (b *Box) Text() string { return b.buf.String() }

// Matcher matches records of a kind with the text and the app's filter mode.
func (b *Box) Matcher(s page.Snapshot, kind string) domain.FilterMatcher {
	return domain.CompileFilterMode(Mode(s, kind), b.buf.String())
}

// Mode is the app's filter mode for a kind, "" and "*" being any.
func Mode(s page.Snapshot, kind string) domain.FilterModeSpec {
	if s == nil {
		return domain.ResolveFilterMode(nil, "")
	}
	return s.FilterMode(strings.TrimSpace(kind))
}

// HighlightEnabled reports whether match highlighting is enabled via ui.filter_highlight (default true).
func (b *Box) HighlightEnabled(s page.Snapshot) bool { return Highlights(s) }

// Highlights is HighlightEnabled for a list without a box of its own.
func Highlights(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.filter_highlight", true)
}

// Facts describes the box to the shell, which draws it.
func (b *Box) Facts() *page.SearchBox {
	return &page.SearchBox{Text: b.buf.String(), Caret: b.buf.Cursor()}
}

// Return puts a kept text in the box, with the caret behind it.
func (b *Box) Return(text string) {
	b.buf.Clear()
	b.buf.InsertText(text)
}
