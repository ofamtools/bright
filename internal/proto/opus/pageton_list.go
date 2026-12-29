package opus

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type turnRow struct {
	id     int
	agent  string
	task   string
	state  string
	tokens int
	cents  int
}

type gridCol struct {
	name  string
	w     int
	num   bool
	text  func(turnRow) string
	order func(a, b turnRow) int
}

var gridCols = []gridCol{
	{"Turn", 6, true, func(r turnRow) string { return fmt.Sprint(r.id) }, func(a, b turnRow) int { return cmp.Compare(a.id, b.id) }},
	{"Agent", 8, false, func(r turnRow) string { return r.agent }, func(a, b turnRow) int { return cmp.Compare(a.agent, b.agent) }},
	{"Task", 0, false, func(r turnRow) string { return r.task }, func(a, b turnRow) int { return cmp.Compare(a.task, b.task) }},
	{"State", 9, false, func(r turnRow) string { return r.state }, func(a, b turnRow) int { return cmp.Compare(a.state, b.state) }},
	{"Tokens", 8, true, func(r turnRow) string { return tokens(r.tokens) }, func(a, b turnRow) int { return cmp.Compare(a.tokens, b.tokens) }},
	{"Cost", 7, true, func(r turnRow) string { return fmt.Sprintf("$%.2f", float64(r.cents)/100) }, func(a, b turnRow) int { return cmp.Compare(a.cents, b.cents) }},
}

// grid is a paged table of 412 turns with typed sorting and filter chips.
type grid struct {
	rows    []turnRow
	chips   []string
	entry   input
	typing  bool
	past    []string
	recall  int
	sortCol int // -1 keeps the natural order
	desc    bool
	at      cursor
	col     int
	size    int // rows on a page, learned from the last drawing
	picked  map[int]bool
	asking  bool
	clock   clock
	notice  toast
}

func newGrid() proto.Component {
	agents := []string{"claude", "codex", "claude", "gemini", "claude", "omp"}
	tasks := []string{"Keep needs_input after a turn", "Rebase the scheduler branch", "Label new issues", "Review #222", "Rewrite the hooks guide", "Clean up merged worktrees", "Token tracking per turn"}
	states := []string{"done", "done", "done", "failed", "done", "stopped", "done", "done"}
	var rows []turnRow
	for i := range 412 {
		n := (i*7919 + 104) % 9973
		rows = append(rows, turnRow{4120 - i, agents[n%6], tasks[n%7], states[n/3%8], 400 + n*7%48000, 1 + n%184})
	}
	return newComponent(proto.KindList, "Turn records",
		"412 agent turns in pages. Sort with 1 to 6, filter with / and enter to add chips, mark with space, delete with x.",
		&grid{rows: rows, entry: newInput(""), sortCol: -1, col: 2, size: 20, picked: map[int]bool{}})
}

func (g *grid) shown() []turnRow {
	terms := g.chips
	if g.typing && !g.entry.empty() {
		terms = append(slices.Clone(terms), strings.TrimSpace(g.entry.value()))
	}
	var out []turnRow
	for _, r := range g.rows {
		if !slices.ContainsFunc(terms, func(t string) bool { return !contains(t, fmt.Sprint(r.id), r.agent, r.task, r.state) }) {
			out = append(out, r)
		}
	}
	if g.sortCol >= 0 {
		slices.SortStableFunc(out, func(a, b turnRow) int {
			if g.desc {
				a, b = b, a
			}
			return gridCols[g.sortCol].order(a, b)
		})
	}
	return out
}

func (g *grid) targets() []int {
	var out []int
	for id := range g.picked {
		out = append(out, id)
	}
	slices.Sort(out)
	slices.Reverse(out)
	if rows := g.shown(); len(out) == 0 && len(rows) > 0 {
		out = []int{rows[min(g.at.at(), len(rows)-1)].id}
	}
	return out
}

func (g *grid) hints() []proto.Hint {
	if g.asking {
		return keys("y", "delete", "esc", "keep")
	}
	if g.typing {
		return keys("type", "filter", "enter", "add chip", "up", "earlier", "esc", "done")
	}
	out := keys("j/k", "move", "[/]", "page", "1-6", "sort", "/", "filter", "space", "mark", "x", "delete", "c", "copy cell")
	if len(g.picked) > 0 {
		return append(out, keys("esc", "clear marks")...)
	}
	if len(g.chips) > 0 {
		return append(out, keys("esc", "clear filter")...)
	}
	return out
}

