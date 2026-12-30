package tasks

import (
	"cmp"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// needsGroup is the group of the rows that wait for the owner. The groups before it are
// those of hubGroups.
const needsGroup = 4

// hubSection is one list of the open tab: some rows of a group (or one artifact/question
// kind, or one dual-parent lane group), out of total, with its own optional independent pager.
type hubSection struct {
	group     int
	kind      string
	laneGroup domain.LaneParentGroup
	hasGroup  bool
	rows      []domain.Record
	total     int
	paged     hubPage
	hasPager  bool
}

type kindGroup struct {
	kind string
	rows []domain.Record
}

func classicHub(s page.Snapshot) bool      { return settingText(s, "ui.tasks_hub_style") == "classic" }
func artifactsByKind(s page.Snapshot) bool { return s.Flag("ui.artifacts_by_kind", true) }

// splitArtifactsByKind partitions artifact/question records by Kind, keeping first-seen
// kind order and omitting any kind that has zero records.
func splitArtifactsByKind(rows []domain.Record) []kindGroup {
	var out []kindGroup
	for _, rec := range rows {
		i := slices.IndexFunc(out, func(g kindGroup) bool { return g.kind == artifactKind(rec) })
		if i < 0 {
			i = len(out)
			out = append(out, kindGroup{kind: artifactKind(rec)})
		}
		out[i].rows = append(out[i].rows, rec)
	}
	return out
}

// artifactKind is the heading that an artifact is under: its noun, but a line that was read
// off a terminal is no question of the owner.
func artifactKind(rec domain.Record) string {
	if page.IsAsk(rec.Kind) {
		return domain.AskKind(rec)
	}
	return rec.Kind
}

// needsOwner reports whether a record waits for the owner to answer, look or decide.
// Interactive shell panes and shell command turns never count as waiting for the owner.
func needsOwner(r domain.Record) bool {
	switch r.Kind {
	case "question", "decision":
		return domain.NeedsAnswer(r)
	case "lane", "run":
		return domain.LaneStateOf(r).Attention()
	case "pane":
		return !domain.IsShellHarness(r.StringProp("harness")) && r.BoolProp("alive") && r.StringProp("runStatus") == "needs_input"
	case "turn":
		return !domain.IsShellHarness(r.StringProp("harness")) && r.BoolProp("unread")
	case "comment":
		return r.BoolProp("unread")
	}
	return false
}

func (p *Page) filterHubRecords(rows []domain.Record, targetKind string, s page.Snapshot) []domain.Record {
	matcher := p.hubSearchMatcher(s, targetKind)
	if matcher.IsEmpty() {
		return rows
	}
	out := make([]domain.Record, 0, len(rows))
	for _, r := range rows {
		if p.hubRecordMatches(r, matcher, s) {
			out = append(out, r)
		}
	}
	return out
}

func (p *Page) hubRecordMatches(r domain.Record, matcher domain.FilterMatcher, s page.Snapshot) bool {
	if matcher.IsEmpty() {
		return true
	}
	if _, ok := matcher.MatchRecord(r, "title"); ok {
		return true
	}
	if pid := r.StringProp("paneId"); pid != "" {
		if _, ok := matcher.MatchText(s.PaneTitle(pid)); ok {
			return true
		}
	}
	return false
}

// sections is what the open tab lists of a task. Drawing, focus and scrolling all use it, so
// a row is at the same index everywhere.
func (p *Page) sections(taskID string, groups hubGroups, s page.Snapshot) []hubSection {
	return p.hubSections.read(p.hubStamp(taskID, s), func() []hubSection {
		return p.buildSections(taskID, groups, s)
	})
}

func (p *Page) buildSections(taskID string, groups hubGroups, s page.Snapshot) []hubSection {
	if p.hubTab != 0 {
		i := p.hubTab - 1
		rows := groups[i]
		if p.hubTab == 1 && !classicHub(s) {
			return p.laneSections(taskID, groups, s)
		} else if p.hubTab == artifactTab && artifactsByKind(s) {
			return p.artifactSections(taskID, p.filterHubRecords(rows, "", s), s)
		} else if p.hubTab == threadTab && threadCardsEnabled(s) {
			pg, _ := p.threadCardPage(taskID, rows, s)
			return []hubSection{{group: i, rows: pg.rows(), total: len(groups[i]), paged: pg, hasPager: pg.count() > 1}}
		} else if p.hasPages() {
			pg := p.openPage(taskID, rows, s)
			return []hubSection{{group: i, rows: pg.rows(), total: len(groups[i]), paged: pg, hasPager: pg.count() > 1}}
		} else {
			rows = p.filterHubRecords(rows, p.hubFilterTargetKind(), s)
		}
		return []hubSection{{group: i, rows: rows, total: len(groups[i])}}
	}
	var out []hubSection
	classic := classicHub(s)
	if !classic {
		var needs []domain.Record
		for _, i := range []int{2, 0, 1, 3} { // questions, lanes and runs, panes, threads
			needs = append(needs, waiting(p.filterHubRecords(groups[i], "", s))...)
		}
		if len(needs) > 0 {
			out = append(out, p.preview(needsGroup, needs))
		}
	}
	for i, rows := range groups {
		rows = p.filterHubRecords(rows, "", s)
		if !classic {
			had := len(rows)
			rows = slices.DeleteFunc(slices.Clone(rows), needsOwner)
			if had > 0 && len(rows) == 0 {
				continue // all of them are under NEEDS YOU
			}
			latestFirst(i, rows)
		} else if i == 2 && len(rows) > 1 {
			rows = slices.Clone(rows)
			slices.SortStableFunc(rows, func(a, b domain.Record) int {
				return cmp.Compare(artifactTier(a), artifactTier(b))
			})
		}
		if i == 2 && artifactsByKind(s) {
			if len(rows) == 0 {
				out = append(out, hubSection{group: 2})
				continue
			}
			for _, kg := range splitArtifactsByKind(rows) {
				out = append(out, p.previewKind(taskID, kg.kind, kg.rows, s))
			}
			continue
		}
		out = append(out, p.preview(i, rows))
	}
	return out
}

// artifactSections returns one section per present artifact/question kind on the Artifacts
// tab, each with its own independent pager, hiding any kind with 0 items.
func (p *Page) artifactSections(taskID string, rows []domain.Record, s page.Snapshot) []hubSection {
	if noun := p.artifactNoun[taskID]; noun != "" {
		kept := slices.DeleteFunc(slices.Clone(rows), func(rec domain.Record) bool { return artifactKind(rec) != noun })
		pg := newHubPage(kept, p.pages[p.kindPageKey(taskID, artifactTab, noun)], pageSize(s), false)
		return []hubSection{{group: artifactTab - 1, kind: noun, rows: pg.rows(), total: len(kept), paged: pg, hasPager: pg.count() > 1}}
	}
	kgs := splitArtifactsByKind(rows)
	if len(kgs) == 0 {
		return []hubSection{{group: artifactTab - 1}}
	}
	out := make([]hubSection, 0, len(kgs))
	for _, kg := range kgs {
		pg := newHubPage(kg.rows, p.pages[p.kindPageKey(taskID, artifactTab, kg.kind)], pageSize(s), false)
		out = append(out, hubSection{
			group:    artifactTab - 1,
			kind:     kg.kind,
			rows:     pg.rows(),
			total:    len(kg.rows),
			paged:    pg,
			hasPager: pg.count() > 1,
		})
	}
	return out
}

// previewKind builds one per-kind section on Overview with its own independent pager when
// collapsed, or all rows when expanded via E.
func (p *Page) previewKind(taskID, kind string, rows []domain.Record, s page.Snapshot) hubSection {
	if p.hubExpandedKind[kind] {
		pg := newHubPage(rows, 0, 0, false)
		return hubSection{group: 2, kind: kind, rows: pg.rows(), total: len(rows), paged: pg}
	}
	limit := 4
	if ps := pageSize(s); ps > 0 && ps < limit {
		limit = ps
	}
	pg := newHubPage(rows, p.pages[p.kindPageKey(taskID, 0, kind)], limit, false)
	return hubSection{
		group:    2,
		kind:     kind,
		rows:     pg.rows(),
		total:    len(rows),
		paged:    pg,
		hasPager: pg.count() > 1,
	}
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
		slices.SortStableFunc(rows, func(a, b domain.Record) int {
			if c := cmp.Compare(artifactTier(a), artifactTier(b)); c != 0 {
				return c
			}
			return b.UpdatedAt.Compare(a.UpdatedAt)
		})
	}
}

