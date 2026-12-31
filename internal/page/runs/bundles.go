package runs

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dispatched"
	"ofam.dev/mabuchii/internal/page/releasebook"
)

// bundle is what several runs worked for, with these runs. They are one row of the list.
type bundle struct {
	of    releasebook.Bundle
	book  *releasebook.Book
	group dispatched.RunGroup // non-empty ID for non-release task/parent-run accordion bundles
	ready []run               // the runs that made something ready for it, the oldest first
	more  []run               // its tries, and what followed on them
}

func (g *bundle) isGroup() bool { return g.group.ID != "" }
func (g *bundle) whole() bool   { return !g.isGroup() && g.of.Whole() }
func (g *bundle) ID() string    { return cmp.Or(g.group.ID, g.of.ID()) }
func (g *bundle) setID() string { return "ready " + g.ID() }
func (g *bundle) all() []run    { return append(slices.Clone(g.ready), g.more...) }
func (g *bundle) begun() []run  { return g.ready }
func (g *bundle) has(runID string) bool {
	return slices.ContainsFunc(g.all(), func(r run) bool { return r.id() == runID })
}

// singlePart is the only part of a release that has just one.
func (g *bundle) singlePart() (domain.Record, bool) { return g.of.SinglePart() }

func (g *bundle) tookNothing() bool {
	if !g.isGroup() || len(g.ready) == 0 {
		return false
	}
	for _, r := range g.ready {
		if !r.tookNothing() {
			return false
		}
	}
	return true
}

func (g *bundle) busy() bool { return slices.ContainsFunc(g.all(), run.live) }
func (g *bundle) meta() dispatched.RunGroup {
	if g.isGroup() {
		m := g.group
		m.Kind = fmt.Sprintf("%s (%d)", m.Kind, len(g.ready))
		return m
	}
	return dispatched.RunGroup{ID: g.of.ID(), Record: g.of.Record(), Label: g.of.Label(), Name: g.of.Name(), Kind: g.of.Kind(), Finds: g.of.Finds()}
}
func (g *bundle) add(r run) {
	if g.whole() && !g.of.Prepares(r.id()) {
		g.more = append(g.more, r)
		return
	}
	g.ready = append(g.ready, r)
}
func (g *bundle) main() (run, bool) {
	all := g.all()
	for _, r := range slices.Backward(all) {
		if r.live() {
			return r, true
		}
	}
	for _, r := range slices.Backward(g.more) {
		if g.troubled(r) || g.of.Tries(r.id()) {
			return r, true
		}
	}
	if len(all) == 0 {
		return run{}, false
	}
	return all[len(all)-1], true
}

// troubled is a run after the tries that went wrong, while nothing newer took its place.
func (g *bundle) troubled(r run) bool {
	if !g.whole() || r.state() != failed && r.state() != lost || g.of.Stand() != releasebook.Over || g.of.Tries(r.id()) || !g.of.Newest() {
		return false
	}
	return !slices.ContainsFunc(g.more, func(o run) bool {
		return o.pipelineID() == r.pipelineID() && o.record().CreatedAt.After(r.record().CreatedAt)
	})
}

func (g *bundle) state() state {
	r, ok := g.main()
	if ok && (g.isGroup() || r.live() || g.troubled(r)) {
		return r.state()
	}
	if g.isGroup() {
		return done
	}
	switch g.of.Stand() {
	case releasebook.NeedsYou:
		return stuck
	case releasebook.Over:
		return done
	case releasebook.Dropped:
		return stopped
	}
	if ok && r.state() == lost {
		return lost
	}
	return queued
}

func (g *bundle) section(now time.Time) section {
	switch g.state() {
	case asking, stuck, paused, lost, failed:
		return needsYou
	case working:
		return atWork
	case queued:
		if g.busy() || (!g.isGroup() && g.of.Stand() == releasebook.Moves) {
			return atWork
		}
	}
	return doneSection(g.last(), now)
}

func (g *bundle) last() time.Time {
	var at time.Time
	if !g.isGroup() {
		if at = g.of.At(); !at.IsZero() {
			return at
		}
		at = g.of.Since()
	}
	for _, r := range g.all() {
		if r.last().After(at) {
			at = r.last()
		}
	}
	return at
}

// createdAt returns the earliest immutable creation time of the bundle so active rows stay put.
func (g *bundle) createdAt() time.Time {
	var first time.Time
	if !g.isGroup() {
		first = g.of.Since()
	}
	for _, r := range g.all() {
		if t := r.record().CreatedAt; !t.IsZero() && (first.IsZero() || t.Before(first)) {
			first = t
		}
	}
	return first
}

