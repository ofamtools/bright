package pipelines

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/o-tui/value"
)

var projectionNouns = append([]string{"pipeline", "run", "step", "lane", "document", "scope", "setting", "noun", "binding"}, page.ProjectNouns...)

// A worker owns all mutable inputs until it sends the result. Keep all
// pipelines together so switching tabs or revealing a run is immediate.
type projection struct {
	pipes          []domain.Record
	byPipe         map[string][]domain.Record
	plans          map[string][]page.Step
	records        map[string][]domain.Record
	matrix         map[string][]declarative.Line
	rows           []laneRow
	ready, roots   int
	base, selected []declarative.Line
}

func (x *projection) pipelines() []domain.Record            { return x.pipes }
func (x *projection) runs(id string) []domain.Record        { return x.byPipe[id] }
func (x *projection) steps(id string) []page.Step           { return x.plans[id] }
func (x *projection) stepRecords(id string) []domain.Record { return x.records[id] }
func (x *projection) lines(id string) []declarative.Line    { return x.matrix[id] }
func (x *projection) lanes() []laneRow                      { return x.rows }
func (x *projection) counts() (int, int)                    { return x.roots, x.ready }

// Selection changes just one row's dossier and height.
func (x *projection) laneLines(cur int, focused bool) []declarative.Line {
	if !focused || cur < 0 || cur >= len(x.rows) || x.rows[cur].expanded || !x.rows[cur].hasDoc {
		return x.base
	}
	lines := slices.Clone(x.base)
	lines[cur] = x.selected[cur]
	return lines
}

// Evaluate once on the worker. Do not retain a worker snapshot in a row.
func projectedLines(lines []declarative.Line) []declarative.Line {
	for i, line := range lines {
		fields := line.Values()
		lines[i].Values = func() []value.Field { return fields }
	}
	return lines
}

func (x *projection) read(s page.Snapshot, expanded map[string]bool, only bool, width int) {
	all := activeScopedLanes(s)
	x.ready = len(domain.BuildLaneForest(all).ArchivableTrees(domain.StrictMergedPolicy()))
	x.rows = laneRows(s, all, expanded)
	for i, row := range x.rows {
		x.rows[i].label, x.rows[i].body, x.rows[i].hasDoc = laneDossierPreview(row, s)
	}
	x.roots, _ = laneCounts(x.rows)
	x.base = projectedLines(laneLines(s, x.rows, width, -1, true, false))
	x.selected = projectedLines(laneLines(s, x.rows, width, -1, true, true))
	if only {
		return
	}
	x.pipes = slices.Collect(s.Records("pipeline"))
	x.byPipe = map[string][]domain.Record{}
	x.plans = map[string][]page.Step{}
	x.records = map[string][]domain.Record{}
	x.matrix = map[string][]declarative.Line{}
	for run := range s.Records("run") {
		id := run.StringProp("pipelineId")
		x.byPipe[id] = append(x.byPipe[id], run)
	}
	for _, pipe := range x.pipes {
		id := pipe.ID
		runs := x.byPipe[id]
		slices.SortStableFunc(runs, func(a, b domain.Record) int { return cmp.Compare(a.ID, b.ID) })
		steps := s.Steps(pipe)
		x.plans[id] = steps
		if from, ok := s.(page.StoredSteps); ok {
			x.records[id] = from.StepRecords(pipe)
		}
		x.matrix[id] = projectedLines(runLines(s, runs, steps, stageWidth(width, steps)))
	}
}

func (p *Page) steps(pipe domain.Record, s page.Snapshot) []page.Step {
	if p.shown != nil {
		return p.shown.steps(pipe.ID)
	}
	return s.Steps(pipe)
}

// A busy pipeline may never stop publishing. Restore the requested row
// as soon as a matching projection contains it, even between writes.
func (x *projection) contains(in page.Intent) bool {
	var rec domain.Record
	switch v := in.(type) {
	case page.Show:
		rec = v.Record
	case page.Reveal:
		rec = v.Record
	}
	match := func(r domain.Record) bool { return r.ID == rec.ID }
	switch rec.Kind {
	case "lane":
		return slices.ContainsFunc(x.rows, func(row laneRow) bool { return match(row.lane) })
	case "pipeline":
		return slices.ContainsFunc(x.pipes, match)
	case "run", "step":
		for _, pipe := range x.pipes {
			rows := x.byPipe[pipe.ID]
			if rec.Kind == "step" {
				rows = x.records[pipe.ID]
			}
			if slices.ContainsFunc(rows, match) {
				return true
			}
		}
	}
	return false
}

// Actions and Facts use the last painted rows. Settle, Draw and explicit navigation
// may publish completed work. Drop obsolete searches and fold states.
func (p *Page) prepare(s page.Snapshot, swap bool) {
	h, ok := page.Background(s)
	if !ok {
		p.shown = nil
		return
	}
	if p.shown != nil && !swap {
		return
	}
	if p.shown == nil {
		p.shown = &projection{}
	}
	controls := fmt.Sprintf("%q %q %d %d", s.Search(), s.FilterMode("*").ID, p.expansion, p.lastW)
	key := fmt.Sprintf("%s %d %q", controls, page.Version(s, projectionNouns...), h.ProjectionRevision())
	if p.pending != nil {
		select {
		case result := <-p.pending:
			p.pending = nil
			if p.controls == controls {
				p.shown, p.published = result, p.requested
				p.generation++
				if p.resume != nil {
					p.restore(p.resume, s, false)
					p.resume = nil
				}
				if in := p.revealAfter; in != nil && (key == p.published || result.contains(in)) {
					p.revealAfter = nil
					if reveal, ok := in.(page.Reveal); ok && reveal.Record.Kind == "lane" {
						p.focusLane(reveal.Record, s)
					} else {
						p.position(in, s)
					}
				}
			}
		default:
			return
		}
	}
	if p.published == key {
		return
	}
	expanded, only, width := maps.Clone(p.expanded), p.lanesOnly, p.lastW
	done := make(chan *projection, 1)
	if h.BackgroundProjection(func(frozen page.Snapshot) {
		x := &projection{}
		x.read(frozen, expanded, only, width)
		done <- x
	}) {
		p.controls, p.requested, p.pending = controls, key, done
	} else {
		p.shown = nil
	}
}

// Only the selected or expanded lane shows a dossier. A run cursor
// movement, on the other hand, leaves every matrix row unchanged.
func (p *Page) laneStamp(s page.Snapshot) string {
	if p.shown == nil {
		return ""
	}
	w, _ := p.lanesHost.Size()
	return fmt.Sprintf("%d %d %d %t", p.generation, w, p.lanesHost.At(), p.lanesFocusActive(s))
}

func (p *Page) runStamp(s page.Snapshot) string {
	if p.shown == nil {
		return ""
	}
	w, _ := p.runsHost.Size()
	return fmt.Sprintf("%d %d %d %t", p.generation, w, p.pipe, !p.stepsFocus && !p.lanesFocusActive(s))
}
