package reading

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

type activeFlowItem struct {
	flow    board.ActiveFlow
	rank    int
	updated time.Time
}

// activeFlows collects every currently active/running/paused/waiting/queued run and active
// queue_entry, deduplicating any queue_entry whose runId (or readyRunId) is already represented as
// an active run and enriching that run with the queue entry's branch and title.
func (x *reader) activeFlows() []board.ActiveFlow {
	queueByID := map[string]domain.Record{}
	queueByPipe := map[string]domain.Record{}
	for q := range x.snap.Records("queue") {
		if q.BoolProp("archived") {
			continue
		}
		queueByID[q.ID] = q
		if id := q.StringProp("runPipelineId"); id != "" {
			queueByPipe[id] = q
		}
		if id := q.StringProp("readyPipelineId"); id != "" {
			queueByPipe[id] = q
		}
	}

	var activeEntries []domain.Record
	entriesByRun := map[string][]domain.Record{}
	for rec := range x.snap.Records("queue_entry") {
		if rec.BoolProp("archived") {
			continue
		}
		state := rec.StringProp("state")
		if !domain.EntryWaits(state) && state != domain.EntryTaken {
			continue
		}
		activeEntries = append(activeEntries, rec)
		if id := strings.TrimSpace(rec.StringProp("runId")); id != "" {
			entriesByRun[id] = append(entriesByRun[id], rec)
		}
		if id := strings.TrimSpace(rec.StringProp("readyRunId")); id != "" && id != strings.TrimSpace(rec.StringProp("runId")) {
			entriesByRun[id] = append(entriesByRun[id], rec)
		}
	}

	var items []activeFlowItem
	seenRun := map[string]bool{}
	for run := range x.snap.Records("run") {
		if run.BoolProp("archived") {
			continue
		}
		status, rank, tone, ok := activeRunStatus(run.StringProp("status"))
		if !ok {
			continue
		}
		seenRun[run.ID] = true

		pipeID := run.StringProp("pipelineId")
		queue := queueByPipe[pipeID]
		if queue.ID == "" {
			if qid := run.StringProp("queueId"); qid != "" {
				queue = queueByID[qid]
			}
		}
		linkedEntries := entriesByRun[run.ID]

		kind := "pipeline"
		if queue.ID != "" || run.StringProp("releaseId") != "" || len(linkedEntries) > 0 {
			kind = "release"
		}

		done, total, step := x.activeRunSteps(run)
		pipeTitle := cmp.Or(x.pipeline[pipeID], queue.Title())
		title := cmp.Or(pipeTitle, run.Title(), run.ID)
		branch := cmp.Or(run.StringProp("branch"), run.StringProp("tag"))

		if len(linkedEntries) > 0 {
			if branch == "" {
				for _, e := range linkedEntries {
					if b := strings.TrimSpace(e.StringProp("branch")); b != "" {
						branch = b
						break
					}
				}
			}
			entryTitle := strings.TrimSpace(linkedEntries[0].Title())
			switch {
			case pipeTitle == "" && entryTitle != "":
				title = entryTitle
			case len(linkedEntries) == 1 && entryTitle != "" && entryTitle != title:
				title = title + " · " + entryTitle
			case len(linkedEntries) > 1 && pipeTitle != "":
				title = fmt.Sprintf("%s · %d branches", pipeTitle, len(linkedEntries))
			}
		}

		if !x.found(title, branch, step, status) {
			continue
		}

		elapsed := firstTime(domain.EntryTime(run, "startedAt"), run.CreatedAt, run.UpdatedAt)
		updated := firstTime(run.UpdatedAt, run.CreatedAt)
		items = append(items, activeFlowItem{
			flow: board.ActiveFlow{
				Record:  run,
				Kind:    kind,
				Title:   title,
				Branch:  branch,
				Step:    step,
				Status:  status,
				Done:    done,
				Total:   total,
				Elapsed: elapsed,
				Tone:    tone,
			},
			rank:    rank,
			updated: updated,
		})
	}

	for _, entry := range activeEntries {
		if seenRun[strings.TrimSpace(entry.StringProp("runId"))] || seenRun[strings.TrimSpace(entry.StringProp("readyRunId"))] {
			continue
		}
		state := entry.StringProp("state")
		status, rank, tone, step := activeEntryStatus(state, entry)
		queue := queueByID[entry.StringProp("queueId")]
		title := cmp.Or(entry.Title(), entry.StringProp("branch"), queue.Title(), entry.ID)
		branch := entry.StringProp("branch")
		if !x.found(title, branch, step, status) {
			continue
		}
		elapsed := firstTime(
			domain.EntryTime(entry, "stateSince"),
			domain.EntryTime(entry, "offeredAt"),
			domain.EntryTime(entry, "handedInAt"),
			entry.UpdatedAt,
			entry.CreatedAt,
		)
		updated := firstTime(entry.UpdatedAt, elapsed, entry.CreatedAt)
		items = append(items, activeFlowItem{
			flow: board.ActiveFlow{
				Record:  entry,
				Kind:    "release",
				Title:   title,
				Branch:  branch,
				Step:    step,
				Status:  status,
				Elapsed: elapsed,
				Tone:    tone,
			},
			rank:    rank,
			updated: updated,
		})
	}

	slices.SortStableFunc(items, func(a, b activeFlowItem) int {
		return cmp.Or(
			cmp.Compare(a.rank, b.rank),
			b.updated.Compare(a.updated),
			b.flow.Elapsed.Compare(a.flow.Elapsed),
			cmp.Compare(a.flow.Record.ID, b.flow.Record.ID),
		)
	})

	out := make([]board.ActiveFlow, len(items))
	for i, item := range items {
		out[i] = item.flow
	}
	return out
}

func activeRunStatus(raw string) (status string, rank int, tone string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "running":
		return "running", 0, "cyan", true
	case "paused":
		return "paused", 1, "amber", true
	case "waiting", "needs_input":
		return "waiting", 1, "amber", true
	case "queued":
		return "queued", 2, "slate", true
	default:
		return "", 0, "", false
	}
}

func activeEntryStatus(state string, entry domain.Record) (status string, rank int, tone, step string) {
	switch state {
	case domain.EntryTaken:
		return "running", 0, "cyan", "in release"
	case domain.EntryGettingReady:
		return "running", 0, "cyan", "getting ready"
	case domain.EntryWaitsForYou:
		return "waiting", 1, "amber", cmp.Or(domain.FirstLine(entry.StringProp("reason")), "waiting for you")
	default:
		return "queued", 2, "slate", "queued for release"
	}
}

func (x *reader) activeRunSteps(run domain.Record) (done, total int, step string) {
	info := x.snap.Run(run)
	total = len(info.Results)
	if pipe, ok := x.snap.Record(domain.Ref{Kind: "pipeline", ID: run.StringProp("pipelineId")}); ok {
		total = max(total, len(x.snap.Steps(pipe)))
	}
	for _, res := range info.Results {
		if res.Status == "passed" || res.Status == "skipped" {
			done++
		} else if res.Name != "" {
			step = res.Name
		}
	}
	step = cmp.Or(step, strings.TrimSpace(run.StringProp("currentStep")))
	return done, total, step
}

func firstTime(times ...time.Time) time.Time {
	for _, t := range times {
		if !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}
