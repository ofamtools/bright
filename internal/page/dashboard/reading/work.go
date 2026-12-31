package reading

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

// agents are the jobs of the agents: the newest turn of each, with where its lane stands.
func (x *reader) agents() list {
	l := list{id: board.Agents, title: "Agent tasks", tone: "teal", newKind: "task", add: "+ New agent", empty: "No agent has worked here yet",
		chips: []board.Filter{{ID: board.Unread, Label: "Unread"}, {ID: board.Running, Label: "Running"}, {ID: board.NeedsYou, Label: "Needs input"}, {ID: board.Done, Label: "Done"}}}
	for _, turn := range x.turns {
		pane, has := x.paneByID[turn.StringProp("paneId")]
		if !x.found(turnTitle(turn), turn.StringProp("prompt"), turn.StringProp("response"), pane.Title(), x.snap.TaskTitle(turn.StringProp("taskId"))) {
			continue
		}
		e := entry{rec: turn, at: turn.CreatedAt, status: turn.StringProp("status"), rank: 3,
			unread: len(x.paneNews[turn.StringProp("paneId")]) > 0 || turn.BoolProp("unread") && !busy(turn.StringProp("status"))}
		switch {
		case has && paneStatus(pane) == "needs_input":
			e.status, e.rank, e.in = "needs_input", 0, append(e.in, board.NeedsYou)
		case busy(e.status) && (!has || !x.snap.PaneAlive(pane.ID)):
			e.status, e.in = "stopped", append(e.in, board.Done)
		case busy(e.status):
			e.rank, e.in = 1, append(e.in, board.Running)
		default:
			e.in = append(e.in, board.Done)
		}
		if e.unread {
			e.rank, e.in = min(e.rank, 2), append(e.in, board.Unread)
		}
		l.entries = append(l.entries, e)
	}
	l.row = x.agentRow
	return l
}

func turnTitle(turn domain.Record) string {
	return cmp.Or(domain.FirstLine(turn.StringProp("summary")), domain.FirstLine(turn.StringProp("prompt")), turn.ID)
}

func (x *reader) agentRow(e entry) board.Row {
	turn, pane := e.rec, x.paneByID[e.rec.StringProp("paneId")]
	row := board.Row{Record: turn, Pane: pane.ID, Title: turnTitle(turn), Status: e.status, Since: e.at, Unread: e.unread,
		News: x.paneNews[turn.StringProp("paneId")], Prompt: turn.StringProp("prompt"), Share: -1, Done: e.rank == 3}
	row.Glyph, row.Tone = look(e.status)
	for _, text := range []string{turn.StringProp("harness"), pane.StringProp("model")} {
		if text != "" {
			row.Pills = append(row.Pills, board.Pill{Text: text, Tone: "violet"})
		}
	}
	task := cmp.Or(turn.StringProp("taskId"), pane.StringProp("taskId"))
	row.Detail = cmp.Or(x.snap.TaskTitle(task), pane.Title())
	if lane := cmp.Or(turn.StringProp("laneId"), pane.StringProp("laneId")); lane != "" {
		row.Share, row.Count, row.Body = x.laneProgress(lane)
	}
	row.Body = append(row.Body, body("Prompt", "violet", row.Prompt)...)
	row.Body = append(row.Body, body("Answer", "teal", turn.StringProp("response"))...)
	return row
}

// laneProgress is how far a lane and those below it are.
func (x *reader) laneProgress(id string) (share int, count string, lines []board.Line) {
	lane, ok := x.forest.Record(id)
	if !ok {
		return -1, "", nil
	}
	lines = append(lines, board.Line{Text: "Lane: " + lane.Title(), Tone: "pink"})
	lines = append(lines, body("Where it stands", "pink", lane.StringProp("summary"))...)
	below := x.forest.Descendants(id)
	if len(below) == 0 {
		return -1, "", lines
	}
	done := 0
	lines = append(lines, board.Line{Text: "Lanes below", Tone: "pink", Head: true})
	for _, rec := range below {
		state := domain.LaneStateOf(rec)
		if state.WorkDone() {
			done++
		}
		lines = append(lines, board.Line{Text: state.Glyph() + " " + rec.Title(), Tone: state.ColorToken()})
	}
	return percent(done, len(below)), fmt.Sprintf("%d/%d", done, len(below)), lines
}

// look is the sign and the colour of what something is doing.
func look(status string) (glyph, tone string) {
	switch status {
	case "working", "running", "queued", "in_progress":
		return "●", "cyan"
	case "needs_input", "waits_for_you", "paused", "review":
		return "◆", "gold"
	case "done", "answered", "passed", "merged":
		return "✓", "emerald"
	case "failed", "blocked", "error", "unfinished":
		return "✗", "crimson"
	case "stopped", "cancelled", "dismissed", "held":
		return "■", "slate"
	}
	return "○", "slate"
}

