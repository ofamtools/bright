// Package states is the feedback of the Pageton set: one sync that walks through
// the designed states. Progress that can be cancelled, a lost connection that
// retries by itself, a removal that can be undone for a few seconds, and an
// empty list that says what to do next.
package states

import (
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/pageton/ui"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

const (
	idle    = iota
	loading // first load into an empty list: skeleton rows
	syncing // refresh of rows that are already there
	waiting // connection lost: counting down to the next try
)

const (
	synced = iota
	queued
	failed
)

// doc is a document and where it stands in the sync.
type doc struct {
	rec   sample.Doc
	state int
}

type view struct {
	docs    []doc
	cur     kit.Cursor
	phase   int
	at      int  // the document being synced
	step    int  // ticks spent on it
	retry   int  // tenths of a second until the next try
	flaky   bool // the next sync loses its connection once
	stopped bool // a sync ended early and left documents behind
	gone    *doc // the removed document, while undo is open
	goneAt  int
	undo    int // tenths of a second left to undo
	spin    int
	beat    kit.Beat
	toast   kit.Toast
	help    ui.Help
}

// New returns the feedback component.
func New() proto.Component {
	v := &view{flaky: true}
	v.load(false)
	return kit.New(proto.KindFeedback, "Sync states", "Press s: progress you can cancel, a lost connection that retries, then x and u for a removal with an undo window.", 44, 13, v)
}

// load fills the list with the sample documents, as they were or freshly fetched.
func (v *view) load(fresh bool) {
	for _, d := range sample.Docs() {
		if fresh {
			d.Mins = 0
		}
		v.docs = append(v.docs, doc{rec: d})
	}
}

func (v *view) busy() bool { return v.phase != idle }

func (v *view) Hints() []proto.Hint {
	switch {
	case v.help.Open():
		return v.help.Hints()
	case v.phase == waiting:
		return kit.Hints("r", "retry now", "esc", "stop the sync", "?", "keys")
	case v.phase == loading:
		return kit.Hints("esc", "cancel the load", "?", "keys")
	case v.busy():
		return kit.Hints("esc", "cancel the sync", "j/k", "move", "?", "keys")
	}
	hs := kit.Hints("s", "sync")
	if len(v.docs) > 0 {
		hs = append(hs, kit.Hints("j/k", "move", "x", "remove")...)
	}
	if v.gone != nil {
		hs = append(hs, kit.Hints("u", "undo")...)
	}
	return append(hs, kit.Hints("?", "keys")...)
}

func (v *view) keys() []ui.Group {
	return []ui.Group{
		{Name: "Documents", Keys: kit.Hints("s", "sync all documents", "esc", "cancel a running sync",
			"r", "retry at once after a lost connection", "x", "remove the document from the list",
			"u", "undo the removal while its clock runs", "j/k  up/down", "move")},
		{Name: "Everywhere", Keys: kit.Hints("?", "this list", "esc", "stop what runs, then go back")},
	}
}

func (v *view) Handle(k keymap.Key) bool {
	if v.help.Key(k) {
		return true
	}
	switch k.Name {
	case "esc":
		if !v.busy() {
			return false
		}
		v.stop("Sync cancelled")
	case "r":
		if v.phase != waiting {
			return false
		}
		v.phase, v.retry = syncing, 0
	case "s":
		if !v.busy() {
			v.start()
		}
	case "x":
		if v.busy() || len(v.docs) == 0 {
			return false
		}
		at := v.cur.At(len(v.docs))
		d := v.docs[at]
		v.gone, v.goneAt, v.undo = &d, at, 80
		v.docs = append(v.docs[:at:at], v.docs[at+1:]...)
	case "u":
		if v.busy() || v.gone == nil {
			return false
		}
		v.docs = append(v.docs[:v.goneAt:v.goneAt], append([]doc{*v.gone}, v.docs[v.goneAt:]...)...)
		v.cur.Set(v.goneAt)
		v.toast.OK("Put back " + v.gone.rec.Title)
		v.gone = nil
	default:
		return v.cur.Key(k, len(v.docs))
	}
	return true
}

func (v *view) start() {
	v.toast.Clear()
	// The rows are counted by position now, so nothing may come back between them.
	v.stopped, v.at, v.step, v.gone = false, 0, 0, nil
	if len(v.docs) == 0 {
		v.phase = loading
		return
	}
	v.phase = syncing
	for i := range v.docs {
		v.docs[i].state = queued
	}
}

// stop ends a sync early. What was not reached is marked, not hidden.
func (v *view) stop(why string) {
	left := 0
	for i := range v.docs {
		if v.docs[i].state != synced {
			v.docs[i].state = failed
			left++
		}
	}
	v.phase, v.stopped = idle, left > 0
	if len(v.docs) == 0 {
		v.toast.Warn("Load cancelled")
		return
	}
	v.toast.Warn(why + " · " + ui.Plural(left, "document") + " left")
}

func (v *view) Tick(now time.Time) bool {
	redraw := v.toast.Tick(now)
	if !v.beat.Step(now, 100*time.Millisecond) {
		return redraw
	}
	if v.gone != nil {
		if v.undo--; v.undo <= 0 {
			v.gone = nil
		}
		redraw = true
	}
	if !v.busy() {
		return redraw
	}
	v.spin++
	switch v.phase {
	case loading:
		if v.step++; v.step >= 14 {
			v.load(true)
			v.phase = idle
			v.toast.OK("Loaded " + ui.Plural(len(v.docs), "document"))
		}
	case waiting:
		if v.retry--; v.retry <= 0 {
			v.phase = syncing
		}
	case syncing:
		if v.step++; v.step < 7 {
			break
		}
		v.step = 0
		if v.flaky && v.at == len(v.docs)*2/3 {
			v.flaky, v.phase, v.retry = false, waiting, 50
			break
		}
		v.docs[v.at].state, v.docs[v.at].rec.Mins = synced, 0
		if v.at++; v.at == len(v.docs) {
			v.phase, v.flaky = idle, true
			v.toast.OK("Sync complete · " + ui.Plural(len(v.docs), "document") + " updated")
		}
	}
	return true
}

func (v *view) status() ui.Status {
	n := strconv.Itoa(len(v.docs))
	switch v.phase {
	case loading:
		return ui.Status{Tone: ui.Busy, State: "Loading", Context: "fetching the documents", Spin: v.spin}
	case syncing:
		return ui.Status{Tone: ui.Busy, State: "Syncing", Context: strconv.Itoa(v.at) + " of " + n + " done", Spin: v.spin}
	case waiting:
		return ui.Status{Tone: ui.Fail, State: "Offline", Context: strconv.Itoa(v.at) + " of " + n + " done · the list shows what it had"}
	}
	if v.stopped {
		return ui.Status{Tone: ui.Warn, State: "Partly synced", Context: "s syncs again"}
	}
	return ui.Status{State: "Connected", Context: ui.Plural(len(v.docs), "document")}
}
