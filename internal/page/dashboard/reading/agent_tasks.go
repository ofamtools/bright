package reading

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dotstrip"
)

// agentTasks are what the owner asked agents for, with what they said about it last.
func (x *reader) agentTasks() list {
	l := list{id: board.Agents, title: "Agent tasks", tone: "teal", newKind: "agent_task", add: "+ New agent", empty: "Nothing that you asked an agent for is recorded yet",
		chips: []board.Filter{{ID: board.Unread, Label: "Unread"}, {ID: board.Running, Label: "Running"}, {ID: board.NeedsYou, Label: "Needs input"}, {ID: board.Done, Label: "Done"}},
		row:   x.agentTaskRow}
	sortMode := domain.DashboardAgentTasksSortNewest
	if x.snap != nil {
		if setting, ok := x.snap.Record(domain.Ref{Kind: "setting", ID: domain.DashboardAgentTasksSortSetting}); ok {
			if v := strings.TrimSpace(domain.FormatValue(setting.Props["value"])); v != "" {
				sortMode = v
			}
		}
	}
	for rec := range x.snap.Records("agent_task") {
		if rec.BoolProp("archived") {
			continue
		}
		evidence, updates := domain.ParseAgentTaskEvidence(rec), domain.ParseAgentTaskUpdates(rec)
		words := []string{rec.StringProp("request"), x.paneByID[rec.StringProp("paneId")].Title(), x.snap.TaskTitle(rec.StringProp("taskId"))}
		for _, e := range evidence {
			words = append(words, e.Prompt, e.Quote)
		}
		for _, u := range updates {
			words = append(words, u.Summary)
		}
		if !x.found(rec.Title(), words...) {
			continue
		}
		status := domain.AgentTaskStatusOf(rec)
		e := entry{rec: rec, at: domain.AgentTaskAt(rec, evidence, updates), status: string(status), unread: rec.BoolProp("unread")}
		switch {
		case status.WaitsForOwner():
			e.in = append(e.in, board.NeedsYou)
			if sortMode != domain.DashboardAgentTasksSortStatus {
				e.rank = 1
			}
		case status.Finished():
			e.rank, e.in = 3, append(e.in, board.Done)
		default:
			e.rank, e.in = 1, append(e.in, board.Running)
		}
		if e.unread {
			e.rank, e.in = min(e.rank, 2), append(e.in, board.Unread)
		}
		l.put(e)
	}
	return l
}

func (x *reader) agentTaskRow(e entry) board.Row {
	rec, status := e.rec, domain.AgentTaskStatus(e.status)
	request := cmp.Or(strings.TrimSpace(rec.StringProp("request")), rec.Title())
	row := board.Row{
		Record: rec, Pane: rec.StringProp("paneId"), Title: domain.FirstLine(request),
		Status: e.status, StatusBadge: agentTaskStatusBadge(status),
		Since: e.at, Unread: e.unread, Share: -1, Done: status.Finished(),
	}
	row.Glyph, row.Tone = status.Look()
	row.SubagentRow = dotstrip.SubagentRows(page.PaneOf(rec), x.snap) > 0 // of the pane that it names
	evidence, updates := domain.ParseAgentTaskEvidence(rec), domain.ParseAgentTaskUpdates(rec)
	if n := len(evidence); n > 0 {
		row.Prompt = evidence[n-1].Prompt
		text := fmt.Sprintf("%d prompts", n)
		if n == 1 {
			text = "1 prompt"
		}
		row.Pills = append(row.Pills, board.Pill{Text: text, Tone: "violet"})
	}
	if n := len(updates); n > 0 {
		row.Detail = domain.FirstLine(updates[n-1].Summary)
	}
	row.Detail = cmp.Or(row.Detail, x.paneByID[row.Pane].Title())
	if lane := rec.StringProp("laneId"); lane != "" {
		row.Share, row.Count, _ = x.laneProgress(lane)
	}
	if strings.Contains(request, "\n") { // else the title has all of it
		row.Body = body("Request", "teal", request)
	}
	for i, from := range evidence {
		if i == 0 {
			row.Body = append(row.Body, board.Line{Text: "Context & evidence", Tone: "violet", Head: true})
		}
		row.Body = append(row.Body, board.Line{Text: shorten(domain.ShowControls(strings.TrimSpace(from.Prompt)))})
		if quote := strings.TrimSpace(from.Quote); quote != "" {
			row.Body = append(row.Body, board.Line{Text: "▎ " + shorten(domain.ShowControls(quote)), Tone: "gold"})
		}
	}
	row.Body = append(row.Body, board.Line{Text: "Agent status updates", Tone: "teal", Head: true}, board.Line{Text: row.Glyph + " " + status.Label(), Tone: row.Tone})
	for _, u := range updates {
		_, tone := u.Status.Look()
		text := u.Status.Label() + " · " + shorten(domain.ShowControls(strings.TrimSpace(u.Summary)))
		if at := u.When(); !at.IsZero() {
			text = at.Local().Format("02 Jan 15:04") + " · " + text
		}
		row.Body = append(row.Body, board.Line{Text: text, Tone: tone})
	}
	return row
}

// agentTaskStatusBadge builds the high-contrast Line-1 status badge pill shown on Dashboard
// Agent tasks rows.
func agentTaskStatusBadge(status domain.AgentTaskStatus) board.Pill {
	switch status {
	case domain.AgentTaskNeedsYou:
		return board.Pill{Text: "needs you", Tone: "needs_input"}
	case domain.AgentTaskBlocked:
		return board.Pill{Text: "blocked", Tone: "blocked"}
	case domain.AgentTaskWorking:
		return board.Pill{Text: "working", Tone: "working"}
	case domain.AgentTaskInReview:
		return board.Pill{Text: "in review", Tone: "review"}
	case domain.AgentTaskHandedIn:
		return board.Pill{Text: "handed in", Tone: "sky"}
	case domain.AgentTaskDone:
		return board.Pill{Text: "done", Tone: "done"}
	case domain.AgentTaskFailed:
		return board.Pill{Text: "failed", Tone: "failed"}
	case domain.AgentTaskCancelled:
		return board.Pill{Text: "cancelled", Tone: "slate"}
	default:
		return board.Pill{Text: "requested", Tone: "slate"}
	}
}
