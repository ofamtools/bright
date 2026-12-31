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
	x := agentReader()
	for filter, want := range map[string][]string{
		board.All: {"stuck", "handed", "work", "over"}, board.Running: {"handed", "work"},
		board.NeedsYou: {"stuck"}, board.Done: {"over"}, board.Unread: {"stuck"},
	} {
		var got []string
		q := board.Query{Filters: map[string]string{board.Agents: filter}, Sizes: board.Sizes{List: 10}}
		for _, row := range x.section(x.agentTasks(), q).Rows {
			got = append(got, row.Record.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("filter %s: %v, want %v", filter, got, want)
		}
	}
	row := x.section(x.agentTasks(), board.Query{Sizes: board.Sizes{List: 1}}).Rows[0]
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