func (g *grid) handle(k keymap.Key) bool {
	if g.asking {
		if k.Name == "y" {
			ids := g.targets()
			g.rows = slices.DeleteFunc(slices.Clone(g.rows), func(r turnRow) bool { return slices.Contains(ids, r.id) })
			g.picked = map[int]bool{}
			g.notice.show(fmt.Sprintf("✓ %s deleted", turns(len(ids))), 40)
		}
		g.asking = false
		g.at.clamp(len(g.shown()))
		return true
	}
	if g.typing {
		return g.handleEntry(k)
	}
	rows := g.shown()
	g.at.clamp(len(rows))
	switch k.Name {
	case "j", "down", "k", "up", "g", "G", "home", "end":
		return g.at.move(k, len(rows))
	case "]", "pgdown":
		g.at.set(min(g.at.at()+g.size, max(len(rows)-1, 0)))
	case "[", "pgup":
		g.at.set(g.at.at() - g.size)
	case "l", "right":
		g.col = min(g.col+1, len(gridCols)-1)
	case "h", "left":
		g.col = max(g.col-1, 0)
	case "1", "2", "3", "4", "5", "6":
		g.sort(int(k.Rune - '1'))
	case "/":
		g.typing, g.recall = true, len(g.past)
		g.entry.set("")
	case "space":
		if len(rows) > 0 {
			id := rows[g.at.at()].id
			if g.picked[id] {
				delete(g.picked, id)
			} else {
				g.picked[id] = true
			}
			g.at.arrows(keymap.Key{Name: "down"}, len(rows))
		}
	case "x":
		g.asking = len(g.targets()) > 0
	case "c":
		if len(rows) > 0 {
			g.notice.show("✓ Copied "+gridCols[g.col].text(rows[g.at.at()]), 40)
		}
	case "esc":
		switch {
		case len(g.picked) > 0:
			g.picked = map[int]bool{}
		case len(g.chips) > 0:
			g.chips = nil
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// sort goes up, down, then back to the natural order.
func (g *grid) sort(col int) {
	switch {
	case g.sortCol != col:
		g.sortCol, g.desc = col, false
	case !g.desc:
		g.desc = true
	default:
		g.sortCol, g.desc = -1, false
	}
}

func (g *grid) handleEntry(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		g.typing = false
	case "enter":
		for _, term := range strings.Split(g.entry.value(), "+") {
			if term = strings.TrimSpace(term); term != "" {
				g.chips = append(slices.Clone(g.chips), term)
				g.past = append(slices.Clone(g.past), term)
			}
		}
		g.typing = false
	case "up", "down":
		step := map[string]int{"up": -1, "down": 1}[k.Name]
		g.recall = min(max(g.recall+step, 0), len(g.past))
		g.entry.set("")
		if g.recall < len(g.past) {
			g.entry.set(g.past[g.recall])
		}
	case "backspace":
		if g.entry.value() == "" && len(g.chips) > 0 {
			g.chips = slices.Clone(g.chips[:len(g.chips)-1])
			break
		}
		return g.entry.handle(k)
	default:
		used := g.entry.handle(k)
		g.at.set(0)
		return used
	}
	g.at.set(0)
	return true
}

func (g *grid) tick(now time.Time) bool {
	return g.notice.step(g.clock.steps(now, 80*time.Millisecond))
}

func turns(n int) string {
	if n == 1 {
		return "1 turn"
	}
	return fmt.Sprintf("%d turns", n)
}

func (g *grid) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 12, p) {
		return
	}
	rows := g.shown()
	g.at.clamp(len(rows))
	g.size = max(c.h()-9, 1)
	from := g.at.at() / g.size * g.size
	to := min(from+g.size, len(rows))

	state := []span{tx("● ", p.Emerald), tx(turns(len(g.rows)), p.TextDim)}
	if n := len(g.picked); n > 0 {
		state = []span{tx("▪ ", p.Blue), tx(fmt.Sprintf("%d marked", n), p.Text)}
	}
	if t := g.notice.text(); t != "" {
		state = []span{tx(t, p.Emerald)}
	}
	place := ""
	if len(rows) > 0 {
		place = fmt.Sprintf("%d to %d of %d", from+1, to, len(rows))
	}
	body := screenFrame(c, []span{bo("Turns", p.Text)}, place, state, nil, g.hints(), p)
	g.drawChips(body, len(rows), p)
	table := body.sub(0, 2, body.w(), body.h()-2)
	if len(rows) == 0 {
		blank(table, "No turn matches these filters", "Backspace removes the last filter. Esc clears them all.", p)
		return
	}
	xs := g.columns(table.w())
	for i, col := range gridCols {
		if xs[i][1] <= 0 {
			continue
		}
		fg, name, attr := p.Muted, col.name, vt.Attr(0)
		if i == g.sortCol {
			fg, attr = p.Text, bold
			name += map[bool]string{false: " ▲", true: " ▼"}[g.desc]
		}
		if col.num {
			table.right(xs[i][0]+xs[i][1], 0, span{name, fg, attr})
		} else {
			table.put(xs[i][0], 0, xs[i][1], name, fg, attr)
		}
	}
	table.hline(0, 1, table.w(), '─', p.Border)
	for y, r := range rows[from:to] {
		g.drawTurn(table.sub(0, 2+y, table.w(), 1), r, xs, from+y == g.at.at(), p)
	}
	if g.asking {
		g.drawAsk(c, p)
	}
}

