package feed

import (
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const (
	colPrimary = 0 // Col 2: Primary agent card
	colShell   = 1 // Col 3: Primary Side Shell card
	colExtra   = 2 // Col 4: Extra Side Panes strip
)

// Side-terminal intent constructors for Feed column focus, promotion, attach, and spawn.
func SideFocus(step int) page.Command      { return page.Command{Name: "side_focus", N: step} }
func SideFocusCycle() page.Command         { return page.Command{Name: "side_focus_cycle"} }
func SideAttach() page.Command             { return page.Command{Name: "side_attach"} }
func SidePromote() page.Command            { return page.Command{Name: "side_promote"} }
func SideCycleChild(step int) page.Command { return page.Command{Name: "side_cycle_child", N: step} }
func SpawnSideShell() page.Command         { return page.Command{Name: "side_spawn"} }

func sideFocusLabel(col int) string {
	switch col {
	case colShell:
		return "shell"
	case colExtra:
		return "extra"
	default:
		return "primary"
	}
}

func (p *Page) sideFocusEnabled(s page.Snapshot) bool {
	return !p.signalsView && feedLayoutMode(s) == "columns" && s.Flag("ui.feed_side_focus", true)
}

func (p *Page) resetSideFocus() {
	p.colFocus = colPrimary
	p.extraIdx = 0
}

// isSideShell is true for a shell or an editor (which runs in a shell) that is still open. The
// agents that a pane has spawned are its children too, but no side shells.
func isSideShell(pane domain.Record) bool {
	return domain.IsShellHarness(pane.StringProp("harness")) && pane.StringProp("runStatus") != "exited" && !pane.BoolProp("archived")
}

func (p *Page) baseChildPanes(parentPaneID string, s page.Snapshot) []domain.Record {
	family, ok := s.(page.PaneFamily)
	if !ok || parentPaneID == "" {
		return nil
	}
	all := family.ChildPanes(parentPaneID)
	var kids []domain.Record
	for _, rec := range all {
		if !isSideShell(rec) || !s.PaneAlive(rec.ID) {
			continue
		}
		kids = append(kids, rec)
	}
	return kids
}

func (p *Page) childPanes(parentPaneID string, s page.Snapshot) (*domain.Record, []domain.Record) {
	kids := p.baseChildPanes(parentPaneID, s)
	if len(kids) == 0 {
		return nil, nil
	}
	if promotedID := p.promotedChild[parentPaneID]; promotedID != "" {
		if idx := slices.IndexFunc(kids, func(r domain.Record) bool { return r.ID == promotedID }); idx > 0 {
			promoted := kids[idx]
			copy(kids[1:idx+1], kids[0:idx])
			kids[0] = promoted
		}
	}
	first := kids[0]
	return &first, kids[1:]
}

func (p *Page) focusedRowTurn(s page.Snapshot) (domain.Record, bool) {
	if p.signalsView {
		return domain.Record{}, false
	}
	turns := p.filteredTurns(s)
	if len(turns) == 0 {
		return domain.Record{}, false
	}
	return turns[clamp(p.cursor, len(turns))], true
}

func (p *Page) effectiveSideFocus(tr domain.Record, s page.Snapshot) (col int, extraIdx int, target *domain.Record) {
	if !p.sideFocusEnabled(s) || p.colFocus == colPrimary {
		return colPrimary, -1, nil
	}
	primaryShell, extraPanes := p.childPanes(cardPaneID(tr), s)
	if primaryShell == nil {
		return colPrimary, -1, nil
	}
	if p.colFocus == colShell || len(extraPanes) == 0 {
		return colShell, -1, primaryShell
	}
	idx := clamp(p.extraIdx, len(extraPanes))
	rec := extraPanes[idx]
	return colExtra, idx, &rec
}

func (p *Page) moveSideFocus(step int, s page.Snapshot) []page.Effect {
	if step == 0 || !p.sideFocusEnabled(s) {
		p.resetSideFocus()
		return nil
	}
	tr, ok := p.focusedRowTurn(s)
	if !ok {
		p.resetSideFocus()
		return nil
	}
	primaryShell, extraPanes := p.childPanes(cardPaneID(tr), s)
	if primaryShell == nil {
		p.resetSideFocus()
		if step > 0 {
			return []page.Effect{page.Status{Text: "No side terminals on this card (s to spawn side shell)"}}
		}
		return nil
	}
	effCol, effExtraIdx, _ := p.effectiveSideFocus(tr, s)
	if step > 0 {
		switch effCol {
		case colPrimary:
			p.colFocus = colShell
			p.extraIdx = 0
		case colShell:
			if len(extraPanes) > 0 {
				p.colFocus = colExtra
				p.extraIdx = 0
			} else {
				p.colFocus = colShell
			}
		case colExtra:
			p.colFocus = colExtra
			p.extraIdx = clamp(effExtraIdx+1, len(extraPanes))
		}
	} else {
		switch effCol {
		case colExtra:
			if effExtraIdx > 0 {
				p.colFocus = colExtra
				p.extraIdx = effExtraIdx - 1
			} else {
				p.colFocus = colShell
				p.extraIdx = 0
			}
		case colShell:
			p.resetSideFocus()
		default:
			p.resetSideFocus()
			return nil
		}
	}
	return p.sideFocusStatus(tr, s)
}

func (p *Page) cycleSideFocus(s page.Snapshot) []page.Effect {
	if !p.sideFocusEnabled(s) {
		p.resetSideFocus()
		return nil
	}
	tr, ok := p.focusedRowTurn(s)
	if !ok {
		p.resetSideFocus()
		return nil
	}
	primaryShell, extraPanes := p.childPanes(cardPaneID(tr), s)
	if primaryShell == nil {
		p.resetSideFocus()
		return []page.Effect{page.Status{Text: "No side terminals on this card (s to spawn side shell)"}}
	}
	effCol, effExtraIdx, _ := p.effectiveSideFocus(tr, s)
	switch effCol {
	case colPrimary:
		p.colFocus = colShell
		p.extraIdx = 0
	case colShell:
		if len(extraPanes) > 0 {
			p.colFocus = colExtra
			p.extraIdx = 0
		} else {
			p.resetSideFocus()
		}
	case colExtra:
		if effExtraIdx+1 < len(extraPanes) {
			p.colFocus = colExtra
			p.extraIdx = effExtraIdx + 1
		} else {
			p.resetSideFocus()
		}
	}
	return p.sideFocusStatus(tr, s)
}

const defaultSideFocusNextKey = "alt+l"

func feedKey(s page.Snapshot, cmd string, step int, fb string) string {
	return page.CommandKey(s, "feed", cmd, step, fb)
}

func feedAttachHint(s page.Snapshot) string {
	return page.Hint("attach", feedKey(s, "side_attach", 0, "enter"), page.ActionKeyIn(s, "pane.attach", "minor.pane", "i"))
}

func feedSideShellHint(s page.Snapshot, multi, toExtra bool) string {
	attach := feedAttachHint(s)
	left, right := page.MotionKey(s, "column", -1, "h"), page.MotionKey(s, "column", 1, "l")
	if multi {
		cycle := page.Hint("cycle", feedKey(s, "side_cycle_child", 1, ">"), feedKey(s, "side_cycle_child", -1, "<"))
		if toExtra {
			return page.JoinHints(attach, cycle, page.Hint("extra", right))
		}
		return page.JoinHints(attach, cycle, page.Hint("card", left))
	}
	return page.JoinHints(attach, page.Hint("card", left), page.Hint("spawn", feedKey(s, "side_spawn", 0, "s")))
}

func feedExtraDotsHint(s page.Snapshot) string {
	return page.JoinHints(
		page.Hint("attach", feedKey(s, "side_attach", 0, "enter")),
		page.Hint("promote", feedKey(s, "side_promote", 0, "P")),
	)
}

func feedFilterBarHint(s page.Snapshot) string {
	return page.JoinHints(
		page.Hint("clear", page.ActionKeyIn(s, "feed.filter_reset", "minor.page.feed", "F 0")),
		page.Hint("cycle view", page.ActionKeyIn(s, "turn.cycle_view", "minor.turn", "f")),
		page.Hint("turns", page.MotionKey(s, "column", -1, "h"), page.MotionKey(s, "column", 1, "l")),
		page.Hint("star", page.ActionKey(s, "record.toggle_star", "*")),
	)
}

func feedSignalsHeader(s page.Snapshot, count int) string {
	hints := page.JoinHints(
		page.Hint("answer", page.ActionKeyIn(s, "decision.answer", "minor.decision", "a")),
		page.Hint("open", page.ActionKeyIn(s, "pr.open", "minor.pr", "o")),
		page.Hint("diff", page.ActionKeyIn(s, "pr.diff", "minor.pr", "D")),
		page.Hint("copy", page.ActionKeyIn(s, "clipboard.copy_content", "minor.clipboard", "c")),
		page.Hint("back to turns", page.ActionKeyIn(s, "feed.toggle_signals", "minor.page.feed", "Q")),
	)
	head := fmt.Sprintf("CAPTURED SIGNALS, QUESTIONS & ARTIFACTS (%d)", count)
	if hints == "" {
		return head
	}
	return head + " — " + hints
}

func feedQuestionBanner(s page.Snapshot, openQ int) string {
	qKey := page.PageKeyOr(s, "questions", "g q")
	sigHint := page.Hint("signals", page.ActionKeyIn(s, "feed.toggle_signals", "minor.page.feed", "Q"))
	lead := fmt.Sprintf("? %d open agent question(s) waiting on you", openQ)
	if qKey != "" {
		lead += " — press " + qKey + " for Questions (batch answer)"
	}
	return page.JoinHints(lead, sigHint)
}

func feedCardHeaderHint(s page.Snapshot, expanded bool) string {
	act := "expand"
	if expanded {
		act = "collapse"
	}
	return page.JoinHints(
		page.Hint(act, page.ActionKeyIn(s, "turn.toggle_expand", "minor.turn", "space")),
		page.Hint("pane", page.ActionKeyIn(s, "turn.open_pane", "minor.turn", "v")),
	)
}

func (p *Page) sideFocusStatus(tr domain.Record, s page.Snapshot) []page.Effect {
	effCol, effExtraIdx, target := p.effectiveSideFocus(tr, s)
	left, right := page.MotionKey(s, "column", -1, "h"), page.MotionKey(s, "column", 1, "l")
	switch effCol {
	case colShell:
		if target != nil {
			h := page.JoinHints(
				feedAttachHint(s),
				page.Hint("card", left),
				page.Hint("cycle", feedKey(s, "side_cycle_child", 1, ">"), feedKey(s, "side_cycle_child", -1, "<")),
				page.Hint("spawn", feedKey(s, "side_spawn", 0, "s")),
			)
			return []page.Effect{page.Status{Text: fmt.Sprintf("Side Shell: %s (%s)", target.Title(), h)}}
		}
	case colExtra:
		if target != nil {
			_, extras := p.childPanes(cardPaneID(tr), s)
			h := page.JoinHints(feedExtraDotsHint(s), page.Hint("step", left, right))
			return []page.Effect{page.Status{Text: fmt.Sprintf("Side pane %d/%d: %s (%s)", effExtraIdx+1, len(extras), target.Title(), h)}}
		}
	default:
		h := page.JoinHints(
			page.Hint("turns", left, right),
			page.Hint("side shell", feedKey(s, "side_focus", 1, defaultSideFocusNextKey), feedKey(s, "side_focus_cycle", 0, "backtab")),
		)
		return []page.Effect{page.Status{Text: "Focused primary card (" + h + ")"}}
	}
	return nil
}

func (p *Page) attachSidePane(s page.Snapshot) []page.Effect {
	tr, ok := p.focusedRowTurn(s)
	if !ok {
		return nil
	}
	_, _, target := p.effectiveSideFocus(tr, s)
	if target == nil || target.ID == "" {
		return nil
	}
	return []page.Effect{page.Attach{Pane: target.ID}}
}

func (p *Page) promoteSidePane(s page.Snapshot) []page.Effect {
	if !p.sideFocusEnabled(s) {
		return nil
	}
	tr, ok := p.focusedRowTurn(s)
	if !ok {
		return nil
	}
	parentID := cardPaneID(tr)
	effCol, _, target := p.effectiveSideFocus(tr, s)
	if effCol == colExtra && target != nil && parentID != "" {
		p.promotedChild[parentID] = target.ID
		p.colFocus = colShell
		p.extraIdx = 0
		return []page.Effect{page.Status{Text: "Promoted " + target.Title() + " to Side Shell"}}
	}
	return p.cycleSideChild(1, s)
}

func (p *Page) cycleSideChild(delta int, s page.Snapshot) []page.Effect {
	if delta == 0 || !p.sideFocusEnabled(s) {
		return nil
	}
	tr, ok := p.focusedRowTurn(s)
	if !ok {
		return nil
	}
	parentID := cardPaneID(tr)
	kids := p.baseChildPanes(parentID, s)
	if len(kids) == 0 {
		return []page.Effect{page.Status{Text: "No side terminals on this card (s to spawn side shell)"}}
	}
	if len(kids) == 1 {
		return []page.Effect{page.Status{Text: "Only 1 side terminal on this card"}}
	}
	curIdx := 0
	if promotedID := p.promotedChild[parentID]; promotedID != "" {
		if idx := slices.IndexFunc(kids, func(r domain.Record) bool { return r.ID == promotedID }); idx >= 0 {
			curIdx = idx
		}
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	nextIdx := (curIdx + step + len(kids)) % len(kids)
	next := kids[nextIdx]
	p.promotedChild[parentID] = next.ID
	if p.colFocus == colExtra {
		p.extraIdx = clamp(p.extraIdx, len(kids)-1)
	}
	return []page.Effect{page.Status{Text: fmt.Sprintf("Side Shell %d/%d: %s", nextIdx+1, len(kids), next.Title())}}
}

func (p *Page) spawnSideShell(s page.Snapshot) []page.Effect {
	tr, ok := p.focusedRowTurn(s)
	if !ok {
		return nil
	}
	parentID := cardPaneID(tr)
	if parentID == "" {
		return []page.Effect{page.Status{Text: "No parent pane on this card to attach a side terminal", IsErr: true}}
	}
	args := map[string]any{
		"harness":  "shell",
		"parentId": parentID,
	}
	if taskID := strings.TrimSpace(effectiveTurnTaskID(tr, s)); taskID != "" {
		args["taskId"] = taskID
	}
	if parentRec, ok := savedPane(parentID, s); ok {
		if cwd := strings.TrimSpace(parentRec.StringProp("cwd")); cwd != "" {
			args["cwd"] = cwd
		}
	}
	if title := strings.TrimSpace(s.PaneTitle(parentID)); title != "" {
		args["title"] = title + " shell"
	} else {
		args["title"] = "Side Shell"
	}
	p.pendingSideSpawnParent = parentID
	return []page.Effect{page.Run{Action: "pane.spawn", Args: args}}
}

func (p *Page) handleSideSpawnFinished(in page.Finished, s page.Snapshot) {
	if in.Action != "pane.spawn" {
		return
	}
	parentID := p.pendingSideSpawnParent
	p.pendingSideSpawnParent = ""
	if parentID == "" || in.Err != nil {
		return
	}
	delete(p.promotedChild, parentID)
	if !p.sideFocusEnabled(s) {
		return
	}
	if tr, ok := p.focusedRowTurn(s); ok && cardPaneID(tr) == parentID {
		if primaryShell, _ := p.childPanes(parentID, s); primaryShell != nil {
			p.colFocus = colShell
			p.extraIdx = 0
		}
	}
}
