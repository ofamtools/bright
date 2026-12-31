package replay

import (
	"cmp"
	_ "embed"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

// dotStripAvailWidth returns the horizontal cell budget for the centered dot strip in
// player mode. Shared between Do/Settle and Draw so scroll-off math matches rendering.
func dotStripAvailWidth(screenW int) int {
	if screenW <= 0 {
		return 40
	}
	return max(5, screenW-4)
}

func stepKey(idx int) string { return fmt.Sprintf("step-%d", idx) }

func (p *Page) initHost() {
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList,
		Read: p.readView, Do: noop,
		Painters: map[string]declarative.Painter{
			"dots":          p.paintDots,
			"terminal":      p.paintTerminal,
			"previewScroll": p.paintPreviewScroll,
		},
	})
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	if c.Screen == nil || c.Area.W <= 0 || c.Area.H <= 0 {
		return
	}
	p.drawW, p.drawH = c.Area.W, c.Area.H
	p.host.Refresh(s)
	if p.activeMode() == modeEditor && p.session.stepCount() > 0 {
		p.host.Focus(stepKey(p.dots.focusIdx()))
		p.host.Do(page.Settle{W: c.Area.W, H: c.Area.H}, s)
	}
	p.host.Draw(c, s)
}

func (p *Page) readView(s page.Snapshot) declarative.Reading {
	steps := p.session.stepsSnapshot()
	curIdx := p.dots.focusIdx()
	var lines []declarative.Line
	if p.activeMode() == modeEditor {
		vis := p.visibleSteps(s)
		lines = make([]declarative.Line, len(vis))
		for i, stepIdx := range vis {
			idx, step := stepIdx, steps[stepIdx]
			lines[i] = declarative.Line{
				Key: stepKey(idx),
				Values: func() []value.Field {
					return []value.Field{declarative.Words("rowText", editorRowWords(idx, step, idx == curIdx)...)}
				},
			}
		}
	}
	return declarative.Reading{
		Lines:  lines,
		Values: func() []value.Field { return p.viewValues(s) },
	}
}

