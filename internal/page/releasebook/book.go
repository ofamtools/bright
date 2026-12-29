// Package releasebook reads what the records say about releases, for every page that shows them:
// which run worked for which version, what became of each branch, and where it is now. It keeps
// nothing: a page reads it again when the records changed.
package releasebook

import (
	"cmp"
	"iter"
	"regexp"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Source is where the records are read. The Snapshot of a page is one.
type Source interface {
	Records(kind string) iter.Seq[domain.Record]
	Run(run domain.Record) page.RunInfo
}

// Book is one reading of the records.
type Book struct {
	releases []Release // the newest first
	place    map[string]int
	runs     map[string]domain.Record
	goesOn   map[string]string // a run that was cut off, and the one that goes on for it
	cutOff   map[string]string // the other way round
	ofRun    map[string]string // the first run of a try, and its release
	entries  map[string]domain.Record
	newer    map[string]string // an entry, and the one that was handed in instead of it
	parts    map[string][]Part // of an entry or a branch, the oldest first
	repos    map[string]string
	queues   map[string]string // the repo of each
	causes   map[string]Cause  // of the runs that brought nothing out
}

var isVersion = regexp.MustCompile(`^v\d+(\.\d+)+$`)

// Read takes in the releases with their parts, and the runs and entries of queues behind them.
func Read(s Source) *Book {
	b := &Book{
		place: map[string]int{}, runs: map[string]domain.Record{}, goesOn: map[string]string{}, cutOff: map[string]string{},
		ofRun: map[string]string{}, entries: map[string]domain.Record{}, newer: map[string]string{}, parts: map[string][]Part{},
		repos: map[string]string{}, queues: map[string]string{}, causes: map[string]Cause{},
	}
	for rec := range s.Records("repo") {
		b.repos[rec.ID] = rec.Title()
	}
	for rec := range s.Records("queue") {
		b.queues[rec.ID] = rec.StringProp("repoId")
	}
	for rec := range s.Records("queue_entry") {
		b.entries[rec.ID] = rec
		if before := rec.StringProp("replacesId"); before != "" {
			b.newer[before] = rec.ID
		}
	}
	for rec := range s.Records("run") {
		b.runs[rec.ID] = rec
	}
	for id, rec := range b.runs {
		if to := rec.StringProp("goesOnAs"); b.runs[to].ID != "" {
			b.goesOn[id], b.cutOff[to] = to, id
		}
		if from := rec.StringProp("goesOnFrom"); b.runs[from].ID != "" {
			b.goesOn[from], b.cutOff[id] = id, from
		}
	}
	b.readReleases(s)
	b.readRunsOfReleases()
	b.readCauses(s)
	return b
}

func (b *Book) readReleases(s Source) {
	of := map[string][]Part{}
	for rec := range s.Records("release_part") {
		id := rec.StringProp("releaseId")
		of[id] = append(of[id], Part{rec: rec})
	}
	for rec := range s.Records("release") {
		parts := of[rec.ID]
		slices.SortFunc(parts, Part.before)
		rel := Release{rec: rec, parts: parts}
		b.reconcileTries(s, &rel)
		b.releases = append(b.releases, rel)
	}
	slices.SortFunc(b.releases, func(x, y Release) int { return y.before(x) })
	for i, r := range b.releases {
		b.place[r.ID()] = i
	}
	for _, r := range slices.Backward(b.releases) {
		for _, p := range r.all() {
			if p.entry() != "" {
				b.parts[p.entry()] = append(b.parts[p.entry()], p)
			}
			if p.branch() != "" {
				b.parts["branch "+p.branch()] = append(b.parts["branch "+p.branch()], p)
			}
		}
	}
}

// reconcileTries adds in-run retries (such as out-test/out-take looping back inside one run)
// that older release records did not count, without double-counting tries already split on parts.
func (b *Book) reconcileTries(s Source, rel *Release) {
	baseTries := rel.Tries()
	seenByRun := map[string]map[int]bool{}
	var chains []string
	addChain := func(runID string, try int) {
		if runID == "" {
			return
		}
		first := b.First(runID)
		if seenByRun[first] == nil {
			seenByRun[first] = map[int]bool{}
			chains = append(chains, first)
		}
		if try > 0 {
			seenByRun[first][try] = true
		}
	}
	for _, p := range rel.all() {
		baseTries = max(baseTries, p.Try())
		addChain(p.runID(), p.Try())
	}
	addChain(rel.prop("runId"), 0)
	extra := 0
	for _, first := range chains {
		run, ok := b.runs[b.Last(first)]
		if !ok {
			continue
		}
		actual := runReleaseTries(s.Run(run).Results)
		recorded := max(1, len(seenByRun[first]))
		if actual > recorded {
			extra += actual - recorded
		}
	}
	if extra > 0 {
		rel.setTries(baseTries+extra, b.First(rel.prop("runId")), b.First)
	} else {
		rel.setTries(baseTries, "", nil)
	}
}

// readRunsOfReleases finds the release of each run: the one it names, that of the run which started
// it, the one whose version it was started with, or the first one that took the entry it made ready.
func (b *Book) readRunsOfReleases() {
	byTag := map[string]string{}
	for _, r := range b.releases {
		if tag := r.prop("tag"); tag != "" {
			if _, two := byTag[tag]; two { // two repos can have the same version
				byTag[tag] = ""
			} else {
				byTag[tag] = r.ID()
			}
		}
		for _, p := range r.all() {
			b.names(p.runID(), r.ID())
		}
		b.names(r.prop("runId"), r.ID())
	}
	for id, run := range b.runs {
		b.names(id, run.StringProp("releaseId"))
	}
	named := map[string]bool{}
	for id := range b.ofRun {
		named[id] = true
	}
	for id := range b.runs {
		if id = b.First(id); named[id] {
			continue
		}
		version := ""
		for at, n := id, 0; at != "" && n < 5; n++ {
			at = b.First(at)
			if named[at] {
				b.ofRun[id] = b.ofRun[at]
				break
			}
			version = cmp.Or(version, versionOf(b.runs[at]))
			at = b.runs[at].StringProp("startedByRunId")
		}
		if b.ofRun[id] != "" {
			continue
		}
		if rel := byTag[version]; rel != "" {
			b.ofRun[id] = rel
		} else if entry := b.MakesReady(id); entry != "" {
			b.names(id, b.firstWith(entry, b.runs[id].CreatedAt))
		}
	}
}

func (b *Book) names(runID, releaseID string) {
	if _, ok := b.place[releaseID]; ok && b.runs[runID].ID != "" {
		b.ofRun[b.First(runID)] = releaseID
	}
}

// firstWith is the first release that took an entry, or the one handed in instead of it, after
// it was being made ready.
func (b *Book) firstWith(entryID string, since time.Time) string {
	for n := 0; entryID != "" && n < 20; n++ {
		for _, p := range b.parts[entryID] {
			began := p.Record().CreatedAt
			if run := b.runs[b.First(p.runID())]; run.ID != "" {
				began = run.CreatedAt
			}
			if !began.Before(since) {
				return p.releaseID()
			}
		}
		entryID = b.newer[entryID]
	}
	return ""
}

func versionOf(run domain.Record) string {
	found := ""
	values, _ := run.Props["values"].(map[string]any)
	for _, v := range values {
		if text, _ := v.(string); isVersion.MatchString(text) {
			if found != "" && found != text {
				return ""
			}
			found = text
		}
	}
	return found
}

func valueOf(run domain.Record, name string) string {
	values, _ := run.Props["values"].(map[string]any)
	text, _ := values[name].(string)
	return text
}

// follow goes along a chain of runs, and ends in a circle too.
func follow(id string, next map[string]string) string {
	for n := 0; next[id] != "" && n < 100; n++ {
		id = next[id]
	}
	return id
}

// First is the run with which the work of a run began, before a restart cut it off, and Last the one
// that has it now.
func (b *Book) First(runID string) string { return follow(runID, b.cutOff) }
func (b *Book) Last(runID string) string  { return follow(runID, b.goesOn) }

func (b *Book) lastRun(runID string) (domain.Record, bool) {
	run, ok := b.runs[b.Last(runID)]
	return run, ok
}

// GoesOn is true for a run whose work is in another one now.
func (b *Book) GoesOn(runID string) bool { return b.goesOn[runID] != "" }

// WasCut is true for a run that goes on for one which a restart cut off.
func (b *Book) WasCut(runID string) bool { return b.cutOff[runID] != "" }

// Began is when the work of a run began.
func (b *Book) Began(runID string) time.Time { return b.runs[b.First(runID)].CreatedAt }

// OfRun is the release that a run worked for.
func (b *Book) OfRun(runID string) (Release, bool) { return b.Release(b.ofRun[b.First(runID)]) }

// MakesReady is the entry of a queue that a run makes ready for a release.
func (b *Book) MakesReady(runID string) string { return valueOf(b.runs[runID], "entryId") }

// Try is the number of the try that a run is, or 0 for any other run of a release.
func (b *Book) Try(runID string) int {
	rel, ok := b.OfRun(runID)
	if !ok {
		return 0
	}
	first := b.First(runID)
	for _, p := range rel.all() {
		if run := p.runID(); run != "" && b.First(run) == first {
			return p.Try()
		}
	}
	if run := rel.prop("runId"); run != "" && b.First(run) == first {
		return max(1, rel.Tries())
	}
	return 0
}

// Releases are all of them, the newest first.
func (b *Book) Releases() []Release { return b.releases }

func (b *Book) Release(id string) (Release, bool) {
	i, ok := b.place[id]
	if !ok {
		return Release{}, false
	}
	return b.releases[i], true
}

// Repo is the name of a repo.
func (b *Book) Repo(id string) string { return b.repos[id] }

// RepoOf is the repo that an entry of a queue is for.
func (b *Book) RepoOf(entry domain.Record) string { return b.queues[entry.StringProp("queueId")] }

// Repos are those that have releases, by name.
func (b *Book) Repos() []string {
	var out []string
	for _, r := range b.releases {
		if id := r.RepoID(); !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, func(x, y string) int { return cmp.Or(cmp.Compare(b.repos[x], b.repos[y]), cmp.Compare(x, y)) })
	return out
}

// Entry is an entry of a queue as it stands now: the one that was handed in last for the same work.
func (b *Book) Entry(id string) (domain.Record, bool) {
	e, ok := b.entries[follow(id, b.newer)]
	return e, ok
}

// RanHere is how long a release ran on this machine until the next one did, or that it does now.
func (b *Book) RanHere(r Release) (ran time.Duration, now, known bool) {
	since := domain.EntryTime(r.Record(), "runsSince")
	if since.IsZero() {
		return 0, false, false
	}
	var next time.Time
	for _, other := range b.releases {
		at := domain.EntryTime(other.Record(), "runsSince")
		if other.RepoID() == r.RepoID() && at.After(since) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	return next.Sub(since), next.IsZero(), true
}
