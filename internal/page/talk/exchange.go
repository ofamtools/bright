package talk

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
)

const (
	messagesRead  = 300
	taskStartText = "Work through the current task"
)

// Exchange is one turn: a text that went to the agent, and its answer. from names who sent
// the text when it was not the owner.
type Exchange struct {
	turn domain.Record
	from string
}

func (e Exchange) Turn() domain.Record { return e.turn }
func (e Exchange) From() string        { return e.from }

// Senders knows who sent a text that is not from the owner.
type Senders struct{ byTurn map[string]string }

func LoadSenders(s page.Snapshot) Senders {
	out := Senders{byTurn: map[string]string{}}
	for _, m := range s.Latest("message", messagesRead) {
		if id := m.StringProp("turnId"); id != "" {
			if strings.TrimSpace(m.StringProp("fromPaneId")) == "" &&
				domain.TurnInitiatedByFromOrigin(m.StringProp("from")) == domain.TurnInitiatedByOwner {
				continue
			}
			out.byTurn[id] = cmp.Or(s.PaneTitle(m.StringProp("fromPaneId")), m.StringProp("from"), "another pane")
		}
	}
	return out
}

// Exchange is a turn with who sent its text.
func (from Senders) Exchange(s page.Snapshot, turn domain.Record) Exchange {
	return Exchange{turn: turn, from: from.of(s, turn)}
}

// of looks only at how the text begins, so what the record holds of it is enough.
func (from Senders) of(s page.Snapshot, turn domain.Record) string {
	text := strings.TrimSpace(turn.StringProp("prompt"))
	if stripped, ok := domain.StripContinuedPrefix(text); ok {
		text = stripped
	}
	if rest, ok := strings.CutPrefix(text, "[From "); ok {
		if name, _, closed := strings.Cut(rest, "]"); closed && len(name) < 80 {
			id, role, _ := strings.Cut(name, ",")
			if title := s.PaneTitle(strings.TrimSpace(id)); title != "" && title != strings.TrimSpace(id) {
				if strings.Contains(strings.ToLower(title), strings.ToLower(strings.TrimSpace(role))) {
					return title
				}
				return title + "," + role
			}
			return name
		}
	}
	if who := from.byTurn[turn.ID]; who != "" {
		return who
	}
	if strings.HasPrefix(text, taskStartText) {
		return "Mabuchii, to start the task"
	}
	return ""
}

// Mine leaves out the texts that the owner did not send.
func Mine(list []Exchange) []Exchange {
	return slices.DeleteFunc(slices.Clone(list), func(ex Exchange) bool { return ex.From() != "" })
}

// Reader is where the owner reads in a conversation: which exchange, and how far down.
type Reader struct {
	turnID    string // empty follows the newest
	scroll    int
	lines     int
	rows      int
	scrolloff int
	pastEnd   bool
	seek      bool // go down to the first marked line
}

// SetScroll configures the scrolloff margin and scroll-past-end behavior.
func (r *Reader) SetScroll(scrolloff int, pastEnd bool) {
	r.scrolloff = max(0, scrolloff)
	r.pastEnd = pastEnd
}

// At is the place of the exchange on screen in list.
func (r *Reader) At(list []Exchange) int {
	if i := slices.IndexFunc(list, func(ex Exchange) bool { return ex.Turn().ID == r.turnID }); i >= 0 {
		return i
	}
	return len(list) - 1
}

func (r *Reader) Current(list []Exchange) (Exchange, bool) {
	if len(list) == 0 {
		return Exchange{}, false
	}
	return list[r.At(list)], true
}

// Show goes to exchange i. The newest one is followed when new ones come.
func (r *Reader) Show(list []Exchange, i int) {
	if len(list) == 0 {
		return
	}
	i = max(0, min(i, len(list)-1))
	r.turnID, r.scroll, r.seek = list[i].Turn().ID, 0, true
	if i == len(list)-1 {
		r.turnID = ""
	}
}

// Stay shows a turn and stays on it, also when it is the newest. Without one it follows the
// newest from the top.
func (r *Reader) Stay(turnID string) { r.turnID, r.scroll, r.seek = turnID, 0, true }

// Leave goes to the exchange before the current one, or else after it, when the current one
// is about to leave the list.
func (r *Reader) Leave(list []Exchange) {
	switch at := r.At(list); {
	case at > 0:
		r.Stay(list[at-1].Turn().ID)
	case len(list) > 1:
		r.Stay(list[1].Turn().ID)
	}
}

func (r *Reader) Scroll() int { return r.scroll }

func (r *Reader) hidden() int {
	if r.lines <= r.rows {
		return 0
	}
	if r.pastEnd {
		return list.MaxTopPastEnd(r.lines, r.rows, r.scrolloff)
	}
	return max(0, r.lines-r.rows)
}

func (r *Reader) ScrollBy(lines int) { r.scroll = max(0, min(r.scroll+lines, r.hidden())) }

// Step scrolls inside a long exchange. It is false at the end of it.
func (r *Reader) Step(lines int) bool {
	if lines > 0 && r.scroll < r.hidden() || lines < 0 && r.scroll > 0 {
		r.ScrollBy(lines)
		return true
	}
	return false
}

// Settle brings the scroll position back into range for this text in rows lines.
func (r *Reader) Settle(lines []Line, rows int) {
	r.lines, r.rows = len(lines), rows
	if r.seek && rows > 0 {
		if at := slices.IndexFunc(lines, Line.Marked); at >= rows-2 {
			r.scroll = at - 2
		}
		r.seek = false
	}
	r.ScrollBy(0)
}

func agoText(at, now time.Time) string {
	if age := domain.AgeSince(at, now); age != "" && age != "now" {
		return "  ·  " + age + " ago"
	}
	return ""
}

// StepNote says where older and newer exchanges are.
func StepNote(at, n int) string {
	switch {
	case n < 2:
		return ""
	case at == n-1:
		return page.JoinHints("newest", page.Hint("older", "h"))
	case at == 0:
		return page.JoinHints("oldest", page.Hint("newer", "l"))
	}
	return page.JoinHints(page.Hint("older", "h"), page.Hint("newer", "l"))
}
