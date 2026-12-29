// Package input is the dialog that asks for text: a prompt with some context, and a
// wrapped editor under it.
package input

import (
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
)

// ExpandMode controls when the editor expands beyond 1 compact line.
const (
	ExpandInsert = "insert" // stay 1 line in normal mode; expand in insert mode as text grows (default)
	ExpandFocus  = "focus"  // expand when focused (normal or insert) as text grows
	ExpandAlways = "always" // expand whenever content spans multiple lines (still 1 line if single-line/empty)
)

// Prompt is what to ask. Body and Hint are shown under the title, and Text is there to edit.
// ExpandMode controls multi-line expansion ("insert", "focus", or "always"; default "insert").
type Prompt struct {
	Title, Body, Hint, Text string
	ExpandMode              string
}

// Submitted and Cancelled are the answers. Both close the dialog.
type (
	Submitted struct{ Text string }
	Cancelled struct{ Text string }
)

type Page struct {
	prompt Prompt
	text   *textedit.Buffer
	insert bool
	top    int // first visible line of the context
	width  int
}

func Spec(ask Prompt) page.Spec {
	return page.Spec{
		New:  func() page.Page { return &Page{prompt: ask, text: textedit.New(ask.Text), insert: true} },
		Keys: keys(),
	}
}

func keys() []page.Key {
	command := func(name string) page.Command { return page.Command{Name: name} }
	rows := []page.Key{
		{Name: "esc", Mode: "insert", Intent: command("normal")},
		{Name: "esc", Mode: "normal", Intent: command("cancel")},
		{Name: "q", Mode: "normal", Intent: command("cancel")},
	}
	for _, mode := range []string{"insert", "normal"} {
		rows = append(rows,
			page.Key{Name: "enter", Mode: mode, When: "pasting", Intent: command("newline")},
			page.Key{Name: "enter", Mode: mode, When: "!pasting", Intent: command("submit")})
	}
	for _, name := range strings.Split("iaAICDxuwbe", "") {
		rows = append(rows, page.Key{Name: name, Mode: "normal", Intent: page.Caret{Key: name, Count: 1}})
	}
	return rows
}

// Title is the first line of the prompt.
func (p *Page) Title() string { return p.prompt.Title }

// Text returns the verbatim underlying text buffer content.
func (p *Page) Text() string { return p.text.String() }

// InsertText inserts text at the current cursor position.
func (p *Page) InsertText(s string) { p.text.InsertText(s) }

// TextAroundCaret returns the text before and after the current cursor position.
func (p *Page) TextAroundCaret() (before, after string) {
	runes := []rune(p.text.String())
	cur := max(0, min(p.text.Cursor(), len(runes)))
	return string(runes[:cur]), string(runes[cur:])
}

func (p *Page) expandMode() string {
	switch strings.ToLower(strings.TrimSpace(p.prompt.ExpandMode)) {
	case ExpandFocus:
		return ExpandFocus
	case ExpandAlways:
		return ExpandAlways
	default:
		return ExpandInsert
	}
}

func (p *Page) editorExpanded(snap page.Snapshot) bool {
	if !compactFieldsEnabled(snap) {
		return true
	}
	switch p.expandMode() {
	case ExpandAlways, ExpandFocus:
		return true
	default:
		return p.insert
	}
}

// EditorHeight returns how many terminal rows the editor box occupies for width columns
// within at most maxH available rows.
func (p *Page) EditorHeight(width, maxH int, snap page.Snapshot) int {
	maxH = max(1, maxH)
	if !compactFieldsEnabled(snap) {
		return maxH
	}
	if !p.editorExpanded(snap) {
		return 1
	}
	text := p.text.String()
	if text == "" {
		return 1
	}
	lines, _, _ := composer.WrapRichInput(text, p.text.Cursor(), max(width-2, 12), composer.PillsFor(snap))
	return min(maxH, max(1, len(lines)))
}

// Facts has the context as its list in normal mode, so that row motions scroll it.
func (p *Page) Facts(page.Snapshot) page.Facts {
	f := page.Facts{Editing: p.insert, CaretMotions: true, Caret: p.text.Cursor(), TextLen: p.text.Len(), EditText: p.text.String()}
	if !p.insert {
		f.Cursor = page.Cursor{At: p.top, Size: len(p.context(p.width)), RowHeight: 3}
	}
	return f
}

func (p *Page) Do(in page.Intent, snap page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in.Name)
	case page.Type:
		p.text.TypeRune(in.Rune)
	case page.Edit:
		p.text.ApplyReadline(in.Op)
	case page.ReplaceText:
		p.text.ReplaceBeforeCaret(in.Back, in.Text)
	case page.Caret:
		if _, insert := p.text.HandleVimMotion(in.Key, in.Count); insert {
			p.insert = true
		}
	case page.Select:
		p.top = in.Index
	case page.Settle:
		p.width = in.W - 4
		p.text.SetWrapWidth(max(p.width-2, 12))
		p.text.SetWrapMode(textedit.WrapInput)
		p.text.SetVisualLines(visualLinesEnabled(snap))
		n := len(p.context(p.width))
		p.top = max(0, min(p.top, n-contextRows(n, in.H)))
	}
	return nil
}

func (p *Page) command(name string) []page.Effect {
	switch name {
	case "normal":
		p.insert = false
		p.text.ClampNormal()
	case "newline":
		p.text.InsertText("\n")
	case "space":
		p.text.InsertText(" ")
	case "submit":
		return []page.Effect{page.Close{}, page.Result{Value: Submitted{p.text.String()}}}
	case "cancel":
		return []page.Effect{page.Close{}, page.Result{Value: Cancelled{p.text.String()}}}
	}
	return nil
}

type part int

const (
	title part = iota
	body
	hint
)

type line struct {
	text string
	part part
}

// context is everything above the editor.
func (p *Page) context(width int) []line {
	var out []line
	add := func(text string, as part) {
		for _, l := range render.Wrap(text, width) {
			out = append(out, line{l, as})
		}
	}
	add(p.prompt.Title, title)
	if p.prompt.Body != "" {
		out = append(out, line{})
		add(p.prompt.Body, body)
	}
	add(p.prompt.Hint, hint)
	return out
}

// contextRows is how many of n context lines fit in a box of height h: they leave room for
// the divider, the mode line, the footer and at least four lines of text.
func contextRows(n, h int) int {
	inner := max(1, h-3)
	return max(2, min(n, max(inner-6, inner*45/100)))
}
