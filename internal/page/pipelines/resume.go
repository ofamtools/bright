package pipelines

import (
	"encoding/json"
	"maps"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Pipe     list.Kept       `json:"pipe"`
	Run      list.Kept       `json:"run"`
	Step     list.Kept       `json:"step"`
	Lane     list.Kept       `json:"lane"`
	OnSteps  bool            `json:"onSteps,omitempty"`
	OnRuns   bool            `json:"onRuns,omitempty"`
	Expanded map[string]bool `json:"expanded,omitempty"`
}

func recID(rows []domain.Record) func(int) string { return func(i int) string { return rows[i].ID } }
func laneID(rows []laneRow) func(int) string      { return func(i int) string { return rows[i].lane.ID } }

// placed is the place of row i in a list that is scrolled to top.
func placed(i, top, n int, id func(int) string) list.Kept {
	var l list.List
	l.Return(list.Kept{At: i, Top: top}, 0, nil)
	return l.Keep(n, id)
}

// put goes to a kept row in a list, and answers its number.
func put(l *list.List, k list.Kept, n int, id func(int) string) int {
	l.Return(k, n, id)
	return max(0, l.Keep(0, nil).At)
}

func (p *Page) Keep(s page.Snapshot) any {
	lanes := p.buildLaneRows(s)
	k := kept{Lane: placed(p.lane, p.laneRows.Top(), len(lanes), laneID(lanes)), Expanded: p.expanded}
	if p.lanesOnly {
		return k
	}
	pipes, runs, steps := pipelines(s), p.runs(s), p.stepRecords(s)
	k.Pipe = placed(p.pipe, 0, len(pipes), recID(pipes))
	k.Run = placed(p.run, p.runRows.Top(), len(runs), recID(runs))
	k.Step = placed(p.step, p.stepRows.Top(), len(steps), recID(steps))
	k.OnSteps, k.OnRuns = p.stepsFocus, p.runsFocus
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	maps.Copy(p.expanded, k.Expanded)
	lanes := p.buildLaneRows(s)
	p.lane = put(&p.laneRows, k.Lane, len(lanes), laneID(lanes))
	if p.lanesOnly {
		return
	}
	var tabs list.List
	pipes := pipelines(s)
	p.pipe = put(&tabs, k.Pipe, len(pipes), recID(pipes))
	runs := p.runs(s)
	p.run = put(&p.runRows, k.Run, len(runs), recID(runs))
	steps := p.stepRecords(s)
	p.step = put(&p.stepRows, k.Step, len(steps), recID(steps))
	p.stepsFocus, p.runsFocus = k.OnSteps, k.OnRuns
}