// questions are those that the owner asked.
func (x *reader) questions() list {
	l := list{id: board.Questions, title: "My questions", tone: "violet", newKind: "question", add: "+ Ask", empty: "You have asked nothing yet",
		chips: []board.Filter{{ID: board.Unread, Label: "Unread"}, {ID: board.Answered, Label: "Answered"}, {ID: board.Pinned, Label: "Pinned"}}}
	for rec := range x.snap.Records("question") {
		if rec.BoolProp("archived") || domain.AskKind(rec) != domain.AskQuestion || !x.found(rec.Title(), rec.StringProp("details"), rec.StringProp("answer")) {
			continue
		}
		e := entry{rec: rec, at: rec.CreatedAt, rank: 1, unread: rec.BoolProp("unread"), status: "open"}
		if strings.TrimSpace(rec.StringProp("answer")) != "" || rec.StringProp("status") == "answered" {
			e.status, e.in = "answered", append(e.in, board.Answered)
		}
		if e.unread {
			e.in = append(e.in, board.Unread)
		}
		if rec.BoolProp("pinned") {
			e.rank, e.in = 0, append(e.in, board.Pinned)
		}
		l.entries = append(l.entries, e)
	}
	l.row = func(e entry) board.Row {
		answer := e.rec.StringProp("answer")
		row := board.Row{Record: e.rec, Pane: e.rec.StringProp("paneId"), Title: e.rec.Title(), Status: e.status, Since: e.at, Unread: e.unread, Share: -1,
			Detail: cmp.Or(domain.FirstLine(answer), "No answer yet")}
		row.Glyph, row.Tone = look(e.status)
		row.Body = append(body("Question", "violet", cmp.Or(e.rec.StringProp("title"), e.rec.Title())), body("Details", "muted", e.rec.StringProp("details"))...)
		row.Body = append(row.Body, body("Answer", "teal", answer)...)
		return row
	}
	return l
}

// tasks has the open ones first. A task is unread while an answer to it is.
func (x *reader) tasks() list {
	l := list{id: board.Tasks, title: "Tasks", tone: "emerald", newKind: "task", add: "+ Add a task", empty: "Nothing on the list",
		chips: []board.Filter{{ID: board.Open, Label: "Open"}, {ID: board.Unread, Label: "Unread"}, {ID: board.Done, Label: "Done"}}}
	order := []string{"in_progress", "review", "blocked", "todo"}
	for rec := range x.snap.Records("task") {
		if rec.BoolProp("archived") || !x.found(rec.Title(), rec.StringProp("body"), rec.StringProp("description")) {
			continue
		}
		e := entry{rec: rec, at: rec.UpdatedAt, status: cmp.Or(rec.StringProp("status"), "todo"), unread: x.taskNews[rec.ID] > 0}
		if e.status == "done" || e.status == "cancelled" {
			e.rank, e.in = len(order), append(e.in, board.Done)
		} else {
			e.rank, e.in = max(0, slices.Index(order, e.status)), append(e.in, board.Open)
		}
		if e.unread {
			e.in = append(e.in, board.Unread)
		}
		l.entries = append(l.entries, e)
	}
	l.row = func(e entry) board.Row {
		row := board.Row{Record: e.rec, Title: e.rec.Title(), Status: e.status, Since: e.at, Unread: e.unread, Share: -1, Done: e.rank == len(order)}
		_, row.Tone = look(e.status)
		row.Glyph = "☐"
		if row.Done {
			row.Glyph = "☑"
		}
		if n := x.taskNews[e.rec.ID]; n > 0 {
			row.Pills = append(row.Pills, board.Pill{Text: fmt.Sprintf("%d unread", n), Tone: "gold"})
		}
		row.Body = append(body("Task", "emerald", e.rec.TaskBody()), body("Description", "muted", e.rec.StringProp("description"))...)
		return row
	}
	return l
}

// panes are the terminals that run, those that need the owner first.
func (x *reader) panes() list {
	l := list{id: board.Panes, title: "Panes", tone: "blue", newKind: "pane", add: "+ New pane", empty: "No terminal is open",
		chips: []board.Filter{{ID: board.Running, Label: "Running"}, {ID: board.NeedsYou, Label: "Needs you"}, {ID: board.Unread, Label: "Unread"}, {ID: board.Idle, Label: "Idle"}}}
	for _, rec := range x.live {
		if !x.found(rec.Title(), rec.StringProp("harness"), rec.StringProp("model"), x.snap.TaskTitle(rec.StringProp("taskId"))) {
			continue
		}
		e := entry{rec: rec, at: rec.CreatedAt, status: cmp.Or(paneStatus(rec), "idle"), unread: len(x.paneNews[rec.ID]) > 0}
		switch e.status {
		case "needs_input":
			e.in = append(e.in, board.NeedsYou)
		case "running":
			e.rank, e.in = 1, append(e.in, board.Running)
		default:
			e.rank, e.in = 3, append(e.in, board.Idle)
		}
		if e.unread {
			e.rank, e.in = min(e.rank, 2), append(e.in, board.Unread)
		}
		l.entries = append(l.entries, e)
	}
	l.row = func(e entry) board.Row {
		row := board.Row{Record: e.rec, Pane: e.rec.ID, Title: e.rec.Title(), Status: e.status, Since: e.at, Unread: e.unread, News: x.paneNews[e.rec.ID], Share: -1}
		row.Glyph, row.Tone = look(e.status)
		for _, text := range []string{e.rec.StringProp("harness"), e.rec.StringProp("model")} {
			if text != "" {
				row.Pills = append(row.Pills, board.Pill{Text: text, Tone: "violet"})
			}
		}
		if n := len(x.paneNews[e.rec.ID]); n > 0 {
			row.Pills = append(row.Pills, board.Pill{Text: fmt.Sprintf("%d unread", n), Tone: "gold"})
		}
		row.Body = append(row.Body, body("Task", "emerald", x.snap.TaskTitle(e.rec.StringProp("taskId")))...)
		if i := slices.IndexFunc(x.turns, func(t domain.Record) bool { return t.StringProp("paneId") == e.rec.ID }); i >= 0 {
			row.Prompt = x.turns[i].StringProp("prompt")
			row.Body = append(row.Body, body("Last prompt", "violet", row.Prompt)...)
			row.Body = append(row.Body, body("Last answer", "teal", x.turns[i].StringProp("response"))...)
		}
		return row
	}
	return l
}
