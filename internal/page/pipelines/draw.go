package pipelines

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	runsTop  = 6  // lines above the first run
	belowRun = 10 // lines kept free below the runs for the steps
)

func fits(w, h int) bool { return w >= 30 && h >= 10 }

// runLines is the room for runs. It is negative when there is none.
func runLines(h int) int { return h - runsTop - belowRun }

// shownRuns is how many of n runs are drawn.
func (p *Page) shownRuns(h, n int) int { return max(0, min(n-p.runRows.Top(), runLines(h))) }

// stepsTop is the number of lines above the first step, with n runs above the steps.
func (p *Page) stepsTop(h, n int) int {
	if n == 0 {
		return runsTop
	}
	return runsTop + p.shownRuns(h, n) + 3
}

type pipeLayout struct {
	showLanes bool
	lanesY    int
	laneRows  int
	runsY     int
	runRows   int
	stepsHdrY int
	stepRows  int
}

// layoutMetrics allocates vertical space cleanly:
//   - When lanes exist and ui.pipelines_lanes_first is enabled, Lanes get the majority (~65%)
//     of vertical space while Steps stay compact at the bottom (and expand when focused with tab).
//   - When no lanes exist (or classic mode), preserves the exact Runs + Steps layout.
func (p *Page) layoutMetrics(h, laneCount, runCount int, lanesFirst bool) pipeLayout {
	if !lanesFirst || laneCount == 0 {
		stTop := p.stepsTop(h, runCount)
		return pipeLayout{
			showLanes: false,
			runsY:     4,
			runRows:   max(0, runLines(h)),
			stepsHdrY: stTop - 2,
			stepRows:  max(1, h-1-stTop),
		}
	}
	bodyTop := 4
	avail := max(6, h-bodyTop-1)
	// Reserve compact steps footer (header + divider + rows); expand when editing steps.
	stepReserve := 6
	if p.stepsFocus {
		stepReserve = max(8, avail/2)
	} else if avail >= 26 {
		stepReserve = 7
	} else if avail < 16 {
		stepReserve = 4
	}
	topBudget := max(4, avail-stepReserve-1)
	runBudget := 0
	if runCount > 0 && topBudget >= 8 {
		// Show compact pipeline runs matrix below lanes when both exist.
		runRows := min(runCount, max(2, topBudget/4))
		runBudget = runRows + 3 // header + col header + rows + gap
		topBudget = max(4, topBudget-runBudget)
	}
	laneRows := max(2, topBudget-2) // 2 header lines above lane rows
	shownLanes := min(laneCount, laneRows)
	nextY := bodyTop + 2 + shownLanes + 1
	lay := pipeLayout{
		showLanes: true,
		lanesY:    bodyTop,
		laneRows:  laneRows,
	}
	if runCount > 0 && runBudget > 0 {
		lay.runsY = nextY
		lay.runRows = max(1, runBudget-3)
		shownRuns := min(runCount, lay.runRows)
		nextY = lay.runsY + 2 + shownRuns + 1
	}
	lay.stepsHdrY = min(h-4, max(nextY, bodyTop+2+laneRows+1))
	if runCount > 0 && runBudget > 0 {
		lay.stepsHdrY = min(h-4, max(nextY, lay.runsY+2+min(runCount, lay.runRows)+1))
	}
	lay.stepRows = max(1, h-1-(lay.stepsHdrY+2))
	return lay
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if !fits(r.W, r.H) {
		return
	}
	if p.lanesOnly {
		p.drawLanesOnly(c, s)
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	pipes := pipelines(s)
	if len(pipes) == 0 {
		c.Screen.DrawText(padX, y, contentW, "No pipelines defined yet.", pal.Muted, pal.Bg, 0)
		return
	}

	// Pipeline tabs bar (h/l switches between pipelines)
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: y, W: r.W, H: 1}, Scope: "page", Kind: "region", ID: "pipelines"})
	pipeIcon, colorName := s.Style("pipeline")
	pipeCol := pal.SemanticColor(colorName)
	cur := at(p.pipe, len(pipes))
	px := padX
	for i, pipe := range pipes {
		label := pipeIcon + " " + pipe.Title()
		startX := px
		if i == cur {
			px = c.Screen.DrawBadge(px, y, padX+contentW, label, pal.Bg, pipeCol, true) + 2
		} else {
			px = c.Screen.DrawTruncated(px, y, 36, label+"  ", pal.Muted, pal.Bg, 0) + 1
		}
		if endX := min(padX+contentW, px-1); endX > startX {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: y, W: endX - startX, H: 1},
				Scope: "page", Kind: "tab", ID: pipe.ID, Index: i,
			})
		}
	}
	y++
	selPipe := pipes[cur]
	desc := selPipe.StringProp("description")
	hint := "(h/l pipeline · j/k select · space expand · r run · P pause/resume · tab edit steps)"
	if desc != "" {
		desc += "  " + hint
	} else {
		desc = hint
	}
	c.Screen.DrawTruncated(padX, y, contentW, desc, pal.Muted, pal.Bg, vt.AttrItalic)
	y += 2

	lanes := p.buildLaneRows(s)
	runs, steps := p.runs(s), s.Steps(selPipe)
	lay := p.layoutMetrics(r.H, len(lanes), len(runs), p.lanesFirstEnabled(s))
	stepsHdrY := r.Y + lay.stepsHdrY

	if lay.showLanes {
		p.drawLanesAccordion(c, r.Y+lay.lanesY, lay.laneRows, lanes, s)
	}
	if len(runs) > 0 && lay.runRows > 0 {
		runsY := r.Y + lay.runsY
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: runsY, W: r.W, H: max(1, stepsHdrY-runsY)}, Scope: "page", Kind: "region", ID: "runs"})
	}
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: stepsHdrY, W: r.W, H: max(1, r.Y+r.H-stepsHdrY)}, Scope: "page", Kind: "region", ID: "steps"})

	runLabel, runColor := "No runs yet — press r to run · tab to edit steps visually", pal.Cyan
	var results []page.StepResult
	p.wake = time.Time{}
	if len(runs) > 0 && lay.runRows > 0 {
		p.drawRunsAt(c, r.Y+lay.runsY, lay.runRows, runs, steps, s)
		run := runs[at(p.run, len(runs))]
		info := s.Run(run)
		runLabel, runColor, results = info.Header, pal.SemanticColor(run.StringProp("status")), info.Results
		if info.Ticking {
			p.wake = s.Now().Add(time.Second)
		}
		if branch := strings.TrimSpace(run.StringProp("branch")); branch != "" {
			runLabel += " · ⎇ " + branch
		}
	}

	y = stepsHdrY
	divCol := pal.Border
	if c.Live && p.stepsFocus {
		divCol = pal.Focus
		sx := c.Screen.DrawBadge(padX, y, padX+contentW, fmt.Sprintf("STEP LIST (%d) · FOCUSED", len(steps)), pal.Bg, pal.Focus, true) + 1
		c.Screen.DrawTruncated(sx, y, contentW-(sx-padX), "a add step · enter/e edit · J/K reorder · A attach · x detach · d del · tab lanes", pal.Text, pal.Bg, vt.AttrBold)
	} else {
		c.Screen.DrawTruncated(padX, y, contentW, runLabel+"  (tab edit steps)", runColor, pal.Bg, vt.AttrBold)
	}
	c.Screen.DrawHLine(padX, y+1, contentW, divCol, pal.Bg)
	p.drawSteps(c, y+2, steps, results)
}

