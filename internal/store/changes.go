package store

import (
	"encoding/json"
	"maps"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// touch names a record that a write may have changed. The relations that start at a record
// always go with it, because its properties make some of them.
type touch struct {
	ref    domain.Ref
	record bool // the record itself, and not only its relations
	around bool // also the relations that end at it
}

// linked: a relation that starts at ref came, went or has other data.
func linked(ref domain.Ref) touch { return touch{ref: ref} }

// wrote: the properties of ref are other ones.
func wrote(ref domain.Ref) touch { return touch{ref: ref, record: true} }

// replaced: ref came back, went, or a record has this name now or had it before.
func replaced(ref domain.Ref) touch { return touch{ref: ref, record: true, around: true} }

func (t touch) and(other touch) touch {
	return touch{ref: t.ref, record: t.record || other.record, around: t.around || other.around}
}

func (t touch) on() domain.Ref  { return t.ref }
func (t touch) hasRecord() bool { return t.record }
func (t touch) hasAround() bool { return t.around }

// maxLogged is how many touches are remembered. Who asks for older ones reads everything.
const maxLogged = 4000

// changeLog knows which records the last epochs were about. Its fields are guarded by Store.mu.
// Whatever it is not sure of, it does not know.
type changeLog struct {
	from  int64 // what was written after this epoch is known
	last  int64 // the newest epoch that it heard of
	known []loggedTouch
}

type loggedTouch struct {
	epoch int64
	what  touch
}

func (t loggedTouch) at() int64    { return t.epoch }
func (t loggedTouch) touch() touch { return t.what }

// begin forgets everything up to and including this epoch.
func (l *changeLog) begin(epoch int64) { l.from, l.last, l.known = epoch, epoch, nil }

func (l *changeLog) add(epoch int64, touches []touch) {
	if epoch != l.last+1 { // somebody moved the epoch and did not say why
		l.begin(epoch)
		return
	}
	l.last = epoch
	for _, t := range touches {
		l.known = append(l.known, loggedTouch{epoch: epoch, what: t})
	}
	if over := len(l.known) - maxLogged; over > 0 {
		cut := over + maxLogged/2
		l.from = max(l.from, l.known[cut-1].at())
		l.known = slices.Clone(l.known[cut:])
	}
}

// since is what was touched after an epoch, up to now. ok is false when that is not known.
func (l *changeLog) since(epoch, now int64) (touched map[domain.Ref]touch, ok bool) {
	if epoch < l.from || epoch > now || now != l.last {
		return nil, false
	}
	touched = map[domain.Ref]touch{}
	for _, logged := range slices.Backward(l.known) {
		if logged.at() <= epoch {
			break
		}
		t := logged.touch()
		touched[t.on()] = t.and(touched[t.on()])
	}
	return touched, true
}

// moveEpochLocked is the way to move the epoch: it says with it what the write touches. Call it
// while mu is held for writing, before the write can be seen, and name too much rather than too
// little. A write that is rolled back does no harm.
func (s *Store) moveEpochLocked(touches ...touch) int64 {
	epoch := s.epoch.Add(1)
	s.changes.add(epoch, touches)
	s.memory.nudge()
	return epoch
}

// moveEpochBlindLocked moves the epoch for a write that can not say what it touches.
func (s *Store) moveEpochBlindLocked() int64 {
	epoch := s.epoch.Add(1)
	s.changes.begin(epoch)
	s.memory.nudge()
	return epoch
}

// anyRecord is the reference of a signal that stands for all records and relations.
var anyRecord = domain.Ref{Kind: "*", ID: "*"}

// touchedKey is where an event says what it touched, when that is more than its own record.
const touchedKey = "touched"

// loggedRef is a touch as an event keeps it, for the other processes that show the data.
type loggedRef struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Record bool   `json:"record,omitempty"`
	Around bool   `json:"around,omitempty"`
}

// logTouches puts them into the payload of an event. More than another process would read one by
// one are left out.
func logTouches(payload map[string]any, touches []touch) {
	if len(touches) > mostTouched {
		return
	}
	list := make([]loggedRef, len(touches))
	for i, t := range touches {
		list[i] = loggedRef{Kind: t.on().Kind, ID: t.on().ID, Record: t.hasRecord(), Around: t.hasAround()}
	}
	payload[touchedKey] = list
}

// outsideTouches is what an event of another process touched. logged is what the event itself says
// of it, and renamed that the record had another name before. ok is false for anything that does not
// name all that it changed.
func outsideTouches(ev domain.Event, renamed bool, logged string) (touches []touch, ok bool) {
	if ev.Ref == anyRecord {
		return nil, false
	}
	if logged != "" {
		var list []loggedRef
		if err := json.Unmarshal([]byte(logged), &list); err != nil {
			return nil, false
		}
		for _, l := range list {
			touches = append(touches, touch{ref: domain.Ref{Kind: l.Kind, ID: l.ID}, record: l.Record, around: l.Around})
		}
		return touches, true
	}
	switch ev.Kind {
	case "relation.created", "relation.deleted":
		return []touch{linked(ev.Ref)}, true
	case "record.created", "record.updated":
		return []touch{wrote(ev.Ref)}, !renamed
	case "record.deleted":
		return []touch{replaced(ev.Ref)}, true
	}
	return nil, false // an undo from before events named what they touched
}

// Changes is what a Window took in when it was refreshed.
type Changes struct {
	whole   bool
	records []domain.Ref
	links   []domain.Relation
}

// Whole is true when everything was read anew, so that anything can be another.
func (c Changes) Whole() bool { return c.whole }

// Records are the records that came, went or are not the same. It is empty for Whole.
func (c Changes) Records() []domain.Ref { return c.records }

// Links are the relations that came and those that went. It is empty for Whole.
func (c Changes) Links() []domain.Relation { return c.links }

// and adds what changed after c. For more than anybody would look through one by one, everything
// can be another.
func (c Changes) and(later Changes) Changes {
	if c.whole || later.whole || len(c.records)+len(later.records)+len(c.links)+len(later.links) > maxLogged {
		return Changes{whole: true}
	}
	records, seen := make([]domain.Ref, 0, len(c.records)+len(later.records)), map[domain.Ref]bool{}
	for _, ref := range slices.Concat(c.records, later.records) {
		if !seen[ref] {
			seen[ref], records = true, append(records, ref)
		}
	}
	return Changes{records: records, links: append(slices.Clone(c.links), later.links...)}
}

// Kind is true when a record of one of these kinds may be another.
func (c Changes) Kind(kinds ...string) bool {
	return c.whole || slices.ContainsFunc(c.records, func(ref domain.Ref) bool { return slices.Contains(kinds, ref.Kind) })
}

// LinkedBy is true when a relation with one of these edges may be another.
func (c Changes) LinkedBy(edges ...string) bool {
	return c.whole || slices.ContainsFunc(c.links, func(rel domain.Relation) bool { return slices.Contains(edges, rel.Edge) })
}

// sortedTouches gives the touches in a fixed order.
func sortedTouches(touched map[domain.Ref]touch) []touch {
	return slices.SortedFunc(maps.Values(touched), func(a, b touch) int { return compareRefs(a.on(), b.on()) })
}
