package branches

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// Selection is what the two lists show.
type Selection struct {
	Range domain.CommitRange
	One   bool // no pin: one commit, or all that a merge or a fold holds
	Fold  int  // so many commits stand under the cursor as one
}

// Pins are the commits with a pin, the first one first.
func (w *Walker) Pins() []int { return slices.Clone(w.pins) }

// Locked reports whether two pins hold the range, so that keys can go to the lists.
func (w *Walker) Locked() bool { return len(w.pins) == 2 }

// Selected is the range between the pins, or between the pin and the cursor. It always reads from
// old to new. The commit with the pin is not in it, as in git.
func (w *Walker) Selected() Selection {
	if len(w.pins) == 0 {
		return w.underCursor()
	}
	from, to := w.pins[0], w.cursor
	if w.Locked() {
		to = w.pins[1]
	}
	if w.turned {
		from, to = to, from
	}
	r := w.graph.Range(from, to)
	if w.Chosen() < 0 && len(r.Commits) == 0 && r.Other > 0 { // you walked back
		r = w.graph.Range(to, from)
	}
	return Selection{Range: r}
}

func (w *Walker) underCursor() Selection {
	if at, ok := w.layout.Of(w.cursor); ok && at.Fold() {
		line := w.lines.Shown[at.Line]
		from := line.Left
		if at.First > 0 {
			from = line.Dots[at.First-1]
		}
		return Selection{Range: w.graph.Range(from, at.Node), One: true, Fold: at.Last - at.First + 1}
	}
	r := domain.CommitRange{From: none, To: w.cursor, Base: none, Commits: []int{w.cursor}}
	if p := w.graph.Parents(w.cursor); len(p) > 0 {
		r.From, r.Base = p[0], p[0]
		if len(p) > 1 { // a merge holds what it brought in
			r.Commits = w.graph.Between(p[0], w.cursor)
		}
	}
	return Selection{Range: r, One: true}
}

// Pin puts a pin on the cursor. On a pin it takes that one up, and you walk on with it.
func (w *Walker) Pin() {
	w.note = ""
	w.remember()
	if i := slices.Index(w.pins, w.cursor); i >= 0 {
		if w.Locked() && i == 0 {
			w.turned = !w.turned // the other pin comes first now, and the range reads as before
		}
		w.pins = slices.Delete(w.pins, i, i+1)
	} else if !w.Locked() {
		w.pins = append(w.pins, w.cursor)
	}
	if len(w.pins) == 0 {
		w.turned = false
	}
	w.follow()
}

// remember keeps a locked range for LastRange.
func (w *Walker) remember() {
	if w.Locked() {
		w.last, w.lastTurned = slices.Clone(w.pins), w.turned
	}
}

// LastRange brings the last locked range back.
func (w *Walker) LastRange() {
	if len(w.last) < 2 || !w.shown(w.last[0]) || !w.shown(w.last[1]) {
		w.note = "There was no range before"
		return
	}
	pins, turned := slices.Clone(w.last), w.lastTurned
	w.pins = nil
	w.GoTo(pins[1])
	w.pins, w.turned = pins, turned
}

// Back takes the last pin up, and goes there. After a chosen comparison the cursor stays.
func (w *Walker) Back() bool {
	w.note, w.column = "", none
	n := len(w.pins)
	if n == 0 {
		return false
	}
	w.remember()
	if n > 1 || w.Chosen() < 0 {
		w.cursor = w.pins[n-1]
	}
	if w.pins = w.pins[:n-1]; n == 1 {
		w.turned = false
	}
	w.follow()
	w.scroll()
	return true
}

// OtherPin goes to the other pin. With one pin, the pin and the cursor change places.
func (w *Walker) OtherPin() {
	w.note, w.column = "", none
	switch {
	case len(w.pins) == 0:
		w.note = "No pin is down"
		return
	case !w.Locked():
		w.pins[0], w.cursor, w.turned = w.cursor, w.pins[0], !w.turned
	case w.cursor == w.pins[0]:
		w.cursor = w.pins[1]
	default:
		w.cursor = w.pins[0]
	}
	w.scroll()
}

// Choose goes d comparisons on. The pin goes to the point, and the cursor to the head of the
// branch, so that both are seen on the line.
func (w *Walker) Choose(d int) {
	w.note, w.column = "", none
	rows := w.options.Comparisons
	if w.mine <= 0 {
		w.note = "No branch with work of its own is shown"
		return
	}
	at := w.Chosen()
	if at < 0 && d < 0 {
		at = 0
	}
	branch, tip := w.lines.Shown[w.mine].Branch.Name, w.tip(w.mine)
	for range rows { // a repo without a remote does not have all points
		at = ((at+d)%len(rows) + len(rows)) % len(rows)
		if base := w.graph.PointAt(rows[at].Point, branch, tip); w.shown(base) {
			w.remember()
			w.pins, w.turned, w.cursor = []int{base}, rows[at].Other, tip
			w.chosen, w.chosenAt = at, [2]int{base, tip}
			w.scroll()
			return
		}
	}
	w.note = "This repo has none of the points that the settings name"
}

// Chosen is the comparison on the screen, or none when a pin or the cursor has moved since.
func (w *Walker) Chosen() int {
	if w.chosen < 0 || len(w.pins) == 0 || w.pins[0] != w.chosenAt[0] || w.options.Comparisons[w.chosen].Other != w.turned {
		return none
	}
	end := w.cursor
	if w.Locked() {
		end = w.pins[1]
	}
	if end != w.chosenAt[1] {
		return none
	}
	return w.chosen
}

// Turn shows what the other side has.
func (w *Walker) Turn() {
	w.note = ""
	at := w.Chosen()
	if at < 0 && (len(w.pins) == 0 || w.Selected().Range.Other == 0) || at >= 0 && w.options.Comparisons[at].Point == domain.PointFork {
		w.note = "The other side has nothing"
		return
	}
	w.turned = !w.turned
	if at >= 0 {
		row := w.options.Comparisons[at]
		row.Other = !row.Other
		w.chosen = slices.Index(w.options.Comparisons, row)
	}
}
