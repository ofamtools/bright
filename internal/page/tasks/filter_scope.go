package tasks

import (
	"maps"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/searchbox"
)

func (p *Page) canFocusPaneFilter(s page.Snapshot) bool {
	return !p.modal &&
		p.canSplit(s) &&
		p.hubTab == threadTab &&
		p.composing == "" &&
		p.jumping == "" &&
		s.Flag("ui.tasks_hub_filter_bar", true) &&
		s.Flag("ui.dot_container_focus", true)
}

func (p *Page) stepHubColumn(step int, s page.Snapshot) []page.Effect {
	if !p.modal && step != 0 && p.hubFocused(s) && !p.paneFilterFocus && p.hubTab == threadTab && threadCardsEnabled(s) {
		if eff, paged := p.pageFocusedThreadCard(step, s); paged {
			return eff
		}
	}
	return p.stepHubDirection(step, s)
}

func (p *Page) stepHubDirection(step int, s page.Snapshot) []page.Effect {
	if p.modal || step == 0 {
		return nil
	}
	if step > 0 {
		p.openDrawer(s)
	}
	if !p.canSplit(s) {
		p.hubFocus = false
		p.paneFilterFocus = false
		return nil
	}
	canPaneFilter := p.canFocusPaneFilter(s)
	if step > 0 {
		if !p.hubFocus {
			p.hubFocus = true
			if canPaneFilter {
				p.paneFilterFocus = true
				return []page.Effect{page.Status{Text: "Panes selector · enter choose · l/j threads · h tasks · esc leave"}}
			}
			p.paneFilterFocus = false
			return nil
		}
		if p.paneFilterFocus {
			p.paneFilterFocus = false
			return []page.Effect{page.Status{Text: "Threads cards · h/k panes · enter/space expand"}}
		}
		return nil
	}
	// step < 0
	if !p.hubFocus {
		p.paneFilterFocus = false
		return nil
	}
	if p.paneFilterFocus {
		return p.leaveHubToTree(s)
	}
	if canPaneFilter {
		p.paneFilterFocus = true
		return []page.Effect{page.Status{Text: "Panes selector · enter choose · l/j threads · h tasks · esc leave"}}
	}
	p.hubFocus = false
	return nil
}

// leaveHubToTree moves the focus from anywhere in the hub straight to the task tree.
func (p *Page) leaveHubToTree(s page.Snapshot) []page.Effect {
	if p.modal {
		return nil
	}
	wasInHub := p.hubFocused(s)
	p.hubFocus = false
	p.paneFilterFocus = false
	if !wasInHub {
		return nil
	}
	return []page.Effect{page.Status{Text: "Tasks tree"}}
}

func (p *Page) hubFilterTargetKind() string {
	switch p.hubTab {
	case 1:
		return "lane"
	case 2:
		return "pane"
	case threadTab:
		return "turn"
	default:
		return ""
	}
}

func (p *Page) hubSearchText() string {
	if p.hubSearch == nil {
		return ""
	}
	return p.hubSearch.Text()
}

func (p *Page) hubSearchMatcher(s page.Snapshot, targetKind string) domain.FilterMatcher {
	if p.hubSearch == nil || strings.TrimSpace(p.hubSearch.Text()) == "" {
		return domain.FilterMatcher{}
	}
	return p.hubSearch.Matcher(s, targetKind)
}

func (p *Page) hubHighlightEnabled(s page.Snapshot) bool {
	if p.hubSearch == nil {
		return s == nil || s.Flag("ui.filter_highlight", true)
	}
	return p.hubSearch.HighlightEnabled(s)
}

func (p *Page) searchHub(in page.Search, s page.Snapshot) []page.Effect {
	if p.modal {
		return nil
	}
	if p.hubSearch == nil {
		p.hubSearch = searchbox.New()
	}
	changed := p.hubSearch.Do(in)
	p.turnToMatches(s)
	if changed || in.Op == "clear" {
		p.focusHubRow(0)
		if tk, ok := p.hubTask(s); ok {
			p.pages[p.pageKey(tk.ID)] = 0
		}
	}
	return nil
}

