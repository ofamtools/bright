package result

import (
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/page"

	"github.com/mattn/go-runewidth"
)

const allActions = "All actions…"

// strip is the line of actions below the list: the most useful ones, and an entry for all.
type strip struct {
	fits  []page.Fit
	is    string // what fits was read for
	at    int
	focus bool // the actions have the focus, not the rows
	w     int
}

func (t *strip) resize(w int) { t.w = w }
func (t *strip) reset()       { *t = strip{w: t.w} }

// offer reads the actions when they are for something else than before, and stays on the
// same action if it is still there.
func (t *strip) offer(is string, read func() []page.Fit) {
	if is == t.is {
		return
	}
	was := ""
	if t.at < len(t.fits) {
		was = t.fits[t.at].Action
	}
	t.is, t.fits, t.at = is, read(), 0
	if i := slices.IndexFunc(t.fits, func(f page.Fit) bool { return f.Action == was }); i > 0 && i < t.chips() {
		t.at = i
	}
	t.focus = t.focus && len(t.fits) > 0
}

func (t strip) isEmpty() bool     { return len(t.fits) == 0 }
func (t strip) hasFocus() bool    { return t.focus }
func (t strip) all() []page.Fit   { return t.fits }
func (t *strip) setFocus(on bool) { t.focus = on && len(t.fits) > 0 }
func (t *strip) step(n int)       { t.goTo(t.at + n) }
func (t *strip) goTo(i int)       { t.at = max(0, min(i, t.chips())) }
func (t strip) find(id string) (page.Fit, bool) {
	if i := slices.IndexFunc(t.fits, func(f page.Fit) bool { return f.Action == id }); i >= 0 {
		return t.fits[i], true
	}
	return page.Fit{}, false
}

// current is the action in focus, or "" for the entry of all of them.
func (t strip) current() string {
	if t.at < t.chips() {
		return t.fits[t.at].Action
	}
	return ""
}

// chips is how many actions fit on the line, before the entry for all of them.
func (t strip) chips() int {
	room := t.w - runewidth.StringWidth(allActions) - 2
	for i, f := range t.fits {
		if room -= runewidth.StringWidth(f.Label) + 3; room < 0 {
			return i
		}
	}
	return len(t.fits)
}

// sentence says what will happen before it runs.
func (t strip) sentence(target string) string {
	f, ok := t.find(t.current())
	if !ok {
		return fmt.Sprintf("Search all %d actions for %s", len(t.fits), target)
	}
	text := f.Title + ": " + target
	if len(f.Asks) > 0 {
		text += " · asks for " + strings.Join(f.Asks, ", ")
	}
	if f.Confirms {
		text += " · asks before it runs"
	}
	return text
}

func (t strip) isActive(i int) bool { return i == t.at && t.focus }

func (t strip) labels() []string {
	n := t.chips()
	out := make([]string, n+1)
	for i := range n {
		out[i] = t.fits[i].Label
	}
	out[n] = allActions
	return out
}
