// Package input is the dialog that asks for text: a prompt with some context, and a
// wrapped editor under it.
package input

import (
	"strings"

	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/textedit"
)

// Prompt is what to ask. Body and Hint are shown under the title, and Text is there to edit.
type Prompt struct{ Title, Body, Hint, Text string }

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
			page.Key{Name: "enter", Mode: mode, When: "pasting", Intent: command("space")},
			page.Key{Name: "enter", Mode: mode, When: "!pasting", Intent: command("submit")})
	}
	for _, name := range []string{"alt+enter", "shift+enter", "ctrl+j"} {
		rows = append(rows, page.Key{Name: name, Mode: "insert", Intent: command("newline")})
	}
	for _, name := range strings.Split("iaAICDxuwbe", "") {
		rows = append(rows, page.Key{Name: name, Mode: "normal", Intent: page.Caret{Key: name, Count: 1}})
	}
	return rows
}

// Title is the first line of the prompt.
func (p *Page) Title() string { return p.prompt.Title }

// Facts has the context as its list in normal mode, so that row motions scroll it.
func (p *Page) Facts(page.Snapshot) page.Facts {
	f := page.Facts{Editing: p.insert, CaretMotions: true, Caret: p.text.Cursor(), TextLen: p.text.Len()}
	if !p.insert {
		f.Cursor = page.Cursor{At: p.top, Size: len(p.context(p.width)), RowHeight: 3}
	}
	return f
}

func (p *Page) Do(in page.Intent, _ page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in.Name)
	case page.Type:
		p.text.TypeRune(in.Rune)
	case page.Edit:
		p.text.ApplyReadline(in.Op)
	case page.Caret:
		if _, insert := p.text.HandleVimMotion(in.Key, in.Count); insert {
			p.insert = true
		}
	case page.Select:
		p.top = in.Index
	case page.Settle:
		p.width = in.W - 4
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
