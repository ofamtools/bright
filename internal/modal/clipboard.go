package modal

import (
	"slices"
	"unicode"
)

// clip is a text in a register. Lines are put below or above and not into a line.
type clip struct {
	text  string
	lines bool
}

type clipboard struct{ clips map[rune]clip }

func newClipboard() *clipboard { return &clipboard{clips: map[rune]clip{}} }

func (c *clipboard) get(register rune) clip {
	if register == 0 {
		register = '"'
	}
	return c.clips[unicode.ToLower(register)]
}

func (c *clipboard) set(register rune, v clip) {
	switch {
	case register == '_':
		return // the one that keeps nothing
	case unicode.IsUpper(register): // adds to it
		register = unicode.ToLower(register)
		old := c.clips[register]
		if old.text != "" && (old.lines || v.lines) {
			old.text, v.lines = old.text+"\n", true
		}
		v.text = old.text + v.text
	}
	if register != 0 {
		c.clips[register] = v
	}
	c.clips['"'] = v
}

// store keeps what an operator took. A yank also stays in register 0, where no delete changes it.
func (e *Editor) store(s span, yank bool) {
	v := clip{text: e.doc.slice(s.from, s.to), lines: s.lines}
	register := e.typed.into()
	e.clips.set(register, v)
	if yank && register == 0 {
		e.clips.set('0', v)
	}
	if yank || register == '+' || register == '*' {
		text := v.text
		if v.lines {
			text += "\n"
		}
		e.out.Events = append(e.out.Events, Event{Kind: Yanked, Text: text, Register: register})
	}
}

func byStart(edits []Edit) []Edit {
	out := slices.Clone(edits)
	slices.SortStableFunc(out, func(a, b Edit) int { return b.Start - a.Start })
	return out
}
