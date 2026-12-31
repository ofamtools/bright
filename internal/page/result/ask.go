package result

import (
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// ask is the form that is open on this page: for an action from elsewhere, or for the
// selected rows.
type ask struct {
	in page.Asking
	on bool
}

func (k *ask) start(in page.Asking) { *k = ask{in: in, on: true} }
func (k *ask) end()                 { *k = ask{} }

func (k ask) isOpen() bool       { return k.on }
func (k ask) about() page.Answer { return k.in.Answer }

// alone is true when the page is about the asked action and not about a list.
func (k ask) alone() bool { return k.on && !k.in.Over }

// visits is true when the page was opened only for the form.
func (k ask) visits() bool { return k.alone() && !k.in.Answer.Shown }

// waitsFor is true for the answer that the form was filled in for.
func (k ask) waitsFor(action string) bool { return k.alone() && k.in.Answer.Action == action }

// formAround is the lines of a form that are not fields: its frame, title, hints and preview.
const formAround = 12

func (k ask) height(room int) int { return min(k.in.Rows+formAround, room) }

// FormBox is where the open form goes: under the words about its action, or under the rows
// that it is for.
func (p *Page) FormBox(area render.Rect) (render.Rect, bool) {
	if p.lastW < 30 || p.lastH < 10 || !p.ask.isOpen() {
		return area, false
	}
	w, footer := p.lastW-2*margin, p.lastH-1
	top := 2 + len(p.header(w)) + 1
	if p.ask.alone() {
		return render.Rect{X: area.X + margin, Y: area.Y + top, W: w, H: p.ask.height(footer - top)}, true
	}
	fh := p.formHeight(p.lastH)
	return render.Rect{X: area.X + margin, Y: area.Y + footer - fh, W: w, H: fh}, true
}

func (p *Page) formHeight(h int) int {
	footer := h - 1
	return min(p.ask.height(footer*2/3), footer-2)
}

// endAsk goes back to where the form was opened from, when it closes without an answer.
func (p *Page) endAsk(s page.Snapshot) []page.Effect {
	if d, ok := s.(page.Dialogs); !ok || !p.ask.isOpen() || d.DialogOpen() {
		return nil
	}
	leave := p.ask.visits()
	p.ask.end()
	if leave {
		return []page.Effect{page.Back{}}
	}
	return nil
}

// again opens the form of the last action with the values it had.
func (p *Page) again() []page.Effect {
	switch {
	case !p.ran || p.answer.Action == "":
		return nil
	case !p.answer.Asks:
		return []page.Effect{page.Status{Text: page.JoinHints(p.answer.Title+" takes no values", page.Hint("runs it again", "N"))}}
	}
	return []page.Effect{page.Ask{Action: p.answer.Action, Args: p.answer.Args}}
}