// drawRunsAt draws the pipeline run matrix starting at startY with at most maxRows run rows.
func (p *Page) drawRunsAt(c page.Canvas, startY, maxRows int, runs []domain.Record, steps []page.Step, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	padX, contentW, y := r.X+3, r.W-6, startY
	focused := c.Live && !p.stepsFocus && !p.lanesFocusActive(s)
	if focused {
		mx := c.Screen.DrawBadge(padX, y, padX+contentW, "FOCUSED", pal.Bg, pal.Focus, true) + 1
		c.Screen.DrawTruncated(mx, y, contentW-(mx-padX), fmt.Sprintf("PIPELINE RUNS (%d) — P pause/resume · a approve · v pane · x cancel", len(runs)), pal.Text, pal.Bg, vt.AttrBold)
	} else {
		c.Screen.DrawTruncated(padX, y, contentW, fmt.Sprintf("PIPELINE RUNS (%d) — Multi-Stage Matrix  (click or tab to focus)", len(runs)), pal.Muted, pal.Bg, vt.AttrBold)
	}
	y++

	// Matrix header row
	c.Screen.FillRect(render.Rect{X: padX, Y: y, W: contentW, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	taskColW := 34
	if contentW < 95 {
		taskColW = 24
	}
	stateColW := 10
	c.Screen.DrawText(padX+1+render.StarGutterWidth, y, taskColW-1-render.StarGutterWidth, "TASK", pal.Blue, pal.Surface, vt.AttrBold)
	c.Screen.DrawText(padX+taskColW, y, stateColW, "STATE", pal.Blue, pal.Surface, vt.AttrBold)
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
		c.Screen.DrawTruncated(stageX+si*stageColW, y, stageColW-1, short, pal.Cyan, pal.Surface, vt.AttrBold)
	}
	y++

	cur, start := p.runRows.At(len(runs)), p.runRows.Top()
	rendered := max(0, min(len(runs)-start, maxRows))
	for ri := start; ri < start+rendered; ri++ {
		run := runs[ri]
		selected := focused && ri == cur
		bg := pal.Bg
		if ri%2 == 1 {
			bg = pal.Surface
		}
		if selected {
			bg = pal.FocusBg
		}
		c.Screen.FillRect(render.Rect{X: padX, Y: y, W: contentW, H: 1}, ' ', pal.Text, bg, 0)
		if selected {
			c.Screen.SetCell(padX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}

		info := s.Run(run)
		runSt := run.StringProp("status")
		runStarred := s.Starred(run)
		gx := c.Screen.DrawStarGutter(padX+1, y, runStarred, bg, pal)
		lblFG, lblAttr := render.StarredText(runStarred, pal.Text, vt.AttrBold, pal)
		taskEnd := page.DrawRightDots(c.Screen, gx+10, padX+taskColW-1, y, run, bg, pal, s)
		c.Screen.DrawTruncated(gx, y, max(8, taskEnd-gx), cmp.Or(info.Task, run.Title()), lblFG, bg, lblAttr)
		c.Screen.DrawText(padX+taskColW, y, stateColW-1, runSt, pal.SemanticColor(runSt), bg, vt.AttrBold)

		for si := range steps {
			if stageX+si*stageColW >= padX+contentW-2 {
				break
			}
			sst := "pending"
			if si < len(info.Results) {
				sst = info.Results[si].Status
			}
			glyph, fg := stageCellStyle(sst, pal)
			c.Screen.DrawTruncated(stageX+si*stageColW, y, stageColW-1, glyph, fg, bg, vt.AttrBold)
		}
		c.Screen.MarkRecord(run, render.Rect{X: padX, Y: y, W: contentW, H: 1})
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: padX, Y: y, W: contentW, H: 1},
			Scope: "page", Kind: "row", ID: "run", Index: ri,
		})
		y++
	}
	c.Screen.DrawScrollBadge(padX+contentW, startY, start, rendered, len(runs), pal, pal.Bg)
}

