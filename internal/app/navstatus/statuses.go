package navstatus

import (
	"cmp"
	"iter"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/panenav"
)

// Input carries the cached in-memory records and mux pane list used to compute
// sidebar nav statuses without performing SQLite queries or daemon RPCs.
type Input struct {
	PageList       domain.PageListInput
	Turns          []domain.Record
	HasMux         bool
	LivePanes      []mux.PaneInfo
	Panes          []domain.Record
	Runs           []domain.Record
	Decisions      iter.Seq[domain.Record]
	Questions      iter.Seq[domain.Record]
	QueueEntries   iter.Seq[domain.Record]
	Releases       iter.Seq[domain.Record]
	Lanes          []domain.Record
	Tasks          []domain.Record
	ChecklistItems []domain.Record
	Pulls          []domain.Record
}

// Compute derives per-page (Active, Waiting, Done) counts purely from cached
// in-memory records and mux state.
func Compute(in Input) map[string]domain.NavStatus {
	statuses := make(map[string]domain.NavStatus, 12)

	// 1. Panes / Agents: active running panes, waiting needs_input/blocked/unread panes, done idle panes.
	unreadPanes := map[string]bool{}
	for _, tr := range in.Turns {
		if panenav.IsFinishedUnreadTurn(tr) {
			if pid := tr.StringProp("paneId"); pid != "" {
				unreadPanes[pid] = true
			}
		}
	}
	var paneSt domain.NavStatus
	if in.HasMux {
		for _, p := range in.LivePanes {
			if p.Status == "exited" {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(p.Status)) {
			case "running", "working":
				paneSt.Active++
			case "needs_input", "blocked", "waiting":
				paneSt.Waiting++
			case "idle", "done", "completed":
				if unreadPanes[p.ID] {
					paneSt.Waiting++
				} else {
					paneSt.Done++
				}
			}
		}
	} else {
		for _, rec := range in.Panes {
			if rec.BoolProp("archived") {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(cmp.Or(rec.StringProp("runStatus"), rec.StringProp("status"))))
			switch st {
			case "running", "working":
				paneSt.Active++
			case "needs_input", "blocked", "waiting":
				paneSt.Waiting++
			case "idle", "done", "completed":
				if unreadPanes[rec.ID] || rec.BoolProp("unread") {
					paneSt.Waiting++
				} else {
					paneSt.Done++
				}
			}
		}
	}
	statuses["agents"] = paneSt
	statuses["by_pane"] = paneSt

	// 2. Pipelines / Runs.
	var runSt domain.NavStatus
	for _, rec := range in.Runs {
		if rec.BoolProp("archived") {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(rec.StringProp("status"))) {
		case "running", "working", "queued", "active":
			runSt.Active++
		case "paused", "waiting", "needs_input", "failed", "blocked":
			runSt.Waiting++
		case "passed", "done", "completed":
			runSt.Done++
		}
	}
	runSt.Waiting = max(runSt.Waiting, in.PageList.Runs)
	statuses["pipelines"] = runSt

	// 3. Decisions / Questions.
	var askSt domain.NavStatus
	for _, seq := range []iter.Seq[domain.Record]{in.Decisions, in.Questions} {
		if seq == nil {
			continue
		}
		for rec := range seq {
			if rec.BoolProp("archived") {
				continue
			}
			if domain.NeedsAnswer(rec) {
				askSt.Waiting++
			} else if domain.AskKind(rec) == domain.AskDecision && strings.EqualFold(rec.StringProp("status"), "answered") {
				askSt.Done++
			}
		}
	}
	askSt.Waiting = max(askSt.Waiting, in.PageList.Asks)
	statuses["questions"] = askSt

	// 4. Queues & Work (coordination).
	var queueSt domain.NavStatus
	if in.QueueEntries != nil {
		for rec := range in.QueueEntries {
			if rec.BoolProp("archived") {
				continue
			}
			switch rec.StringProp("state") {
			case domain.EntryTaken, domain.EntryGettingReady:
				queueSt.Active++
			case domain.EntryWaitsForYou, domain.EntryGivenBack, domain.EntryReady:
				queueSt.Waiting++
			case domain.EntryDone:
				queueSt.Done++
			}
		}
	}
	statuses["queues"] = queueSt
	workSt := queueSt
	workSt.Waiting += in.PageList.Dirty
	statuses["coordination"] = workSt

	// 5. Releases.
	var relSt domain.NavStatus
	if in.Releases != nil {
		for rec := range in.Releases {
			if rec.BoolProp("archived") {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(rec.StringProp("state"))) {
			case domain.ReleaseAtWork, "running", "building":
				relSt.Active++
			case domain.ReleaseWaits, "failed", "needs_repair":
				relSt.Waiting++
			case domain.ReleaseOut:
				relSt.Done++
			}
		}
	}
	statuses["releases"] = relSt

	// 6. Lanes.
	var laneSt domain.NavStatus
	for _, rec := range in.Lanes {
		if rec.BoolProp("archived") {
			continue
		}
		ls := domain.LaneStateOf(rec)
		switch {
		case ls.Running():
			laneSt.Active++
		case ls.Attention():
			laneSt.Waiting++
		case ls.WorkDone():
			laneSt.Done++
		}
	}
	statuses["lanes"] = laneSt

	// 7. Tasks.
	var taskSt domain.NavStatus
	for _, rec := range in.Tasks {
		if rec.BoolProp("archived") {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(rec.StringProp("status"))) {
		case "in_progress", "running", "working":
			taskSt.Active++
		case "blocked", "waiting", "needs_input":
			taskSt.Waiting++
		case "done", "completed":
			taskSt.Done++
		}
	}
	statuses["tasks"] = taskSt

	// 8. Checklists.
	var chkSt domain.NavStatus
	for _, rec := range in.ChecklistItems {
		if rec.BoolProp("archived") {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(rec.StringProp("status")))
		switch {
		case st == "in_progress" || st == "running" || st == "working":
			chkSt.Active++
		case st == "blocked" || st == "waiting":
			chkSt.Waiting++
		case st == "done" || st == "completed" || rec.BoolProp("checked"):
			chkSt.Done++
		}
	}
	statuses["checklists"] = chkSt

	// 9. PRs / Pull requests & Noise.
	var prSt domain.NavStatus
	for _, rec := range in.Pulls {
		if rec.BoolProp("archived") {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(rec.StringProp("status")))
		switch st {
		case "merged":
			prSt.Done++
		case "closed":
		default:
			if rec.BoolProp("mine") && rec.IntProp("checksPending") > 0 {
				prSt.Active++
			}
			if rec.StringProp("reviewDecision") == "approved" {
				prSt.Done++
			}
		}
	}
	prSt.Waiting = max(prSt.Waiting, in.PageList.Pulls)
	statuses["prs"] = prSt
	statuses[domain.NoisePage] = domain.NavStatus{Waiting: in.PageList.Wants}

	return statuses
}