// turnToMatches opens each thread at its newest turn that has what is searched, so that the
// match can be read. Without a search the threads are again where they were.
func (p *Page) turnToMatches(s page.Snapshot) {
	matcher := p.hubSearchMatcher(s, "turn")
	if matcher.IsEmpty() {
		if p.turnsBefore != nil {
			p.paneTurnIdx, p.turnsBefore = p.turnsBefore, nil
		}
		return
	}
	tk, ok := p.hubTask(s)
	if !ok || p.hubTab != threadTab {
		return
	}
	if p.turnsBefore == nil {
		p.turnsBefore = maps.Clone(p.paneTurnIdx)
		if p.turnsBefore == nil {
			p.turnsBefore = map[string]int{}
		}
	}
	p.paneTurnIdx = maps.Clone(p.turnsBefore)
	kept := slices.DeleteFunc(slices.Clone(p.index.of(s)[tk.ID][threadTab-1]), func(rec domain.Record) bool { return !p.passes(tk.ID, rec) })
	for _, card := range groupThreadCards(kept, nil, nil, domain.Ref{}) {
		if card.paneID == "" {
			continue
		}
		at := slices.IndexFunc(card.turns, func(turn domain.Record) bool {
			return len(matcher.LiteralSpans(turn.StringProp("prompt")+"\n"+turn.StringProp("response"))) > 0
		})
		if at >= 0 {
			p.paneTurnIdx[card.paneID] = at
		}
	}
}

// Found are the tasks that match. In the hub and the dock the shell asks row by row.
func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	if !p.modal && (p.hubFocused(s) || p.dockFocused(s)) {
		return p.foundThreads(s, match)
	}
	return searchbox.FoundRecords(p.visible(s), match), true
}

// foundThreads are the thread cards that match in any of their turns.
func (p *Page) foundThreads(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	tk, ok := p.hubTask(s)
	if !ok || p.dockFocused(s) || p.hubTab != threadTab || !threadCardsEnabled(s) {
		return nil, false
	}
	var found []int
	open, cards := p.threadCardPage(tk.ID, p.index.of(s)[tk.ID][threadTab-1], s)
	for i, rec := range open.rows() {
		if card, known := cards[rec.Ref()]; known && threadCardMatches(card, match, s) {
			found = append(found, i)
		}
	}
	return found, true
}

// withEdited keeps the task that is typed in, and the tasks above it, in a list that a view, a
// day or a tag narrows: a task that is being made has not got yet what the filter asks for.
func (p *Page) withEdited(rows []domain.Record, s page.Snapshot) []domain.Record {
	id := p.b.editingID()
	has := func(recs []domain.Record) bool {
		return slices.ContainsFunc(recs, func(r domain.Record) bool { return r.ID == id })
	}
	if !p.b.isEditing() || id == "" || has(rows) {
		return rows
	}
	tree := s.TaskTree()
	if !has(tree) {
		return rows
	}
	keep := domain.FilterImmunity{Editing: true, ActiveID: id}.ImmuneTreeIDs(tree, "parentId")
	for _, r := range rows {
		keep[r.ID] = true
	}
	return slices.DeleteFunc(slices.Clone(tree), func(r domain.Record) bool { return !keep[r.ID] })
}

func tasksLeftMatcher(s page.Snapshot) domain.FilterMatcher {
	if s == nil {
		return domain.FilterMatcher{}
	}
	q := strings.TrimSpace(s.Search())
	if q == "" {
		return domain.FilterMatcher{}
	}
	return domain.CompileFilterMode(s.FilterMode("*"), q)
}

func filterTasksByScope(tasks []domain.Record, s page.Snapshot, immuneID string) []domain.Record {
	sc, ok := page.ActiveScope(s)
	if !ok || sc.IsEmpty() || len(tasks) == 0 {
		return tasks
	}
	byID := make(map[string]domain.Record, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}
	keep := make(map[string]bool, len(tasks))
	markAncestors := func(id string) {
		for cur := id; cur != "" && !keep[cur]; {
			keep[cur] = true
			rec, exists := byID[cur]
			if !exists {
				break
			}
			cur = strings.TrimSpace(rec.StringProp("parentId"))
		}
	}
	if immuneID != "" {
		markAncestors(immuneID)
	}
	for _, t := range tasks {
		if page.ScopeMatches(s, t) {
			markAncestors(t.ID)
		}
	}
	out := make([]domain.Record, 0, len(keep))
	for _, t := range tasks {
		if keep[t.ID] {
			out = append(out, t)
		}
	}
	return out
}