// columns places each column; Task takes what is left, and narrow screens drop Tokens.
func (g *grid) columns(w int) [][2]int {
	left := w - 3
	hide := -1
	if w < 70 {
		hide = 4
	}
	for i, col := range gridCols {
		if i != hide {
			left -= col.w + 2
		}
	}
	out := make([][2]int, len(gridCols))
	x := 3
	for i, col := range gridCols {
		if i == hide {
			continue
		}
		cw := col.w
		if cw == 0 {
			cw = max(left+2, 6)
		}
		out[i] = [2]int{x, cw}
		x += cw + 2
	}
	return out
}

func (g *grid) drawTurn(c canvas, r turnRow, xs [][2]int, here bool, p render.Palette) {
	if here {
		c.fill(p.FocusBg)
		c.cell(0, 0, '▸', p.Focus, 0)
	}
	if g.picked[r.id] {
		c.text(1, 0, "▪", p.Blue)
	}
	for i, col := range gridCols {
		x, w := xs[i][0], xs[i][1]
		if w <= 0 {
			continue
		}
		fg, attr := p.TextDim, vt.Attr(0)
		if i == 2 {
			fg = p.Text
		}
		if i == 3 && r.state == "failed" {
			fg = p.Rose
		}
		if here && i == g.col {
			fg, attr = p.Text, underline
		}
		s := cut(col.text(r), w)
		if i == 3 {
			s = map[string]string{"done": "✓ ", "failed": "✗ ", "stopped": "■ "}[r.state] + s
		}
		if col.num {
			c.right(x+w, 0, span{s, fg, attr})
		} else {
			c.put(x, 0, w, s, fg, attr)
		}
	}
}

func (g *grid) drawChips(c canvas, n int, p render.Palette) {
	x := 0
	for _, chip := range g.chips {
		x = c.pill(x, 0, chip+" ×", p.Text, p.SurfaceHi, 0) + 1
	}
	if g.typing {
		c.text(x, 0, "/", p.Blue)
		g.entry.draw(c, x+2, 0, max(c.w()-x-16, 8), "agent, task or state", p)
		c.right(c.w(), 0, tx(fmt.Sprintf("%d match", n), p.TextDim))
	} else if x == 0 {
		c.text(0, 0, "All turns", p.TextDim)
	}
}

func (g *grid) drawAsk(c canvas, p render.Palette) {
	ids := g.targets()
	in := modal(c, 52, 9, "Delete "+turns(len(ids))+"?", p.Rose, p)
	for _, r := range g.rows {
		if r.id == ids[0] {
			in.put(0, 0, in.w(), fmt.Sprintf("%d  %s  %s", r.id, r.agent, r.task), p.Text, 0)
			break
		}
	}
	if len(ids) > 1 {
		in.text(0, 1, fmt.Sprintf("and %d more", len(ids)-1), p.TextDim)
	}
	in.text(0, 2, "Their transcripts go too. There is no undo.", p.TextDim)
	in.spans(0, 4, in.w(), bo("y", p.Rose), tx(" delete    ", p.TextDim), bo("esc", p.Text), tx(" keep", p.TextDim))
}
