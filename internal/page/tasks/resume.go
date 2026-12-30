package tasks

import (
	"encoding/json"
	"maps"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// keptEdit is a text that was being written.
type keptEdit struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Caret   int    `json:"caret"`
	Created bool   `json:"created,omitempty"`
}

// keptBoard is the outline, which the page and the modal share.
type keptBoard struct {
	Task      string    `json:"task,omitempty"`
	At        int       `json:"at,omitempty"`
	Collapsed []string  `json:"collapsed,omitempty"`
	Edit      *keptEdit `json:"edit,omitempty"`
}

type keptActive struct {
	Held    string               `json:"held,omitempty"`
	Created map[string]bool      `json:"created,omitempty"`
	Seen    map[string]time.Time `json:"seen,omitempty"`
}

type keptHub struct {
	Focus     bool                `json:"focus,omitempty"`
	Drawer    bool                `json:"drawer,omitempty"`
	Tab       string              `json:"tab,omitempty"`
	At        int                 `json:"at,omitempty"`
	Row       domain.Ref          `json:"row"`
	Search    string              `json:"search,omitempty"`
	Sections  []bool              `json:"sections,omitempty"`
	Kinds     map[string]bool     `json:"kinds,omitempty"`
	Expanded  []domain.Ref        `json:"expanded,omitempty"`
	Scrolls   map[string]int      `json:"scrolls,omitempty"`
	BodyOf    string              `json:"bodyOf,omitempty"`
	BodyTop   int                 `json:"bodyTop,omitempty"`
	Drafts    map[string]string   `json:"drafts,omitempty"`
	Targets   map[string]string   `json:"targets,omitempty"`
	Writing   *keptEdit           `json:"writing,omitempty"`
	History   []string            `json:"history,omitempty"`
	Panes     map[string][]string `json:"panes,omitempty"`
	Turns     map[string]int      `json:"turns,omitempty"`
	Artifacts map[string]string   `json:"artifacts,omitempty"`
	Grouping  string              `json:"grouping,omitempty"`
	Tags      map[string]string   `json:"tags,omitempty"`
	Pages     map[string]int      `json:"pages,omitempty"`
}

type keptDock struct {
	Focus     bool `json:"focus,omitempty"`
	Collapsed bool `json:"collapsed,omitempty"`
	At        int  `json:"at,omitempty"`
	Top       int  `json:"top,omitempty"`
}

type kept struct {
	Board      keptBoard  `json:"board"`
	Top        int        `json:"top,omitempty"`
	ActiveList string     `json:"activeList,omitempty"`
	ListsFocus bool       `json:"listsFocus,omitempty"`
	View       string     `json:"view,omitempty"`
	TodayOnly  bool       `json:"todayOnly,omitempty"`
	TodayDate  string     `json:"todayDate,omitempty"`
	TodayView  string     `json:"todayView,omitempty"`
	Revealed   string     `json:"revealed,omitempty"`
	Active     keptActive `json:"active"`
	Hub        keptHub    `json:"hub"`
	Dock       keptDock   `json:"dock"`

	Screens keptScreens `json:"screens"`
}

func (b *board) keep(visible []domain.Record) keptBoard {
	k := keptBoard{At: b.taskIdx, Collapsed: slices.Sorted(maps.Keys(b.collapsed))}
	if len(visible) > 0 {
		k.Task = visible[b.at(len(visible))].ID
	}
	if b.editing {
		k.Edit = &keptEdit{ID: b.editID, Text: b.editBuf.text(), Caret: b.editBuf.caret(), Created: b.editCreated}
	}
	return k
}

func (b *board) fold(k keptBoard) {
	for _, id := range k.Collapsed {
		b.setCollapsed(id, true)
	}
}

// resume puts the cursor on its task, and goes on with the text that was being written.
func (b *board) resume(k keptBoard, visible, all []domain.Record) {
	b.taskIdx = max(0, k.At)
	b.selectByID(visible, k.Task)
	if k.Edit == nil {
		return
	}
	tk, ok := taskByID(all, k.Edit.ID)
	if !ok {
		return
	}
	b.openEditor(tk)
	b.editCreated = k.Edit.Created
	b.editBuf.set(k.Edit.Text)
	b.editBuf.moveTo(k.Edit.Caret)
}

func (o *outlineScroll) resume(top int) { o.state.TopLine = max(0, top) }

func (v *activeView) keep() keptActive {
	return keptActive{Held: v.heldID, Created: v.created, Seen: v.seen}
}

func (v *activeView) resume(k keptActive) { v.heldID, v.created, v.seen = k.Held, k.Created, k.Seen }

