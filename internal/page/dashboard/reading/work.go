package reading

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/o-agentkit/transcript"
	"ofam.dev/o-tui/actionbar"
)

// hasRunningSubagent reports whether paneID owns at least one active running/background
// subagent (and none explicitly waiting for owner input).
func (x *reader) hasRunningSubagent(paneID string) bool {
	if paneID == "" || x.snap == nil {
		return false
	}
	roster, ok := x.snap.(page.SubagentRoster)
	if !ok {
		return false
	}
	running := false
	for _, sub := range roster.ActiveSubagents() {
		if sub.PaneID != paneID {
			continue
		}
		if sub.State == domain.SubagentNeedsInput {
			return false
		}
		if sub.State == "" || sub.State == domain.SubagentRunning || sub.State == domain.SubagentBackground {
			running = true
		}
	}
	return running
}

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
			unread: len(x.paneNews[turn.StringProp("paneId")]) > 0 || panenav.IsFinishedUnreadTurn(turn)}
		switch {
		case has && paneStatus(pane) == "needs_input" && x.hasRunningSubagent(pane.ID):
			e.status, e.rank, e.in = "running", 1, append(e.in, board.Running)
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
		l.put(e)
	}
	l.drawnBy(x.agentRow)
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
	row.Body = append(row.Body, x.turnBody(turn.StringProp("paneId"), turn, "Prompt", "Answer")...)
	return row
}

// turnBody builds the inspector prompt/answer sections for a turn. When latest is still waiting
// for a response and the opt-out setting is enabled, it appends the pane's previous answered
// prompt and answer below the waiting prompt so context stays visible while the agent works.
func (x *reader) turnBody(paneID string, latest domain.Record, promptHead, answerHead string) []board.Line {
	prompt := latest.StringProp("prompt")
	response := latest.StringProp("response")
	if strings.TrimSpace(response) != "" {
		var lines []board.Line
		lines = append(lines, body(promptHead, "violet", prompt)...)
		lines = append(lines, body(answerHead, "teal", response)...)
		return lines
	}
	var lines []board.Line
	lines = append(lines, body(promptHead, "violet", prompt)...)
	lines = append(lines, board.Line{Text: "Waiting for response…", Tone: "muted"})
	if x.prevTurnWhileWaiting && paneID != "" {
		if prev, ok := x.prevAnswered[paneID]; ok && prev.ID != latest.ID {
			lines = append(lines, body("Previous prompt", "violet", prev.StringProp("prompt"))...)
			lines = append(lines, body("Previous answer", "teal", prev.StringProp("response"))...)
		}
	}
	return lines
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
		l.put(e)
	}
	l.drawnBy(func(e entry) board.Row {
		answer := e.rec.StringProp("answer")
		row := board.Row{Record: e.rec, Pane: e.rec.StringProp("paneId"), Title: e.rec.Title(), Status: e.status, Since: e.at, Unread: e.unread, Share: -1,
			Detail: cmp.Or(domain.FirstLine(answer), "No answer yet")}
		row.Glyph, row.Tone = look(e.status)
		row.Body = append(body("Question", "violet", cmp.Or(e.rec.StringProp("title"), e.rec.Title())), body("Details", "muted", e.rec.StringProp("details"))...)
		row.Body = append(row.Body, body("Answer", "teal", answer)...)
		return row
	})
	return l
}

