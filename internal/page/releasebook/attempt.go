package releasebook

import (
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Attempt is one try of a release: its run, how long that took, and the branches that it had.
type Attempt struct {
	n     int
	run   domain.Record
	began time.Time
	took  time.Duration
	parts []Part
	why   string
}

func (a Attempt) N() int                     { return a.n }
func (a Attempt) Run() (domain.Record, bool) { return a.run, a.run.ID != "" }
func (a Attempt) Began() time.Time           { return a.began }
func (a Attempt) Took() time.Duration        { return a.took }
func (a Attempt) Parts() []Part              { return a.parts }
func (a Attempt) Why() string                { return a.why }

// With are its branches that ended in this way.
func (a Attempt) With(outcome string) []Part {
	return slices.DeleteFunc(slices.Clone(a.parts), func(p Part) bool { return p.Outcome() != outcome })
}

func runReleaseTries(steps []page.StepResult) int {
	n := 1
	for _, st := range steps {
		att := max(st.Attempts, len(st.History))
		if att <= n {
			continue
		}
		id, name := strings.ToLower(st.ID), strings.ToLower(st.Name)
		if id == "out-take" || id == "out-merge" || id == "out-test" ||
			strings.Contains(name, "take what is ready") || strings.Contains(name, "full test") {
			n = att
		}
	}
	return n
}

// attemptTiming extracts the start time, duration, and failure hint for the idx-th try inside one run.
func attemptTiming(steps []page.StepResult, idx int, isLatest bool) (began time.Time, took time.Duration, why string, hasHist bool) {
	for _, st := range steps {
		if idx < len(st.History) {
			hasHist = true
			h := st.History[idx]
			took += h.Took()
			if !h.StartedAt.IsZero() && (began.IsZero() || h.StartedAt.Before(began)) {
				began = h.StartedAt
			}
			if h.Status == "failed" && why == "" {
				why = StepName(st.Name) + " failed"
			}
		} else if isLatest && (st.Status == "running" || st.Status == "needs_input") {
			took += time.Duration(st.DurationMs) * time.Millisecond
			if !st.Started.IsZero() && (began.IsZero() || st.Started.Before(began)) {
				began = st.Started
			}
		}
	}
	return began, took, why, hasHist
}

// Attempts are the tries of a release, the first one first.
func (b *Book) Attempts(s Source, r Release) []Attempt {
	last := r.Tries()
	for _, p := range r.all() {
		last = max(last, p.Try())
	}
	runIDs := make([]string, last+1)
	chainCounts := map[string]int{}
	lastRunID := r.prop("runId")
	lastRun, hasLastRun := b.runs[b.Last(lastRunID)]
	inRunMulti := hasLastRun && runReleaseTries(s.Run(lastRun).Results) > 1
	for n := 1; n <= last; n++ {
		for _, p := range r.OfTry(n) {
			if runIDs[n] = p.runID(); runIDs[n] != "" {
				break
			}
		}
		if runIDs[n] == "" && (n == last || inRunMulti) {
			runIDs[n] = lastRunID
		}
		if runIDs[n] != "" {
			chainCounts[b.First(runIDs[n])]++
		}
	}
	seenInChain := map[string]int{}
	var out []Attempt
	for n := 1; n <= last; n++ {
		parts, runID, began := r.OfTry(n), runIDs[n], time.Time{}
		for _, p := range parts {
			began = p.Record().CreatedAt
			if p.runID() != "" {
				break
			}
		}
		run, ok := b.runs[b.Last(runID)]
		took, why := time.Duration(0), ""
		if ok {
			first := b.First(runID)
			idx := seenInChain[first]
			seenInChain[first]++
			totalInRun := chainCounts[first]
			steps := s.Run(run).Results
			if totalInRun > 1 {
				hb, ht, hw, hasHist := attemptTiming(steps, idx, idx == totalInRun-1)
				why = hw
				if hasHist {
					if !hb.IsZero() {
						began = hb
					} else if began.IsZero() {
						began = b.Began(runID)
					}
					took = ht
				} else {
					if began.IsZero() {
						began = b.Began(runID)
					}
					if idx == totalInRun-1 {
						for _, st := range steps {
							took += time.Duration(st.DurationMs) * time.Millisecond
						}
					}
				}
				if why == "" && idx < totalInRun-1 {
					why = b.causeOf(run.ID).words()
				}
			} else {
				began = b.Began(runID)
				for _, st := range steps {
					took += time.Duration(st.DurationMs) * time.Millisecond
				}
			}
		}
		if len(parts) > 0 || ok {
			out = append(out, Attempt{n: n, run: run, began: began, took: took, parts: parts, why: why})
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
