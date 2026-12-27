package runs

import (
	"cmp"
	"slices"
	"time"

	"bright/internal/page"
	"bright/internal/page/releasebook"
)

// bundle is what several runs worked for, with these runs. They are one row of the list.
type bundle struct {
	of    releasebook.Bundle
	book  *releasebook.Book
	ready []run // the runs that made something ready for it, the oldest first
	more  []run // its tries, and what followed on them
}

// about is what the runs worked for.
func (g *bundle) about() releasebook.Bundle { return g.of }

func (g *bundle) ID() string { return g.of.ID() }

// setID is the row that stands for several runs that made something ready.
func (g *bundle) setID() string { return "ready " + g.ID() }

func (g *bundle) all() []run   { return append(slices.Clone(g.ready), g.more...) }
func (g *bundle) begun() []run { return g.ready }

func (g *bundle) add(r run) {
	if g.of.Whole() && !g.of.Prepares(r.id()) {
		g.more = append(g.more, r)
		return
	}
	g.ready = append(g.ready, r)
}

func (g *bundle) has(runID string) bool {
	return slices.ContainsFunc(g.all(), func(r run) bool { return r.id() == runID })
}

// busy is true while one of its runs is not over.
func (g *bundle) busy() bool { return slices.ContainsFunc(g.all(), run.live) }

// main is the run that says how it stands: the one that is not over, or else the last try.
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
	if !g.of.Whole() || r.state() != failed && r.state() != lost || g.of.Stand() != releasebook.Over || g.of.Tries(r.id()) || !g.of.Newest() {
		return false
	}
	return !slices.ContainsFunc(g.more, func(o run) bool {
		return o.pipelineID() == r.pipelineID() && o.record().CreatedAt.After(r.record().CreatedAt)
	})
}

func (g *bundle) state() state {
	r, ok := g.main()
	if ok && (r.live() || g.troubled(r)) {
		return r.state()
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
		if g.busy() || g.of.Stand() == releasebook.Moves {
			return atWork
		}
	}
	return doneSection(g.last(), now)
}

func (g *bundle) last() time.Time {
	if at := g.of.At(); !at.IsZero() {
		return at
	}
	at := g.of.Since()
	for _, r := range g.all() {
		if r.last().After(at) {
			at = r.last()
		}
	}
	return at
}

func (g *bundle) sentence(progress releasebook.Progress) string {
	r, ok := g.main()
	switch {
	case ok && r.state() == working:
		return progress.Now()
	case ok && (r.live() || g.troubled(r) || g.state() == lost):
		return r.sentence()
	}
	return g.of.Says()
}

// inside is what one of the runs did.
func (g *bundle) inside(r run) (name, doer, what string, st state) {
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

// insideReady is the same for all runs that made something ready.
func (g *bundle) insideReady() (name, doer, what string, st state, took time.Duration) {
	st = done
	var ids []string
	var passed []bool
	for _, r := range g.ready {
		ids, passed = append(ids, r.id()), append(passed, r.state() == done)
		took = max(took, r.took())
		if r.live() {
			st = r.state()
		}
	}
	name, doer, what = g.of.ReadyAll(ids, passed)
	return name, doer, what, st, took
}

// readBundles puts each run where it belongs. What is left are the runs of nothing else, each with
// those of before a restart as one.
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
	for _, r := range slices.Backward(b.runs) { // the oldest first
		if b.book.GoesOn(r.id()) {
			continue
		}
		if x, ok := b.book.BundleOf(r.id()); ok {
			put(x).add(r)
		} else {
			b.loose = append(b.loose, r)
		}
	}
	slices.Reverse(b.loose)
	b.usual = map[string]releasebook.Usual{}
	for _, r := range b.runs { // the newest first
		if _, ok := b.usual[r.pipelineID()]; !ok && r.state() == done {
			b.usual[r.pipelineID()] = releasebook.UsualOf(r.parts())
		}
	}
}

func (b board) progress(r run) releasebook.Progress {
	return releasebook.ProgressOf(r.parts(), !r.live(), b.usual[r.pipelineID()])
}

// innerLines are the rows of what is in a bundle, while it is open.
func (g *bundle) innerLines(where section, open map[string]bool) []line {
	if !open[g.ID()] {
		return nil
	}
	var out []line
	if set := g.begun(); len(set) > 1 && g.of.Whole() {
		out = append(out, line{in: where, bundle: g, set: true, deep: 1})
		for i := range set {
			if open[g.setID()] {
				out = append(out, line{in: where, bundle: g, run: &set[i], deep: 2, ends: i == len(set)-1, over: len(g.more) > 0})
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

// opens are the rows that a run is folded into.
func (b board) opens(runID string) []string {
	for _, g := range b.bundles {
		if g.has(runID) {
			return []string{g.ID(), g.setID()}
		}
	}
	return nil
}

// bundled is how many runs are in the bundles of these sections.
func (b board) bundled(in ...section) int {
	n := 0
	for _, l := range b.list {
		if g, ok := l.ofBundle(); ok && slices.Contains(in, l.section()) {
			n += len(g.all())
		}
	}
	return n
}
