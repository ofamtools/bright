package keys

import (
	"slices"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
)

// Board dispatches keys to a list of bindings and shows that list as hints and
// as the "?" help screen.
type Board struct {
	binds []Bind
	// noHelp says when "?" must stay shut: another dialog is open.
	noHelp func() bool
	help   bool
	top    int
	page   int
}

// New makes a board from groups of bindings, in hint-bar order.
func New(groups ...[]Bind) *Board {
	return &Board{binds: slices.Concat(groups...)}
}

// HelpWhen limits the help screen to when the given test holds, so that it
// never opens on top of another dialog.
func (b *Board) HelpWhen(when func() bool) { b.noHelp = func() bool { return !when() } }

// helps reports whether "?" opens help now: not while a text field owns the
// keyboard, where it is a letter, and not over another dialog.
func (b *Board) helps() bool {
	return !b.typing() && (b.noHelp == nil || !b.noHelp())
}

// typing reports whether a text field owns the keyboard, so "?" is a letter.
func (b *Board) typing() bool {
	return slices.ContainsFunc(b.binds, func(x Bind) bool { return x.Text != nil && Works(x) })
}

// HelpOpen reports whether the help screen is shown.
func (b *Board) HelpOpen() bool { return b.help }

// Working returns the bindings of the given groups that work now and are not
// text entry. This is what a command palette lists.
func (b *Board) Working(groups ...string) []Bind {
	var out []Bind
	for _, x := range b.binds {
		if x.Text == nil && x.Do != nil && slices.Contains(groups, x.Group) && Works(x) {
			out = append(out, x)
		}
	}
	return out
}

// Hints lists the keys that work now. "?" is last, so the hint bar keeps it.
func (b *Board) Hints() []proto.Hint {
	if b.help {
		return kit.Hints("j/k", "scroll", "esc", "close help")
	}
	var out []proto.Hint
	for _, x := range b.binds {
		if x.Quiet || !Works(x) {
			continue
		}
		key := x.Keys
		if x.Hint != "" {
			key = x.Hint
		}
		out = append(out, proto.Hint{Key: key, Label: x.Label})
	}
	if b.helps() {
		out = append(out, proto.Hint{Key: "?", Label: "help"})
	}
	return out
}

// Handle runs the first working binding of the key. Esc is never swallowed by
// text entry, so it can always take one step back.
func (b *Board) Handle(k keymap.Key) bool {
	if b.help {
		// The dialog may have grown since: start from the line that is really on top.
		last := max(len(b.lines())-b.page, 0)
		b.top = min(b.top, last)
		switch k.Name {
		case "esc", "?", "q":
			b.help = false
		case "j", "down":
			b.top++
		case "k", "up":
			b.top--
		case "g", "home":
			b.top = 0
		}
		b.top = kit.Clamp(b.top, 0, last)
		return true
	}
	if k.Name == "?" && b.helps() {
		b.help, b.top = true, 0
		return true
	}
	for _, x := range b.binds {
		if x.Do != nil && has(x, k.Name) && Works(x) {
			x.Do()
			return true
		}
	}
	if k.Name == "esc" {
		return false
	}
	for _, x := range b.binds {
		if x.Text != nil && Works(x) {
			x.Text(k)
			return true
		}
	}
	return false
}

func (b *Board) rank(group string) int {
	if slices.ContainsFunc(b.binds, func(x Bind) bool { return x.Group == group && Works(x) }) {
		return 0
	}
	return 1
}

type helpLine struct {
	head, keys, name string
	works            bool
}

func (b *Board) lines() []helpLine {
	var out []helpLine
	var groups []string
	for _, x := range b.binds {
		if !slices.Contains(groups, x.Group) {
			groups = append(groups, x.Group)
		}
	}
	// Groups with a key that works now come first.
	slices.SortStableFunc(groups, func(a, c string) int { return b.rank(a) - b.rank(c) })
	for _, g := range groups {
		if len(out) > 0 {
			out = append(out, helpLine{})
		}
		out = append(out, helpLine{head: g})
		for _, x := range b.binds {
			if x.Group == g {
				out = append(out, helpLine{keys: x.Keys, name: Name(x), works: Works(x)})
			}
		}
	}
	return out
}

// DrawHelp shows every binding in a dialog: key, action, and whether it works
// in the state behind the dialog.
func (b *Board) DrawHelp(p kit.Pen) {
	lines := b.lines()
	w := kit.Clamp(p.W()*7/10, 30, 62)
	h := min(len(lines)+2, p.H()-1)
	in := p.Modal(w, h, "Keys")
	b.page = in.H()
	top := kit.Clamp(b.top, 0, len(lines)-in.H())
	c := p.Pal()
	keyW := 0
	for _, l := range lines {
		keyW = max(keyW, kit.Width(l.keys))
	}
	keyW = min(keyW, 14)
	for y := 0; y < in.H() && top+y < len(lines); y++ {
		l := lines[top+y]
		switch {
		case l.head != "":
			in.Bold(0, y, l.head, c.Text)
		case l.works:
			in.Cell(1, y, keyW, l.keys, c.Text)
			in.Put(keyW+3, y, l.name, c.TextDim)
		case l.keys != "":
			in.Cell(1, y, keyW, l.keys, c.Muted)
			x := in.Put(keyW+3, y, l.name, c.Muted)
			in.Put(x, y, "  not now", c.Muted)
		}
	}
	if top+in.H() < len(lines) {
		in.Right(0, in.H()-1, in.W(), "▾ more", c.TextDim)
	}
}
