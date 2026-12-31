// Package replay implements the Replay Player + Replay Checklist Editor page:
// step through prompt sequences with a single-character glyph dot strip, submit
// prompts manually or on auto-play to a live terminal, capture full outputs, and
// edit or reorder the prompt checklist inline.
package replay

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/searchbox"
)

const (
	modePlayer = "player"
	modeEditor = "editor"
)

// Page holds all private state for the Replay Player and Checklist Editor.
type Page struct {
	host          *declarative.Host
	session       replaySession
	dots          dotStepper
	editorList    list.List
	mode          string
	autoPlay      bool
	runningIdx    int
	showOutput    bool
	termFocused   bool
	previewScroll int
	previewStart  int
	previewTotal  int
	width         int
	height        int
	drawW         int
	drawH         int
	lastMargin    int
}

// New constructs a Replay Page with default player mode and "%s\n" submit template.
func New() *Page {
	p := &Page{
		session:    newReplaySession(),
		mode:       modePlayer,
		runningIdx: -1,
		lastMargin: defaultDotScrollMargin,
	}
	p.initHost()
	return p
}

// Spec registers the Replay page and its mode-guarded local keys.
func Spec() page.Spec {
	return page.Spec{New: func() page.Page { return New() }, Keys: keys()}
}

// SetPane returns an intent that binds the replay page to an existing live pane ID.
func SetPane(id string) page.Intent { return page.Command{Name: "set_pane", Arg: id} }

// LoadFile returns an intent that loads a replay file from disk.
func LoadFile(path string) page.Intent { return page.Command{Name: "load_file", Arg: path} }

// OpenSetup returns an intent that opens the Replay Setup picker.
func OpenSetup() page.Intent { return page.Command{Name: "open_setup"} }

// ToggleEditor returns an intent that toggles between Player and Checklist Editor modes.
func ToggleEditor() page.Intent { return page.Command{Name: "toggle_editor"} }

// keys holds only the Replay keys claimed by minor.pane (s, A, space, i in editor)
// or intercepted by normal-mode word motion (w). All other Replay keys live in minor.page.replay*.
func keys() []page.Key {
	return []page.Key{
		{Name: "s", Mode: "normal", When: "mode==player", EndsCount: true, Intent: page.Command{Name: "submit"}},
		{Name: "A", Mode: "normal", When: "mode==player", EndsCount: true, Intent: page.Command{Name: "toggle_auto"}},
		{Name: "space", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "toggle_enabled"}},
		{Name: "i", Mode: "normal", When: "mode==editor", EndsCount: true, Intent: page.Command{Name: "edit_step"}},
		{Name: "w", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "save"}},
	}
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	badgeText := "▶ Replay"
	if name := p.session.shortName(); name != "" {
		badgeText = "▶ " + name
	}
	focusName := "steps"
	if p.activeMode() == modePlayer {
		if p.termFocused {
			focusName = "term"
		} else {
			focusName = "dots"
		}
	}
	mode := p.activeMode()
	f := page.Facts{
		Badge:             page.Badge{Text: badgeText, Color: "emerald"},
		ModeFor:           "*",
		TerminalUnfocused: true,
		Extra: map[string]string{
			"mode":     mode,
			"focus":    focusName,
			"hasPane":  strconv.FormatBool(p.session.pane() != ""),
			"autoPlay": strconv.FormatBool(p.autoPlay),
		},
		Guards: map[string]string{
			"mode": mode,
		},
	}
	if mode == modeEditor {
		f.Extra["nestedNav"] = "true"
		vis := p.visibleSteps(s)
		n := len(vis)
		at := max(0, slices.Index(vis, p.dots.focusIdx()))
		if n == 0 {
			at = 0
		}
		vt, vb := p.editorList.ViewRange(n)
		f.Cursor = page.Cursor{
			At: at, Size: n, Chrome: 4, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		}
		f.About = p.aboutEditor(s)
		return f
	}
	if s != nil && p.session.pane() != "" {
		if rec, ok := s.Current(domain.Ref{Kind: "pane", ID: p.session.pane()}); ok {
			f.Focused, f.HasFocused = rec, true
		}
	}
	if !f.HasFocused {
		f.About = p.aboutPlayer(s)
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		p.selectStep(in.Index, s)
	case page.Click:
		switch in.Kind {
		case "dot", "row", "step":
			p.termFocused = false
			p.selectStep(in.Index, s)
		case "term":
			p.mode = modePlayer
			p.termFocused = true
		case "region":
			if in.ID == "term" {
				p.mode = modePlayer
				p.termFocused = true
			} else {
				p.termFocused = false
			}
		}
	case page.Settle:
		p.settle(in, s)
	case page.ReplayConfigured:
		return p.configured(in, s)
	case page.ReplayStepEdited:
		return p.stepEdited(in)
	case page.ReplayPaneEvent:
		return p.paneEvent(in, s)
	}
	return nil
}

