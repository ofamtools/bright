package reading

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

type agentSnapshot struct{ listSnapshot }

func (agentSnapshot) PaneAlive(string) bool { return true }

func agentReader() *reader {
	rec := func(id, status string, unread bool) domain.Record {
		return domain.Record{Kind: "agent_task", ID: id, Props: map[string]any{
			"title": id, "request": "Do " + id, "agentStatus": status, "unread": unread, "paneId": "a",
			"evidence": []domain.AgentTaskEvidence{{TurnID: "t1", PaneID: "a", At: "2026-12-30T10:00:00Z", Prompt: "Please do " + id, Quote: "do " + id}},
			"updates":  []domain.AgentTaskUpdate{{TurnID: "t1", At: "2026-12-30T10:05:00Z", Status: domain.AgentTaskStatus(status), Summary: "Said about " + id}},
		}}
	}
	gone := rec("gone", "working", true)
	gone.Props["archived"] = true
	x := &reader{snap: agentSnapshot{listSnapshot{records: []domain.Record{
		rec("work", "working", false), rec("handed", "handed_in", false), rec("stuck", "blocked", true), rec("over", "done", false), gone,
	}}}, paneByID: map[string]domain.Record{"a": {Kind: "pane", ID: "a", Props: map[string]any{"title": "Worker"}}}}
	x.turns = []domain.Record{{Kind: "turn", ID: "raw", CreatedAt: time.Unix(1, 0), Props: map[string]any{"paneId": "a", "prompt": "Raw prompt", "status": "done"}}}
	return x
}

func TestAgentTasksBoxListsTheRecords(t *testing.T) {
	// Default sort ("newest"): active Needs input & Running share rank 1 and sort newest-first,
	// with finished items below at rank 3 and Needs input chip still filtering directly to waiting items.
	x := agentReader()
	for filter, want := range map[string][]string{
		board.All: {"handed", "stuck", "work", "over"}, board.Running: {"handed", "work"},
		board.NeedsYou: {"stuck"}, board.Done: {"over"}, board.Unread: {"stuck"},
	} {
		var got []string
		q := board.Query{Filters: map[string]string{board.Agents: filter}, Sizes: board.Sizes{List: 10}}
		for _, row := range x.section(x.agentTasks(), q).Rows {
			got = append(got, row.Record.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("newest filter %s: %v, want %v", filter, got, want)
		}
	}

	// Verify a freshly created working task beats an older blocked (Needs input) task under default "newest",
	// and preserves legacy Needs-input-first ordering under ui.dashboard_agent_tasks_sort="status".
	makeTimed := func(id, status, at string, unread bool) domain.Record {
		return domain.Record{Kind: "agent_task", ID: id, Props: map[string]any{
			"title": id, "request": "Do " + id, "agentStatus": status, "unread": unread, "paneId": "a",
			"updates": []domain.AgentTaskUpdate{{TurnID: "t1", At: at, Status: domain.AgentTaskStatus(status), Summary: "Said about " + id}},
		}}
	}
	timedRecs := []domain.Record{
		makeTimed("old-stuck", "blocked", "2026-12-30T09:00:00Z", true),
		makeTimed("fresh-work", "working", "2026-12-30T11:00:00Z", true),
		makeTimed("fresh-done", "done", "2026-12-30T12:00:00Z", false),
	}
	xNewest := &reader{snap: agentSnapshot{listSnapshot{records: timedRecs}}, paneByID: x.paneByID}
	rowsNewest := xNewest.section(xNewest.agentTasks(), board.Query{Sizes: board.Sizes{List: 10}}).Rows
	var gotNewest []string
	for _, r := range rowsNewest {
		gotNewest = append(gotNewest, r.Record.ID)
	}
	if !slices.Equal(gotNewest, []string{"fresh-work", "old-stuck", "fresh-done"}) {
		t.Errorf("default newest sort = %v, want [fresh-work old-stuck fresh-done]", gotNewest)
	}

	// Legacy "status" mode puts Needs input (rank 0) ahead of Running (rank 1).
	xStatus := &reader{snap: agentSnapshot{listSnapshot{
		paneSnapshot: paneSnapshot{settings: map[string]string{domain.DashboardAgentTasksSortSetting: domain.DashboardAgentTasksSortStatus}},
		records:      timedRecs,
	}}, paneByID: x.paneByID}
	rowsStatus := xStatus.section(xStatus.agentTasks(), board.Query{Sizes: board.Sizes{List: 10}}).Rows
	var gotStatus []string
	for _, r := range rowsStatus {
		gotStatus = append(gotStatus, r.Record.ID)
	}
	if !slices.Equal(gotStatus, []string{"old-stuck", "fresh-work", "fresh-done"}) {
		t.Errorf("status sort = %v, want [old-stuck fresh-work fresh-done]", gotStatus)
	}

	row := x.section(x.agentTasks(), board.Query{Filters: map[string]string{board.Agents: board.NeedsYou}, Sizes: board.Sizes{List: 1}}).Rows[0]
	if row.Title != "Do stuck" || row.Status != "blocked" || row.Detail != "Said about stuck" || row.Pane != "a" || len(row.Pills) != 1 || row.Pills[0].Text != "1 prompt" {
		t.Errorf("row %+v", row)
	}
	var text strings.Builder
	for _, line := range row.Body {
		text.WriteString(line.Text + "\n")
	}
	for _, want := range []string{"Context & evidence", "Please do stuck", "▎ do stuck", "Agent status updates", "blocked", "Said about stuck"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("the inspector lacks %q:\n%s", want, text.String())
		}
	}
}