func (p *Page) drawSteps(c page.Canvas, y int, steps []page.Step, results []page.StepResult) {
	r, pal := c.Area, c.Palette
	padX, contentW := r.X+3, r.W-6
	if len(steps) == 0 {
		if y < r.Y+r.H-1 {
			c.Screen.DrawTruncated(padX, y, contentW, "No steps configured yet — press tab then a (or o) to add a step visually.", pal.Muted, pal.Bg, vt.AttrItalic)
		}
		return
	}
	focused, cur, start := c.Live && p.stepsFocus, p.stepRows.At(len(steps)), p.stepRows.Top()
	rendered := 0
	for i := start; i < len(steps); i++ {
		if y >= r.Y+r.H-1 {
			break
		}
		step := steps[i]
		rendered++
		rowBG := pal.Bg
		if focused && i == cur {
			rowBG = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: padX, Y: y, W: contentW, H: 1}, ' ', pal.Text, rowBG, 0)
			c.Screen.SetCell(padX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
		}
		st := "pending"
		out := ""
		dur := ""
		if i < len(results) {
			st = results[i].Status
			out = results[i].Output
			if results[i].DurationMs > 0 {
				if results[i].DurationMs >= 1000 {
					dur = fmt.Sprintf("%.1fs", float64(results[i].DurationMs)/1000.0)
				} else {
					dur = fmt.Sprintf("%dms", results[i].DurationMs)
				}
			}
		}
		glyph, stCol := stageGlyphOnly(st, pal)
		kindCol := stepKindColor(step.Kind, pal)

		gx := c.Screen.DrawStarGutter(padX+1, y, step.Starred, rowBG, pal)
		x := c.Screen.DrawText(gx, y, 2, glyph, stCol, rowBG, vt.AttrBold)
		x = c.Screen.DrawText(x+1, y, 4, fmt.Sprintf("%2d. ", i+1), pal.Muted, rowBG, vt.AttrBold)
		badge := formatStepBadge(step)
		x = c.Screen.DrawBadge(x, y, padX+contentW, badge, pal.Bg, kindCol, true) + 1
		stepFG, stepAttr := render.StarredText(step.Starred, pal.Text, vt.AttrBold, pal)
		x = c.Screen.DrawTruncated(x, y, 28, cleanStepName(step.Name), stepFG, rowBG, stepAttr) + 1
		if dur != "" {
			x = c.Screen.DrawText(x, y, 7, dur+" ", pal.Muted, rowBG, 0)
		}
		c.Screen.DrawTruncated(x, y, padX+contentW-x, strings.ReplaceAll(cmp.Or(out, step.Detail), "\n", " · "), pal.TextDim, rowBG, 0)
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: padX, Y: y, W: contentW, H: 1},
			Scope: "page", Kind: "row", ID: "step", Index: i,
		})
		y++
	}
	// When there is spare room below the visual step list, show a structured human-readable
	// preview of the focused step (name, kind, harness/command/prompt — never raw JSON).
	if focused && cur >= 0 && cur < len(steps) && y+2 < r.Y+r.H-1 {
		step := steps[cur]
		y++
		c.Screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
		y++
		meta := fmt.Sprintf("STEP %d/%d  %s  %s", cur+1, len(steps), formatStepBadge(step), cleanStepName(step.Name))
		c.Screen.DrawTruncated(padX, y, contentW, meta, pal.Text, pal.Bg, vt.AttrBold)
		y++
		if y < r.Y+r.H-1 {
			detailLabel := stepDetailLabel(step.Kind)
			detailVal := strings.ReplaceAll(strings.TrimSpace(step.Detail), "\n", " · ")
			if detailVal == "" {
				detailVal = "(press enter or e to configure)"
			}
			c.Screen.DrawTruncated(padX, y, contentW, detailLabel+": "+detailVal, pal.TextDim, pal.Bg, 0)
		}
	}
	c.Screen.DrawScrollBadge(padX+contentW, r.Y+r.H-1, start, rendered, len(steps), pal, pal.Bg)
}

