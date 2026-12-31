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
	liveOnly := p.isLiveOnly(s)
	var kids []domain.Record
	for _, rec := range all {
		if !isSideShell(rec) || liveOnly && !s.PaneAlive(rec.ID) {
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

func (p *Page) sideFocusStatus(tr domain.Record, s page.Snapshot) []page.Effect {
	effCol, effExtraIdx, target := p.effectiveSideFocus(tr, s)
	switch effCol {
	case colShell:
		if target != nil {
			return []page.Effect{page.Status{Text: fmt.Sprintf("Side Shell: %s (enter/i/a attach · h card · >/< cycle · s spawn)", target.Title())}}
		}
	case colExtra:
		if target != nil {
			_, extras := p.childPanes(cardPaneID(tr), s)
			return []page.Effect{page.Status{Text: fmt.Sprintf("Side pane %d/%d: %s (enter/i/a attach · P promote · h/l step)", effExtraIdx+1, len(extras), target.Title())}}
		}
	default:
		return []page.Effect{page.Status{Text: "Focused primary card (h/l turns · alt+l/backtab side shell)"}}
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
