package releasetiming

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/releasebook"
)

const (
	phasePrep = iota
	phaseTest
	phaseNews
	phaseBuild
	phaseWait
)

const (
	filterAll = iota
	filterSlowest
	filterRetried
	filterFailed
	filter24h
	filter7d
	filterCount
)

const (
	sortNewest = iota
	sortSlowest
	sortTest
	sortWait
	sortRetries
	sortCount
)

var (
	phaseLabels  = [5]string{"Review / Prep", "Full Test", "News", "Build & Sign", "Wait"}
	filterIDs    = [filterCount]string{"all", "slowest", "retried", "failed", "24h", "7d"}
	filterLabels = [filterCount]string{"All", "Slowest", "Retried", "Failed", "Last 24h", "Last 7d"}
	sortIDs      = [sortCount]string{"newest", "slowest", "test", "wait", "retries"}
	buildWords   = []string{"build", "sign", "push", "install", "place-", "load-", "tidy", "newest", "done"}
	statusByRel  = map[string]string{domain.ReleaseOut: "passed", domain.ReleaseAtWork: "running", domain.ReleaseGivenUp: "failed", domain.ReleaseWaits: "failed"}
)

type stepMetric struct {
	id, name, status        string
	phase, tries            int
	workMs, waitMs, totalMs int64
	attempts                []page.StepAttempt
}

type releaseEntry struct {
	rel                                  releasebook.Release
	repoName, status, slowestStep, query string
	run                                  domain.Record
	hasRun, hasRetry, hadFailure         bool
	tries                                int
	phaseMs                              [5]int64
	workMs, totalMs, slowestStepMs       int64
	handInToTestMs                       int64
	steps                                []stepMetric
	branches                             []string
}

type summaryMetrics struct {
	shown, total, passed, failed, retried                         int
	medianMs, medianDeltaMs, testAvgMs, avgWaitMs, avgWorkMs      int64
	hasMedianDelta, hasTestDelta                                  bool
	testDeltaPct, waitPct, firstTryPassPct, firstTryPassed, doneN int
	slowestPhase                                                  string
	slowestPhaseAvgMs, maxTotalMs                                 int64
	slowestPhasePct                                               int
}

func classifyPhase(id, name string) int {
	t := strings.ToLower(id + " " + name)
	if strings.Contains(t, "test") || strings.Contains(t, "verify") {
		return phaseTest
	}
	if strings.Contains(t, "news") || strings.Contains(t, "changelog") {
		return phaseNews
	}
	if slices.ContainsFunc(buildWords, func(k string) bool { return strings.Contains(t, k) }) {
		return phaseBuild
	}
	return phasePrep
}

func buildReleaseEntries(s page.Snapshot, book *releasebook.Book, repo string) (out []releaseEntry) {
	for _, rel := range book.Releases() {
		if repo == "" || rel.RepoID() == repo {
			out = append(out, buildReleaseEntry(s, book, rel))
		}
	}
	return out
}

