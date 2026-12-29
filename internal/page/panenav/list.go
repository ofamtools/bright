// Package panenav provides the shared nested left-rail pane list and tabbed Focus stage
// chrome used by both the Agents and By Pane pages.
package panenav

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// State describes a pane's live attention state.
type State int

const (
	StateNeedsYou State = iota
	StateWorking
	StateIdle
	StateClosed
)

// Section identifies a group in the nested left navigation rail.
type Section int

const (
	SecNeedsYou Section = iota
	SecWorking
	SecPanes
	SecClosed
	SecPages
)

// Item is one selectable row in the nested left rail: either a pane or an EVERYWHERE page jump.
type Item struct {
	Key      string
	Section  Section
	PaneID   string
	PageID   string
	PageKey  string
	Record   domain.Record
	Title    string
	Project  string
	Color    vt.Color
	Assigned bool
	State    State
	Open     bool
	Need     string
	At       time.Time
}

// IsPage reports whether this row jumps to another Bright page.
func (it Item) IsPage() bool { return it.PageID != "" }

// Options configures which panes and sections are included in the nested rail.
type Options struct {
	TaskFilter    string
	IncludeClosed bool
	IncludePages  bool
	StablePanes   bool
	ClosedLimit   int
	CurrentPageID string
}

// List is the built snapshot of nested rail rows and section totals.
type List struct {
	Items         []Item
	OpenCount     int
	Filters       []string
	SectionCounts map[Section]int
}

// RowOfKey finds the item index matching key, or -1.
func (l List) RowOfKey(key string) int {
	if key == "" {
		return -1
	}
	return slices.IndexFunc(l.Items, func(it Item) bool { return it.Key == key })
}

// RowOfPane finds the first item index for paneID (preferring the stable PANES section), or -1.
func (l List) RowOfPane(paneID string) int {
	if paneID == "" {
		return -1
	}
	if i := slices.IndexFunc(l.Items, func(it Item) bool { return it.Section == SecPanes && it.PaneID == paneID }); i >= 0 {
		return i
	}
	return slices.IndexFunc(l.Items, func(it Item) bool { return it.PaneID == paneID })
}

// PaneItem returns the first pane item for paneID.
func (l List) PaneItem(paneID string) (Item, bool) {
	if i := l.RowOfPane(paneID); i >= 0 {
		return l.Items[i], true
	}
	return Item{}, false
}

// SectionName returns the display heading for a rail section.
func SectionName(sec Section, stablePanes bool) string {
	switch sec {
	case SecNeedsYou:
		return "NEEDS YOU"
	case SecWorking:
		return "WORKING"
	case SecPanes:
		if stablePanes {
			return "PANES"
		}
		return "IDLE"
	case SecClosed:
		return "CLOSED"
	case SecPages:
		return "EVERYWHERE"
	}
	return ""
}

// StateLabel returns the human-readable status label for a pane state.
func StateLabel(st State) string {
	switch st {
	case StateNeedsYou:
		return "NEEDS YOU"
	case StateWorking:
		return "LIVE"
	case StateIdle:
		return "IDLE"
	default:
		return "CLOSED"
	}
}

// StateMark returns the status glyph and palette color for a pane state.
func StateMark(st State, pal render.Palette) (string, vt.Color) {
	switch st {
	case StateNeedsYou:
		return "?", pal.Orange
	case StateWorking:
		return "●", pal.Emerald
	case StateIdle:
		return "○", pal.Slate
	default:
		return "·", pal.Zinc
	}
}