func (p *Page) activeMode() string {
	if p.mode == modeEditor {
		return modeEditor
	}
	return modePlayer
}

func matchesReplayStep(st replayStep, match domain.FilterMatcher, query string) bool {
	return searchbox.Matches(match, query, st.Title(), st.Prompt(), st.Output(), st.effectiveStatus())
}

func (p *Page) visibleSteps(s page.Snapshot) []int {
	steps := p.session.stepsSnapshot()
	query := ""
	if s != nil {
		query = strings.TrimSpace(s.Search())
	}
	var match domain.FilterMatcher
	if query != "" {
		match = domain.CompileFilterMode(searchbox.Mode(s, "*"), query)
	}
	filtering := !match.IsEmpty()
	out := make([]int, 0, len(steps))
	for i, st := range steps {
		if filtering && !matchesReplayStep(st, match, query) {
			continue
		}
		out = append(out, i)
	}
	return out
}

func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	if p.activeMode() != modeEditor {
		return nil, false
	}
	steps := p.session.stepsSnapshot()
	vis := p.visibleSteps(s)
	query := ""
	if s != nil {
		query = strings.TrimSpace(s.Search())
	}
	var found []int
	for rowIdx, stepIdx := range vis {
		if matchesReplayStep(steps[stepIdx], match, query) {
			found = append(found, rowIdx)
		}
	}
	return found, true
}

func (p *Page) selectStep(idx int, s page.Snapshot) {
	p.termFocused = false
	n := p.session.stepCount()
	if n == 0 {
		p.dots.reset()
		p.editorList.Reset()
		return
	}
	if p.activeMode() == modeEditor {
		vis := p.visibleSteps(s)
		if len(vis) == 0 {
			p.editorList.Reset()
			return
		}
		p.editorList.Select(idx, len(vis))
		visIdx := p.editorList.At(len(vis))
		p.dots.jump(vis[visIdx], n, p.dotVisibleCount(), p.marginFor(s))
		p.editorList.Settle(len(vis), p.editorVisibleRows())
		p.previewScroll = 0
		return
	}
	p.editorList.Select(idx, n)
	p.dots.jump(p.editorList.At(n), n, p.dotVisibleCount(), p.marginFor(s))
	p.editorList.Settle(n, p.editorVisibleRows())
	p.previewScroll = 0
}

func (p *Page) settle(in page.Settle, s page.Snapshot) {
	p.width, p.height = in.W, in.H
	p.lastMargin = dotScrollMargin(s)
	n := p.session.stepCount()
	p.dots.reconcile(n, p.dotVisibleCount(), p.lastMargin)
	p.editorList.Select(p.dots.focusIdx(), n)
	p.editorList.Settle(n, p.editorVisibleRows())
}

func (p *Page) marginFor(s page.Snapshot) int {
	if s != nil {
		p.lastMargin = dotScrollMargin(s)
	}
	return p.lastMargin
}

