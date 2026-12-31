package tasks

import (
	"maps"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/tasks/lists"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

// Each projection keeps only its last result. Read the returned slices as immutable.
type projection[K comparable, V any] struct {
	valid bool
	key   K
	value V
}

func (m *projection[K, V]) read(key K, build func() V) V {
	if !m.valid || m.key != key {
		m.value = build()
		m.valid, m.key = true, key
	}
	return m.value
}

// taskStamp is about the records that the page reads, except the turns.
type taskStamp struct {
	records                int64
	settings, search, mode string
}

// taskReads sums up what the page reads. The hub shows every noun that is linked to a task, so all
// count but the few that never show and are written all the time.
type taskReads struct {
	nouns    page.EveryNounBut
	settings page.SettingsRead
}

// Turns have a version of their own, see hubMemo.of, and so have settings.
var neverOnATask = []string{"turn", "setting", "step", "step_signal"}

var settingsUsed = []string{"ui.tasks_*", "ui.today_*", "ui.scope_*", "ui.project_*", "ui.dot_*", "ui.filter_*", "ui.readline_*",
	"ui.panes_active_*", "ui.artifacts_by_kind", "ui.custom_tag_views", "ui.ref_pills", "ui.attachment_pills", "ui.collapse_dispatched_subtasks",
	domain.CodeFileInArtifactsSetting, domain.ThreadCardSummarySetting, domain.CardPaneSnapshotSetting, domain.ScrollPastEndSetting,
	"scope.active", "project.active"}

func (r *taskReads) stamp(s page.Snapshot) taskStamp {
	search, mode := s.Search(), ""
	if search != "" {
		mode = s.FilterMode("*").ID
	}
	return taskStamp{records: r.nouns.Version(s, neverOnATask...), settings: r.settings.Stamp(s, settingsUsed...), search: search, mode: mode}
}

// The modal and page share folds and held tasks, even when just one receives a key.
func (b *board) revision() uint64    { return b.changed }
func (m *hubMemo) generation() int64 { return m.gen }
func (m *hubMemo) rowsShown() int64  { return m.rows }

type outlineStamp struct {
	data                                         taskStamp
	hub                                          int64
	board, active                                uint64
	list, edit, reveal, date, today, todayView   string
	opened, whole, done                          string
	view                                         int
	window                                       time.Duration
	strict, scoped, todayOnly, editing           bool
	folding, doneBottom, subtasks, custom, scope bool
}

func (p *Page) outlineStamp(s page.Snapshot) outlineStamp {
	if !p.modal && p.view != 0 {
		p.index.of(s)
	}
	return outlineStamp{
		data: p.index.stamp(s), hub: p.index.rowsShown(), board: p.b.revision(), active: p.activeRevision,
		list: p.activeListID, scoped: p.modalScoped, edit: p.b.editingID(), editing: p.b.isEditing(),
		reveal: p.revealedID, date: todayISO(s), today: p.todayDate, todayOnly: p.todayOnly, todayView: p.activeTodayView(s),
		opened: p.screens.openedID(), whole: p.screens.wholeUnder(), done: p.screens.doneShown(),
		view: p.view, strict: activeStrict(s), window: activeDoneWindow(s),
		folding: p.outlineFolding(s), doneBottom: tasksDoneBottomEnabled(s),
		subtasks: s.Flag(domain.IncludeSubtasksSetting, true), custom: s.Flag("ui.custom_tag_views", true), scope: s.Flag("ui.scope_enabled", true),
	}
}

// Search updates the visible rows and folding together on publication.
func (k taskStamp) searching() bool { return k.search != "" }

func (p *Page) outlineFolding(s page.Snapshot) bool {
	if projectionHost(s) != nil {
		return !p.index.stamp(s).searching() && s.Flag("ui.tasks_tree_folding", true)
	}
	return p.foldingEnabled(s)
}

type taskHeading struct {
	all    []domain.Record
	views  []taskViewEntry
	counts []int
	today  int
	tabs   map[string]int
}

func (p *Page) heading(s page.Snapshot, idx map[string]hubGroups) taskHeading {
	return p.headings.read(p.outlineStamp(s), func() taskHeading {
		all := p.listScopedAllTasks(s)
		views := allTaskViews(all, idx, s, p.active.picker(s))
		h := taskHeading{all: all, views: views, counts: make([]int, len(views))}
		for i, v := range views {
			h.counts[i] = p.countOnScreen(v.tasks, i, s)
		}
		day := todayISO(s)
		var rows []domain.Record
		if p.todayOnly {
			if p.todayDate != "" {
				day = p.todayDate
			}
			rows = p.todayRows(s, day)
			h.tabs = make(map[string]int)
			for _, id := range domain.TodayViews() {
				subset := rows
				if id != p.activeTodayView(s) {
					subset = p.todayRowsFor(s, day, id)
				}
				h.tabs[id] = p.countOnScreen(subset, p.view, s)
			}
		} else {
			rows = p.todayRowsFor(s, day, domain.TodayViewAssigned)
		}
		h.today = p.countOnScreen(rows, p.activeViewIndex(views), s)
		return h
	})
}

type layoutStamp struct {
	dots                              int
	liveDot                           bool
	count                             int
	first                             *domain.Record
	size                              value.Size
	cur                               int
	pal                               render.Palette
	settings                          outlineSettings
	pins                              int
	hub                               int64
	notes                             uint64
	covered, split, lanes, markdown   bool
	inline, minimal, comments, gutter bool
}

// Compare only the session's pager and expansion choices, never the grouped records.
type hubFilters struct {
	pages, turns map[string]int
	kinds        map[string]bool
	panes        []string
	gen          uint64
}

func (f *hubFilters) revision(pages map[string]int, kinds map[string]bool, panes []string, turns map[string]int) uint64 {
	if !maps.Equal(f.pages, pages) || !maps.Equal(f.kinds, kinds) || !maps.Equal(f.turns, turns) || !slices.Equal(f.panes, panes) {
		f.pages, f.kinds, f.turns, f.panes = maps.Clone(pages), maps.Clone(kinds), maps.Clone(turns), slices.Clone(panes)
		f.gen++
	}
	return f.gen
}

type hubStamp struct {
	gen                                     int64
	tab, pageSize                           int
	task, search, mode, grouping, tag, noun string
	filters                                 uint64
	expanded                                [5]bool
	classic, byKind, cards                  bool
	reply                                   domain.Ref
}

func (p *Page) hubStamp(taskID string, s page.Snapshot) hubStamp {
	k := hubStamp{gen: p.index.generation(), task: taskID, tab: p.hubTab, search: p.hubSearchText(), expanded: p.hubExpandedSec,
		grouping: p.laneGrouping, tag: p.laneTagFilter[taskID], noun: p.artifactNoun[taskID],
		classic: classicHub(s), byKind: artifactsByKind(s), cards: threadCardsEnabled(s), pageSize: pageSize(s)}
	if k.search != "" {
		k.mode = s.FilterMode(p.hubFilterTargetKind()).ID
	}
	// Include transient page changes too (jump-to-record probes more than one page).
	k.filters = p.filters.revision(p.pages, p.hubExpandedKind, p.threadPanes[taskID], p.paneTurnIdx)
	if p.hubTab == threadTab {
		if ref, ok := s.Replying(); ok {
			k.reply = ref
		}
	}
	return k
}

func (p *Page) listsEntries(s page.Snapshot) []lists.Entry {
	return p.sidebar.read(p.index.stamp(s), func() []lists.Entry { return lists.BuildEntries(s) })
}

type activeStamp struct {
	data                             taskStamp
	focus                            string
	covered, watching, strict, scope bool
	window                           time.Duration
}

type threadPage struct {
	open  hubPage
	cards map[domain.Ref]threadCard
}

type rowSet struct {
	first *domain.Record
	count int
	gen   int64
}

func (m *hubMemo) rowsKey(rows []domain.Record) rowSet {
	k := rowSet{count: len(rows), gen: m.gen}
	if len(rows) > 0 {
		k.first = &rows[0]
	}
	return k
}
