package tasks

import (
	"cmp"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
)

// needsGroup is the group of the rows that wait for the owner. The groups before it are
// those of hubGroups.
const needsGroup = 4

// hubSection is one list of the open tab: some rows of a group, out of total.
type hubSection struct {
	group int
	rows  []domain.Record
	total int
}

func classicHub(s page.Snapshot) bool { return settingText(s, "ui.tasks_hub_style") == "classic" }

// needsOwner reports whether a record waits for the owner to answer, look or decide.
func needsOwner(r domain.Record) bool {
	switch r.Kind {
	case "question":
		return r.StringProp("status") == "open"
	case "lane", "run":
		return slices.Contains([]string{"blocked", "failed", "review"}, laneStatus(r))
	case "pane":
		return r.BoolProp("alive") && r.StringProp("runStatus") == "needs_input"
	case "turn":
		return r.BoolProp("unread")
	}
	return false
}

func laneStatus(r domain.Record) string {
	return cmp.Or(r.StringProp("laneStatus"), r.StringProp("status"))
}

// sections is what the open tab lists of a task. Drawing, focus and scrolling all use it, so
// a row is at the same index everywhere.
func (p *Page) sections(taskID string, groups hubGroups, s page.Snapshot) []hubSection {
	if p.hubTab != 0 {
		i := p.hubTab - 1
		rows := groups[i]
		if p.hubTab == 1 && !classicHub(s) {
			rows = p.index.lanesFor(taskID)
		} else if p.hasPages() {
			rows = p.openPage(taskID, rows, s).rows()
		}
		return []hubSection{{group: i, rows: rows, total: len(groups[i])}}
	}
	var out []hubSection
	classic := classicHub(s)
	if !classic {
		var needs []domain.Record
		for _, i := range []int{2, 0, 1, 3} { // questions, lanes and runs, panes, threads
			needs = append(needs, waiting(groups[i])...)
		}
		if len(needs) > 0 {
			out = append(out, p.preview(needsGroup, needs))
		}
	}
	for i, rows := range groups {
		if !classic {
			had := len(rows)
			rows = slices.DeleteFunc(slices.Clone(rows), needsOwner)
			if had > 0 && len(rows) == 0 {
				continue // all of them are under NEEDS YOU
			}
			latestFirst(i, rows)
		}
		out = append(out, p.preview(i, rows))
	}
	return out
}

// waiting is the rows that need the owner, the newest first.
func waiting(rows []domain.Record) []domain.Record {
	var out []domain.Record
	for _, r := range rows {
		if needsOwner(r) {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.Record) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out
}

// latestFirst orders the rows of a group for the overview. A lane keeps its child lanes
// below it, threads stay a conversation, and running panes do not trade places with every
// line that they print.
func latestFirst(group int, rows []domain.Record) {
	switch group {
	case 0:
		depth := laneDepths(rows)
		var trees [][]domain.Record
		for _, r := range rows {
			if depth[r.ID] == 0 || len(trees) == 0 { // lanes can be each other's parent
				trees = append(trees, nil)
			}
			trees[len(trees)-1] = append(trees[len(trees)-1], r)
		}
		changed := func(tree []domain.Record) domain.Record {
			return slices.MaxFunc(tree, func(a, b domain.Record) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
		}
		slices.SortStableFunc(trees, func(a, b []domain.Record) int { return changed(b).UpdatedAt.Compare(changed(a).UpdatedAt) })
		copy(rows, slices.Concat(trees...))
	case 1:
		slices.SortStableFunc(rows, func(a, b domain.Record) int {
			if up := a.BoolProp("alive"); up != b.BoolProp("alive") {
				if up {
					return -1
				}
				return 1
			}
			return b.CreatedAt.Compare(a.CreatedAt)
		})
	case 2:
		slices.SortStableFunc(rows, func(a, b domain.Record) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	}
}

// laneDepths is how many of its ancestors are in the same list, for each child lane.
func laneDepths(rows []domain.Record) map[string]int {
	parent := map[string]string{}
	for _, r := range rows {
		if r.Kind == "lane" {
			parent[r.ID] = r.StringProp("parentId")
		}
	}
	depth := map[string]int{}
	for id := range parent {
		seen := map[string]bool{id: true}
		for up := parent[id]; !seen[up]; up = parent[up] {
			if _, listed := parent[up]; !listed {
				break
			}
			seen[up] = true
			depth[id]++
		}
	}
	return depth
}

// preview is a section of the overview, cut to a few rows unless E expanded it.
func (p *Page) preview(group int, rows []domain.Record) hubSection {
	sec := hubSection{group: group, rows: rows, total: len(rows)}
	if limit := []int{3, 3, 4, 4, 6}[group]; !p.hubExpandedSec[group] && len(rows) > limit {
		if group == threadTab-1 {
			sec.rows = rows[len(rows)-limit:]
		} else {
			sec.rows = rows[:limit]
		}
	}
	return sec
}

func sectionRows(sections []hubSection) []domain.Record {
	var rows []domain.Record
	for _, sec := range sections {
		rows = append(rows, sec.rows...)
	}
	return rows
}

func (p *Page) hubRows(t domain.Record, s page.Snapshot) []domain.Record {
	return sectionRows(p.sections(t.ID, p.index.of(s)[t.ID], s))
}

// sectionAt is the section that row at is in.
func sectionAt(sections []hubSection, at int) (hubSection, bool) {
	for _, sec := range sections {
		if at < len(sec.rows) {
			return sec, true
		}
		at -= len(sec.rows)
	}
	return hubSection{}, false
}

func (p *Page) toggleHubSectionExpand(t domain.Record, s page.Snapshot) []page.Effect {
	group := 2
	if sec, ok := sectionAt(p.sections(t.ID, p.index.of(s)[t.ID], s), p.hubIdx); ok {
		group = sec.group
	}
	p.hubExpandedSec[group] = !p.hubExpandedSec[group]
	names := []string{"Lanes & Runs", "Agent Panes", "Artifacts & Questions", "Agent Thread", "Needs You"}
	state := "expanded (showing all)"
	if !p.hubExpandedSec[group] {
		state = "collapsed (preview)"
	}
	return []page.Effect{page.Status{Text: names[group] + " " + state}}
}

// focusHubRow moves the focus to a row of the open tab.
func (p *Page) focusHubRow(i int) { p.hubIdx, p.hubAt = i, domain.Ref{} }

// followHubRow keeps the focus on the same record when rows appear, go or change places.
func (p *Page) followHubRow(rows []domain.Record, s page.Snapshot) {
	if p.hubFocused(s) && !p.hubAt.IsZero() {
		if i := slices.IndexFunc(rows, func(r domain.Record) bool { return r.Ref() == p.hubAt }); i >= 0 {
			p.hubIdx = i
		}
	}
	p.hubIdx, p.hubAt = clamp(p.hubIdx, len(rows)), domain.Ref{}
	if len(rows) > 0 {
		p.hubAt = rows[p.hubIdx].Ref()
	}
}