func (p *Page) dotVisibleCount() int {
	n := p.session.stepCount()
	if n == 0 {
		return 0
	}
	return maxVisibleDots(dotStripAvailWidth(p.width), n)
}

func (p *Page) editorVisibleRows() int {
	if p.height <= 0 {
		return 10
	}
	bodyH := max(1, p.height-3)
	if p.width >= 90 {
		return max(1, bodyH)
	}
	return max(1, min(bodyH, max(3, (bodyH*3)/5)))
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	switch c.Name {
	case "set_pane":
		p.session.setPane(c.Arg)
		return status("Replay pane -> " + p.session.pane())
	case "load_file":
		return p.configured(page.ReplayConfigured{File: c.Arg, Template: p.session.template()}, s)
	case "step_prev":
		p.stepDots(-1, s)
	case "step_next":
		p.stepDots(1, s)
	case "step_first":
		p.jumpDot(0, s)
	case "step_last":
		p.jumpDot(max(0, p.session.stepCount()-1), s)
	case "submit":
		return p.submitFocused(s)
	case "attach":
		return p.attachPane()
	case "toggle_auto":
		return p.toggleAutoPlay(s)
	case "open_setup":
		return p.openSetup()
	case "toggle_editor", "esc":
		return p.toggleEditor(s)
	case "toggle_enabled":
		return p.toggleEnabled()
	case "toggle_view":
		p.showOutput = !p.showOutput
		p.previewScroll = 0
		if p.showOutput {
			return status("Preview -> Captured output")
		}
		return status("Preview -> Prompt")
	case "preview_down":
		p.previewScroll += 3
	case "preview_up":
		p.previewScroll = max(0, p.previewScroll-3)
	case "capture":
		return p.captureFocused()
	case "save":
		return p.saveAll(s)
	case "pin":
		return []page.Effect{page.Run{Action: "ui.page.pin", Args: map[string]any{"page": "replay"}}}
	case "player_delete_hint":
		return status("Press e to edit/delete steps in Checklist Editor")
	case "edit_step":
		return p.editFocusedStep(s)
	case "add_step":
		return p.addStep(s)
	case "delete_step":
		return p.deleteFocusedStep(s)
	case "move_down":
		return p.moveFocusedStep(1, s)
	case "move_up":
		return p.moveFocusedStep(-1, s)
	}
	return nil
}

func (p *Page) stepDots(delta int, s page.Snapshot) {
	p.termFocused = false
	if n := p.session.stepCount(); n > 0 {
		p.dots.step(delta, n, p.dotVisibleCount(), p.marginFor(s))
		p.editorList.Select(p.dots.focusIdx(), n)
		p.previewScroll = 0
	}
}

func (p *Page) jumpDot(idx int, s page.Snapshot) {
	p.termFocused = false
	if n := p.session.stepCount(); n > 0 {
		p.dots.jump(idx, n, p.dotVisibleCount(), p.marginFor(s))
		p.editorList.Select(p.dots.focusIdx(), n)
		p.previewScroll = 0
	}
}

func (p *Page) openSetup() []page.Effect {
	return []page.Effect{page.ReplaySetup{
		File:     p.session.sourceFile(),
		Target:   p.session.targetName(),
		Template: p.session.template(),
	}}
}

func (p *Page) attachPane() []page.Effect {
	if p.session.pane() == "" {
		return append(p.openSetup(), errStatus("No replay pane configured — open Setup (o)")...)
	}
	return []page.Effect{page.Attach{Pane: p.session.pane()}}
}