// Build constructs the grouped nested rail rows from the current Snapshot.
func Build(s page.Snapshot, opts Options, pal render.Palette) List {
	out := List{SectionCounts: map[Section]int{}}
	if s == nil {
		return out
	}
	closedLimit := opts.ClosedLimit
	if closedLimit <= 0 {
		closedLimit = 12
	}

	asksByPane := map[string]int{}
	for rec := range page.Asks(s) {
		if !domain.NeedsAnswer(rec) {
			continue
		}
		if pid := strings.TrimSpace(rec.StringProp("paneId")); pid != "" {
			asksByPane[pid]++
		}
	}

	activeOnly := page.NewActivePanes(s)
	_, scoped := page.ActiveScope(s)
	searchText := strings.TrimSpace(s.Search())

	if opts.IncludeClosed {
		out.Filters = append(out.Filters, "[all]")
	} else {
		out.Filters = append(out.Filters, "[live]")
	}
	if activeOnly.Only() {
		out.Filters = append(out.Filters, "[active]")
	}
	if opts.TaskFilter != "" {
		title := cmp.Or(s.TaskTitle(opts.TaskFilter), opts.TaskFilter)
		out.Filters = append(out.Filters, "[task:"+title+"]")
	}
	if searchText != "" {
		out.Filters = append(out.Filters, "[/"+searchText+"]")
	}

	var openItems []Item
	seen := map[string]bool{}
	for _, wp := range s.Workspace(opts.TaskFilter) {
		rec := wp.Record
		if rec.ID == "" || rec.BoolProp("archived") || rec.BoolProp("pendingArchive") {
			continue
		}
		if scoped && !page.ScopeMatches(s, rec) {
			continue
		}
		seen[rec.ID] = true
		open := rec.StringProp("runStatus") != "exited"
		if !open && !opts.IncludeClosed {
			continue
		}
		item := makePaneItem(s, rec, wp, asksByPane[rec.ID], pal)
		if activeOnly.Only() && item.State != StateNeedsYou && !activeOnly.Shows(rec) {
			continue
		}
		if searchText != "" && !matchesSearch(item, searchText) {
			continue
		}
		if open {
			openItems = append(openItems, item)
		}
	}

	var closedItems []Item
	if opts.IncludeClosed {
		for rec := range s.Records("pane") {
			if seen[rec.ID] || rec.BoolProp("archived") || rec.BoolProp("pendingArchive") {
				continue
			}
			if scoped && !page.ScopeMatches(s, rec) {
				continue
			}
			item := makePaneItem(s, rec, page.Pane{Record: rec}, asksByPane[rec.ID], pal)
			item.Open = false
			item.State = StateClosed
			if searchText != "" && !matchesSearch(item, searchText) {
				continue
			}
			closedItems = append(closedItems, item)
		}
		slices.SortStableFunc(closedItems, func(a, b Item) int {
			return b.At.Compare(a.At)
		})
		if len(closedItems) > closedLimit {
			closedItems = closedItems[:closedLimit]
		}
	}

	out.OpenCount = len(openItems)

	var needs, working, stable, idle []Item
	for _, it := range openItems {
		switch it.State {
		case StateNeedsYou:
			cp := it
			cp.Section = SecNeedsYou
			cp.Key = "needs:" + it.PaneID
			needs = append(needs, cp)
		case StateWorking:
			cp := it
			cp.Section = SecWorking
			cp.Key = "working:" + it.PaneID
			working = append(working, cp)
		default:
			cp := it
			cp.Section = SecPanes
			cp.Key = "panes:" + it.PaneID
			idle = append(idle, cp)
		}
		if opts.StablePanes {
			cp := it
			cp.Section = SecPanes
			cp.Key = "panes:" + it.PaneID
			stable = append(stable, cp)
		}
	}

	newestFirst := func(a, b Item) int { return b.At.Compare(a.At) }
	oldestFirst := func(a, b Item) int {
		if !a.Record.CreatedAt.IsZero() && !b.Record.CreatedAt.IsZero() {
			if d := a.Record.CreatedAt.Compare(b.Record.CreatedAt); d != 0 {
				return d
			}
		}
		return cmp.Compare(a.PaneID, b.PaneID)
	}
	slices.SortStableFunc(needs, newestFirst)
	slices.SortStableFunc(working, newestFirst)
	if opts.StablePanes {
		slices.SortStableFunc(stable, oldestFirst)
	} else {
		slices.SortStableFunc(idle, newestFirst)
	}

	out.Items = append(out.Items, needs...)
	out.Items = append(out.Items, working...)
	if opts.StablePanes {
		out.Items = append(out.Items, stable...)
		out.SectionCounts[SecPanes] = len(stable)
	} else {
		out.Items = append(out.Items, idle...)
		out.SectionCounts[SecPanes] = len(idle)
	}
	out.SectionCounts[SecNeedsYou] = len(needs)
	out.SectionCounts[SecWorking] = len(working)

	for i := range closedItems {
		closedItems[i].Section = SecClosed
		closedItems[i].Key = "closed:" + closedItems[i].PaneID
	}
	out.Items = append(out.Items, closedItems...)
	out.SectionCounts[SecClosed] = len(closedItems)

	if opts.IncludePages {
		pages := buildPageItems(s, opts.CurrentPageID, pal)
		out.Items = append(out.Items, pages...)
		out.SectionCounts[SecPages] = len(pages)
	}
	return out
}

