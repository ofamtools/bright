package reading

import (
	"cmp"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/panenav"
)

// turnsList shows recent non-archived turns sorted newest-first with short stripped prompt titles,
// agent name pills, and semantic prompt/turn status badges.
func (x *reader) turnsList() list {
	l := list{
		id: board.Turns, title: "Turns", tone: "cyan", newKind: "turn", empty: "No turns yet",
		chips: []board.Filter{
			{ID: board.Unread, Label: "Unread"},
			{ID: board.Working, Label: "Working"},
			{ID: board.Answered, Label: "Answered"},
		},
		row: x.turnRow,
	}
	for turn := range x.snap.Records("turn") {
		if turn.BoolProp("archived") || domain.IsShellHarness(turn.StringProp("harness")) {
			continue
		}
		paneID := turn.StringProp("paneId")
		paneName := x.turnAgentName(paneID)
		harness := strings.TrimSpace(turn.StringProp("harness"))
		stripped, _ := domain.StripContinuedPrefix(turn.StringProp("prompt"))
		title := turnShortPrompt(turn, stripped)
		status := turnEffectiveStatus(turn)
		if !x.found(title, stripped, turn.StringProp("response"), paneName, harness, status) {
			continue
		}
		unread := panenav.IsFinishedUnreadTurn(turn) || (turn.BoolProp("unread") && !isWorkingTurnStatus(status))
		e := entry{
			rec:    turn,
			at:     turn.CreatedAt,
			status: status,
			unread: unread,
		}
		if unread {
			e.in = append(e.in, board.Unread)
		}
		switch {
		case isWorkingTurnStatus(status):
			e.in = append(e.in, board.Working)
		case status == "answered" || status == "done" || strings.TrimSpace(turn.StringProp("response")) != "":
			e.in = append(e.in, board.Answered)
		}
		l.put(e)
	}
	return l
}

func turnShortPrompt(turn domain.Record, stripped string) string {
	return cmp.Or(domain.FirstLine(stripped), domain.FirstLine(turn.Title()), turn.ID)
}

func turnEffectiveStatus(turn domain.Record) string {
	status := strings.ToLower(strings.TrimSpace(turn.StringProp("status")))
	if status != "" {
		return status
	}
	if strings.TrimSpace(turn.StringProp("response")) != "" {
		return "answered"
	}
	return "working"
}

func isWorkingTurnStatus(status string) bool {
	return status == "working" || status == "running" || status == "queued"
}

func (x *reader) turnAgentName(paneID string) string {
	if paneID == "" {
		return ""
	}
	if pane, ok := x.paneByID[paneID]; ok {
		if title := strings.TrimSpace(pane.Title()); title != "" {
			return title
		}
	}
	if x.snap != nil {
		return strings.TrimSpace(x.snap.PaneTitle(paneID))
	}
	return ""
}

func (x *reader) turnRow(e entry) board.Row {
	turn := e.rec
	paneID := turn.StringProp("paneId")
	paneName := x.turnAgentName(paneID)
	harness := strings.TrimSpace(turn.StringProp("harness"))
	stripped, _ := domain.StripContinuedPrefix(turn.StringProp("prompt"))
	title := turnShortPrompt(turn, stripped)

	badge := paneStatusBadge(e.status)
	if e.status == "answered" {
		badge.Text = "answered"
	}

	var pills []board.Pill
	if paneName != "" {
		pills = append(pills, board.Pill{Text: paneName, Tone: "sky"})
	}
	if harness != "" && !strings.EqualFold(harness, paneName) {
		pills = append(pills, board.Pill{Text: harness, Tone: "violet"})
	}
	if phase := domain.TurnPhase(turn); phase == domain.TurnPhaseStart || phase == domain.TurnPhaseUpdate || phase == domain.TurnPhaseEnd {
		pills = append(pills, board.Pill{Text: phase, Tone: "cyan"})
	}

	var news []string
	if e.unread {
		news = []string{turn.ID}
	}

	row := board.Row{
		Record:      turn,
		Pane:        paneID,
		Title:       title,
		Status:      e.status,
		StatusBadge: badge,
		Pills:       pills,
		Detail:      cmp.Or(paneName, harness),
		Since:       e.at,
		Unread:      e.unread,
		News:        news,
		Prompt:      turn.StringProp("prompt"),
		Share:       -1,
		Done:        e.status == "done" || e.status == "answered",
	}
	row.Glyph, row.Tone = look(e.status)

	row.Body = append(row.Body, body("Prompt", "violet", cmp.Or(strings.TrimSpace(stripped), turn.StringProp("prompt")))...)
	if resp := turn.StringProp("response"); strings.TrimSpace(resp) != "" {
		row.Body = append(row.Body, body("Answer", "teal", resp)...)
	} else if isWorkingTurnStatus(e.status) {
		row.Body = append(row.Body, board.Line{Text: "Waiting for response…", Tone: "muted"})
	}
	return row
}
