package releasebook

import (
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

// Attempt is one try of a release: its run, how long that took, and the branches that it had.
type Attempt struct {
	n     int
	run   domain.Record
	began time.Time
	took  time.Duration
	parts []Part
}

func (a Attempt) N() int                     { return a.n }
func (a Attempt) Run() (domain.Record, bool) { return a.run, a.run.ID != "" }
func (a Attempt) Began() time.Time           { return a.began }
func (a Attempt) Took() time.Duration        { return a.took }
func (a Attempt) Parts() []Part              { return a.parts }

// With are its branches that ended in this way.
func (a Attempt) With(outcome string) []Part {
	return slices.DeleteFunc(slices.Clone(a.parts), func(p Part) bool { return p.Outcome() != outcome })
}

// Attempts are the tries of a release, the first one first.
func (b *Book) Attempts(s page.Snapshot, r Release) []Attempt {
	last := r.Tries()
	for _, p := range r.all() {
		last = max(last, p.Try())
	}
	var out []Attempt
	for n := 1; n <= last; n++ {
		parts, runID, began := r.OfTry(n), "", time.Time{}
		for _, p := range parts {
			began = p.Record().CreatedAt
			if runID = p.runID(); runID != "" {
				break
			}
		}
		if runID == "" && n == last {
			runID = r.prop("runId")
		}
		run, ok := b.runs[b.Last(runID)]
		took := time.Duration(0)
		if ok {
			began = b.Began(runID)
			for _, st := range s.Run(run).Results {
				took += time.Duration(st.DurationMs) * time.Millisecond
			}
		}
		if len(parts) > 0 || ok {
			out = append(out, Attempt{n: n, run: run, began: began, took: took, parts: parts})
		}
	}
	return out
}

// Beside is the next release of the same repo: -1 is a newer one, and 1 an older one.
func (b *Book) Beside(r Release, step int) (Release, bool) {
	for i := b.place[r.ID()] + step; i >= 0 && i < len(b.releases); i += step {
		if b.releases[i].RepoID() == r.RepoID() {
			return b.releases[i], true
		}
	}
	return Release{}, false
}

// Since is the version that was out before a release.
func (b *Book) Since(r Release) string {
	for o, ok := b.Beside(r, 1); ok; o, ok = b.Beside(o, 1) {
		if o.Out() {
			return o.Version()
		}
	}
	return ""
}

// EntryOf is the entry of the queue behind a part, as it stands now.
func (b *Book) EntryOf(p Part) (domain.Record, bool) { return b.Entry(p.entry()) }

// Earlier is the last try of another release that had the branch of a part before.
func (b *Book) Earlier(p Part) (Part, Release, bool) {
	r, _ := b.Release(p.releaseID())
	for _, key := range []string{p.entry(), "branch " + p.branch()} {
		for _, o := range slices.Backward(b.parts[key]) {
			if of, ok := b.Release(o.releaseID()); ok && key != "" && of.ID() != r.ID() && of.At().Before(r.At()) {
				return o, of, true
			}
		}
	}
	return Part{}, Release{}, false
}
