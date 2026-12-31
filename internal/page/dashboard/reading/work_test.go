package reading

import (
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/bypane/sections"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/render"
)

type paneSnapshot struct{ page.Snapshot }

func (paneSnapshot) TaskTitle(string) string                    { return "" }
func (paneSnapshot) Starred(domain.Record) bool                 { return false }
func (paneSnapshot) ProjectMark(domain.Record) page.ProjectMark { return page.ProjectMark{} }
func (paneSnapshot) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{}
}

func TestPanesSortByLastPromptOrCreation(t *testing.T) {
	x := reader{
		snap: paneSnapshot{},
		live: []domain.Record{
			{Kind: "pane", ID: "newer", CreatedAt: time.Unix(2, 0)},
			{Kind: "pane", ID: "unprompted", CreatedAt: time.Unix(4, 0)},
			{Kind: "pane", ID: "older", CreatedAt: time.Unix(1, 0)},
			{Kind: "pane", ID: "running-old", Props: map[string]any{"status": "running"}, CreatedAt: time.Unix(1, 0)},
		},
		turns: []domain.Record{
			{Kind: "turn", Props: map[string]any{"paneId": "newer"}, CreatedAt: time.Unix(3, 0)},
			{Kind: "turn", Props: map[string]any{"paneId": "older"}, CreatedAt: time.Unix(5, 0)},
			{Kind: "turn", Props: map[string]any{"paneId": "running-old"}, CreatedAt: time.Unix(1, 0)},
		},
	}
	var got []string
	for _, row := range x.section(x.panes(), board.Query{Sizes: board.Sizes{List: len(x.live)}}).Rows {
		got = append(got, row.Pane)
	}
	if want := []string{"running-old", "older", "unprompted", "newer"}; !slices.Equal(got, want) {
		t.Fatalf("panes = %v, want %v", got, want)
	}
}

func TestWorkingPaneUnreadTurnsAgreeAcrossSurfaces(t *testing.T) {
	turn := func(id, pane, status string) domain.Record {
		return domain.Record{Kind: "turn", ID: id, Props: map[string]any{"paneId": pane, "taskId": "shared", "unread": true, "status": status}}
	}
	pane := domain.Record{Kind: "pane", ID: "a", Props: map[string]any{"runStatus": "running", "taskId": "shared"}}
	s := listSnapshot{records: []domain.Record{
		turn("done", "a", "done"), turn("answer", "a", "answered"), turn("other", "b", "done"),
		turn("busy", "a", "running"), turn("empty", "a", "failed"),
		{Kind: "turn", ID: "old", Props: map[string]any{"paneId": "a", "unread": true, "status": "done", "archived": true}},
		{Kind: "turn", ID: "shell", Props: map[string]any{"paneId": "a", "unread": true, "status": "done", "harness": "shell"}},
	}}
	x := reader{snap: s, live: []domain.Record{pane}, paneNews: map[string][]string{}, taskNews: map[string]int{}}
	x.readTurns()
	rows := x.section(x.panes(), board.Query{Sizes: board.Sizes{List: 1}}).Rows
	if len(rows) != 1 || !slices.Equal(rows[0].News, []string{"done", "answer"}) {
		t.Fatalf("dashboard news: %+v", rows)
	}
	if n := panenav.UnreadFinishedPanes(s)[pane.ID]; n != len(rows[0].News) {
		t.Errorf("rail count %d, dashboard %v", n, rows[0].News)
	}
	badges := sections.BuildBadges(s, sections.PaneInput{Pane: pane, Turns: s.records, UnreadBadge: true})
	if len(badges) != 1 || badges[0].Label() != "2 unread" {
		t.Fatalf("By Pane badges %+v", badges)
	}
}
