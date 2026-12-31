package reading

import (
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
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