// artifactTier orders pinned artifacts first, then starred artifacts, then remaining items.
func artifactTier(r domain.Record) int {
	if r.BoolProp("pinned") {
		return 0
	}
	if r.BoolProp("starred") {
		return 1
	}
	return 2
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
	sec, _, ok := sectionAtWithStart(sections, at)
	return sec, ok
}

// sectionAtWithStart returns the section containing row at and its starting row index.
func sectionAtWithStart(sections []hubSection, at int) (hubSection, int, bool) {
	start := 0
	for _, sec := range sections {
		if at < start+len(sec.rows) {
			return sec, start, true
		}
		start += len(sec.rows)
	}
	return hubSection{}, 0, false
}

func (p *Page) toggleHubSectionExpand(t domain.Record, s page.Snapshot) []page.Effect {
	group := 2
	kind := ""
	if sec, ok := sectionAt(p.sections(t.ID, p.index.of(s)[t.ID], s), p.hubIdx); ok {
		group = sec.group
		kind = sec.kind
	}
	if kind != "" && p.hubTab == 0 {
		if p.hubExpandedKind == nil {
			p.hubExpandedKind = map[string]bool{}
		}
		p.hubExpandedKind[kind] = !p.hubExpandedKind[kind]
		state := "expanded (showing all)"
		if !p.hubExpandedKind[kind] {
			state = "collapsed (preview)"
		}
		return []page.Effect{page.Status{Text: nounPlural(kind, s) + " " + state}}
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
		if !(p.hubIdx >= 0 && p.hubIdx < len(rows) && rows[p.hubIdx].Ref() == p.hubAt) {
			if i := slices.IndexFunc(rows, func(r domain.Record) bool { return r.Ref() == p.hubAt }); i >= 0 {
				p.hubIdx = i
			}
		}
	}
	p.hubIdx, p.hubAt = clamp(p.hubIdx, len(rows)), domain.Ref{}
	if len(rows) > 0 {
		p.hubAt = rows[p.hubIdx].Ref()
	}
}
