package pipelines

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

type pipeLayout struct {
	showLanes                                             bool
	lanesY, laneRows, runsY, runRows, stepsHdrY, stepRows int
}

func (p *Page) layoutMetrics(s page.Snapshot, h, laneCount, runCount int, lanesFirst bool) pipeLayout {
	if !lanesFirst || laneCount == 0 {
		runCap, top := max(0, h-runsTop-belowRun), 0
		if p.runsHost != nil {
			top = p.runsHost.Facts(s).Cursor.ViewTop
		}
		stTop := runsTop
		if runCount > 0 {
			stTop = runsTop + max(0, min(runCount-top, runCap)) + 3
		}
		return pipeLayout{runsY: 4, runRows: runCap, stepsHdrY: stTop - 2, stepRows: max(1, h-1-stTop)}
	}
	bodyTop, avail, stepReserve := 4, max(6, h-5), 6
	if p.stepsFocus {
		stepReserve = max(8, avail/2)
	} else if avail >= 26 {
		stepReserve = 7
	} else if avail < 16 {
		stepReserve = 4
	}
	topBudget, runBudget := max(4, avail-stepReserve-1), 0
	if runCount > 0 && topBudget >= 8 {
		runBudget = min(runCount, max(2, topBudget/4)) + 3
		topBudget = max(4, topBudget-runBudget)
	}
	laneRows := max(2, topBudget-2)
	nextY := bodyTop + 2 + min(laneCount, laneRows) + 1
	lay := pipeLayout{showLanes: true, lanesY: bodyTop, laneRows: laneRows}
	if runCount > 0 && runBudget > 0 {
		lay.runsY, lay.runRows = nextY, max(1, runBudget-3)
		nextY = lay.runsY + 2 + min(runCount, lay.runRows) + 1
	}
	lay.stepsHdrY = min(h-4, max(nextY, bodyTop+2+laneRows+1))
	if runCount > 0 && runBudget > 0 {
		lay.stepsHdrY = min(h-4, max(nextY, lay.runsY+2+min(runCount, lay.runRows)+1))
	}
	lay.stepRows = max(1, h-1-(lay.stepsHdrY+2))
	return lay
}

func (p *Page) readPage(s page.Snapshot) declarative.Reading {
	pipes := p.pipelines(s)
	desc := ""
	if len(pipes) > 0 {
		hint := "(h/l pipeline · j/k select · space expand · r run · P pause/resume · tab edit steps)"
		desc = hint
		if d := pipes[at(p.pipe, len(pipes))].StringProp("description"); d != "" {
			desc = d + "  " + hint
		}
	}
	return declarative.Reading{Values: func() []value.Field {
		return []value.Field{declarative.Flag("noPipes", len(pipes) == 0), declarative.Text("desc", desc)}
	}}
}

func (p *Page) readTabs(s page.Snapshot) declarative.Reading {
	pipes, cur := p.pipelines(s), at(p.pipe, len(p.pipelines(s)))
	pipeIcon, colorName := s.Style("pipeline")
	lines := make([]declarative.Line, len(pipes))
	for i, rec := range pipes {
		idx, label := i, pipeIcon+" "+rec.Title()
		lines[i] = declarative.Line{
			Key: rec.ID,
			Values: func() []value.Field {
				return []value.Field{
					declarative.Flag("active", idx == cur), declarative.Text("col", colorName),
					declarative.Text("pill", " "+label+" "), declarative.Text("label", runewidth.Truncate(label+"  ", 36, "…")),
				}
			},
		}
	}
	return declarative.Reading{Lines: lines}
}

func (p *Page) drawTabs(at declarative.Place) {
	sub := at.Canvas
	sub.Area = at.Rect
	p.tabsHost.Do(page.Settle{W: at.Rect.W, H: at.Rect.H}, at.Snapshot)
	p.tabsHost.Draw(sub, at.Snapshot)
}

func (p *Page) drawSections(at declarative.Place) {
	c, s := at.Canvas, at.Snapshot
	r := c.Area
	lanes, runs := p.buildLaneRows(s), p.runs(s)
	lay := p.layoutMetrics(s, r.H, len(lanes), len(runs), p.lanesFirstEnabled(s))
	p.wake = time.Time{}
	if len(runs) > 0 && lay.runRows > 0 && s.Run(runs[hostIdx(p.runsHost, len(runs))]).Ticking {
		p.wake = s.Now().Add(time.Second)
	}
	drawSub := func(h *declarative.Host, y, height int) {
		if height <= 0 || y >= r.Y+r.H {
			return
		}
		sub := c
		sub.Area = render.Rect{X: r.X, Y: y, W: r.W, H: min(height, r.Y+r.H-y)}
		h.Do(page.Settle{W: sub.Area.W, H: sub.Area.H}, s)
		h.Draw(sub, s)
	}
	if lay.showLanes {
		drawSub(p.lanesHost, r.Y+lay.lanesY, lay.laneRows+2)
	}
	if len(runs) > 0 && lay.runRows > 0 {
		drawSub(p.runsHost, r.Y+lay.runsY, lay.runRows+2)
	}
	drawSub(p.stepsHost, r.Y+lay.stepsHdrY, r.H-lay.stepsHdrY)
}

