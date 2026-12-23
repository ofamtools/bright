package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/pipeline"
	"bright/internal/render"
	"bright/internal/vt"
)

func runTaskLabel(run domain.Record, tasks []domain.Record) (string, string) {
	id := run.StringProp("taskId")
	if id == "" {
		return "", ""
	}
	for _, task := range tasks {
		if task.ID == id {
			return task.Title(), strings.TrimSpace(task.StringProp("status") + " " + task.StringProp("priority"))
		}
	}
	return cmp.Or(run.StringProp("taskTitle"), id), ""
}

func formatSelectedRunHeader(run domain.Record, tasks []domain.Record) string {
	title, state := runTaskLabel(run, tasks)
	task := "no task"
	if title != "" {
		task = "◆ " + title
		if state != "" {
			task += " [" + state + "]"
		}
	}
	label := fmt.Sprintf("Selected Run %s · %s · %s · %s", run.Title(), task, run.StringProp("status"), run.StringProp("summary"))
	if run.StringProp("manifestPath") != "" {
		label += " · manifest"
	}
	return label
}

// cachedPipelineSteps uses the same attachment order and legacy fallbacks as LoadSteps.
func cachedPipelineSteps(pipe domain.Record, relations []domain.Relation, byRef map[domain.Ref]domain.Record, steps []domain.Record) []pipeline.StepSpec {
	var records []domain.Record
	order := make(map[string]int)
	for _, rel := range relations {
		if rel.From != pipe.Ref() || rel.Edge != "has_step" || rel.To.Kind != "step" {
			continue
		}
		if _, seen := order[rel.To.ID]; seen {
			continue
		}
		if rec, ok := byRef[rel.To]; ok {
			records = append(records, rec)
			order[rec.ID] = pipeline.RelationOrder(rel.Meta, rec.IntProp("order"))
		}
	}
	if len(records) == 0 {
		for _, rec := range steps {
			if rec.StringProp("pipelineId") == pipe.ID {
				records = append(records, rec)
				order[rec.ID] = rec.IntProp("order")
			}
		}
	}
	if len(records) == 0 {
		return pipeline.ParseSteps(pipe)
	}
	slices.SortFunc(records, func(a, b domain.Record) int {
		return cmp.Or(cmp.Compare(order[a.ID], order[b.ID]), cmp.Compare(a.ID, b.ID))
	})
	return pipeline.StepSpecs(records)
}

