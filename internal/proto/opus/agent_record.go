package opus

import (
	"fmt"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

type sessionTurn struct {
	ask    string
	answer string
	in     int
	out    int
	cost   int // tenths of a cent
	steps  int
}

// sessionCard is what /session prints: identity, limits, and the cost of each turn.
type sessionCard struct {
	turns     []sessionTurn
	at        cursor
	open      int
	compacted bool
	note      toast
}

func newSessionCard() proto.Component {
	return newComponent(proto.KindRecord, "Session usage",
		"What /session prints: limits, tokens and the cost of every turn. Open a turn, or compact to free the context.",
		&sessionCard{open: -1, turns: []sessionTurn{
			{"why did the nightly triage pipeline stop at step 3?", "Step 3 hit its $0.50 limit after 41 issues; 9 are unlabelled.", 12400, 1830, 98, 3},
			{"raise the limit to $0.75 and run it again", "Changed `maxCost` in the pipeline and restarted from step 3. All 50 issues are labelled.", 18900, 940, 121, 4},
			{"remove worktrees whose pull request merged", "Removed `pr-218`. Kept `pr-214`: it has two uncommitted files.", 26300, 1210, 164, 5},
			{"stop losing needs_input when the turn ends", "Changed the signal extractor so that a waiting question wins over `agent.done`. Tests pass.", 41700, 3920, 307, 4},
			{"open a pull request and have it reviewed", "Opened `#222` and started a reviewer in pane 7.", 52100, 780, 262, 4},
		}})
}

func (s *sessionCard) hints() []proto.Hint {
	return keys("j/k", "turn", "enter", "open", "c", "compact", "e", "export")
}

func (s *sessionCard) handle(k keymap.Key) bool {
	s.note.step(1)
	if s.at.move(k, len(s.turns)) {
		return true
	}
	switch k.Name {
	case "enter", "space":
		if s.open == s.at.at() {
			s.open = -1
		} else {
			s.open = s.at.at()
		}
	case "c":
		s.compact()
	case "e":
		s.note.show("Saved as nightly-triage.md", 1)
	case "esc":
		if s.open < 0 {
			return false
		}
		s.open = -1
	default:
		return false
	}
	return true
}

func (s *sessionCard) compact() {
	if s.compacted {
		s.note.show("Already compact: nothing left to summarise", 1)
		return
	}
	s.compacted = true
	s.note.show("Turns 1 to 3 are now a summary: 52.1k → 17.8k tokens", 1)
}

func (s *sessionCard) context() int {
	if s.compacted {
		return 17800
	}
	return s.turns[len(s.turns)-1].in
}

func (s *sessionCard) draw(c canvas, p render.Palette) {
	c = column(c)
	const label = 11
	steps, cost, out := 0, 0, 0
	for _, t := range s.turns {
		steps, cost, out = steps+t.steps, cost+t.cost, out+t.out
	}
	c.spans(0, 1, c.w(), bo("› ", p.Emerald), tx("/session", p.Text))
	y := 3
	field := func(name string, spans ...span) {
		c.text(0, y, name, p.Muted)
		c.spans(label, y, c.w()-label, spans...)
		y++
	}
	field("session", bo("nightly-triage", p.Text), tx("   pane 4 · started 14:02", p.Muted))
	field("model", tx("anthropic/claude-opus-5.5", p.Cyan))
	y++
	limit := func(name string, frac float64, amount, note string) {
		fg := p.Emerald
		if frac > 0.85 {
			fg = p.Rose
		} else if frac > 0.6 {
			fg = p.Amber
		}
		bar := min(28, max(c.w()-label-24, 4))
		c.text(0, y, name, p.Muted)
		c.rail(label, y, bar, frac, fg, p.SurfaceHi)
		c.spans(label+bar+2, y, 60, tx(amount, p.Text), tx(note, p.Muted))
		y++
	}
	limit("context", float64(s.context())/200000, tokens(s.context()), " of 200k tokens")
	limit("cost", float64(cost)/1000, fmt.Sprintf("$%.2f", float64(cost)/1000), " of $1.00")
	limit("steps", float64(steps)/30, fmt.Sprint(steps), " of 30")
	y++
	s.drawTurns(c.sub(0, y, c.w(), c.h()-y-2), p)
	note := s.note.text()
	if note != "" {
		c.spans(0, c.h()-1, c.w(), tx("✓ ", p.Emerald), tx(note, p.Text))
	} else {
		c.spans(0, c.h()-1, c.w(), tx(fmt.Sprintf("%s tokens written in %d turns", tokens(out), len(s.turns)), p.Muted))
	}
}

func (s *sessionCard) drawTurns(c canvas, p render.Palette) {
	costX, inX := c.w()-7, c.w()-16
	barX := inX - 22
	if c.w() < 90 {
		barX = inX
	}
	c.text(4, 0, "turn", p.Muted)
	c.right(inX+7, 0, tx("context", p.Muted))
	c.right(costX+6, 0, tx("cost", p.Muted))
	y := 1
	for i, t := range s.turns {
		if i == s.at.at() {
			c.wash(0, y, c.w(), 1, p.FocusBg)
			c.cell(0, y, '▌', p.Focus, 0)
		}
		ask, in := p.Text, t.in
		if s.compacted && i < 3 {
			ask, in = p.Muted, in/8
		}
		c.text(2, y, fmt.Sprint(i+1), p.Muted)
		c.put(4, y, barX-6, t.ask, ask, 0)
		if barX < inX {
			c.rail(barX, y, 20, float64(in)/60000, p.Blue, p.SurfaceHi)
		}
		c.right(inX+7, y, tx(tokens(in), p.TextDim))
		c.right(costX+6, y, tx(fmt.Sprintf("$%.2f", float64(t.cost)/1000), p.TextDim))
		y++
		if i != s.open {
			continue
		}
		for _, l := range wrap(t.answer, min(c.w()-8, 86)) {
			c.cell(2, y, '│', p.Border, 0)
			c.spans(4, y, c.w()-6, prose(l, p)...)
			y++
		}
		c.cell(2, y, '└', p.Border, 0)
		c.text(4, y, fmt.Sprintf("%d steps · %s tokens out", t.steps, tokens(t.out)), p.Muted)
		y += 2
	}
}
