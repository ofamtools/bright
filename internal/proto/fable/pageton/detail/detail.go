package detail

import (
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/pageton/ui"
	"ofam.dev/mabuchii/internal/proto/kit"
)

var tabs = []string{"Summary", "Checks", "Files"}

type view struct {
	recs  []record
	at    int
	tab   int
	cur   [3]kit.Cursor // one per tab, kept when the tab or the record changes
	log   bool          // the log of the selected check is open
	spin  int
	beat  kit.Beat
	toast kit.Toast
	help  ui.Help
}

// New returns the record component.
func New() proto.Component {
	v := &view{recs: records()}
	return kit.New(proto.KindRecord, "Pull request", "One record in three tabs: tab switches, [ and ] step through the pull requests, enter opens a check's log, r runs it again.", 46, 15, v)
}

func (v *view) rec() *record { return &v.recs[v.at] }

// rows is how many rows the cursor can stand on in the current tab.
func (v *view) rows() int {
	switch v.tab {
	case 0:
		return len(v.fields())
	case 1:
		return len(v.rec().checks)
	}
	return len(v.rec().files)
}

func (v *view) Hints() []proto.Hint {
	switch {
	case v.help.Open():
		return v.help.Hints()
	case v.log:
		return kit.Hints("esc", "back to checks", "r", "run again", "?", "keys")
	}
	hs := kit.Hints("tab", "next tab", "j/k", "move", "[/]", "pull request")
	switch v.tab {
	case 0:
		hs = append(hs, kit.Hints("c", "copy value")...)
	case 1:
		hs = append(hs, kit.Hints("enter", "open log", "r", "run again")...)
	}
	return append(hs, kit.Hints("?", "keys")...)
}

func (v *view) keys() []ui.Group {
	return []ui.Group{
		{Name: "Pull request", Keys: kit.Hints("tab / backtab", "next, previous tab", "1 2 3", "Summary, Checks, Files",
			"j/k  up/down", "move", "[ / ]", "previous, next pull request",
			"c", "copy the value under the cursor", "enter", "Checks: open the log",
			"r", "Checks: run the check again")},
		{Name: "Everywhere", Keys: kit.Hints("?", "this list", "esc", "close the log, then go back")},
	}
}

func (v *view) Handle(k keymap.Key) bool {
	if v.help.Key(k) {
		return true
	}
	v.toast.Clear()
	n := len(v.recs)
	switch k.Name {
	case "esc":
		if !v.log {
			return false
		}
		v.log = false
	case "r":
		if v.tab != 1 {
			return false
		}
		c := &v.rec().checks[v.cur[1].At(len(v.rec().checks))]
		if c.state == "running" {
			v.toast.Warn(c.name + " is already running")
			break
		}
		c.state, c.left, c.secs = "running", 20, 0
		c.log = logOf(*c, v.rec().pr)
	case "tab", "backtab", "[", "]", "1", "2", "3", "enter", "c":
		if v.log {
			return true // the log is one step down: only esc and r act here
		}
		switch k.Name {
		case "tab":
			v.tab = (v.tab + 1) % len(tabs)
		case "backtab":
			v.tab = (v.tab + len(tabs) - 1) % len(tabs)
		case "[":
			v.at = (v.at + n - 1) % n
		case "]":
			v.at = (v.at + 1) % n
		case "enter":
			v.log = v.tab == 1
			return v.log
		case "c":
			if v.tab != 0 {
				return false
			}
			f := v.fields()[v.cur[0].At(len(v.fields()))]
			v.toast.OK("Copied " + f.label + " · " + strconv.Itoa(len(f.copy)) + " bytes")
		default:
			v.tab = int(k.Rune - '1')
		}
	default:
		return !v.log && v.cur[v.tab].Key(k, v.rows())
	}
	return true
}

// Tick runs the checks that were started again and lets them pass.
func (v *view) Tick(now time.Time) bool {
	redraw := v.toast.Tick(now)
	if !v.beat.Step(now, 100*time.Millisecond) {
		return redraw
	}
	for i := range v.recs {
		r := &v.recs[i]
		for j := range r.checks {
			c := &r.checks[j]
			if c.state != "running" {
				continue
			}
			redraw = true
			if c.left < 0 {
				continue // still running upstream: only the spinner moves
			}
			if c.left--; c.left%10 == 0 {
				c.secs++
			}
			if c.left == 0 {
				c.state = "passed"
				c.log = logOf(*c, r.pr)
				v.toast.OK(c.name + " passed on #" + strconv.Itoa(r.pr.Num))
			}
		}
	}
	if redraw {
		v.spin++
	}
	return redraw
}
