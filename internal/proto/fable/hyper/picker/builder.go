package picker

import (
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/look"
	"ofam.dev/mabuchii/internal/proto/kit"
)

const labels = "asdf"

// builder is the screen under the overlays: three slots and a button.
type builder struct {
	slots   []*slot
	focus   int // a slot, or len(slots) for the button
	open    bool
	filter  kit.Input
	cur     string // the option under the picker's cursor: a value, not a row
	at      int    // its last row, used when the filter takes it away
	jumping bool
	said    string
	runs    int
}

// New returns the command builder with its picker.
func New() proto.Component {
	return look.New(proto.KindOverlay, "Value picker",
		"Pick the three values of a command from a list over the screen; esc leaves a value as it was, and f jumps straight to a target.",
		34, 11, &builder{slots: slots(), focus: 1, filter: kit.NewInput("")})
}

func (b *builder) targets() int { return len(b.slots) + 1 }

// options finds the cursor in the filtered list. When the filter took its
// option away, the cursor keeps its row, clamped to the list.
func (b *builder) options() ([]option, int) {
	list := b.slots[b.focus].matching(b.filter.Text())
	for i, o := range list {
		if o.value == b.cur {
			b.at = i
			return list, i
		}
	}
	if len(list) == 0 {
		return list, -1
	}
	b.at = kit.Clamp(b.at, 0, len(list)-1)
	b.cur = list[b.at].value
	return list, b.at
}

func (b *builder) Typing() bool { return b.open }

func (b *builder) Hints() []proto.Hint {
	switch {
	case b.open:
		s := b.slots[b.focus]
		h := kit.Hints("type", "filter")
		if _, i := b.options(); i >= 0 {
			h = append(h, kit.Hints("enter", "take "+b.cur)...)
		}
		return append(h, kit.Hints("esc", "keep "+s.value(), "up/down", "move")...)
	case b.jumping:
		return kit.Hints(strings.Join(strings.Split(labels[:b.targets()], ""), "/"), "go to that target", "esc", "stay here")
	case b.focus == len(b.slots):
		return kit.Hints("enter", "run the command", "j/k", "move", "f", "jump to a target")
	}
	return kit.Hints("enter", "pick the "+strings.ToLower(b.slots[b.focus].name()), "j/k", "move", "f", "jump to a target")
}

func (b *builder) Handle(k keymap.Key) bool {
	switch {
	case b.open:
		b.handlePicker(k)
		return true
	case b.jumping:
		b.jumping = false
		if i := strings.Index(labels[:b.targets()], k.Name); i >= 0 && len(k.Name) == 1 {
			b.focus = i
		}
		return true
	}
	var cur kit.Cursor
	cur.Set(b.focus)
	switch {
	case k.Name == "f":
		b.jumping = true
	case k.Name == "enter" || k.Name == "space":
		if b.focus == len(b.slots) {
			b.runs++
			b.said = "✓ handed over " + strconv.Itoa(b.runs) + " time(s): this sample runs nothing"
			return true
		}
		b.open, b.cur = true, b.slots[b.focus].value()
		b.filter.Clear()
	case cur.Key(k, b.targets()):
		b.focus = cur.At(b.targets())
	default:
		return false
	}
	return true
}

// handlePicker owns every key while the picker is open. Letters are filter
// text, so only the arrow keys move. Closing puts the keys back on the slot.
func (b *builder) handlePicker(k keymap.Key) {
	s := b.slots[b.focus]
	list, i := b.options()
	switch k.Name {
	case "esc":
		b.open = false
		b.said = "cancelled: " + s.name() + " is still " + s.value()
	case "enter":
		if i < 0 {
			return
		}
		b.open = false
		s.pick(b.cur)
		b.said = "✓ " + s.name() + " is " + s.value()
		if s.value() == noAgent {
			b.said += ": a choice, not a cancel"
		}
	case "up", "down", "pgup", "pgdn", "home", "end", "ctrl+p", "ctrl+n":
		if i < 0 {
			return
		}
		name := map[string]string{"ctrl+p": "up", "ctrl+n": "down"}[k.Name]
		if name == "" {
			name = k.Name
		}
		var cur kit.Cursor
		cur.Set(i)
		cur.Key(keymap.Key{Name: name}, len(list))
		b.at = cur.At(len(list))
		b.cur = list[b.at].value
	case "tab", "backtab":
	default:
		b.filter.Key(k)
	}
}

