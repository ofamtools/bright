package optimistic

import (
	"maps"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// Change is all that one act of the owner changes: other values of records, new records, and
// relations that come or go. It is shown as a whole and taken back as a whole. Each step gives a
// new Change; the first record named is the one that it is about.
type Change struct {
	parts []part
	links []link
}

// Setting is a Change of one record. rec is the record as drawn, set has absolute values, never
// "the other one"; nil removes a property.
func Setting(rec domain.Record, set map[string]any) Change { return Change{}.Set(rec, set) }

// Making is a Change that makes one record. Its ID is known from the start, so that what comes
// after it can name it already.
func Making(ref domain.Ref, props map[string]any) Change { return Change{}.Make(ref, props) }

// Set adds other values of a record. They are refused when somebody else changed the same ones.
func (c Change) Set(rec domain.Record, set map[string]any) Change {
	return c.with(newPart(rec, set, true))
}

// Follow adds values that only follow from the rest, such as the order of a list. Whoever saves
// the change works them out again, so nobody is asked whether they still are what they were.
func (c Change) Follow(rec domain.Record, set map[string]any) Change {
	return c.with(newPart(rec, set, false))
}

// Note adds what the owner did with a record, such as looking at it. That does not make the record
// newer, and nobody has to be asked about it.
func (c Change) Note(rec domain.Record, set map[string]any) Change {
	return c.with(newPart(rec, set, false).noted())
}

// Make adds a new record.
func (c Change) Make(ref domain.Ref, props map[string]any) Change {
	set := plainProps(props)
	if _, given := set["tags"]; !given {
		if tags := domain.AutoTagsForKind(ref.Kind); len(tags) > 0 {
			set["tags"] = plain(tags)
		}
	}
	return c.with(part{ref: ref, set: set, made: true})
}

// Link adds a relation that comes.
func (c Change) Link(from domain.Ref, edge string, to domain.Ref) Change {
	return c.and(link{from: from, edge: edge, to: to})
}

// Unlink adds a relation that goes.
func (c Change) Unlink(from domain.Ref, edge string, to domain.Ref) Change {
	return c.and(link{from: from, edge: edge, to: to, gone: true})
}

// Also gives the record that it is about these values too, as if they had been named with the first
// ones.
func (c Change) Also(set map[string]any) Change {
	if len(c.parts) == 0 || len(set) == 0 {
		return c
	}
	parts := slices.Clone(c.parts)
	parts[0] = parts[0].also(set)
	return Change{parts: parts, links: c.links}
}

func (c Change) with(p part) Change {
	return Change{parts: append(slices.Clip(c.parts), p), links: c.links}
}

func (c Change) and(l link) Change {
	return Change{parts: c.parts, links: append(slices.Clip(c.links), l)}
}

// Empty is true for a Change that changes nothing.
func (c Change) Empty() bool { return len(c.parts)+len(c.links) == 0 }

// Ref is the record that it is about.
func (c Change) Ref() domain.Ref {
	switch {
	case len(c.parts) > 0:
		return c.parts[0].on()
	case len(c.links) > 0:
		return c.links[0].start()
	}
	return domain.Ref{}
}

// Names are the properties of that record that it changes. Without any, it is about relations.
func (c Change) Names() []string {
	if len(c.parts) == 0 {
		return nil
	}
	return c.parts[0].names()
}

// Makes is true when that record is a new one.
func (c Change) Makes() bool { return len(c.parts) > 0 && c.parts[0].isNew() }

// Made is the record that it is about when that is a new one, as it is shown until it is saved.
func (c Change) Made(at time.Time) (domain.Record, bool) {
	if !c.Makes() {
		return domain.Record{}, false
	}
	return c.newRecord(c.Ref(), at)
}

// Quiet is true when it only notes what the owner did.
func (c Change) Quiet() bool {
	return len(c.links) == 0 && !slices.ContainsFunc(c.parts, func(p part) bool { return !p.Quiet() })
}

// Refs are all records that it changes or makes, each once.
func (c Change) Refs() (refs []domain.Ref) {
	for _, p := range c.parts {
		if !slices.Contains(refs, p.on()) {
			refs = append(refs, p.on())
		}
	}
	return refs
}

// Links are the relations that come and go.
func (c Change) Links() []Link {
	out := make([]Link, len(c.links))
	for i, l := range c.links {
		out[i] = l
	}
	return out
}

// comes is true when it makes this relation.
func (c Change) comes(from domain.Ref, edge string, to domain.Ref) bool {
	return slices.Contains(c.links, link{from: from, edge: edge, to: to})
}

// Parts are its records, in the order in which they were named.
func (c Change) Parts() []Part {
	out := make([]Part, len(c.parts))
	for i, p := range c.parts {
		out[i] = p
	}
	return out
}

// alone is true when it is about other values of one record, and nothing else.
func (c Change) alone() bool {
	return len(c.parts) == 1 && len(c.links) == 0 && !c.parts[0].isNew()
}

// instead is true when this Change leaves nothing of an older one: both set the same properties
// of the same one record.
func (c Change) instead(older Change) bool {
	return c.alone() && older.alone() && c.Ref() == older.Ref() && slices.Equal(c.Names(), older.Names())
}

// apply gives a record the form that it will have.
func (c Change) apply(rec domain.Record, at time.Time) domain.Record {
	for _, p := range c.parts {
		rec = p.apply(rec, at)
	}
	return rec
}

// newRecord is a record that it makes.
func (c Change) newRecord(ref domain.Ref, at time.Time) (domain.Record, bool) {
	i := slices.IndexFunc(c.parts, func(p part) bool { return p.isNew() && p.on() == ref })
	if i < 0 {
		return domain.Record{}, false
	}
	return c.parts[i].record(at)
}

// again is the same Change, asked for now: somebody who changed the same before that is no reason
// to refuse it any more.
func (c Change) again(now func(domain.Ref) (domain.Record, bool)) Change {
	next := Change{parts: make([]part, len(c.parts)), links: c.links}
	for i, p := range c.parts {
		next.parts[i] = p.again(now)
	}
	return next
}

// newer has the values of a later Change of the same properties, and still knows what they were
// before the first one.
func (c Change) newer(later Change) Change {
	return Change{parts: []part{c.parts[0].newer(later.parts[0])}}
}

// after is the same Change once an earlier one of the owner is saved: what that one set is now what
// he looked at, in the form in which it was saved.
func (c Change) after(earlier Change, now func(domain.Ref) (domain.Record, bool)) Change {
	next := Change{parts: make([]part, len(c.parts)), links: c.links}
	for i, p := range c.parts {
		next.parts[i] = p.after(earlier, now)
	}
	return next
}

func (c Change) conflicts(now domain.Record, same func(a, b any) bool) (names []string) {
	for _, p := range c.parts {
		if p.on() == now.Ref() {
			names = append(names, p.conflicts(now, same)...)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func (c Change) value(ref domain.Ref, name string) (any, bool) {
	for _, p := range slices.Backward(c.parts) {
		if v, ok := p.value(name); ok && p.on() == ref {
			return v, true
		}
	}
	return nil, false
}

// Part is what a Change does to one record.
type Part interface {
	Ref() domain.Ref
	New() bool             // the record is made
	Quiet() bool           // the record does not get newer by it
	Patch() map[string]any // a copy
}

// part is that. checked parts are refused when was is not true any more.
type part struct {
	ref           domain.Ref
	set, was      map[string]any
	made, checked bool
	quiet         bool
}

func newPart(rec domain.Record, set map[string]any, checked bool) part {
	p := part{ref: rec.Ref(), set: plainProps(set), was: make(map[string]any, len(set)), checked: checked}
	for name := range set {
		p.was[name], _ = rec.Prop(name)
	}
	return p
}

func (p part) Ref() domain.Ref       { return p.ref }
func (p part) New() bool             { return p.made }
func (p part) Quiet() bool           { return p.quiet }
func (p part) Patch() map[string]any { return maps.Clone(p.set) }

func (p part) on() domain.Ref  { return p.ref }
func (p part) isNew() bool     { return p.made }
func (p part) names() []string { return slices.Sorted(maps.Keys(p.set)) }

// noted is the same as a mere note.
func (p part) noted() part {
	p.quiet = true
	return p
}

func (p part) value(name string) (any, bool) {
	v, ok := p.set[name]
	return v, ok
}

// apply never writes to rec, which is shared. A new record that is there by now is saved, and
// saved is what counts.
func (p part) apply(rec domain.Record, at time.Time) domain.Record {
	if p.made || rec.Ref() != p.ref {
		return rec
	}
	if p.quiet || rec.UpdatedAt.After(at) { // somebody wrote later, and a record does not get older
		at = rec.UpdatedAt
	}
	out, _, err := Patched(rec, p.set, at)
	if err != nil {
		return rec // the writer refuses it too, and says why
	}
	return out
}

func (p part) record(at time.Time) (domain.Record, bool) {
	rec, _, err := Patched(domain.Record{Kind: p.ref.Kind, ID: p.ref.ID, CreatedAt: at}, p.set, at)
	return rec, err == nil
}

func (p part) again(now func(domain.Ref) (domain.Record, bool)) part {
	if rec, ok := now(p.ref); ok && !p.made {
		next := newPart(rec, p.set, p.checked)
		next.quiet = p.quiet
		return next
	}
	return p
}

func (p part) also(set map[string]any) part {
	next := part{ref: p.ref, set: plainProps(set), was: p.was, made: p.made, checked: p.checked, quiet: p.quiet}
	for name, value := range p.set {
		if _, given := next.set[name]; !given {
			next.set[name] = value
		}
	}
	return next
}

func (p part) after(earlier Change, now func(domain.Ref) (domain.Record, bool)) part {
	rec, ok := now(p.ref)
	if !ok || p.made || !p.checked {
		return p
	}
	was := maps.Clone(p.was)
	for name := range was {
		if _, set := earlier.value(p.ref, name); set {
			was[name], _ = rec.Prop(name)
		}
	}
	return part{ref: p.ref, set: p.set, was: was, checked: p.checked, quiet: p.quiet}
}

func (p part) newer(later part) part {
	return part{ref: p.ref, set: later.Patch(), was: p.was, checked: p.checked, quiet: p.quiet}
}

func (p part) conflicts(now domain.Record, same func(a, b any) bool) (names []string) {
	if !p.checked {
		return nil
	}
	for name, old := range p.was {
		if is, _ := now.Prop(name); !same(is, old) && !same(is, p.set[name]) {
			names = append(names, name)
		}
	}
	return names
}

// Link is a relation that comes or goes.
type Link interface {
	Ends() (from domain.Ref, edge string, to domain.Ref)
	Gone() bool
}

type link struct {
	from, to domain.Ref
	edge     string
	gone     bool
}

func (l link) Ends() (domain.Ref, string, domain.Ref) { return l.from, l.edge, l.to }
func (l link) Gone() bool                             { return l.gone }
func (l link) start() domain.Ref                      { return l.from }

func plainProps(props map[string]any) map[string]any {
	out := make(map[string]any, len(props))
	for name, value := range props {
		out[name] = plain(value)
	}
	return out
}
