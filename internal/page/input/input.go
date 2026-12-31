// Package input is the dialog that asks for text: a prompt with some context, and a
// wrapped editor under it.
package input

import (
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	oinput "ofam.dev/o-tui/input"
)

// ExpandMode controls when the editor expands beyond 1 compact line.
const (
	ExpandInsert = oinput.ExpandInsert // stay 1 line in normal mode; expand in insert mode as text grows (default)
	ExpandFocus  = oinput.ExpandFocus  // expand when focused (normal or insert) as text grows
	ExpandAlways = oinput.ExpandAlways // expand whenever content spans multiple lines (still 1 line if single-line/empty)
)

// Prompt is what to ask. Body and Hint are shown under the title, and Text is there to edit.
// ExpandMode controls multi-line expansion ("insert", "focus", or "always"; default "insert").
type Prompt = oinput.Prompt

// Submitted and Cancelled are the answers. Both close the dialog.
type (
	Submitted = oinput.Submitted
	Cancelled = oinput.Cancelled
)

// Page holds the private state of the text-entry dialog.
type Page struct {
	core *oinput.Dialog
}

func Spec(ask Prompt) page.Spec {
	defs := oinput.DefaultKeys()
	keys := make([]page.Key, len(defs))
	for i, k := range defs {
		var intent page.Intent
		if k.Caret != "" {
			intent = page.Caret{Key: k.Caret, Count: 1}
		} else {
			intent = page.Command{Name: k.Command}
		}
		keys[i] = page.Key{Name: k.Key, Mode: k.Mode, When: k.When, Intent: intent}
	}
	return page.Spec{
		New:  func() page.Page { return &Page{core: oinput.New(ask)} },
		Keys: keys,
	}
}

// Title is the first line of the prompt.
func (p *Page) Title() string { return p.core.Title() }

// Text returns the verbatim underlying text buffer content.
func (p *Page) Text() string { return p.core.Text() }

// InsertText inserts text at the current cursor position.
func (p *Page) InsertText(s string) { p.core.InsertText(s) }

// TextAroundCaret returns the text before and after the current cursor position.
func (p *Page) TextAroundCaret() (before, after string) { return p.core.TextAroundCaret() }

// EditorHeight returns how many terminal rows the editor box occupies for width columns
// within at most maxH available rows.
func (p *Page) EditorHeight(width, maxH int, snap page.Snapshot) int {
	return p.core.EditorHeight(width, maxH, optionsFor(snap))
}

// Facts has the context as its list in normal mode, so that row motions scroll it.
func (p *Page) Facts(page.Snapshot) page.Facts {
	f := page.Facts{
		Editing:      p.core.Editing(),
		CaretMotions: true,
		Caret:        p.core.Caret(),
		TextLen:      p.core.Len(),
		EditText:     p.core.Text(),
	}
	if !f.Editing {
		c := p.core.Cursor()
		f.Cursor = page.Cursor{At: c.At, Size: c.Size, RowHeight: c.RowHeight}
	}
	return f
}

func (p *Page) Do(in page.Intent, snap page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		switch ev := p.core.Command(in.Name).(type) {
		case oinput.Submitted:
			return []page.Effect{page.Close{}, page.Result{Value: ev}}
		case oinput.Cancelled:
			return []page.Effect{page.Close{}, page.Result{Value: ev}}
		}
	case page.Type:
		p.core.Type(in.Rune)
	case page.Edit:
		p.core.Edit(in.Op)
	case page.ReplaceText:
		p.core.ReplaceBeforeCaret(in.Back, in.Text)
	case page.Caret:
		p.core.CaretMotion(in.Key, in.Count)
	case page.Select:
		p.core.Select(in.Index)
	case page.Settle:
		p.core.Settle(in.W, in.H, visualLinesEnabled(snap))
	}
	return nil
}

func (p *Page) Draw(c page.Canvas, snap page.Snapshot) {
	if c.Screen == nil {
		return
	}
	p.core.Draw(c.Screen.Core(), c.Area, c.Palette, optionsFor(snap))
}

func visualLinesEnabled(snap page.Snapshot) bool {
	if snap == nil {
		return true
	}
	return snap.Flag("ui.readline_visual_lines", true)
}

func optionsFor(snap page.Snapshot) oinput.Options {
	compact := true
	if snap != nil {
		compact = snap.Flag("ui.multiline_compact_fields", true)
	}
	return oinput.Options{
		CompactFields: compact,
		VisualLines:   visualLinesEnabled(snap),
		Pills:         composer.PillsFor(snap),
	}
}