func (p *Page) viewValues(s page.Snapshot) []value.Field {
	mode := p.activeMode()
	n := p.session.stepCount()
	focusIdx := p.dots.focusIdx()
	step, hasStep := p.session.stepAt(focusIdx)

	target := p.displayTarget(s)
	title := p.session.titleText()
	if title == "" {
		title = p.session.shortName()
	}
	if title == "" {
		title = "No file loaded"
	}
	counter := "0/0"
	stepStatus := ""
	if n > 0 {
		counter = fmt.Sprintf("%d/%d", focusIdx+1, n)
		if hasStep {
			stepStatus = step.effectiveStatus()
		}
	}
	editorName := p.session.shortName()
	if editorName == "" {
		editorName = "Unsaved checklist"
	}
	rk := func(cmd, fb string) string { return page.CommandKey(s, "replay", cmd, 0, fb) }
	addKey, saveKey, edKey := rk("add_step", "n"), rk("save", "w"), rk("toggle_editor", "e")
	editorMeta := p.session.sourceFile()
	if editorMeta == "" {
		editorMeta = page.JoinHints("Press "+addKey+" to add a prompt", page.Hint("to save snapshot", saveKey), page.Hint("to return to Replay Player", edKey))
	}
	subKey, subAlt := rk("submit", "s"), page.OtherCommandKey(s, "replay", "submit", 0, "enter")
	if subAlt == subKey {
		subAlt = ""
	}
	leader := cmp.Or(page.MuxLeader(s), domain.DefaultMuxLeader)
	footerHint := page.JoinHints(
		page.Hint("step", rk("step_prev", "h"), rk("step_next", "l")),
		page.Hint("submit", subKey, subAlt),
		page.Hint("attach ("+leader+" d detach)", rk("attach", "i")),
		page.Hint("auto", rk("toggle_auto", "A")),
		page.Hint("checklist", edKey),
		page.Hint("setup", rk("open_setup", "o")),
		page.Hint("output", rk("toggle_view", "v")),
		page.Hint("save", saveKey),
		page.Hint("pin", rk("pin", "P")),
	)
	if mode == modeEditor {
		footerHint = page.JoinHints(
			page.Hint("move", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
			page.Hint("toggle", rk("toggle_enabled", "space")),
			page.Hint("tweak prompt", rk("edit_step", "enter")),
			page.Hint("add", addKey),
			page.Hint("del", rk("delete_step", "d")),
			page.Hint("reorder", rk("move_down", "J"), rk("move_up", "K")),
			page.Hint("save", saveKey),
			page.Hint("back to player", edKey),
		)
	}

	tmplDisp := strings.ReplaceAll(strings.ReplaceAll(p.session.template(), "\n", "\\n"), "\r", "\\r")
	fields := []value.Field{
		declarative.Text("mode", mode),
		declarative.Flag("hasTarget", target != ""),
		declarative.Text("targetBadge", " "+target+" "),
		declarative.Flag("autoPlay", p.autoPlay),
		declarative.Text("title", title),
		declarative.Text("counter", counter),
		declarative.Flag("hasStepStatus", stepStatus != ""),
		declarative.Text("stepStatusBadge", " "+stepStatus+" "),
		declarative.Text("statusTone", stepStatusTone(stepStatus)),
		declarative.Flag("hasSteps", n > 0),
		declarative.Flag("hasCurrentStep", hasStep),
		declarative.Flag("hasPane", p.session.pane() != ""),
		declarative.Flag("showOutput", p.showOutput),
		declarative.Text("editorName", editorName),
		declarative.Flag("dirty", p.session.isDirty()),
		declarative.Text("editorSummary", fmt.Sprintf("%d/%d enabled", p.session.enabledCount(), n)),
		declarative.Text("editorMeta", editorMeta),
		declarative.Text("footerHint", footerHint),
		declarative.Text("quickTmpl", "File (optional) · Terminal / Agent · Submit template ("+strings.ReplaceAll(p.session.template(), "\n", "\\n")+")"),
		declarative.Text("quickReady", fmt.Sprintf("%d steps ready (%d enabled) — select or spawn a terminal with o", n, p.session.enabledCount())),
	}

	if hasStep {
		check, checkTone := "[x]", "emerald"
		if !step.Enabled() {
			check, checkTone = "[ ]", "dim"
		}
		modeTag := "PROMPT"
		if p.showOutput {
			modeTag = "OUTPUT"
		}
		left := []declarative.Word{
			{Text: fmt.Sprintf(" #%d/%d ", focusIdx+1, n), Tone: "text", Bold: true},
			{Text: check + " ", Tone: checkTone, Bold: true},
		}
		if t := strings.TrimSpace(step.Title()); t != "" {
			left = append(left, declarative.Word{Text: t + " ", Tone: "dim"})
		}
		rightMeta := fmt.Sprintf(" %s · fmt:%s ", modeTag, tmplDisp)
		innerW := max(8, p.drawW-4)
		hasRight := innerW > len([]rune(rightMeta))+12

		content := step.Prompt()
		emptyMsg := "(empty prompt — press e then enter to edit)"
		if p.showOutput {
			content = step.Output()
			emptyMsg = "(no captured output yet — press s to submit or c to capture)"
		}
		previewEmpty := strings.TrimSpace(content) == ""
		fields = append(fields,
			declarative.Words("previewLeft", left...),
			declarative.Flag("hasPreviewRight", hasRight),
			declarative.Text("previewRight", rightMeta),
			declarative.Flag("previewEmpty", previewEmpty),
			declarative.Text("previewEmptyMsg", emptyMsg),
			declarative.Flag("previewDim", !step.Enabled() && !p.showOutput),
			declarative.Text("detailStepLabel", fmt.Sprintf("Step #%d", focusIdx+1)),
			declarative.Flag("hasDuration", step.DurationMs() > 0),
			declarative.Text("durationLabel", fmt.Sprintf("%dms", step.DurationMs())),
			declarative.Flag("hasStepTitle", strings.TrimSpace(step.Title()) != ""),
			declarative.Text("stepTitle", strings.TrimSpace(step.Title())),
			declarative.Flag("detailPromptEmpty", strings.TrimSpace(step.Prompt()) == ""),
			declarative.Text("stepPrompt", step.Prompt()),
		)
		if !previewEmpty {
			bodyLines := previewBodyHeight(p.drawH)
			wrapped := render.Wrap(content, innerW)
			start := clampInt(p.previewScroll, 0, max(0, len(wrapped)-bodyLines))
			p.previewStart, p.previewTotal = start, len(wrapped)
			for i := range 6 {
				has := i < bodyLines && start+i < len(wrapped)
				fields = append(fields, declarative.Flag(fmt.Sprintf("hasP%d", i), has))
				if has {
					fields = append(fields, declarative.Text(fmt.Sprintf("p%d", i), wrapped[start+i]))
				}
			}
		} else {
			p.previewStart, p.previewTotal = 0, 0
		}
	}
	return fields
}

func previewBodyHeight(screenH int) int {
	bodyH := max(0, screenH-3)
	previewH := 0
	if bodyH >= 12 {
		previewH = clampInt(bodyH/4, 5, 7)
	} else if bodyH >= 6 {
		previewH = 4
	} else if bodyH >= 2 {
		previewH = bodyH
	}
	return max(0, previewH-1)
}

func editorRowWords(idx int, step replayStep, focused bool) []declarative.Word {
	check, checkTone := "[x] ", "emerald"
	if !step.Enabled() {
		check, checkTone = "[ ] ", "dim"
	}
	glyph, glyphTone := dotGlyphAndTone(step)
	textTone := "text"
	if !step.Enabled() {
		textTone = "dim"
	}
	return []declarative.Word{
		{Text: check, Tone: checkTone, Bold: true},
		{Text: fmt.Sprintf("%2d ", idx+1), Tone: "muted"},
		{Text: string(glyph) + " ", Tone: glyphTone, Bold: true},
		{Text: step.summaryLine(), Tone: textTone, Bold: focused},
	}
}

func dotGlyphAndTone(step replayStep) (rune, string) {
	switch step.effectiveStatus() {
	case statusRunning:
		return '●', "cyan"
	case statusDone:
		return '✓', "emerald"
	case statusNeedsInput:
		return '?', "amber"
	case statusError:
		return '✗', "rose"
	case statusSkipped:
		return '·', "dim"
	default:
		return '○', "muted"
	}
}

func stepStatusTone(st string) string {
	switch st {
	case statusRunning:
		return "cyan"
	case statusDone:
		return "emerald"
	case statusNeedsInput:
		return "amber"
	case statusError:
		return "rose"
	case statusSkipped:
		return "dim"
	default:
		return "muted"
	}
}

func (p *Page) paintDots(at declarative.Place) {
	steps := p.session.stepsSnapshot()
	if len(steps) == 0 {
		return
	}
	p.dots.drawStrip(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, steps, at.Canvas.Palette, at.Canvas.Palette.Surface)
}

func (p *Page) paintTerminal(at declarative.Place) {
	if p.session.pane() != "" && at.Canvas.Terminal != nil {
		at.Canvas.Terminal(page.Terminal{Pane: p.session.pane(), Area: at.Rect, Focused: true})
	}
}

func (p *Page) paintPreviewScroll(at declarative.Place) {
	if p.previewTotal <= 0 || at.Rect.H <= 0 {
		return
	}
	shown := min(at.Rect.H, p.previewTotal-p.previewStart)
	at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y, p.previewStart, shown, p.previewTotal, at.Canvas.Palette, at.Canvas.Palette.Bg)
}

func (p *Page) displayTarget(s page.Snapshot) string {
	if t := p.session.targetName(); t != "" {
		return t
	}
	if h := p.session.harnessName(); h != "" {
		return h
	}
	if pid := p.session.pane(); pid != "" {
		if s != nil {
			if title := strings.TrimSpace(s.PaneTitle(pid)); title != "" {
				return title
			}
		}
		return pid
	}
	return ""
}