func (p *Page) readRuns(s page.Snapshot) declarative.Reading {
	runs := p.runs(s)
	sel, _ := p.selected(s)
	steps := p.steps(sel, s)
	w, _ := p.runsHost.Size()
	stageColW := stageWidth(cmp.Or(w, p.lastW), steps)
	var headCols strings.Builder
	for si, st := range steps {
		headCols.WriteString(padRight(render.Truncate(fmt.Sprintf("S%d %s", si+1, shortStageWord(st.Name)), stageColW-1), stageColW))
	}
	focused := !p.stepsFocus && !p.lanesFocusActive(s)
	headText := fmt.Sprintf("PIPELINE RUNS (%d) — Multi-Stage Matrix  (click or tab to focus)", len(runs))
	if focused {
		headText = fmt.Sprintf("PIPELINE RUNS (%d) — P pause/resume · a approve · v pane · x cancel", len(runs))
	}
	values := func() []value.Field {
		return []value.Field{declarative.Flag("runsFocused", focused), declarative.Text("headText", headText), declarative.Text("stagesHead", headCols.String())}
	}
	if p.shown != nil {
		return declarative.Reading{Values: values, Lines: p.shown.lines(sel.ID)}
	}
	return declarative.Reading{Values: values, Lines: runLines(s, runs, steps, stageColW)}
}

func stageWidth(w int, steps []page.Step) int {
	contentW := max(24, w-6)
	taskColW := 34
	if contentW < 95 {
		taskColW = 24
	}
	stageColW := 9
	if len(steps) > 0 && (contentW-taskColW-10)/len(steps) > 6 {
		stageColW = min(11, (contentW-taskColW-10)/len(steps))
	}
	return stageColW
}

func runLines(s page.Snapshot, runs []domain.Record, steps []page.Step, stageColW int) []declarative.Line {
	lines := make([]declarative.Line, len(runs))
	for i, rec := range runs {
		idx, run := i, rec
		lines[i] = declarative.Line{
			Key: run.ID, Record: domain.Record{ID: "run"},
			Values: func() []value.Field {
				info, runSt := s.Run(run), run.StringProp("status")
				var stages []declarative.Word
				for si := range steps {
					sst := "pending"
					if si < len(info.Results) {
						sst = info.Results[si].Status
					}
					glyph, tone := stageCellStyle(sst)
					stages = append(stages, declarative.Word{Text: padRight(render.Truncate(glyph, stageColW-1), stageColW), Tone: tone, Bold: true, Cut: true})
				}
				return []value.Field{
					declarative.Flag("odd", idx%2 == 1), declarative.Flag("starred", s.Starred(run)),
					declarative.Text("task", cmp.Or(info.Task, run.Title())), declarative.Toned("state", runSt, runSt),
					declarative.Words("stages", stages...),
				}
			},
		}
	}
	return lines
}

