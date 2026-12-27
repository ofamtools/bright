package runs

import (
	"encoding/json"
	"maps"

	"bright/internal/page"
	"bright/internal/page/list"
)

type keptEditor struct {
	Pipeline string `json:"pipeline"`
	Focus    string `json:"focus"`
	Right    bool   `json:"right,omitempty"`
	Row      int    `json:"row,omitempty"`
	Option   int    `json:"option"`
}

type kept struct {
	View   string          `json:"view"`
	Came   []string        `json:"came,omitempty"`
	Row    list.Kept       `json:"row"`
	Open   map[string]bool `json:"open,omitempty"`
	Run    string          `json:"run,omitempty"`
	Parts  list.Kept       `json:"parts"`
	WasAt  int             `json:"wasAt"`
	Side   string          `json:"side,omitempty"`
	Marked int             `json:"marked,omitempty"`
	Output int             `json:"output,omitempty"` // the step whose output is shown
	Top    int             `json:"top,omitempty"`
	Change *keptEditor     `json:"change,omitempty"`
}

func (e editor) keep() *keptEditor {
	return &keptEditor{Pipeline: e.id, Focus: e.focus, Right: e.right, Row: e.row, Option: e.at}
}

// resume is where the editor was. The next refresh reads its pipeline.
func (e *editor) resume(k keptEditor) {
	e.id, e.focus, e.right, e.row, e.at = k.Pipeline, k.Focus, k.Right, max(0, k.Row), max(-1, k.Option)
}

func (o *output) resume(step, top int) { *o = output{at: max(0, step), top: max(0, top)} }

func (b board) rowID(i int) string { return b.list[i].id() }

func (p *Page) Keep(s page.Snapshot) any {
	p.refresh(s)
	k := kept{
		View: p.view, Came: p.came, Row: p.rows.Keep(len(p.data.rows()), p.data.rowID), Open: p.open, Run: p.runID,
		Parts: p.parts.Keep(0, nil), WasAt: p.wasAt, Side: p.side, Marked: p.marked, Output: p.out.step(), Top: p.out.first(),
	}
	if p.view == viewChange {
		k.Change = p.edit.keep()
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	maps.Copy(p.open, k.Open)
	p.refresh(s) // the list, with its groups open
	p.rows.Return(k.Row, len(p.data.rows()), p.data.rowID)
	p.focus = k.Row.ID
	switch k.View {
	case viewRun, viewOutput:
		if _, ok := p.data.runByID(k.Run); !ok {
			return
		}
	case viewChange:
		if k.Change == nil {
			return
		}
		if _, ok := p.data.pipeByID(k.Change.Pipeline); !ok {
			return
		}
		p.edit.resume(*k.Change)
	default:
		return
	}
	p.view, p.came, p.runID, p.side, p.marked, p.wasAt = k.View, k.Came, k.Run, k.Side, max(0, k.Marked), k.WasAt
	p.parts.Return(k.Parts, 0, nil)
	p.out.resume(k.Output, k.Top)
	p.stamp = "" // read the pipeline that is being changed, too
	p.refresh(s)
}
