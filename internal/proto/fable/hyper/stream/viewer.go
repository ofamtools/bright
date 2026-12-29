package stream

import (
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/look"
	"ofam.dev/mabuchii/internal/proto/kit"
)

const (
	drawerNone = iota
	drawerDetails
	drawerErrors
)

var levelNames = []string{"all", "warn and up", "errors only"}

// viewer is the window on the journal: where it stands, what it filters, and
// which drawer is open.
type viewer struct {
	log    journal
	follow bool
	sel    int // seq of the selected line
	behind int // lines that arrived since following stopped
	level  int
	search kit.Input
	typing bool
	drawer int
	errAt  kit.Cursor
	win    kit.Cursor
	op     operation
	toast  kit.Toast
	spin   int
	beat   kit.Beat
}

// New returns the event log, following its end.
func New() proto.Component {
	v := &viewer{follow: true, search: kit.NewInput("")}
	v.fill(40)
	return look.New(proto.KindFeedback, "Event log",
		"A log that follows its end until you scroll back, an error list that stays, and a retry you cannot start twice.",
		34, 12, v)
}

// fill plays the first lines, so the log has a past to scroll back to.
func (v *viewer) fill(n int) {
	for range n {
		v.log.play()
	}
}

// lines finds the selected line among the shown ones. Following means the
// last line. A selected line that left the view gives its place to the next.
func (v *viewer) lines() ([]event, int) {
	list := v.log.matching(v.level, v.search.Text())
	if len(list) == 0 {
		return list, -1
	}
	at := len(list) - 1
	if !v.follow {
		for i, e := range list {
			if e.seq >= v.sel {
				at = i
				break
			}
		}
	}
	v.sel = list[at].seq
	return list, at
}

func (v *viewer) Typing() bool { return v.typing }

func (v *viewer) Hints() []proto.Hint {
	switch {
	case v.typing:
		return kit.Hints("type", "search", "enter", "keep the search", "esc", "drop the search")
	case v.drawer == drawerErrors:
		return kit.Hints("j/k", "error", "enter", "find it in the log", "esc", "close the list")
	}
	var h []proto.Hint
	if v.follow {
		h = kit.Hints("space", "pause", "k", "scroll back")
	} else {
		h = kit.Hints("space", "follow again", "j/k", "move")
	}
	h = append(h, kit.Hints("e", "errors ("+strconv.Itoa(len(v.log.failures()))+")")...)
	switch {
	case v.op.canCancel():
		h = append(h, kit.Hints("c", "cancel the retry")...)
	case !v.op.busy():
		h = append(h, kit.Hints("r", "retry ci watch")...)
	}
	h = append(h, kit.Hints("enter", "details", "/", "search", "v", "level: "+levelNames[(v.level+1)%3])...)
	if v.drawer != drawerNone || !v.search.Empty() {
		h = append(h, kit.Hints("esc", "close")...)
	}
	return h
}

func (v *viewer) Handle(k keymap.Key) bool {
	list, at := v.lines()
	if v.typing {
		switch k.Name {
		case "enter":
			v.typing = false
		case "esc":
			v.typing = false
			v.search.Clear()
		default:
			v.search.Key(k)
		}
		return true
	}
	if v.drawer == drawerErrors && v.handleErrors(k) {
		return true
	}
	switch k.Name {
	case "esc":
		switch {
		case v.drawer != drawerNone:
			v.drawer = drawerNone
		case !v.search.Empty():
			v.search.Clear()
		default:
			return false
		}
	case "space":
		v.follow, v.behind = !v.follow, 0
	case "end", "G":
		v.follow, v.behind = true, 0
	case "/":
		v.typing = true
	case "v":
		v.level = (v.level + 1) % 3
	case "e":
		v.drawer = map[bool]int{true: drawerNone, false: drawerErrors}[v.drawer == drawerErrors]
		v.errAt.Set(len(v.log.failures()))
	case "enter":
		// Looking at one line is a move of your own: the log stops following.
		v.drawer = map[bool]int{true: drawerNone, false: drawerDetails}[v.drawer == drawerDetails]
		v.follow = v.follow && v.drawer == drawerNone
	case "r":
		if v.op.start() {
			v.toast.Clear()
		} else {
			v.toast.Warn(v.op.name() + " is still on its way: nothing was started twice")
		}
	case "c":
		if !v.op.cancel() {
			return false
		}
	default:
		if at < 0 {
			return false
		}
		var cur kit.Cursor
		cur.Set(at)
		if !cur.Key(k, len(list)) {
			return false
		}
		// Any move of your own stops following; only space or G takes it up again.
		v.follow = false
		v.sel = list[cur.At(len(list))].seq
	}
	return true
}

func (v *viewer) handleErrors(k keymap.Key) bool {
	errs := v.log.failures()
	if k.Name != "enter" {
		return v.errAt.Key(k, len(errs))
	}
	if len(errs) == 0 {
		return true
	}
	e := errs[v.errAt.At(len(errs))]
	if _, dropped := v.log.kept(); e.seq < dropped {
		v.toast.Warn("that line left the log; the error list still has it")
		return true
	}
	v.follow, v.sel, v.level, v.drawer = false, e.seq, 0, drawerDetails
	v.search.Clear()
	return true
}

// Tick brings a new line every 600ms, moves the retry on, and fades the toast.
// Lines arrive whether or not they are looked at.
func (v *viewer) Tick(now time.Time) bool {
	changed := v.toast.Tick(now)
	if !v.beat.Step(now, 600*time.Millisecond) {
		if v.op.busy() {
			v.spin++
			return true
		}
		return changed
	}
	v.spin++
	if e := v.log.play(); e.level == levelError {
		v.toast.Warn("new error from " + e.src + ": e lists all of them")
	}
	if line, level := v.op.step(); line != "" {
		v.log.add(level, "retry", line)
		if !v.follow {
			v.behind++
		}
	}
	if !v.follow {
		v.behind++
	}
	return true
}
