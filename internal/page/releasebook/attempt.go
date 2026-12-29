package releasebook

import (
	"maps"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/tries"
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

// triesOf is how many tries a run made, and stepOfTries the step that began each of them.
func (b *Book) triesOf(s Source, runID string) int {
	run, ok := b.lastRun(runID)
	if !ok {
		return 1
	}
	n, _ := stepOfTries(run, s.Run(run).Results)
	return n
}

func stepOfTries(run domain.Record, results []page.StepResult) (n int, stepID string) {
	attempts, again := map[string]int{}, false
	for _, st := range results {
		attempts[st.ID] = max(st.Attempts, len(st.History))
		again = again || attempts[st.ID] > 1
	}
	if !again { // so it is for most runs, and their steps need not be read
		return 1, ""
	}
	return tries.InRun(tries.StepsOf(run), func(id string) int { return attempts[id] })
}

// ranStep is one time that a step ran.
type ranStep struct {
	at    int // its place among the steps
	name  string
	did   page.StepAttempt
	finds bool // it looked for the branch to blame, and its answer is still there
}

// ranIn is all that ran in a run, in the order of time. The last time of a step can be missing in its
// history: it is still at work, or it is from before there was one.
func ranIn(results []page.StepResult) []ranStep {
	var out []ranStep
	for i, st := range results {
		times := slices.Clone(st.History)
		if n := len(times); !st.Started.IsZero() && (n == 0 || st.Started.After(times[n-1].StartedAt)) {
			end := st.Started.Add(time.Duration(st.DurationMs) * time.Millisecond)
			times = append(times, page.StepAttempt{StartedAt: st.Started, EndedAt: end, Status: st.Status})
		}
		for n, did := range times {
			out = append(out, ranStep{at: i, name: st.Name, did: did, finds: n == len(times)-1 && readFindings(st.Output).known()})
		}
	}
	slices.SortStableFunc(out, func(x, y ranStep) int { return x.did.StartedAt.Compare(y.did.StartedAt) })
	return out
}

// stretch is what ran in one try of a run.
type stretch []ranStep

// stretchesOf cuts a run where the step ran again that begins its tries. What ran before the first
// time belongs to the first try. It is one stretch when nobody knows when that step ran.
func stretchesOf(run domain.Record, results []page.StepResult) []stretch {
	_, stepID := stepOfTries(run, results)
	out, begun := []stretch{nil}, false
	for _, r := range ranIn(results) {
		if stepID != "" && results[r.at].ID == stepID {
			if begun {
				out = append(out, nil)
			}
			begun = true
		}
		out[len(out)-1] = append(out[len(out)-1], r)
	}
	return out
}

func (t stretch) time() (began time.Time, took time.Duration) {
	for i, r := range t {
		if took += r.did.Took(); i == 0 {
			began = r.did.StartedAt
		}
	}
	return began, took
}

// why is what ended the try: what was found out about the branches, or else the last step that failed.
// A step that failed and was followed by the next one only asked something.
func (t stretch) why(found Cause) string {
	for i, r := range slices.Backward(t) {
		if r.finds && found.known() {
			return found.words()
		}
		wentOn := i+1 < len(t) && t[i+1].at == r.at+1
		if r.did.Status == "failed" && !wentOn {
			return StepName(r.name) + " failed"
		}
	}
	return ""
}

// runsOfTries is the run of each try, where the first try has the number 1. A try without branches is
// of the run beside it that made more tries than its branches name.
func (b *Book) runsOfTries(s Source, r Release, last int) []string {
	runs, named := make([]string, last+1), map[string]int{}
	for n := 1; n <= last; n++ {
		runID := ""
		for _, p := range r.OfTry(n) {
			if runID = p.runID(); runID != "" {
				break
			}
		}
		if runID == "" && n == last {
			runID = r.prop("runId")
		}
		runs[n] = runID
		named[b.First(runID)]++
	}
	fill := func(n, beside int) {
		if id := runs[beside]; runs[n] == "" && id != "" && named[b.First(id)] < b.triesOf(s, id) {
			runs[n] = id
			named[b.First(id)]++
		}
	}
	for n := last - 1; n >= 1; n-- {
		fill(n, n+1)
	}
	for n := 2; n <= last; n++ {
		fill(n, n-1)
	}
	return runs
}

// Attempts are the tries of a release, the first one first.
func (b *Book) Attempts(s Source, r Release) []Attempt {
	last := r.Tries() // no part has a later one, see reconcileTries
	runs := b.runsOfTries(s, r, last)
	made := map[string]int{} // the tries of a chain
	for _, id := range runs {
		made[b.First(id)]++
	}
	left := maps.Clone(made) // those still to come
	var out []Attempt
	for n := 1; n <= last; n++ {
		a := attemptOf(n, r.OfTry(n))
		run, ok := b.lastRun(runs[n])
		if ok {
			first := b.First(runs[n])
			left[first]--
			a.ranIn(run, b.Began(run.ID), s.Run(run).Results, b.causeOf(run.ID), made[first] == 1, left[first])
		}
		if len(a.Parts()) > 0 || ok {
			out = append(out, a)
		}
	}
	return out
}

func attemptOf(n int, parts []Part) Attempt {
	a := Attempt{n: n, parts: parts}
	for _, p := range parts {
		if a.began = p.Record().CreatedAt; p.runID() != "" {
			break
		}
	}
	return a
}

// ranIn says when a try began, how long it took and why it ended. alone is true for the only try of a
// run, and after is how many tries of the same run came after it.
func (a *Attempt) ranIn(run domain.Record, runBegan time.Time, results []page.StepResult, found Cause, alone bool, after int) {
	a.run = run
	if alone || a.began.IsZero() {
		a.began = runBegan
	}
	tries := stretchesOf(run, results)
	switch at := len(tries) - 1 - after; {
	case alone || len(tries) == 1 && after == 0:
		for _, st := range results {
			a.took += time.Duration(st.DurationMs) * time.Millisecond
		}
	case len(tries) > 1 && at >= 0:
		a.began, a.took = tries[at].time()
		if after > 0 || run.StringProp("status") == "failed" {
			a.why = tries[at].why(found)
		}
	default: // the run does not say when this try was
		a.why = found.words()
	}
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