func formatStepBadge(step page.Step) string {
	kind := strings.ToLower(strings.TrimSpace(step.Kind))
	if kind == "" {
		kind = "agent"
	}
	if kind == "agent" {
		if h := strings.TrimSpace(step.Harness); h != "" {
			return fmt.Sprintf("[agent · %s]", h)
		}
	}
	return fmt.Sprintf("[%s]", kind)
}

func stepKindColor(kind string, pal render.Palette) vt.Color {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "agent":
		return pal.Violet
	case "gate":
		return pal.Amber
	case "record":
		return pal.Emerald
	default:
		return pal.Blue
	}
}

func stepDetailLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "shell":
		return "Command"
	case "gate":
		return "Gate"
	case "record":
		return "Action"
	default:
		return "Prompt"
	}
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
		return "✓ done", pal.StatusColor("passed")
	case "running":
		return "● run", pal.StatusColor("running")
	case "paused":
		return "⏸ hold", pal.StatusColor("paused")
	case "needs_input":
		return "? gate", pal.StatusColor("needs_input")
	case "queued":
		return "◷ prep", pal.StatusColor("queued")
	case "cancelled":
		return "⊘ stop", pal.StatusColor("cancelled")
	case "failed":
		return "✗ fail", pal.StatusColor("failed")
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
	case "paused":
		return "⏸", pal.StatusColor("paused")
	case "queued":
		return "◷", pal.Cyan
	case "failed":
		return "✗", pal.Rose
	default:
		return "○", pal.Muted
	}
}
