package panels

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/look"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

const (
	panelPRs = iota
	panelChecks
)

// rerun names one pending write: which check of which pull request. A result
// is filed under this name, wherever the selection is by then.
type rerun struct {
	pr   int
	name string
}

// browser holds the open pull requests, their checks, and which panel has the keys.
type browser struct {
	prs     []sample.PR
	closed  []sample.PR
	checks  map[int][]check
	panel   int
	order   int
	sel     int // number of the selected pull request: an identity, not a row
	at      int // its last row, used when it leaves the list
	checkAt map[int]*kit.Cursor
	filter  kit.Input
	typing  bool
	zoom    bool
	asking  bool
	pending map[rerun]int
	spin    int
	beat    kit.Beat
	said    string
}

// New returns the pull request browser.
func New() proto.Component {
	b := &browser{prs: sample.PRs(), checks: map[int][]check{}, checkAt: map[int]*kit.Cursor{},
		filter: kit.NewInput(""), pending: map[rerun]int{}}
	b.load()
	return look.New(proto.KindList, "Pull requests and checks",
		"Two lists and a detail panel with fixed roles: sort, filter and close, and the selection stays on the same pull request.",
		34, 9, b)
}

// load gives every pull request its checks and puts the cursor on the first row.
func (b *browser) load() {
	for _, pr := range b.prs {
		b.checks[pr.Num] = checksOf(pr)
		b.checkAt[pr.Num] = &kit.Cursor{}
	}
	b.sel = b.list()[0].Num
}

func (b *browser) list() []sample.PR { return ordered(b.prs, b.order, b.filter.Text()) }

// current finds the selected pull request in the list. When it left the list,
// the row it was on is taken by the next one, clamped to the list.
func (b *browser) current() ([]sample.PR, int) {
	list := b.list()
	for i, pr := range list {
		if pr.Num == b.sel {
			b.at = i
			return list, i
		}
	}
	if len(list) == 0 {
		return list, -1
	}
	b.at = kit.Clamp(b.at, 0, len(list)-1)
	b.sel = list[b.at].Num
	return list, b.at
}

func (b *browser) Typing() bool { return b.typing }

func (b *browser) Hints() []proto.Hint {
	_, i := b.current()
	switch {
	case b.asking:
		return kit.Hints("y", "close it", "n/esc", "keep it open")
	case b.typing:
		return kit.Hints("type", "filter", "enter", "keep the filter", "esc", "drop the filter")
	case b.zoom:
		return kit.Hints("esc", "back to the panels", "j/k", "next and previous", "tab", "other panel")
	}
	var h []proto.Hint
	switch {
	case i < 0 && b.filter.Empty():
		// Every pull request is closed: only u, below, does something here.
	case i < 0:
		h = kit.Hints("esc", "drop the filter", "/", "change the filter")
	case b.panel == panelPRs:
		h = kit.Hints("j/k", "move", "tab", "to the checks", "enter", "zoom", "/", "filter", "s", "sort", "x", "close")
	default:
		h = kit.Hints("j/k", "move", "tab", "to the pull requests", "r", "run again", "enter", "zoom", "/", "filter")
	}
	if len(b.closed) > 0 {
		h = append(h, kit.Hints("u", "reopen #"+strconv.Itoa(b.closed[len(b.closed)-1].Num))...)
	}
	if !b.filter.Empty() && i >= 0 {
		h = append(h, kit.Hints("esc", "drop the filter")...)
	}
	return h
}

func (b *browser) Handle(k keymap.Key) bool {
	list, i := b.current()
	switch {
	case b.asking:
		b.asking = false
		if k.Name == "y" && i >= 0 {
			b.close(list[i])
		}
		return true
	case b.typing:
		switch k.Name {
		case "enter":
			b.typing = false
		case "esc":
			b.typing = false
			b.filter.Clear()
		default:
			b.filter.Key(k)
		}
		return true
	}
	switch k.Name {
	case "esc":
		switch {
		case b.zoom:
			b.zoom = false
		case !b.filter.Empty():
			b.filter.Clear()
		default:
			return false
		}
	case "/":
		b.typing, b.zoom = true, false
	case "u":
		if n := len(b.closed); n > 0 {
			pr := b.closed[n-1]
			b.closed, b.prs = b.closed[:n-1], append(b.prs, pr)
			b.sel, b.said = pr.Num, "reopened #"+strconv.Itoa(pr.Num)
		}
	case "tab", "backtab":
		b.panel = 1 - b.panel
	case "s":
		b.order = (b.order + 1) % len(sorts)
		b.said = "sorted by " + sorts[b.order].name + "; still on #" + strconv.Itoa(b.sel)
	case "enter":
		b.zoom = i >= 0 && !b.zoom
	case "x":
		b.asking = i >= 0 && b.panel == panelPRs && !b.zoom
	case "r":
		if i >= 0 && b.panel == panelChecks {
			b.runAgain(list[i].Num)
		}
	default:
		if i < 0 {
			return false
		}
		if b.panel == panelChecks {
			return b.checkAt[b.sel].Key(k, len(b.checks[b.sel]))
		}
		var cur kit.Cursor
		cur.Set(i)
		if !cur.Key(k, len(list)) {
			return false
		}
		b.at = cur.At(len(list))
		b.sel = list[b.at].Num
	}
	return true
}

func (b *browser) close(pr sample.PR) {
	for i, have := range b.prs {
		if have.Num == pr.Num {
			b.prs = append(b.prs[:i], b.prs[i+1:]...)
			break
		}
	}
	b.closed = append(b.closed, pr)
	b.said = "closed #" + strconv.Itoa(pr.Num) + "; u reopens it"
}

// runAgain starts one run of the selected check. A second press while it is
// pending starts nothing: the same write is already on its way.
func (b *browser) runAgain(pr int) {
	cs := b.checks[pr]
	c := cs[b.checkAt[pr].At(len(cs))]
	op := rerun{pr, c.name}
	if _, busy := b.pending[op]; busy {
		b.said = c.name + " on #" + strconv.Itoa(pr) + " already runs again; nothing new started"
		return
	}
	b.pending[op] = 14
	b.said = "started " + c.name + " on #" + strconv.Itoa(pr) + " again"
}

func (b *browser) Tick(now time.Time) bool {
	if len(b.pending) == 0 || !b.beat.Step(now, 200*time.Millisecond) {
		return false
	}
	b.spin++
	// In a fixed order, so that of two that end together the same one is told last.
	order := func(x, y rerun) int { return cmp.Or(cmp.Compare(x.pr, y.pr), cmp.Compare(x.name, y.name)) }
	for _, op := range slices.SortedFunc(maps.Keys(b.pending), order) {
		if left := b.pending[op]; left > 1 {
			b.pending[op] = left - 1
			continue
		}
		delete(b.pending, op)
		// The result goes to the check it was started for, not to the selection.
		for i, c := range b.checks[op.pr] {
			if c.name == op.name {
				b.checks[op.pr][i].state, b.checks[op.pr][i].secs = "passed", 19
				b.checks[op.pr][i].log = []string{"run again by you", "ok"}
			}
		}
		b.said = op.name + " on #" + strconv.Itoa(op.pr) + " passed"
	}
	return true
}
