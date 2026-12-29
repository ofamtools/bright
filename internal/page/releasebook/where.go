package releasebook

import (
	"cmp"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Way is how a branch that was handed in goes on.
type Way string

const (
	Unknown     Way = ""
	IsOut       Way = "out"
	IsInWork    Way = "in work" // in a release that is at work
	GoesNext    Way = "next"
	BeingReady  Way = "getting ready"
	WaitsForYou Way = "waits"
	InRepair    Way = "repair"
	GivenUp     Way = "given up"
)

// Where is a branch now: how it goes on, and the release that has it.
type Where struct {
	way Way
	in  Release
}

func (w Where) Way() Way { return w.way }

// Release is the one that it is in, if that is known.
func (w Where) Release() Release { return w.in }

// Color is the colour of that way on every page, and Tone its name.
func (w Where) Color(pal render.Palette) vt.Color {
	switch w.Tone() {
	case "orange":
		return pal.Orange
	case "blue":
		return pal.Blue
	case "amber":
		return pal.Amber
	case "cyan":
		return pal.Cyan
	}
	return pal.Muted
}

func (w Where) Tone() string {
	switch w.way {
	case WaitsForYou:
		return "orange"
	case GoesNext, BeingReady:
		return "blue"
	case IsInWork, InRepair:
		return "amber"
	case IsOut:
		return "cyan"
	}
	return "muted"
}

// Moves is true while it is on its way without you.
func (w Where) Moves() bool {
	return slices.Contains([]Way{IsInWork, GoesNext, BeingReady, InRepair}, w.way)
}

func (w Where) Text() string {
	switch known := w.in.ID() != ""; w.way {
	case IsOut:
		if !known {
			return "on main"
		}
		return "in " + w.in.Version()
	case IsInWork:
		if !known {
			return "at work"
		}
		return "goes into " + w.in.Version()
	case GoesNext:
		return "goes next"
	case BeingReady:
		return "is made ready"
	case WaitsForYou:
		return "waits for you"
	case InRepair:
		return "in repair"
	case GivenUp:
		return "given up"
	}
	return ""
}

// ofParts is the last release that has one of the parts, when it is out or at work with it.
func (b *Book) ofParts(parts []Part, since time.Time) (Where, bool) {
	for _, p := range slices.Backward(parts) {
		r, ok := b.Release(p.releaseID())
		if !ok || !p.in() || r.At().Before(since) {
			continue
		}
		if r.Out() {
			return Where{IsOut, r}, true
		}
		if r.State() == domain.ReleaseAtWork {
			return Where{IsInWork, r}, true
		}
	}
	return Where{}, false
}

// WhereIs says where an entry of a queue is now.
func (b *Book) WhereIs(entryID string) Where {
	e, ok := b.Entry(entryID)
	if !ok {
		return Where{}
	}
	return b.stands(e)
}

// stands is where one entry is, whatever was handed in after it.
func (b *Book) stands(e domain.Record) Where {
	if w, ok := b.ofParts(b.parts[e.ID], time.Time{}); ok {
		return w
	}
	if branch := e.StringProp("branch"); branch != "" { // it can go out without its queue, too
		if w, ok := b.ofParts(b.parts["branch "+branch], domain.EntryTime(e, "handedInAt")); ok {
			return w
		}
	}
	return Where{way: map[string]Way{
		domain.EntryReady: GoesNext, domain.EntryTaken: IsInWork, domain.EntryGettingReady: BeingReady, domain.EntryWaitsForYou: WaitsForYou,
		domain.EntryStopped: WaitsForYou, domain.EntryGivenBack: InRepair, domain.EntryDone: IsOut, domain.EntryClosed: GivenUp,
	}[e.StringProp("state")]}
}

// Now says where the branch of a part is now.
func (b *Book) Now(p Part) Where {
	if w := b.WhereIs(p.entry()); w.Way() != Unknown {
		return w
	}
	w, _ := b.ofParts(b.parts["branch "+p.branch()], time.Time{})
	return w
}

// Branch is an entry of a queue that is in no version yet.
type Branch struct {
	rec   domain.Record
	where Where
	tried int
	last  Part
	why   string // the last part did not go along
}

func (h Branch) Record() domain.Record { return h.rec }
func (h Branch) Title() string {
	return FirstLine(h.rec.Title())
}
func (h Branch) Where() Where { return h.where }

// At is when it was handed in first.
func (h Branch) At() time.Time { return domain.EntryTime(h.rec, "handedInAt") }

// Why says why it is not out yet.
func (h Branch) Why() string {
	why := FirstLine(h.rec.StringProp("reason"))
	if why == "" && h.last.known() {
		why = h.why
	}
	switch {
	case h.where.Way() == GoesNext && h.tried > 0:
		return "ready, tried " + times(h.tried) + with(": ", why)
	case h.where.Way() == GoesNext:
		return "ready" + with(": ", why)
	case why != "":
		return why
	case h.rec.StringProp("state") == domain.EntryStopped:
		return "it was stopped before it was ready"
	case h.where.Way() == InRepair:
		return "it was given back"
	case h.where.Way() == BeingReady:
		return "it is checked and reviewed"
	}
	return ""
}

// branch reads how an entry of a queue stands, and how often it or one before it was tried.
func (b *Book) branch(e domain.Record) Branch {
	h := Branch{rec: e, where: b.WhereIs(e.ID)}
	tries := map[string]bool{}
	for n := 0; e.ID != "" && n < 20; n++ {
		of := b.parts[e.ID]
		for _, p := range of {
			tries[p.runID()+" "+p.releaseID()] = true
		}
		if len(of) > 0 {
			h = h.triedAs(of[len(of)-1], b.Why(of[len(of)-1]))
		}
		e = b.entries[e.StringProp("replacesId")]
	}
	return h.times(len(tries))
}

func (h Branch) times(n int) Branch { h.tried = n; return h }

// triedAs notes the last part that it had. A later one is known already.
func (h Branch) triedAs(p Part, why string) Branch {
	if !h.last.known() {
		h.last, h.why = p, why
	}
	return h
}

// NotOut are the branches that were handed in and are in no version, and on their way or waiting for
// you. What needs you comes first, then the newest.
func (b *Book) NotOut() []Branch {
	repos := b.Repos()
	var out []Branch
	for id, e := range b.entries {
		if b.newer[id] != "" || !slices.Contains(repos, b.RepoOf(e)) {
			continue
		}
		if w := b.WhereIs(id).Way(); w == GoesNext || w == BeingReady || w == WaitsForYou || w == InRepair {
			out = append(out, b.branch(e))
		}
	}
	first := func(h Branch) int {
		if h.Where().Way() == WaitsForYou {
			return 0
		}
		return 1
	}
	slices.SortFunc(out, func(x, y Branch) int {
		return cmp.Or(first(x)-first(y), y.At().Compare(x.At()), cmp.Compare(x.Record().ID, y.Record().ID))
	})
	return out
}