func makePaneItem(s page.Snapshot, rec domain.Record, wp page.Pane, askCount int, pal render.Palette) Item {
	mark := s.ProjectMark(rec)
	col := pal.NoProject
	if mark.Assigned {
		col = mark.Color
	}
	open := rec.StringProp("runStatus") != "exited"
	waiting := max(wp.Waiting.Count, rec.IntProp("waitingMessages"))
	st := StateIdle
	need := ""
	switch {
	case !open:
		st = StateClosed
	case rec.StringProp("runStatus") == "needs_input" && !domain.IsShellHarness(rec.StringProp("harness")):
		st, need = StateNeedsYou, "waits"
	case rec.StringProp("runStatus") == "running":
		st = StateWorking
	}
	if open && askCount > 0 {
		st, need = StateNeedsYou, fmt.Sprintf("%d dec", askCount)
	} else if open && waiting > 0 {
		st, need = StateNeedsYou, fmt.Sprintf("%d msg", waiting)
	}
	at := rec.UpdatedAt
	if lt := page.PaneLatestTurn(s, rec.ID); lt.After(at) {
		at = lt
	}
	if at.IsZero() {
		at = rec.CreatedAt
	}
	title := strings.TrimSpace(rec.Title())
	if title == "" {
		title = cmp.Or(strings.TrimSpace(rec.StringProp("harness")), rec.ID)
	}
	return Item{
		PaneID:   rec.ID,
		Record:   rec,
		Title:    title,
		Project:  mark.Title,
		Color:    col,
		Assigned: mark.Assigned,
		State:    st,
		Open:     open,
		Need:     need,
		At:       at,
	}
}

func matchesSearch(it Item, q string) bool {
	ql := strings.ToLower(q)
	return strings.Contains(strings.ToLower(it.Title), ql) ||
		strings.Contains(strings.ToLower(it.Project), ql) ||
		strings.Contains(strings.ToLower(it.Record.StringProp("harness")), ql) ||
		strings.Contains(strings.ToLower(it.Need), ql)
}

func buildPageItems(s page.Snapshot, currentPageID string, pal render.Palette) []Item {
	type targetMeta struct {
		id, label, key string
	}
	byLabel := map[string]string{}
	if dir, ok := s.(page.PageDirectory); ok {
		for _, pt := range dir.PageTargets() {
			if !pt.Custom {
				byLabel[strings.ToLower(pt.Label)] = pt.ID
			}
		}
	}
	var out []Item
	seen := map[string]bool{}
	for key, title := range s.Pages() {
		id := byLabel[strings.ToLower(title)]
		if id == "" {
			id = inferBuiltinPageID(title)
		}
		if id == "" || id == currentPageID || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, Item{
			Key:     "page:" + id,
			Section: SecPages,
			PageID:  id,
			PageKey: key,
			Title:   title,
			Color:   pal.Muted,
		})
	}
	return out
}

func inferBuiltinPageID(title string) string {
	switch strings.ToLower(strings.TrimSpace(title)) {
	case "focus":
		return "focus"
	case "by pane":
		return "bypane"
	case "agents":
		return "agents"
	case "tasks":
		return "tasks"
	case "today":
		return "today"
	case "feed":
		return "feed"
	case "decisions":
		return "questions"
	case "data":
		return "data"
	case "work":
		return "coordination"
	case "pipelines":
		return "pipelines"
	case "checklists":
		return "checklists"
	case "config":
		return "config"
	}
	return ""
}