func (p *Page) readSteps(s page.Snapshot) declarative.Reading {
	sel, _ := p.selected(s)
	steps, runs := p.steps(sel, s), p.runs(s)
	runLabel, runTone := "No runs yet — press r to run · tab to edit steps visually", "cyan"
	var results []page.StepResult
	if len(runs) > 0 {
		run := runs[hostIdx(p.runsHost, len(runs))]
		info := s.Run(run)
		runLabel, runTone, results = info.Header, run.StringProp("status"), info.Results
		if branch := strings.TrimSpace(run.StringProp("branch")); branch != "" {
			runLabel += " · ⎇ " + branch
		}
	}
	_, areaH := p.stepsHost.Size()
	cur := hostIdx(p.stepsHost, len(steps))
	showPreview := p.stepsFocus && len(steps) > 0 && areaH > 3+len(steps)+2
	previewMeta, previewDetail := "", ""
	if showPreview {
		st := steps[cur]
		previewMeta = fmt.Sprintf("STEP %d/%d  %s  %s", cur+1, len(steps), formatStepBadge(st), cleanStepName(st.Name))
		previewDetail = stepDetailLabel(st.Kind) + ": " + cmp.Or(strings.ReplaceAll(strings.TrimSpace(st.Detail), "\n", " · "), "(press enter or e to configure)")
	}
	values := func() []value.Field {
		return []value.Field{
			declarative.Flag("stepsFocused", p.stepsFocus), declarative.Text("focusBadge", fmt.Sprintf(" STEP LIST (%d) · FOCUSED ", len(steps))),
			declarative.Toned("runHead", runLabel+"  (tab edit steps)", runTone), declarative.Flag("showPreview", showPreview),
			declarative.Flag("showPreviewDetail", showPreview && areaH > 3+len(steps)+3),
			declarative.Text("previewMeta", previewMeta), declarative.Text("previewDetail", previewDetail),
		}
	}
	lines := make([]declarative.Line, len(steps))
	for i, st := range steps {
		idx, step := i, st
		lines[i] = declarative.Line{
			Key: cmp.Or(step.ID, fmt.Sprintf("step-%d", i)), Record: domain.Record{ID: "step"},
			Values: func() []value.Field {
				status, out, dur := "pending", "", ""
				if idx < len(results) {
					status, out = results[idx].Status, results[idx].Output
					if ms := results[idx].DurationMs; ms >= 1000 {
						dur = fmt.Sprintf("%.1fs ", float64(ms)/1000.0)
					} else if ms > 0 {
						dur = fmt.Sprintf("%dms ", ms)
					}
				}
				glyph, stTone := stageGlyphOnly(status)
				return []value.Field{
					declarative.Flag("starred", step.Starred), declarative.Toned("glyph", glyph, stTone),
					declarative.Text("num", fmt.Sprintf("%2d. ", idx+1)), declarative.Text("kindCol", stepKindTone(step.Kind)),
					declarative.Text("badge", " "+formatStepBadge(step)+" "), declarative.Text("name", cleanStepName(step.Name)),
					declarative.Flag("hasDur", dur != ""), declarative.Text("dur", dur),
					declarative.Text("detail", strings.ReplaceAll(cmp.Or(out, step.Detail), "\n", " · ")),
				}
			},
		}
	}
	return declarative.Reading{Values: values, Lines: lines}
}

func formatStepBadge(step page.Step) string {
	kind := cmp.Or(strings.ToLower(strings.TrimSpace(step.Kind)), "agent")
	if kind == "agent" && strings.TrimSpace(step.Harness) != "" {
		return fmt.Sprintf("[agent · %s]", strings.TrimSpace(step.Harness))
	}
	return fmt.Sprintf("[%s]", kind)
}

var (
	stepKindTones    = map[string]string{"agent": "violet", "gate": "amber", "record": "emerald"}
	stepDetailLabels = map[string]string{"shell": "Command", "gate": "Gate", "record": "Action"}
	stageCellStyles  = map[string][2]string{
		"passed": {"✓ done", "passed"}, "running": {"● run", "running"}, "paused": {"⏸ hold", "paused"},
		"needs_input": {"? gate", "needs_input"}, "queued": {"◷ prep", "queued"}, "cancelled": {"⊘ stop", "cancelled"}, "failed": {"✗ fail", "failed"},
	}
	stageGlyphStyles = map[string][2]string{
		"passed": {"✓", "emerald"}, "running": {"●", "amber"}, "paused": {"⏸", "paused"}, "queued": {"◷", "cyan"}, "failed": {"✗", "rose"},
	}
)

func stepKindTone(kind string) string {
	return cmp.Or(stepKindTones[strings.ToLower(strings.TrimSpace(kind))], "blue")
}

func stepDetailLabel(kind string) string {
	return cmp.Or(stepDetailLabels[strings.ToLower(strings.TrimSpace(kind))], "Prompt")
}

func stageCellStyle(st string) (string, string) {
	if s, ok := stageCellStyles[st]; ok {
		return s[0], s[1]
	}
	return "· wait", "muted"
}

func stageGlyphOnly(st string) (string, string) {
	if s, ok := stageGlyphStyles[st]; ok {
		return s[0], s[1]
	}
	return "○", "muted"
}

func cleanStepName(name string) string {
	cleaned := strings.TrimSpace(name)
	if idx := strings.Index(cleaned, ". "); idx > 0 && idx < 4 {
		allDigits := true
		for i := range idx {
			allDigits = allDigits && cleaned[i] >= '0' && cleaned[i] <= '9'
		}
		if allDigits {
			return strings.TrimSpace(cleaned[idx+2:])
		}
	}
	return cleaned
}

func shortStageWord(name string) string {
	fields := strings.Fields(cleanStepName(name))
	if len(fields) == 0 {
		return ""
	}
	return fields[0][:min(5, len(fields[0]))]
}

func padRight(text string, width int) string {
	if pad := width - render.StringWidth(text); pad > 0 {
		return text + strings.Repeat(" ", pad)
	}
	return text
}