func (b *builder) Tick(time.Time) bool { return false }

func (b *builder) Draw(p kit.Pen) {
	c := look.Of(p)
	p.Bold(1, 0, "New worktree", c.Text)
	p.Put(1, 1, "Three values, each picked from a list.", c.Muted)
	wide := p.W() >= 60
	for i, s := range b.slots {
		y := 3 + i
		row := p.Sub(0, y, p.W(), 1)
		if i == b.focus {
			row = p.Select(y, !b.open)
		}
		b.drawMark(row, i)
		row.Cell(3, 0, 13, s.name(), c.Muted)
		x := row.Cell(16, 0, 22, s.value(), c.Text)
		if wide {
			row.Cell(x+1, 0, row.W()-x-2, s.note(), c.Muted)
		}
	}
	y := 4 + len(b.slots)
	row := p.Sub(0, y, p.W(), 1)
	if b.focus == len(b.slots) {
		row = p.Select(y, true)
	}
	b.drawMark(row, len(b.slots))
	row.Bold(3, 0, "[ Create the worktree ]", c.Text)

	p.Rule(p.H() - 3)
	x := p.Put(1, p.H()-2, "$ ", c.Faint)
	p.Put(x, p.H()-2, command(b.slots), c.Text)
	said := b.said
	if said == "" {
		said = "the line above is all this screen gives back"
	}
	p.Put(1, p.H()-1, said, c.Muted)
	if b.open {
		b.drawPicker(p, 3+b.focus)
	}
}

// drawMark shows the cursor, or in jump mode the letter that takes you there.
func (b *builder) drawMark(row kit.Pen, i int) {
	if b.jumping {
		row.Bold(1, 0, labels[i:i+1], row.Focus())
		return
	}
	look.Mark(row, 1, 0, i == b.focus, !b.open)
}

// drawPicker opens under the slot it belongs to, or in the middle when there
// is no room below.
func (b *builder) drawPicker(p kit.Pen, slotY int) {
	c := look.Of(p)
	s := b.slots[b.focus]
	list, at := b.options()
	w, h := min(p.W()-2, 56), min(len(s.choices())+4, 12)
	var m kit.Pen
	if x, y := min(15, p.W()-w), slotY+1; p.H()-y-3 >= h {
		m = p.Block(x, y, w, h, p.Pal().Surface).Panel(s.name(), "", true)
	} else {
		m = p.Modal(w, min(h, p.H()), s.name())
	}
	m.Bold(0, 0, ">", p.Focus())
	count := strconv.Itoa(len(list)) + " of " + strconv.Itoa(len(s.choices()))
	b.filter.Draw(m, 2, 0, m.W()-3-kit.Width(count), true, "type to filter")
	m.Right(m.W()-kit.Width(count), 0, kit.Width(count), count, c.Faint)
	m.Rule(1)
	rows := m.Sub(0, 2, m.W(), m.H()-2)
	if at < 0 {
		rows.Put(2, 0, "nothing matches \""+b.filter.Text()+"\"", c.Text)
		rows.Put(2, 1, "backspace widens it, esc keeps "+s.value(), c.Muted)
		return
	}
	var cur kit.Cursor
	cur.Set(at)
	from, to := cur.Window(len(list), rows.H())
	for i := from; i < to; i++ {
		o, y := list[i], i-from
		row := rows.Sub(0, y, rows.W(), 1)
		if i == at {
			row = rows.Select(y, true)
		}
		look.Mark(row, 0, 0, i == at, true)
		now := "○"
		if o.value == s.value() {
			now = "◉" // the value the slot holds now
		}
		row.Put(2, 0, now, c.Muted)
		x := row.Cell(4, 0, 20, o.value, c.Text)
		row.Cell(x+1, 0, row.W()-x-1, o.note, c.Muted)
	}
}