// panes are the terminals that run, those that need the owner first.
func (x *reader) panes() list {
	l := list{id: board.Panes, title: "Panes", tone: "blue", newKind: "pane", add: "+ New pane", empty: "No terminal is open",
		chips: []board.Filter{{ID: board.Running, Label: "Running"}, {ID: board.NeedsYou, Label: "Needs you"}, {ID: board.Unread, Label: "Unread"}, {ID: board.Idle, Label: "Idle"}}}
	turnByPane := make(map[string]int, len(x.turns))
	for i, turn := range x.turns {
		if pane := turn.StringProp("paneId"); pane != "" {
			if prev, ok := turnByPane[pane]; !ok || turn.CreatedAt.After(x.turns[prev].CreatedAt) {
				turnByPane[pane] = i
			}
		}
	}
	for _, rec := range x.live {
		if !x.found(rec.Title(), rec.StringProp("harness"), rec.StringProp("model"), x.snap.TaskTitle(rec.StringProp("taskId"))) {
			continue
		}
		at := rec.CreatedAt
		if i, ok := turnByPane[rec.ID]; ok && !x.turns[i].CreatedAt.IsZero() {
			at = x.turns[i].CreatedAt
		}
		e := entry{rec: rec, at: at, status: cmp.Or(paneStatus(rec), "idle"), unread: len(x.paneNews[rec.ID]) > 0}
		if e.status == "needs_input" && x.hasRunningSubagent(rec.ID) {
			e.status = "running"
		}
		switch e.status {
		case "needs_input":
			e.in = append(e.in, board.NeedsYou)
		case "running", "working", "queued":
			e.rank, e.in = 1, append(e.in, board.Running)
		default:
			e.rank, e.in = 3, append(e.in, board.Idle)
		}
		if e.unread {
			e.rank, e.in = min(e.rank, 2), append(e.in, board.Unread)
		}
		l.put(e)
	}
	l.drawnBy(func(e entry) board.Row {
		row := board.Row{
			Record: e.rec, Pane: e.rec.ID, Title: e.rec.Title(), Status: e.status,
			StatusBadge: paneStatusBadge(e.status), Since: e.at, Unread: e.unread,
			News: x.paneNews[e.rec.ID], Share: -1,
		}
		row.Glyph, row.Tone = look(e.status)
		row.SubagentRow = dotstrip.SubagentRows(e.rec, x.snap) > 0
		for _, text := range []string{e.rec.StringProp("harness"), e.rec.StringProp("model")} {
			if text != "" {
				row.Pills = append(row.Pills, board.Pill{Text: text, Tone: "violet"})
			}
		}
		if x.snap.Flag(domain.AgentContextUsageSetting, true) {
			if ctxPill, ok := paneContextPill(e.rec, x.snap); ok {
				row.Pills = append(row.Pills, ctxPill)
			}
		}
		if n := len(x.paneNews[e.rec.ID]); n > 0 {
			row.Pills = append(row.Pills, board.Pill{Text: fmt.Sprintf("%d unread", n), Tone: "gold"})
		}
		row.Body = append(row.Body, body("Task", "emerald", x.snap.TaskTitle(e.rec.StringProp("taskId")))...)
		if i, ok := turnByPane[e.rec.ID]; ok {
			latest := x.turns[i]
			row.Prompt = latest.StringProp("prompt")
			row.Asked, row.Said = oneLine(row.Prompt), lines(latest.StringProp("response"))
			row.Body = append(row.Body, x.turnBody(e.rec.ID, latest, "Last prompt", "Last answer")...)
		}
		return row
	})
	return l
}

// paneStatusBadge builds the canonical status badge pill shown on Dashboard Panes rows.
// Tone resolves through Palette.SemanticColor / Palette.StatusColor (never pal.Focus).
func paneStatusBadge(status string) board.Pill {
	norm := strings.ToLower(strings.TrimSpace(status))
	switch norm {
	case "running", "working":
		return board.Pill{Text: "working", Tone: "running"}
	case "needs_input", "waits_for_you":
		return board.Pill{Text: "needs you", Tone: "needs_input"}
	case "queued":
		return board.Pill{Text: "queued", Tone: "queued"}
	case "blocked":
		return board.Pill{Text: "blocked", Tone: "blocked"}
	case "failed", "error":
		return board.Pill{Text: "failed", Tone: "failed"}
	case "done", "answered", "passed":
		return board.Pill{Text: "done", Tone: "done"}
	case "exited", "stopped", "cancelled":
		return board.Pill{Text: norm, Tone: "exited"}
	case "", "idle":
		return board.Pill{Text: "idle", Tone: "idle"}
	default:
		tone := norm
		if spec, ok := domain.LookupStatusIndicator(norm); ok {
			tone = spec.ColorToken
		} else {
			_, tone = look(norm)
		}
		return board.Pill{Text: strings.ReplaceAll(norm, "_", " "), Tone: tone}
	}
}

func paneContextPill(rec domain.Record, s page.Snapshot) (board.Pill, bool) {
	pct := rec.IntProp("contextPct")
	used := int64(rec.IntProp("contextUsed"))
	if pct <= 0 && used <= 0 {
		return board.Pill{}, false
	}
	warnPct, critPct := 60, 85
	if s != nil {
		if set, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.AgentContextWarnPctSetting}); ok {
			if v := set.IntProp("value"); v > 0 {
				warnPct = v
			}
		}
		if set, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.AgentContextCritPctSetting}); ok {
			if v := set.IntProp("value"); v > 0 {
				critPct = v
			}
		}
	}
	label := fmt.Sprintf("ctx %d%%", pct)
	if pct <= 0 && used > 0 {
		label = "ctx " + transcript.FormatContextTokens(used)
	}
	return board.Pill{
		Text: label,
		Tone: actionbar.ContextMeterTone(pct, warnPct, critPct),
	}, true
}