func buildReleaseEntry(s page.Snapshot, book *releasebook.Book, rel releasebook.Release) releaseEntry {
	e := releaseEntry{rel: rel, repoName: cmp.Or(book.Repo(rel.RepoID()), rel.RepoID()), status: cmp.Or(statusByRel[rel.State()], "planned")}
	parts := rel.In()
	if len(parts) == 0 {
		parts = rel.LeftOut()
	}
	var handedInAt, firstTestStart, finishedAt time.Time
	early := func(dst *time.Time, t time.Time) {
		if !t.IsZero() && (dst.IsZero() || t.Before(*dst)) {
			*dst = t
		}
	}
	late := func(dst *time.Time, t time.Time) {
		if !t.IsZero() && (dst.IsZero() || t.After(*dst)) {
			*dst = t
		}
	}
	for _, p := range parts {
		e.branches = append(e.branches, p.Title())
		early(&handedInAt, p.Record().CreatedAt)
		if entry, ok := s.Record(domain.Ref{Kind: "queue_entry", ID: p.Record().StringProp("entryId")}); ok {
			early(&handedInAt, entry.CreatedAt)
		}
	}
	early(&handedInAt, rel.Record().CreatedAt)
	late(&finishedAt, map[bool]time.Time{true: s.Now(), false: rel.At()}[e.status == "running"])
	attempts, seen, runs := book.Attempts(s, rel), map[string]bool{}, []domain.Record(nil)
	addRun := func(rec domain.Record) {
		if first := book.First(rec.ID); rec.ID != "" && !seen[first] { // a run that goes on for one that was cut off has its steps too
			seen[first], e.run, e.hasRun, runs = true, rec, true, append(runs, rec)
		}
	}
	for _, a := range attempts {
		if run, ok := a.Run(); ok {
			addRun(run)
		}
	}
	if run, ok := s.Record(domain.Ref{Kind: "run", ID: book.Last(rel.Record().StringProp("runId"))}); ok {
		addRun(run)
	}
	maxStepTries, stepNames := 0, []string(nil)
	for _, run := range runs {
		early(&handedInAt, run.CreatedAt)
		if e.status != "running" {
			late(&finishedAt, run.UpdatedAt)
		}
		e.hadFailure = e.hadFailure || run.StringProp("status") == "failed"
		for _, st := range s.Run(run).Results {
			sm := measureStep(st, s.Now())
			if sm.totalMs == 0 && st.Status == "pending" && len(sm.attempts) == 0 {
				continue
			}
			if sm.phase == phaseTest {
				early(&firstTestStart, st.Started)
			}
			for _, att := range sm.attempts {
				if sm.phase == phaseTest {
					early(&firstTestStart, att.StartedAt)
				}
				late(&finishedAt, att.EndedAt)
			}
			e.steps, stepNames, maxStepTries = append(e.steps, sm), append(stepNames, sm.name, sm.id), max(maxStepTries, sm.tries)
			e.hasRetry = e.hasRetry || sm.tries > 1
			e.hadFailure = e.hadFailure || sm.status == "failed" || slices.ContainsFunc(sm.attempts, func(a page.StepAttempt) bool { return a.Status == "failed" })
			e.phaseMs[sm.phase], e.phaseMs[phaseWait], e.workMs = e.phaseMs[sm.phase]+sm.workMs, e.phaseMs[phaseWait]+sm.waitMs, e.workMs+sm.workMs
			if sm.totalMs > e.slowestStepMs {
				e.slowestStep, e.slowestStepMs = sm.name, sm.totalMs
			}
		}
	}
	if !handedInAt.IsZero() && firstTestStart.After(handedInAt) {
		e.handInToTestMs = firstTestStart.Sub(handedInAt).Milliseconds()
	}
	if e.workMs+e.phaseMs[phaseWait] == 0 {
		for _, a := range attempts {
			e.phaseMs[phasePrep] += a.Took().Milliseconds()
		}
		e.workMs = e.phaseMs[phasePrep]
	}
	if !handedInAt.IsZero() && finishedAt.After(handedInAt) {
		if wallMs := finishedAt.Sub(handedInAt).Milliseconds(); wallMs > e.workMs+e.phaseMs[phaseWait] {
			e.phaseMs[phaseWait] = wallMs - e.workMs
		}
	}
	e.totalMs = e.workMs + e.phaseMs[phaseWait]
	e.tries = max(rel.Tries(), len(attempts), maxStepTries)
	if e.tries == 0 && e.status != "planned" {
		e.tries = 1
	}
	e.hasRetry, e.hadFailure = e.hasRetry || e.tries > 1, e.hadFailure || e.status == "failed"
	e.query = strings.Join([]string{rel.Version(), rel.Finds(), e.repoName, e.status, e.slowestStep, strings.Join(e.branches, " "), strings.Join(stepNames, " ")}, " ")
	return e
}

func measureStep(st page.StepResult, now time.Time) stepMetric {
	sm, hist, dur := stepMetric{id: st.ID, name: cmp.Or(releasebook.StepName(st.Name), st.ID), status: st.Status, phase: classifyPhase(st.ID, st.Name)}, slices.Clone(st.History), st.DurationMs
	if (st.Status == "running" || st.Status == "needs_input") && !st.Started.IsZero() && !now.IsZero() {
		dur = max(dur, max(0, now.Sub(st.Started).Milliseconds()))
	}
	if len(hist) == 0 && st.Status != "pending" {
		hist = []page.StepAttempt{{Attempt: max(1, st.Attempts), StartedAt: st.Started, Status: st.Status, WorkMs: dur}}
	} else if st.Status == "running" && !st.Started.IsZero() && (len(hist) == 0 || st.Started.After(hist[len(hist)-1].StartedAt)) {
		hist = append(hist, page.StepAttempt{Attempt: max(len(hist)+1, st.Attempts), StartedAt: st.Started, Status: st.Status, WorkMs: dur})
	}
	for i := range hist {
		hist[i].Attempt = max(hist[i].Attempt, i+1)
		w, wk := max(0, hist[i].WaitMs), max(0, hist[i].WorkMs)
		if w == 0 && wk == 0 {
			wk, hist[i].WorkMs = max(0, hist[i].Took().Milliseconds()), max(0, hist[i].Took().Milliseconds())
		}
		sm.waitMs, sm.workMs = sm.waitMs+w, sm.workMs+wk
	}
	sm.totalMs, sm.attempts, sm.tries = sm.waitMs+sm.workMs, hist, max(st.Attempts, len(hist))
	if sm.tries == 0 && st.Status != "pending" {
		sm.tries = 1
	}
	return sm
}