func (p *Page) Keep(s page.Snapshot) any {
	k := kept{Board: p.b.keep(p.visible(s)), Top: p.oScroll.topLine()}
	if p.modal {
		return k
	}
	k.ActiveList, k.ListsFocus = p.activeListID, p.listsFocus
	views := allTaskViews(p.listScopedAllTasks(s), p.index.of(s), s, p.active.picker(s))
	k.View = views[p.activeViewIndex(views)].id
	k.TodayOnly, k.TodayDate, k.TodayView, k.Revealed, k.Active = p.todayOnly, p.todayDate, p.todayView, p.revealedID, p.active.keep()
	k.Screens = p.screens.keep()
	k.Hub = keptHub{
		Focus: p.hubFocus, Drawer: p.drawerOpen, Tab: taskTabs[p.hubTab], At: p.hubIdx, Row: p.hubAt,
		Search: p.hubSearch.Text(), Sections: p.hubExpandedSec[:], Kinds: p.hubExpandedKind, Scrolls: p.hubScrolls,
		BodyOf: p.drawerTask, BodyTop: p.drawerTop, Drafts: p.hubDrafts, Targets: p.hubTargets, History: p.hubHistory,
		Panes: p.threadPanes, Turns: p.paneTurnIdx, Artifacts: p.artifactNoun, Grouping: p.laneGrouping,
		Tags: p.laneTagFilter, Pages: p.pages,
	}
	for ref, on := range p.expanded {
		if on {
			k.Hub.Expanded = append(k.Hub.Expanded, ref)
		}
	}
	if p.composing != "" {
		k.Hub.Writing = &keptEdit{ID: p.composing, Text: p.hubBuf.String(), Caret: p.hubBuf.Cursor()}
	}
	k.Dock = keptDock{Focus: p.dockFocus, Collapsed: p.dockCollapsed, At: p.dockIdx, Top: p.dockScroll}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.b.fold(k.Board)
	if !p.modal {
		p.activeListID, p.listsFocus = k.ActiveList, k.ListsFocus
		p.resumeHub(k.Hub, s)
		p.todayOnly, p.todayDate, p.todayView, p.revealedID = k.TodayOnly, k.TodayDate, k.TodayView, k.Revealed
		p.active.resume(k.Active)
		p.activeRevision++
		p.activeKey = activeStamp{}
		p.dockFocus, p.dockCollapsed, p.dockIdx, p.dockScroll = k.Dock.Focus, k.Dock.Collapsed, max(0, k.Dock.At), max(0, k.Dock.Top)
		views := allTaskViews(p.listScopedAllTasks(s), p.index.of(s), s, p.active.picker(s))
		p.view = max(0, slices.IndexFunc(views, func(v taskViewEntry) bool { return v.id == k.View }))
	}
	if p.twoScreens(s) {
		p.screens.resume(k.Screens)
		p.bringOn(k.Board.Task, s)
	}
	p.b.resume(k.Board, p.visible(s), allTasks(s))
	p.oScroll.resume(k.Top)
}

func (p *Page) resumeHub(k keptHub, s page.Snapshot) {
	p.hubFocus, p.drawerOpen, p.hubTab = k.Focus, k.Drawer, max(0, slices.Index(taskTabs, k.Tab))
	p.hubIdx, p.hubAt = max(0, k.At), k.Row
	p.hubSearch.Return(k.Search)
	copy(p.hubExpandedSec[:], k.Sections)
	p.drawerTask, p.drawerTop = k.BodyOf, max(0, k.BodyTop)
	p.hubHistory, p.laneGrouping = k.History, k.Grouping
	maps.Copy(p.hubExpandedKind, k.Kinds)
	maps.Copy(p.hubScrolls, k.Scrolls)
	maps.Copy(p.hubDrafts, k.Drafts)
	maps.Copy(p.hubTargets, k.Targets)
	maps.Copy(p.threadPanes, k.Panes)
	maps.Copy(p.paneTurnIdx, k.Turns)
	maps.Copy(p.artifactNoun, k.Artifacts)
	maps.Copy(p.laneTagFilter, k.Tags)
	maps.Copy(p.pages, k.Pages)
	for _, ref := range k.Expanded {
		p.expanded[ref] = true
	}
	if k.Writing == nil {
		return
	}
	p.hubDrafts[k.Writing.ID] = k.Writing.Text // it is there again when its task is opened
	if _, ok := taskByID(allTasks(s), k.Writing.ID); ok {
		p.composing = k.Writing.ID
		p.hubBuf.Set(k.Writing.Text)
		p.hubBuf.SetCursor(k.Writing.Caret)
	}
}