func (p *Page) submitFocused(s page.Snapshot) []page.Effect {
	if p.session.pane() == "" || p.session.stepCount() == 0 {
		return p.openSetup()
	}
	idx := p.dots.focusIdx()
	step, ok := p.session.stepAt(idx)
	if !ok {
		return p.openSetup()
	}
	if !step.Enabled() {
		return errStatus(fmt.Sprintf("Step %d is disabled — press space to enable", idx+1))
	}
	return p.submitStep(idx, step, s, fmt.Sprintf("Submitted step %d/%d", idx+1, p.session.stepCount()))
}

func (p *Page) submitStep(idx int, step replayStep, s page.Snapshot, msg string) []page.Effect {
	p.session.markStepRunning(idx, snapNow(s))
	p.runningIdx = idx
	p.previewScroll = 0
	return []page.Effect{
		page.ReplaySubmit{Pane: p.session.pane(), Text: step.Prompt(), Template: p.session.template(), StepIdx: idx},
		page.Status{Text: msg},
	}
}

func (p *Page) toggleAutoPlay(s page.Snapshot) []page.Effect {
	if p.autoPlay {
		p.autoPlay = false
		return status("Auto-play OFF")
	}
	if p.session.pane() == "" || p.session.stepCount() == 0 {
		return append(p.openSetup(), errStatus("Configure replay file and terminal before enabling auto-play")...)
	}
	p.autoPlay = true
	if p.runningIdx >= 0 {
		return status("Auto-play ON · will advance when current step completes")
	}
	if !p.paneReadyForSubmit(s) {
		return status("Auto-play ON · waiting for pane to become idle")
	}
	nextIdx := p.session.firstEnabledPendingFrom(p.dots.focusIdx())
	if nextIdx < 0 {
		p.autoPlay = false
		return errStatus("No enabled steps to run")
	}
	p.jumpDot(nextIdx, s)
	step, _ := p.session.stepAt(nextIdx)
	return p.submitStep(nextIdx, step, s, fmt.Sprintf("Auto-play ON · submitting step %d/%d", nextIdx+1, p.session.stepCount()))
}

func (p *Page) paneReadyForSubmit(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	paneID := p.session.pane()
	if paneID == "" || !s.PaneAlive(paneID) {
		return false
	}
	if rec, ok := s.Current(domain.Ref{Kind: "pane", ID: paneID}); ok {
		switch strings.ToLower(strings.TrimSpace(rec.StringProp("status"))) {
		case "running", "working", "needs_input", "exited":
			return false
		}
	}
	return true
}

func (p *Page) toggleEditor(s page.Snapshot) []page.Effect {
	p.termFocused = false
	n := p.session.stepCount()
	if p.activeMode() == modePlayer {
		p.mode = modeEditor
		p.editorList.Select(p.dots.focusIdx(), n)
		p.editorList.Settle(n, p.editorVisibleRows())
		rk := func(cmd, fb string) string { return page.CommandKey(s, "replay", cmd, 0, fb) }
		return status(page.JoinHints(
			"Checklist Editor",
			page.Hint("toggle", rk("toggle_enabled", "space")),
			page.Hint("edit", rk("edit_step", "enter")),
			page.Hint("add", rk("add_step", "n")),
			page.Hint("del", rk("delete_step", "d")),
			page.Hint("reorder", rk("move_down", "J"), rk("move_up", "K")),
			page.Hint("save", rk("save", "w")),
			page.Hint("back", rk("toggle_editor", "e")),
		))
	}
	p.mode = modePlayer
	p.dots.jump(p.editorList.At(n), n, p.dotVisibleCount(), p.marginFor(s))
	p.previewScroll = 0
	return status("Replay Player")
}

func (p *Page) toggleEnabled() []page.Effect {
	idx := p.dots.focusIdx()
	on, ok := p.session.toggleStepEnabled(idx)
	if !ok {
		return nil
	}
	if on {
		return status(fmt.Sprintf("Step %d enabled", idx+1))
	}
	return status(fmt.Sprintf("Step %d disabled", idx+1))
}

