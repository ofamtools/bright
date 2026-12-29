package dispatch

import (
	"cmp"
	"context"
	"iter"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/releasebook"
	"ofam.dev/mabuchii/internal/pipeline"
)

// StepResults are the steps of a run as pages show them. ticking is true while one of them runs.
func StepResults(logs []pipeline.StepResult, now time.Time) (out []page.StepResult, ticking bool) {
	for _, l := range logs {
		ticking = ticking || !l.StartedAt.IsZero() && l.EndedAt.IsZero()
		var hist []page.StepAttempt
		if len(l.History) > 0 {
			hist = make([]page.StepAttempt, len(l.History))
			for i, h := range l.History {
				hist[i] = page.StepAttempt{
					Attempt: h.Attempt, StartedAt: h.StartedAt, EndedAt: h.EndedAt,
					Status: h.Status, WaitMs: h.WaitMs, WorkMs: h.WorkMs, Error: h.Error, Summary: h.Summary,
				}
			}
		}
		out = append(out, page.StepResult{
			ID: l.ID, Name: l.Name, Kind: l.Kind, Pane: l.PaneID, Status: l.Status, Output: l.Output,
			DurationMs: l.Took(now).Milliseconds(), Started: l.StartedAt, Attempts: l.Attempts, History: hist,
		})
	}
	return out, ticking
}

// storedReleases has a book of the releases read from the store, for an answer without a page.
type storedReleases struct {
	list   func(kind string) []domain.Record
	tracks map[domain.Ref][]string
}

func (s storedReleases) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values(s.list(kind))
}
func (s storedReleases) TrackedTasks(lane domain.Ref) []string { return s.tracks[lane] }

func (s storedReleases) Run(run domain.Record) page.RunInfo {
	results, ticking := StepResults(pipeline.ParseStepLogs(run), time.Now())
	return page.RunInfo{Results: results, Ticking: ticking}
}

func (s storedReleases) StepOutput(run domain.Record, i int) string { return StepOutput(run, i) }

// StepOutput is all that a step of a run printed.
func StepOutput(run domain.Record, i int) string {
	logs := pipeline.ParseStepLogs(run)
	if i < 0 || i >= len(logs) {
		return ""
	}
	return pipeline.ReadStepOutput(run.StringProp("artifactsDir"), i, logs[i].ID, logs[i].Name)
}

// whyNotOut says in which release the work for a record went out, or why it is not out yet.
func (d *Dispatcher) whyNotOut(ctx context.Context, ref domain.Ref) (Result, error) {
	if _, err := d.store.Get(ctx, ref); err != nil {
		return Result{}, err
	}
	links, failed := d.store.RelationsOf(ctx, "tracks")
	src := storedReleases{
		tracks: domain.TracksOf(links, func(ref domain.Ref) bool { return ref.Kind == "lane" }),
		list: func(kind string) []domain.Record {
			all, err := d.store.List(ctx, domain.Query{Kind: kind})
			failed = cmp.Or(failed, err)
			return all
		},
	}
	out := releasebook.PlacesOf(src).OutIn(src, ref, time.Now())
	if failed != nil {
		return Result{}, failed
	}
	res := Result{ActionID: "record.why_not_out", Message: "Nothing was handed in for it", Data: out}
	if text := out.Text(); text != "" {
		res.Message = text
	}
	return res, nil
}