// drawPipelinesPage renders the 7-Step Deterministic + AI Automation Studio with a
// multi-task pipeline matrix showing all tasks in flight (queued, running, QA, passed)
// plus a detailed step-by-step rail for the focused run.
func (a *App) drawPipelinesPage(r render.Rect, pal render.Palette) {
	if r.W < 30 || r.H < 10 {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	if len(a.ui.cache.pipelines) == 0 {
		a.screen.DrawText(padX, y, contentW, "No pipelines defined yet.", pal.Muted, pal.Bg, 0)
		return
	}

	// Pipeline tabs bar (h/l switches between pipelines)
	pipeIcon, pipeCol, _ := a.nounStyle("pipeline", pal)
	curPipeIdx := clampIdx(a.ui.pipeIdx, len(a.ui.cache.pipelines))
	px := padX
	for i, p := range a.ui.cache.pipelines {
		label := pipeIcon + " " + p.Title()
		if i == curPipeIdx {
			px = a.screen.DrawBadge(px, y, padX+contentW, label, pal.Bg, pipeCol, true) + 2
		} else {
			px = a.screen.DrawTruncated(px, y, 36, label+"  ", pal.Muted, pal.Bg, 0) + 1
		}
	}
	y++
	selPipe := a.ui.cache.pipelines[curPipeIdx]
	a.screen.DrawTruncated(padX, y, contentW, selPipe.StringProp("description")+"  (h/l pipeline · j/k task run · r run live)", pal.Muted, pal.Bg, vt.AttrItalic)
	y += 2

	steps := cachedPipelineSteps(selPipe, a.ui.cache.dotRels, a.ui.cache.dotRecords, a.ui.cache.steps)
	runs := a.runsForSelectedPipeline()

	// Multi-Task Pipeline Matrix (shows 5+ tasks across all 7 stages simultaneously!)
	if len(runs) > 0 {
		runsFocused := !a.tasksModalOpen() && !a.ui.pipeFocusSteps
		if runsFocused {
			mx := a.screen.DrawBadge(padX, y, padX+contentW, "FOCUSED", pal.Bg, pal.Focus, true) + 1
			a.screen.DrawText(mx, y, contentW-(mx-padX), fmt.Sprintf("TASKS IN PIPELINE (%d) — Multi-Stage Live Matrix", len(runs)), pal.Text, pal.Bg, vt.AttrBold)
		} else {
			a.screen.DrawText(padX, y, contentW, fmt.Sprintf("TASKS IN PIPELINE (%d) — Multi-Stage Live Matrix  (tab to focus)", len(runs)), pal.Muted, pal.Bg, vt.AttrBold)
		}
		y++

		// Matrix header row
		a.screen.FillRect(render.Rect{X: padX, Y: y, W: contentW, H: 1}, ' ', pal.Muted, pal.Surface, 0)
		taskColW := 34
		if contentW < 95 {
			taskColW = 24
		}
		stateColW := 10
		a.screen.DrawText(padX+1+starGutterWidth, y, taskColW-1-starGutterWidth, "TASK", pal.Blue, pal.Surface, vt.AttrBold)
		a.screen.DrawText(padX+taskColW, y, stateColW, "STATE", pal.Blue, pal.Surface, vt.AttrBold)
		stageX := padX + taskColW + stateColW
		stageColW := 9
		if len(steps) > 0 && (contentW-taskColW-stateColW)/len(steps) > 6 {
			stageColW = (contentW - taskColW - stateColW) / len(steps)
			if stageColW > 11 {
				stageColW = 11
			}
		}
		for si, st := range steps {
			if stageX+si*stageColW >= padX+contentW-2 {
				break
			}
			short := fmt.Sprintf("S%d %s", si+1, shortStageWord(st.Name))
			a.screen.DrawTruncated(stageX+si*stageColW, y, stageColW-1, short, pal.Cyan, pal.Surface, vt.AttrBold)
		}
		y++

		curRunIdx := clampIdx(a.ui.pipeRunIdx, len(runs))
		runsAvail := max(1, (r.Y+r.H-10)-y)
		runStart := a.computeScrollWindow("pipe_runs", curRunIdx, len(runs), runsAvail)
		runRendered := 0
		for ri := runStart; ri < len(runs); ri++ {
			if y >= r.Y+r.H-10 {
				break
			}
			run := runs[ri]
			runRendered++
			selected := !a.tasksModalOpen() && !a.ui.pipeFocusSteps && ri == curRunIdx
			bg := pal.Bg
			if ri%2 == 1 {
				bg = pal.Surface
			}
			if selected {
				bg = pal.FocusBg
			}
			a.screen.FillRect(render.Rect{X: padX, Y: y, W: contentW, H: 1}, ' ', pal.Text, bg, 0)
			if selected {
				a.screen.SetCell(padX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}

			taskLabel, _ := runTaskLabel(run, a.ui.cache.tasks)
			taskLabel = cmp.Or(taskLabel, run.Title())
			runSt := run.StringProp("status")
			runStarred := a.isRecordStarred(run)
			gx := a.drawStarGutter(padX+1, y, runStarred, bg, pal)
			lblFG, lblAttr := starredTextStyle(runStarred, pal.Text, vt.AttrBold, pal)
			a.screen.DrawTruncated(gx, y, max(8, taskColW-1-starGutterWidth), taskLabel, lblFG, bg, lblAttr)
			a.screen.DrawText(padX+taskColW, y, stateColW-1, runSt, pal.SemanticColor(runSt), bg, vt.AttrBold)

			rLogs := pipeline.ParseStepLogs(run)
			for si := range steps {
				if stageX+si*stageColW >= padX+contentW-2 {
					break
				}
				sst := "pending"
				if si < len(rLogs) {
					sst = rLogs[si].Status
				}
				glyph, fg := stageCellStyle(sst, pal)
				a.screen.DrawTruncated(stageX+si*stageColW, y, stageColW-1, glyph, fg, bg, vt.AttrBold)
			}
			y++
		}
		a.drawScrollBadge(padX+contentW, r.Y+4, runStart, runRendered, len(runs), pal, pal.Bg)
		y++
	}

	// Step-by-step detail rail for the selected task run (or pipeline template if no runs yet)
	var latestRun *domain.Record
	if len(runs) > 0 {
		sel := runs[clampIdx(a.ui.pipeRunIdx, len(runs))]
		latestRun = &sel
	}
	var logs []pipeline.StepResult
	if latestRun != nil {
		logs = pipeline.ParseStepLogs(*latestRun)
	}

	runLabel, runColor := "No runs yet — press r to execute deterministically", pal.Cyan
	if latestRun != nil {
		runLabel = formatSelectedRunHeader(*latestRun, a.ui.cache.tasks)
		runColor = pal.SemanticColor(latestRun.StringProp("status"))
	}
	stepsFocused := !a.tasksModalOpen() && a.ui.pipeFocusSteps
	if stepsFocused {
		sx := a.screen.DrawBadge(padX, y, padX+contentW, "STEPS · FOCUSED", pal.Bg, pal.Focus, true) + 1
		a.screen.DrawTruncated(sx, y, contentW-(sx-padX), "o new · A attach existing · e edit · J/K reorder · x detach · d del · tab runs", pal.Text, pal.Bg, vt.AttrBold)
	} else {
		a.screen.DrawTruncated(padX, y, contentW, runLabel+"  (tab edit steps)", runColor, pal.Bg, vt.AttrBold)
	}
	y++
	divCol := pal.Border
	if stepsFocused {
		divCol = pal.Focus
	}
	a.screen.DrawHLine(padX, y, contentW, divCol, pal.Bg)
	y++

	selStepIdx := clampIdx(a.ui.pipeStepIdx, len(steps))
	stepsAvail := max(1, (r.Y+r.H-1)-y)
	stepStart := a.computeScrollWindow("pipe_steps", selStepIdx, len(steps), stepsAvail)
	stepRendered := 0
	for i := stepStart; i < len(steps); i++ {
		if y >= r.Y+r.H-1 {
			break
		}
		step := steps[i]
		stepRendered++
		rowBG := pal.Bg
		if stepsFocused && i == selStepIdx {
			rowBG = pal.FocusBg
			a.screen.FillRect(render.Rect{X: padX, Y: y, W: contentW, H: 1}, ' ', pal.Text, rowBG, 0)
			a.screen.SetCell(padX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
		}
		st := "pending"
		out := ""
		dur := ""
		if i < len(logs) {
			st = logs[i].Status
			out = logs[i].Output
			if logs[i].DurationMs > 0 {
				if logs[i].DurationMs >= 1000 {
					dur = fmt.Sprintf("%.1fs", float64(logs[i].DurationMs)/1000.0)
				} else {
					dur = fmt.Sprintf("%dms", logs[i].DurationMs)
				}
			}
		}
		glyph, stCol := stageGlyphOnly(st, pal)
		kindCol := pal.Blue
		switch step.Kind {
		case "agent":
			kindCol = pal.Violet
		case "gate":
			kindCol = pal.Amber
		case "record":
			kindCol = pal.Emerald
		}

		stepStarred := false
		if stepRec, ok := a.ui.cache.dotRecords[domain.Ref{Kind: "step", ID: step.ID}]; ok {
			stepStarred = stepRec.BoolProp("starred")
		}
		gx := a.drawStarGutter(padX+1, y, stepStarred, rowBG, pal)
		x := a.screen.DrawText(gx, y, 2, glyph, stCol, rowBG, vt.AttrBold)
		x = a.screen.DrawText(x+1, y, 4, fmt.Sprintf("%2d. ", i+1), pal.Muted, rowBG, vt.AttrBold)
		badge := strings.ToUpper(step.Kind)
		if step.Kind == "agent" && step.Harness != "" {
			badge = strings.ToUpper(step.Harness)
		}
		x = a.screen.DrawBadge(x, y, padX+contentW, badge, pal.Bg, kindCol, true) + 1
		stepFG, stepAttr := starredTextStyle(stepStarred, pal.Text, vt.AttrBold, pal)
		x = a.screen.DrawTruncated(x, y, 26, cleanStepName(step.Name), stepFG, rowBG, stepAttr) + 1
		if dur != "" {
			x = a.screen.DrawText(x, y, 7, dur+" ", pal.Muted, rowBG, 0)
		}
		detail := out
		if detail == "" {
			detail = step.Prompt
			if detail == "" {
				detail = step.Command
			}
			if detail == "" {
				detail = step.Expect
			}
			if detail == "" {
				detail = step.Action
			}
		}
		a.screen.DrawTruncated(x, y, padX+contentW-x, strings.ReplaceAll(detail, "\n", " · "), pal.TextDim, rowBG, 0)
		y++
	}
	a.drawScrollBadge(padX+contentW, r.Y+r.H-1, stepStart, stepRendered, len(steps), pal, pal.Bg)
}

func cleanStepName(name string) string {
	cleaned := strings.TrimSpace(name)
	if idx := strings.Index(cleaned, ". "); idx > 0 && idx < 4 {
		allDigits := true
		for i := 0; i < idx; i++ {
			if cleaned[i] < '0' || cleaned[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return strings.TrimSpace(cleaned[idx+2:])
		}
	}
	return cleaned
}

func shortStageWord(name string) string {
	cleaned := cleanStepName(name)
	fields := strings.Fields(cleaned)
	if len(fields) == 0 {
		return ""
	}
	w := fields[0]
	if len(w) > 5 {
		w = w[:5]
	}
	return w
}

func stageCellStyle(st string, pal render.Palette) (string, vt.Color) {
	switch st {
	case "passed":
		return "✓ done", pal.Emerald
	case "running":
		return "● run", pal.Amber
	case "needs_input":
		return "? gate", pal.Focus
	case "queued":
		return "◷ prep", pal.Cyan
	case "cancelled":
		return "⊘ stop", pal.Muted
	case "failed":
		return "✗ fail", pal.Rose
	default:
		return "· wait", pal.Muted
	}
}

func stageGlyphOnly(st string, pal render.Palette) (string, vt.Color) {
	switch st {
	case "passed":
		return "✓", pal.Emerald
	case "running":
		return "●", pal.Amber
	case "queued":
		return "◷", pal.Cyan
	case "failed":
		return "✗", pal.Rose
	default:
		return "○", pal.Muted
	}
}
