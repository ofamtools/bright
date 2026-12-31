// Package searchbox is the `/` search text of a page that keeps its own. How it filters is the
// app's filter mode, page.Snapshot.FilterMode.
package searchbox

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/o-edit/textedit"
	osearch "ofam.dev/o-tui/searchbox"
)

// OpModeChanged tells a page that its search now filters by another mode.
const OpModeChanged = osearch.OpModeChanged

// Box holds a page's search text.
type Box struct{ core *osearch.Box }

func New() *Box { return &Box{core: osearch.New()} }

// TypeRune edits a filter, ignoring a repeated search opener on an empty
// buffer. At the start, \/ enters one literal slash.
func TypeRune(buf *textedit.Buffer, r rune) bool { return osearch.TypeRune(buf, r) }

// Do reports whether other rows can match now, so that the page can go back to its first row.
// Clearing the text or pasting into it does not count.
func (b *Box) Do(in page.Search) bool {
	return b.core.Do(osearch.Input{Rune: in.Rune, Paste: in.Paste, Op: in.Op})
}

func (b *Box) Text() string { return b.core.Text() }

// Matcher matches records of a kind with the text and the app's filter mode.
func (b *Box) Matcher(s page.Snapshot, kind string) domain.FilterMatcher {
	return domain.CompileFilterMode(Mode(s, kind), b.core.Text())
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
	st := b.core.State()
	return &page.SearchBox{Text: st.Text, Caret: st.Caret}
}

// Return puts a kept text in the box, with the caret behind it.
func (b *Box) Return(text string) { b.core.Return(text) }