func TestAgentTasksBoxCanListTurnsInstead(t *testing.T) {
	x := agentReader()
	rows := x.section(x.agents(), board.Query{Sizes: board.Sizes{List: 10}}).Rows
	if len(rows) != 1 || rows[0].Record.Ref() != (domain.Ref{Kind: "turn", ID: "raw"}) || rows[0].Title != "Raw prompt" {
		t.Fatalf("rows %+v", rows)
	}
}

func TestAgentTaskRowSetsHighContrastStatusBadges(t *testing.T) {
	want := map[domain.AgentTaskStatus]board.Pill{
		domain.AgentTaskNeedsYou:  {Text: "needs you", Tone: "needs_input"},
		domain.AgentTaskBlocked:   {Text: "blocked", Tone: "blocked"},
		domain.AgentTaskWorking:   {Text: "working", Tone: "working"},
		domain.AgentTaskInReview:  {Text: "in review", Tone: "review"},
		domain.AgentTaskHandedIn:  {Text: "handed in", Tone: "sky"},
		domain.AgentTaskDone:      {Text: "done", Tone: "done"},
		domain.AgentTaskFailed:    {Text: "failed", Tone: "failed"},
		domain.AgentTaskCancelled: {Text: "cancelled", Tone: "slate"},
		domain.AgentTaskRequested: {Text: "requested", Tone: "slate"},
	}
	var recs []domain.Record
	for status := range want {
		recs = append(recs, domain.Record{Kind: "agent_task", ID: string(status), Props: map[string]any{
			"title": string(status), "request": "Work on " + string(status), "agentStatus": string(status),
		}})
	}
	x := &reader{snap: agentSnapshot{listSnapshot{records: recs}}, paneByID: map[string]domain.Record{}}
	rows := x.section(x.agentTasks(), board.Query{Sizes: board.Sizes{List: 20}}).Rows
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d", len(rows), len(want))
	}
	for _, row := range rows {
		status := domain.AgentTaskStatus(row.Record.ID)
		if got, exp := row.StatusBadge, want[status]; got != exp {
			t.Errorf("%s: StatusBadge = %+v, want %+v", status, got, exp)
		}
		if row.StatusBadge.Tone == "focus" || row.StatusBadge.Tone == "" {
			t.Errorf("%s: invalid StatusBadge.Tone %q", status, row.StatusBadge.Tone)
		}
	}
}