func (g *bundle) sentence(progress releasebook.Progress) string {
	r, ok := g.main()
	switch {
	case ok && r.state() == working:
		return progress.Now()
	case ok && (g.isGroup() || r.live() || g.troubled(r) || g.state() == lost):
		return r.sentence()
	}
	return g.of.Says()
}

func (g *bundle) inside(r run) (name, doer, what string, st state) {
	if g.isGroup() {
		return cmp.Or(r.name(), r.pipeline()), r.pipeline(), r.sentence(), r.state()
	}
	over := !r.live() && r.state() != lost
	did := g.of.DidOf(r.id(), cmp.Or(r.pipeline(), r.name()), over, r.state() == done)
	st, what = r.state(), cmp.Or(did.What(), r.sentence())
	if did.Failed() {
		st = failed
	}
	if g.book.WasCut(r.id()) {
		what += " · cut by a restart, then went on"
	}
	return did.Name(), did.Who(), what, st
}

func (g *bundle) insideReady() (name, doer, what string, st state, took time.Duration) {
	st = done
	var ids []string
	var passed []bool
	for _, r := range g.ready {
		ids, passed, took = append(ids, r.id()), append(passed, r.state() == done), max(took, r.took())
		if r.live() {
			st = r.state()
		}
	}
	name, doer, what = g.of.ReadyAll(ids, passed)
	return name, doer, what, st, took
}

func (b *board) readBundles(s page.Snapshot) {
	b.book = releasebook.Read(s)
	of := map[string]*bundle{}
	put := func(x releasebook.Bundle) *bundle {
		if of[x.ID()] == nil {
			of[x.ID()] = &bundle{of: x, book: b.book}
			b.bundles = append(b.bundles, of[x.ID()])
		}
		return of[x.ID()]
	}
	for _, x := range b.book.Unfinished() {
		put(x)
	}
	for _, r := range slices.Backward(b.runs) {
		if b.book.GoesOn(r.id()) {
			continue
		}
		if x, ok := b.book.BundleOf(r.id()); ok {
			put(x).add(r)
		} else {
			b.loose = append(b.loose, r)
		}
	}
	if groups, byRun := dispatched.GroupLooseRuns(s, len(b.loose), func(i int) domain.Record { return b.loose[i].record() }); len(groups) > 0 {
		made := make([]*bundle, len(groups))
		for i, grp := range groups {
			made[i] = &bundle{group: grp, book: b.book}
		}
		b.bundles = append(b.bundles, made...)
		b.loose = slices.DeleteFunc(b.loose, func(r run) bool {
			gi, ok := byRun[r.id()]
			if ok {
				made[gi].add(r)
			}
			return ok
		})
	}
	slices.Reverse(b.loose)
	b.usual = map[string]releasebook.Usual{}
	for _, r := range b.runs {
		if _, ok := b.usual[r.pipelineID()]; !ok && r.state() == done {
			b.usual[r.pipelineID()] = releasebook.UsualOf(r.parts())
		}
	}
}

func (b board) progress(r run) releasebook.Progress {
	return releasebook.ProgressOf(r.parts(), !r.live(), b.usual[r.pipelineID()])
}

func (g *bundle) innerLines(where section, open map[string]bool) []line {
	if !open[g.ID()] {
		return nil
	}
	var out []line
	if set := g.begun(); len(set) > 1 && g.whole() {
		ready := line{in: where, bundle: g, set: true, deep: 1, ends: len(g.more) == 0}
		out = append(out, ready)
		for i := range set {
			if open[g.setID()] {
				out = append(out, line{in: where, bundle: g, run: &set[i], deep: 2, ends: i == len(set)-1, bars: ready.below()})
			}
		}
	} else {
		for i := range set {
			out = append(out, line{in: where, bundle: g, run: &set[i], deep: 1, ends: i == len(set)-1 && len(g.more) == 0})
		}
	}
	for i := range g.more {
		out = append(out, line{in: where, bundle: g, run: &g.more[i], deep: 1, ends: i == len(g.more)-1})
	}
	return out
}

func (b board) opens(runID string) []string {
	for _, g := range b.bundles {
		if g.has(runID) {
			return []string{g.ID(), g.setID()}
		}
	}
	return nil
}

func (b board) bundled(in ...section) int {
	n := 0
	for _, l := range b.list {
		if g, ok := l.ofBundle(); ok && slices.Contains(in, l.section()) {
			n += len(g.all())
		}
	}
	return n
}