func filterAndSort(all []releaseEntry, filter, sortBy int, search domain.FilterMatcher, now time.Time) (out []releaseEntry) {
	medianAll := int64(0)
	if filter == filterSlowest {
		medianAll, _ = statsOf(all, func(e releaseEntry) int64 { return e.totalMs })
	}
	for _, e := range all {
		keep := filter == filterAll || (filter == filterSlowest && e.totalMs > 0 && e.totalMs >= medianAll) ||
			(filter == filterRetried && e.hasRetry) || (filter == filterFailed && (e.status == "failed" || e.hadFailure)) ||
			(filter == filter24h && !e.rel.At().IsZero() && now.Sub(e.rel.At()) <= 24*time.Hour) ||
			(filter == filter7d && !e.rel.At().IsZero() && now.Sub(e.rel.At()) <= 7*24*time.Hour)
		if _, ok := search.MatchFields(e.rel.Version()+" "+e.rel.Brought(), "", e.query); keep && (search.IsEmpty() || ok) {
			out = append(out, e)
		}
	}
	slices.SortStableFunc(out, func(a, b releaseEntry) int {
		switch sortBy {
		case sortSlowest:
			return cmp.Or(cmp.Compare(b.totalMs, a.totalMs), b.rel.At().Compare(a.rel.At()))
		case sortTest:
			return cmp.Or(cmp.Compare(b.phaseMs[phaseTest], a.phaseMs[phaseTest]), cmp.Compare(b.totalMs, a.totalMs))
		case sortWait:
			return cmp.Or(cmp.Compare(b.phaseMs[phaseWait], a.phaseMs[phaseWait]), cmp.Compare(b.totalMs, a.totalMs))
		case sortRetries:
			return cmp.Or(cmp.Compare(b.tries, a.tries), cmp.Compare(b.totalMs, a.totalMs))
		}
		return cmp.Or(b.rel.At().Compare(a.rel.At()), cmp.Compare(a.rel.ID(), b.rel.ID()))
	})
	return out
}

func computeSummary(shown, all []releaseEntry) summaryMetrics {
	m := summaryMetrics{shown: len(shown), total: len(all)}
	var sumWait, sumWork int64
	var phaseSums [5]int64
	var timed []releaseEntry
	for _, e := range shown {
		if e.status == "passed" {
			m.passed, m.doneN = m.passed+1, m.doneN+1
			if !e.hasRetry {
				m.firstTryPassed++
			}
		} else if e.status == "failed" {
			m.failed, m.doneN = m.failed+1, m.doneN+1
		}
		if e.hasRetry {
			m.retried++
		}
		if e.totalMs > 0 {
			timed, sumWait, sumWork, m.maxTotalMs = append(timed, e), sumWait+e.phaseMs[phaseWait], sumWork+e.workMs, max(m.maxTotalMs, e.totalMs)
			for i, ms := range e.phaseMs {
				phaseSums[i] += ms
			}
		}
	}
	getTot, getTest := func(e releaseEntry) int64 { return e.totalMs }, func(e releaseEntry) int64 { return e.phaseMs[phaseTest] }
	m.medianMs, _ = statsOf(timed, getTot)
	_, m.testAvgMs = statsOf(shown, getTest)
	m.firstTryPassPct = pctOf(int64(m.firstTryPassed), int64(m.doneN))
	if n := int64(len(timed)); n > 0 {
		m.avgWaitMs, m.avgWorkMs, m.waitPct = sumWait/n, sumWork/n, pctOf(sumWait, sumWait+sumWork)
		var totalPhases int64
		best := 0
		for i, s := range phaseSums {
			if totalPhases += s; s > phaseSums[best] {
				best = i
			}
		}
		if phaseSums[best] > 0 {
			m.slowestPhase, m.slowestPhaseAvgMs, m.slowestPhasePct = phaseLabels[best], phaseSums[best]/n, pctOf(phaseSums[best], totalPhases)
		}
	}
	slices.SortStableFunc(timed, func(a, b releaseEntry) int { return a.rel.At().Compare(b.rel.At()) })
	if len(timed) >= 2 {
		early, recent := timed[:len(timed)/2], timed[len(timed)/2:]
		eMed, _ := statsOf(early, getTot)
		rMed, _ := statsOf(recent, getTot)
		m.medianDeltaMs, m.hasMedianDelta = rMed-eMed, true
		if _, eT := statsOf(early, getTest); eT > 0 {
			if _, rT := statsOf(recent, getTest); rT > 0 {
				m.testDeltaPct, m.hasTestDelta = int(math.Round(float64(rT-eT)*100/float64(eT))), true
			}
		}
	}
	return m
}

func statsOf(entries []releaseEntry, pick func(releaseEntry) int64) (median, avg int64) {
	var vals []int64
	var sum int64
	for _, e := range entries {
		if v := pick(e); v > 0 {
			vals, sum = append(vals, v), sum+v
		}
	}
	if len(vals) == 0 {
		return 0, 0
	}
	slices.Sort(vals)
	n := len(vals)
	median = (vals[(n-1)/2] + vals[n/2]) / 2
	return median, sum / int64(n)
}

func pctOf(num, denom int64) int {
	if denom <= 0 {
		return 0
	}
	return int(math.Round(float64(num) * 100 / float64(denom)))
}

func fmtMs(ms int64) string {
	if ms <= 0 {
		return "–"
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return releasebook.Took(time.Duration(ms) * time.Millisecond)
}