func (p *Page) captureFocused() []page.Effect {
	if p.session.pane() == "" {
		return errStatus("No replay pane configured")
	}
	return []page.Effect{page.ReplayCapture{Pane: p.session.pane(), StepIdx: p.dots.focusIdx()}}
}

func (p *Page) saveAll(s page.Snapshot) []page.Effect {
	var saved, errs []string
	if p.session.sourceFile() != "" {
		if err := p.session.saveChecklist(); err != nil {
			errs = append(errs, "checklist: "+err.Error())
		} else {
			saved = append(saved, filepath.Base(p.session.sourceFile()))
		}
	}
	if p.activeMode() == modePlayer || p.session.sourceFile() == "" {
		if runPath, err := p.session.saveRun(snapNow(s)); err != nil {
			errs = append(errs, "run: "+err.Error())
		} else {
			saved = append(saved, filepath.Base(runPath))
		}
	}
	if len(errs) > 0 {
		return errStatus("Save error: " + strings.Join(errs, "; "))
	}
	return status("Saved " + strings.Join(saved, " & "))
}

func (p *Page) editFocusedStep(s page.Snapshot) []page.Effect {
	if p.session.stepCount() == 0 {
		return p.addStep(s)
	}
	idx := p.dots.focusIdx()
	step, ok := p.session.stepAt(idx)
	if !ok {
		return nil
	}
	return []page.Effect{page.ReplayEditStep{StepIdx: idx, Title: step.Title(), Prompt: step.Prompt()}}
}

func (p *Page) addStep(s page.Snapshot) []page.Effect {
	newIdx := p.session.addStepAfter(p.dots.focusIdx(), "", "")
	if p.runningIdx >= newIdx {
		p.runningIdx++
	}
	p.selectStep(newIdx, s)
	step, _ := p.session.stepAt(newIdx)
	return []page.Effect{page.ReplayEditStep{StepIdx: newIdx, Title: step.Title(), Prompt: step.Prompt()}}
}

func (p *Page) deleteFocusedStep(s page.Snapshot) []page.Effect {
	idx := p.dots.focusIdx()
	if !p.session.deleteStep(idx) {
		return nil
	}
	switch {
	case p.runningIdx == idx:
		p.runningIdx = -1
		p.autoPlay = false
	case p.runningIdx > idx:
		p.runningIdx--
	}
	p.selectStep(min(idx, max(0, p.session.stepCount()-1)), s)
	return status(fmt.Sprintf("Deleted step %d", idx+1))
}

func (p *Page) moveFocusedStep(delta int, s page.Snapshot) []page.Effect {
	oldIdx := p.dots.focusIdx()
	newIdx, ok := p.session.moveStep(oldIdx, delta)
	if !ok {
		return nil
	}
	switch p.runningIdx {
	case oldIdx:
		p.runningIdx = newIdx
	case newIdx:
		p.runningIdx = oldIdx
	}
	p.selectStep(newIdx, s)
	return status(fmt.Sprintf("Moved step to #%d", newIdx+1))
}

func (p *Page) configured(in page.ReplayConfigured, s page.Snapshot) []page.Effect {
	if f := strings.TrimSpace(in.File); f != "" {
		if err := p.session.loadFile(f); err != nil {
			return errStatus("Load replay failed: " + err.Error())
		}
		p.dots.reset()
		p.editorList.Reset()
		p.runningIdx = -1
		p.previewScroll = 0
		p.showOutput = false
		p.dots.reconcile(p.session.stepCount(), p.dotVisibleCount(), p.marginFor(s))
	}
	tmpl := in.Template
	if tmpl == "" {
		tmpl = defaultSubmitTemplate
	}
	p.session.setConfig(in.Target, in.Harness, in.PaneID, tmpl)
	p.autoPlay = false

	parts := []string{}
	if name := p.session.shortName(); name != "" {
		parts = append(parts, fmt.Sprintf("%s (%d steps)", name, p.session.stepCount()))
	} else {
		parts = append(parts, fmt.Sprintf("%d steps", p.session.stepCount()))
	}
	if t := firstNonEmpty(p.session.targetName(), p.session.harnessName()); t != "" {
		parts = append(parts, t)
	}
	if pid := p.session.pane(); pid != "" {
		parts = append(parts, "pane "+pid)
	}
	return status("Replay configured · " + strings.Join(parts, " · "))
}

