package today

import (
	"encoding/json"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Date string    `json:"date,omitempty"` // empty follows today
	View string    `json:"view,omitempty"`
	Row  list.Kept `json:"row"`
}

func taskID(tasks []domain.Record) func(int) string {
	return func(i int) string { return tasks[i].ID }
}

func (b *board) keep(row list.Kept) kept { return kept{Date: b.date, View: b.view, Row: row} }

// Keep is the day and the task of this view. The day and what it lists are
// the same in the other view.
func (p *Page) Keep(s page.Snapshot) any {
	tasks := p.tasks(s)
	return p.board.keep(p.board.cursor(p.modal).Keep(len(tasks), taskID(tasks)))
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	if k.Date != "" {
		p.board.show(k.Date)
	}
	if k.View != "" {
		p.board.setView(k.View)
	}
	tasks := p.tasks(s)
	p.board.cursor(p.modal).Return(k.Row, len(tasks), taskID(tasks))
}
