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
		runsFocused := !a.ui.tasksDrawerFocus && !a.ui.pipeFocusSteps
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
		a.screen.DrawText(padX+1, y, taskColW-1, "TASK", pal.Blue, pal.Surface, vt.AttrBold)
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
			selected := !a.ui.tasksDrawerFocus && !a.ui.pipeFocusSteps && ri == curRunIdx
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
			a.screen.DrawTruncated(padX+2, y, taskColW-3, taskLabel, pal.Text, bg, vt.AttrBold)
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
	stepsFocused := !a.ui.tasksDrawerFocus && a.ui.pipeFocusSteps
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

		x := a.screen.DrawText(padX+1, y, 2, glyph, stCol, rowBG, vt.AttrBold)
		x = a.screen.DrawText(x+1, y, 4, fmt.Sprintf("%2d. ", i+1), pal.Muted, rowBG, vt.AttrBold)
		badge := strings.ToUpper(step.Kind)
		if step.Kind == "agent" && step.Harness != "" {
			badge = strings.ToUpper(step.Harness)
		}
		x = a.screen.DrawBadge(x, y, padX+contentW, badge, pal.Bg, kindCol, true) + 1
		x = a.screen.DrawTruncated(x, y, 26, cleanStepName(step.Name), pal.Text, rowBG, vt.AttrBold) + 1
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

