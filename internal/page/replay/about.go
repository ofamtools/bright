package replay

import (
	"cmp"
	"fmt"

	"ofam.dev/mabuchii/internal/page"
)

func (p *Page) aboutEditor(s page.Snapshot) *page.About {
	n := p.session.stepCount()
	idx := p.dots.focusIdx()
	step, ok := p.session.stepAt(idx)
	if !ok {
		a := &page.About{
			Title: "Replay Checklist Editor",
			Line:  "No steps in checklist yet",
			Color: "muted",
		}
		p.appendSessionFacts(a)
		addReplayKey(a, s, "add_step", "n", "add step")
		addReplayKey(a, s, "toggle_editor", "e", "back to player")
		return a
	}
	st := step.effectiveStatus()
	title := cmp.Or(step.Title(), fmt.Sprintf("Step %d", idx+1))
	line := fmt.Sprintf("Step %d of %d · %s", idx+1, n, st)
	a := &page.About{Title: title, Line: line, Color: stepStatusColor(st)}
	if step.Enabled() {
		a.Facts = append(a.Facts, [2]string{"Enabled", "yes"})
	} else {
		a.Facts = append(a.Facts, [2]string{"Enabled", "disabled (skipped)"})
	}
	a.Facts = append(a.Facts, [2]string{"Prompt", step.summaryLine()})
	if step.Output() != "" {
		a.Facts = append(a.Facts, [2]string{"Output", fmt.Sprintf("%d chars captured", len(step.Output()))})
	}
	if step.ErrMsg() != "" {
		a.Facts = append(a.Facts, [2]string{"Error", step.ErrMsg()})
	}
	p.appendSessionFacts(a)
	addReplayKey(a, s, "edit_step", "enter", "edit prompt")
	addReplayKey(a, s, "toggle_enabled", "space", "toggle enabled")
	addReplayKey(a, s, "add_step", "n", "add step")
	addReplayKey(a, s, "delete_step", "d", "delete step")
	addReplayKey(a, s, "move_down", "J", "move down")
	addReplayKey(a, s, "move_up", "K", "move up")
	addReplayKey(a, s, "save", "w", "save")
	addReplayKey(a, s, "toggle_editor", "e", "player mode")
	return a
}

func (p *Page) aboutPlayer(s page.Snapshot) *page.About {
	n := p.session.stepCount()
	if n == 0 {
		a := &page.About{
			Title: "Replay Player",
			Line:  "No replay checklist loaded",
			Color: "muted",
		}
		p.appendSessionFacts(a)
		addReplayKey(a, s, "open_setup", "o", "open setup")
		addReplayKey(a, s, "toggle_editor", "e", "checklist editor")
		return a
	}
	idx := p.dots.focusIdx()
	step, _ := p.session.stepAt(idx)
	st := step.effectiveStatus()
	title := cmp.Or(step.Title(), fmt.Sprintf("Step %d", idx+1))
	line := fmt.Sprintf("Step %d of %d · %s", idx+1, n, st)
	a := &page.About{Title: title, Line: line, Color: stepStatusColor(st)}
	a.Facts = append(a.Facts, [2]string{"Prompt", step.summaryLine()})
	if p.autoPlay {
		a.Facts = append(a.Facts, [2]string{"Auto-play", "on"})
	}
	p.appendSessionFacts(a)
	addReplayKey(a, s, "submit", "enter", "submit step")
	addReplayKey(a, s, "open_setup", "o", "setup")
	addReplayKey(a, s, "toggle_editor", "e", "checklist editor")
	return a
}

func (p *Page) appendSessionFacts(a *page.About) {
	if name := p.session.shortName(); name != "" {
		if p.session.isDirty() {
			name += " (unsaved)"
		}
		a.Facts = append(a.Facts, [2]string{"Checklist", name})
	}
	if n := p.session.stepCount(); n > 0 {
		a.Facts = append(a.Facts, [2]string{"Progress", fmt.Sprintf("%d done / %d enabled (%d total)", p.session.completedCount(), p.session.enabledCount(), n)})
	}
	if tgt := firstNonEmpty(p.session.targetName(), p.session.harnessName()); tgt != "" {
		a.Facts = append(a.Facts, [2]string{"Target", tgt})
	}
	if pid := p.session.pane(); pid != "" {
		a.Facts = append(a.Facts, [2]string{"Pane", pid})
	}
}

func stepStatusColor(status string) string {
	switch status {
	case statusDone:
		return "emerald"
	case statusRunning:
		return "cyan"
	case statusNeedsInput:
		return "amber"
	case statusError:
		return "rose"
	case statusSkipped:
		return "muted"
	default:
		return "dim"
	}
}

func addReplayKey(a *page.About, s page.Snapshot, cmd, fallback, label string) {
	if k := page.CommandKey(s, "replay", cmd, 0, fallback); k != "" {
		a.Keys = append(a.Keys, [2]string{k, label})
	}
}
