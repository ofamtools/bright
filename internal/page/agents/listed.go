package agents

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dispatched"
)

// runSlots are the slots of a workspace: a pane each, or one for all terminals of a pipeline
// run. The list, the STAGE badge and the stage keys all read them here.
func (p *Page) runSlots(taskID string, s page.Snapshot) (slots []domain.PipelineSlotGroup, byID map[string]page.Pane) {
	byID = map[string]page.Pane{}
	var recs []domain.Record
	_, scoped := page.ActiveScope(s)
	searchText := ""
	var matcher domain.FilterMatcher
	if s != nil {
		searchText = strings.TrimSpace(s.Search())
		if searchText != "" {
			matcher = domain.CompileFilterMode(s.FilterMode("pane"), searchText)
		}
	}
	for _, pane := range s.Workspace(taskID) {
		if isPendingOrArchivedPane(pane, s) || scoped && !page.ScopeMatches(s, paneRecordForScope(pane)) {
			continue
		}
		if searchText != "" && !matcher.IsEmpty() {
			if _, ok := matcher.MatchRecord(paneRecordForScope(pane), "title"); !ok {
				continue
			}
		}
		recs = append(recs, pane.Record)
		byID[pane.Record.ID] = pane
	}
	if s.Flag("ui.agents_pipeline_single_slot", true) {
		slots = domain.GroupPipelinePaneSlots(recs, p.pinnedStages)
	} else {
		for _, rec := range recs {
			slots = append(slots, domain.PipelineSlotGroup{Key: rec.ID, Panes: []domain.Record{rec}})
		}
	}
	if s != nil && dispatched.Enabled(s) && s.Flag(domain.AgentsCollapseDispatchedPanesSetting, false) {
		slots = dispatched.Read(s).CollapseAgentSlots(slots, p.pinnedStages)
	}
	for i, slot := range slots {
		for _, rec := range slot.Panes {
			if byID[rec.ID].Attached {
				slots[i], _ = slot.SelectPane(rec.ID) // a new stage does not take the keys away
			}
		}
	}
	if active := page.NewActivePanes(s); active.Only() {
		slots = slices.DeleteFunc(slots, func(slot domain.PipelineSlotGroup) bool {
			return !slices.ContainsFunc(slot.Panes, func(rec domain.Record) bool {
				return rec.ID == p.stay || byID[rec.ID].Attached || active.Shows(rec)
			})
		})
	}
	return slots, byID
}

func (p *Page) workspacePanesFor(taskID string, s page.Snapshot) []page.Pane {
	slots, byID := p.runSlots(taskID, s)
	panes := make([]page.Pane, 0, len(slots))
	for _, slot := range slots {
		panes = append(panes, byID[slot.Primary().ID])
	}
	return p.sortWorkspacePanes(panes, s)
}

// pipelineSlotFor is the slot of a pane that shares it with other terminals of its run.
func (p *Page) pipelineSlotFor(paneID string, s page.Snapshot) (domain.PipelineSlotGroup, bool) {
	if paneID == "" {
		return domain.PipelineSlotGroup{}, false
	}
	slots, _ := p.runSlots(p.task, s)
	at, _, ok := domain.FindPipelineSlotByPane(slots, paneID)
	if !ok || !slots[at].IsPipeline || slots[at].StageCount() < 2 {
		return domain.PipelineSlotGroup{}, false
	}
	return slots[at], true
}

// pinStage brings a pane to the front of the slot of its run or parent group.
func (p *Page) pinStage(paneID string, s page.Snapshot) {
	slots, _ := p.runSlots("", s)
	if at, _, ok := domain.FindPipelineSlotByPane(slots, paneID); ok && slots[at].RunID != "" {
		if p.pinnedStages == nil {
			p.pinnedStages = map[string]string{}
		}
		p.pinnedStages[slots[at].RunID] = paneID
	}
}

// follow keeps the selection on its pane while others leave the list because they are not
// active any more. Without that a key could reach a pane that the owner did not choose.
func (p *Page) follow(s page.Snapshot) {
	if p.stay == "" || !page.NewActivePanes(s).Only() {
		return
	}
	if at := p.rowOf(p.stay, s); at >= 0 {
		p.pane = at
	}
}

// note remembers the selected pane. The one selected before can leave the list then, so the
// row is looked up again.
func (p *Page) note(s page.Snapshot) {
	if p.back != "" {
		return // the list is not complete yet
	}
	if !page.NewActivePanes(s).Only() {
		p.stay = ""
		return
	}
	panes := p.workspacePanes(s)
	if len(panes) == 0 || p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
		if p.stay != "" {
			p.stay = ""
			p.pane = len(p.workspacePanes(s))
		}
		return
	}
	p.stay = panes[clamp(p.pane, len(panes))].Record.ID
	if at := p.rowOf(p.stay, s); at >= 0 {
		p.pane = at
	}
}

// rowOf is the row of a pane, or of the slot that it shares with other terminals of its run.
func (p *Page) rowOf(paneID string, s page.Snapshot) int {
	slots, _ := p.runSlots(p.task, s)
	at, _, ok := domain.FindPipelineSlotByPane(slots, paneID)
	if !ok {
		return -1
	}
	shown := slots[at].Primary().ID
	return slices.IndexFunc(p.workspacePanes(s), func(pane page.Pane) bool { return pane.Record.ID == shown })
}