func (p *Page) stepEdited(in page.ReplayStepEdited) []page.Effect {
	if !p.session.setStepPrompt(in.StepIdx, in.Prompt) {
		return errStatus("Step index out of range")
	}
	if p.session.sourceFile() != "" {
		if err := p.session.saveChecklist(); err != nil {
			return errStatus(fmt.Sprintf("Updated step %d (save failed: %v)", in.StepIdx+1, err))
		}
		return status(fmt.Sprintf("Updated & saved step %d", in.StepIdx+1))
	}
	return status(fmt.Sprintf("Updated step %d", in.StepIdx+1))
}

func (p *Page) paneEvent(in page.ReplayPaneEvent, s page.Snapshot) []page.Effect {
	now := snapNow(s)
	if in.ManualCapture {
		idx := in.StepIdx
		if idx < 0 || idx >= p.session.stepCount() {
			idx = p.dots.focusIdx()
		}
		if !p.session.setStepOutput(idx, in.Output) {
			return errStatus("No step selected to store capture")
		}
		runPath, err := p.session.saveRun(now)
		if err != nil {
			return errStatus(fmt.Sprintf("Captured step %d (save failed: %v)", idx+1, err))
		}
		return status(fmt.Sprintf("Captured step %d -> %s", idx+1, filepath.Base(runPath)))
	}

	if p.runningIdx < 0 || (in.Pane != "" && p.session.pane() != "" && in.Pane != p.session.pane()) {
		return nil
	}
	idx := p.runningIdx
	if in.Output != "" {
		p.session.setStepOutput(idx, in.Output)
	}

	st := strings.ToLower(strings.TrimSpace(in.Status))
	if in.AskingQuestion || st == statusNeedsInput {
		p.session.markStepNeedsInput(idx, now, in.Output)
		p.runningIdx = -1
		p.autoPlay = false
		_, _ = p.session.saveRun(now)
		return errStatus("Paused: agent is asking a question (press i to answer)")
	}
	if st == "exited" {
		p.session.markStepError(idx, now, in.Output, "pane exited")
		p.runningIdx = -1
		p.autoPlay = false
		_, _ = p.session.saveRun(now)
		return errStatus(fmt.Sprintf("Paused: pane exited during step %d (output saved)", idx+1))
	}
	if st == "idle" && !in.AskingQuestion {
		p.session.markStepDone(idx, now, in.Output)
		p.runningIdx = -1
		_, _ = p.session.saveRun(now)
		if p.autoPlay {
			if nextIdx := p.session.nextEnabledAfter(idx); nextIdx >= 0 {
				p.jumpDot(nextIdx, s)
				nextStep, _ := p.session.stepAt(nextIdx)
				return p.submitStep(nextIdx, nextStep, s, fmt.Sprintf("Step %d done · auto-submitting step %d/%d", idx+1, nextIdx+1, p.session.stepCount()))
			}
			p.autoPlay = false
			return status("Replay complete — all outputs saved")
		}
		return status(fmt.Sprintf("Step %d/%d done — output saved", idx+1, p.session.stepCount()))
	}
	return nil
}

func snapNow(s page.Snapshot) time.Time {
	if s != nil {
		if t := s.Now(); !t.IsZero() {
			return t
		}
	}
	return time.Now()
}

func status(text string) []page.Effect    { return []page.Effect{page.Status{Text: text}} }
func errStatus(text string) []page.Effect { return []page.Effect{page.Status{Text: text, IsErr: true}} }