// drawDataPage renders the Web-Admin-Dashboard-Style Schema-Free Data Explorer.
func (a *App) drawDataPage(r render.Rect, pal render.Palette) {
	if r.W < 40 || r.H < 10 {
		return
	}
	sideW := 24
	if r.W < 70 {
		sideW = 18
	}

	// Left Noun Sidebar
	sideFocused := !a.ui.tasksDrawerFocus && a.ui.dataSidebar
	tableFocused := !a.ui.tasksDrawerFocus && !a.ui.dataSidebar
	sideRect := render.Rect{X: r.X, Y: r.Y, W: sideW, H: r.H}
	a.screen.FillRect(sideRect, ' ', pal.Text, pal.Surface, 0)
	divCol := pal.Border
	if sideFocused || tableFocused {
		divCol = pal.Focus
	}
	a.screen.DrawVLine(r.X+sideW-1, r.Y, r.H, divCol, pal.Surface)

	sy := r.Y + 1
	if sideFocused {
		a.screen.DrawBadge(r.X+1, sy, r.X+sideW-1, "NOUNS · FOCUSED", pal.Bg, pal.Focus, true)
	} else {
		a.screen.DrawText(r.X+2, sy, sideW-3, "NOUNS  (h focus)", pal.Muted, pal.Surface, vt.AttrBold)
	}
	sy += 2

	kinds := a.dataKinds()
	selKindIdx := clampIdx(a.ui.dataKindIdx, len(kinds))
	schemaByKind := map[string]domain.NounSchema{}
	for _, sc := range a.ui.cache.schemas {
		schemaByKind[sc.Kind] = sc
	}

	kindsAvail := max(1, (r.Y+r.H-1)-sy)
	kindStart := a.computeScrollWindow("data_kinds", selKindIdx, len(kinds), kindsAvail)
	for i := kindStart; i < len(kinds); i++ {
		if sy >= r.Y+r.H-1 {
			break
		}
		k := kinds[i]
		selected := i == selKindIdx
		bg := pal.Surface
		fg := pal.TextDim
		if selected {
			bg = pal.SurfaceHi
			if sideFocused {
				bg = pal.FocusBg
			}
			fg = pal.Text
			a.screen.FillRect(render.Rect{X: r.X, Y: sy, W: sideW - 1, H: 1}, ' ', fg, bg, 0)
			if sideFocused {
				a.screen.SetCell(r.X, sy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		icon := "◆"
		col := pal.Accent
		if sc, ok := schemaByKind[k]; ok {
			if sc.Icon != "" {
				icon = sc.Icon
			}
			col = pal.SemanticColor(sc.Color)
		}
		cnt := a.ui.cache.counts[k]
		a.screen.DrawText(r.X+2, sy, 2, icon, col, bg, vt.AttrBold)
		a.screen.DrawTruncated(r.X+4, sy, sideW-10, k, fg, bg, 0)
		cntStr := fmt.Sprintf("%d", cnt)
		a.screen.DrawText(r.X+sideW-len(cntStr)-2, sy, len(cntStr)+1, cntStr, pal.Muted, bg, 0)
		sy++
	}

	// Center Admin Table
	tblX := r.X + sideW + 2
	tblW := r.W - sideW - 4
	y := r.Y + 1

	activeKind := a.selectedDataKind()
	sc := schemaByKind[activeKind]
	totalCnt := a.ui.cache.counts[activeKind]
	dataFilter := strings.TrimSpace(a.ui.dataSearchBuf.String())
	hdr := fmt.Sprintf("%s %s (%d records)", sc.Icon, activeKind, len(a.ui.cache.dataRows))
	if dataFilter != "" {
		hdr = fmt.Sprintf("%s %s (%d/%d matching)", sc.Icon, activeKind, len(a.ui.cache.dataRows), totalCnt)
	}
	hx := tblX
	if tableFocused {
		hx = a.screen.DrawBadge(tblX, y, tblX+tblW, "TABLE · FOCUSED", pal.Bg, pal.Focus, true) + 2
	}
	if dataFilter != "" {
		hx = a.screen.DrawBadge(hx, y, tblX+tblW, fmt.Sprintf("FILTER: %s · esc clear", dataFilter), pal.Bg, pal.Amber, true) + 2
	}
	if tableFocused {
		a.screen.DrawTruncated(hx, y, tblX+tblW-hx, hdr, pal.Text, pal.Bg, vt.AttrBold)
	} else {
		a.screen.DrawTruncated(hx, y, tblX+tblW-hx, hdr+"  (l / enter to focus table · / filter)", pal.Text, pal.Bg, vt.AttrBold)
	}
	y++
	if sc.Description != "" {
		a.screen.DrawTruncated(tblX, y, tblW, sc.Description, pal.Muted, pal.Bg, vt.AttrItalic)
	}
	y += 2

	label := sc.EffectiveLabelProp()
	cols := []string{label}
	for _, col := range sc.Columns {
		if col != label && col != "id" {
			cols = append(cols, col)
		}
	}
	cols = append(cols, "id")
	colW := tblW / len(cols)
	if colW < 10 {
		colW = 10
	}

	// Table header row
	a.screen.FillRect(render.Rect{X: tblX, Y: y, W: tblW, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	for ci, col := range cols {
		a.screen.DrawTruncated(tblX+ci*colW+1, y, colW-2, strings.ToUpper(col), pal.Blue, pal.Surface, vt.AttrBold)
	}
	y++

	// Table rows
	if len(a.ui.cache.dataRows) == 0 {
		emptyBG := pal.Bg
		if tableFocused {
			emptyBG = pal.FocusBg
			a.screen.FillRect(render.Rect{X: tblX, Y: y, W: tblW, H: 1}, ' ', pal.Text, emptyBG, 0)
			a.screen.SetCell(tblX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: emptyBG, Width: 1})
		}
		emptyMsg := "No records yet — press n to create one."
		if dataFilter != "" {
			emptyMsg = fmt.Sprintf("No %s records match %q — press esc to clear filter.", activeKind, dataFilter)
		}
		a.screen.DrawTruncated(tblX+2, y, tblW-3, emptyMsg, pal.Muted, emptyBG, vt.AttrItalic)
		return
	}
	curRow := clampIdx(a.ui.dataRowIdx, len(a.ui.cache.dataRows))
	dataAvail := max(1, (r.Y+r.H-1)-y)
	dataStart := a.computeScrollWindow("data_rows_"+activeKind, curRow, len(a.ui.cache.dataRows), dataAvail)
	dataRendered := 0
	for ri := dataStart; ri < len(a.ui.cache.dataRows); ri++ {
		if y >= r.Y+r.H-1 {
			break
		}
		rec := a.ui.cache.dataRows[ri]
		dataRendered++
		selected := tableFocused && ri == curRow
		bg := pal.Bg
		if ri%2 == 1 {
			bg = pal.Surface
		}
		if selected {
			bg = pal.FocusBg
		}
		a.screen.FillRect(render.Rect{X: tblX, Y: y, W: tblW, H: 1}, ' ', pal.Text, bg, 0)
		if selected {
			a.screen.SetCell(tblX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		for ci, col := range cols {
			val := a.propertyText(rec, col, false)
			fg := pal.Text
			switch col {
			case "id":
				fg = pal.Muted
			case "key":
				fg = pal.Amber
			case "mode":
				if strings.HasPrefix(val, "minor.") {
					fg = pal.Emerald
				} else {
					fg = pal.Cyan
				}
			case "enabled":
				if val == "true" {
					fg = pal.Emerald
				} else {
					fg = pal.Rose
				}
			case "status", "checks", "runStatus", "priority":
				fg = pal.SemanticColor(val)
			}
			a.screen.DrawTruncated(tblX+ci*colW+1, y, colW-2, val, fg, bg, 0)
		}
		y++
	}
	a.drawScrollBadge(tblX+tblW, r.Y+1, dataStart, dataRendered, len(a.ui.cache.dataRows), pal, pal.Bg)
}

// drawConfigPage renders the live Config Studio for Modes, Bindings, Themes, Settings & Harnesses.
func (a *App) drawConfigPage(r render.Rect, pal render.Palette) {
	if r.W < 30 || r.H < 10 {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	tabs := []string{"Modes", "Bindings", "Themes", "Settings", "Profiles", "Schedules", "Pomodoros"}
	tx := padX
	for i, t := range tabs {
		if i == a.ui.cfgTabIdx%7 {
			tx = a.screen.DrawBadge(tx, y, padX+contentW, t, pal.Bg, pal.Accent, true) + 1
		} else {
			tx = a.screen.DrawText(tx, y, 12, t+" ", pal.Muted, pal.Bg, 0) + 1
		}
	}
	if cfgFilter := strings.TrimSpace(a.ui.cfgSearchBuf.String()); cfgFilter != "" {
		tx = a.screen.DrawBadge(tx+1, y, padX+contentW, fmt.Sprintf("FILTER: %s · esc clear", cfgFilter), pal.Bg, pal.Amber, true) + 1
	}
	a.screen.DrawText(padX+contentW-42, y, 42, "h/l tabs · / filter · enter edit/toggle", pal.Muted, pal.Bg, 0)
	y += 2

	rows := a.configTabRows()
	cur := clampIdx(a.ui.cfgRowIdx, len(rows))
	cfgAvail := max(1, (r.Y+r.H-1)-y)
	cfgStart := a.computeScrollWindow(fmt.Sprintf("cfg_%d", a.ui.cfgTabIdx%7), cur, len(rows), cfgAvail)
	cfgRendered := 0
	for i := cfgStart; i < len(rows); i++ {
		if y >= r.Y+r.H-1 {
			break
		}
		rec := rows[i]
		cfgRendered++
		selected := !a.ui.tasksDrawerFocus && i == cur
		bg := pal.Bg
		if selected {
			bg = pal.FocusBg
			a.screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, bg, 0)
			a.screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		rIcon, rCol, _ := a.nounStyle(rec.Kind, pal)
		a.screen.DrawText(padX+1, y, 2, rIcon, rCol, bg, vt.AttrBold)
		a.screen.DrawTruncated(padX+3, y, 20, rec.Title(), pal.Text, bg, vt.AttrBold)
		a.screen.DrawTruncated(padX+24, y, 26, rec.ID, pal.Muted, bg, 0)
		summary := rec.StringProp("value")
		if summary == "" {
			summary = rec.StringProp("description")
		}
		switch rec.Kind {
		case "mode":
			en := "OFF"
			if rec.BoolProp("enabled") {
				en = "ON"
			}
			summary = fmt.Sprintf("[%s] target=%s · %s", en, rec.StringProp("targetKind"), rec.StringProp("description"))
		case "binding":
			en := "ON"
			if enabled, ok := rec.Props["enabled"].(bool); ok && !enabled {
				en = "OFF"
			}
			when := rec.StringProp("when")
			if when != "" {
				when = " · " + when
			}
			summary = fmt.Sprintf("[%s] %s · %s · %s%s", en, rec.StringProp("key"), rec.StringProp("mode"), rec.StringProp("action"), when)
		case "profile":
			summary = fmt.Sprintf("harness=%s model=%s effort=%s perm=%s", rec.StringProp("harness"), rec.StringProp("model"), rec.StringProp("effort"), rec.StringProp("permissionMode"))
		case "schedule":
			en := "OFF"
			if rec.BoolProp("enabled") {
				en = "ON"
			}
			summary = fmt.Sprintf("[%s] every %ds · %s · runs=%d · %s", en, rec.IntProp("everySeconds"), rec.StringProp("action"), rec.IntProp("runCount"), rec.StringProp("lastStatus"))
		case "pomodoro":
			rem := rec.IntProp("remainingSec")
			summary = fmt.Sprintf("[%s] %02d:%02d · focus=%dm break=%dm · cycles=%d · bg=%s", strings.ToUpper(rec.StringProp("state")), rem/60, rem%60, rec.IntProp("focusMinutes"), rec.IntProp("breakMinutes"), rec.IntProp("cyclesCompleted"), rec.StringProp("focusBg"))
		case "theme":
			summary = fmt.Sprintf("bg=%s accent=%s focus=%s", rec.StringProp("bg"), rec.StringProp("accent"), rec.StringProp("focus"))
		}
		a.screen.DrawTruncated(padX+51, y, contentW-52, summary, pal.TextDim, bg, 0)
		y++
	}
	a.drawScrollBadge(padX+contentW, r.Y+2, cfgStart, cfgRendered, len(rows), pal, pal.Bg)
}
