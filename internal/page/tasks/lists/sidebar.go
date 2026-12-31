// Package lists builds and formats the toggleable Lists sidebar model for the Tasks page.
// All structs here are pure methodless value DTOs so strict encapsulation stays clean.
package lists

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const (
	// SettingSidebar is the opt-out setting controlling visibility of the Lists sidebar rail.
	SettingSidebar = "ui.tasks_lists_sidebar"

	minBodyWidthForSidebar = 62
	minRailWidth           = 20
	maxRailWidth           = 26
)

// Entry is a pure display DTO for one checklist row in the Tasks Lists sidebar.
type Entry struct {
	Record     domain.Record
	ID         string
	Title      string
	Icon       string
	Color      string
	Pinned     bool
	IsDefault  bool
	Starred    bool
	OpenCount  int
	TotalCount int
}

// SidebarEnabled reports whether the Lists sidebar setting is enabled (default true).
func SidebarEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag(SettingSidebar, true)
}

// RailWidth returns the horizontal width of the Lists sidebar rail for bodyW, or 0 when
// the terminal is too narrow to fit both the rail and a comfortable task outliner.
func RailWidth(bodyW int) int {
	if bodyW < minBodyWidthForSidebar {
		return 0
	}
	return min(maxRailWidth, max(minRailWidth, bodyW/5))
}

// TitleOf returns the human-readable title of a checklist record.
func TitleOf(cl domain.Record) string {
	if t := strings.TrimSpace(cl.StringProp("title")); t != "" {
		return t
	}
	if cl.ID == domain.DefaultTasksChecklistID || cl.BoolProp("isDefault") {
		return "Tasks"
	}
	return "Untitled list"
}

// IconOf returns the display icon for a checklist record.
func IconOf(cl domain.Record) string {
	if ic := strings.TrimSpace(cl.StringProp("icon")); ic != "" {
		return ic
	}
	return "☑"
}

// ColorOf returns the semantic accent color token for a checklist record.
func ColorOf(cl domain.Record) string {
	if col := strings.TrimSpace(cl.StringProp("color")); col != "" {
		return col
	}
	if cl.ID == domain.DefaultTasksChecklistID || cl.BoolProp("isDefault") {
		return "cyan"
	}
	return "emerald"
}

// FormatStatesCSV formats a checklist's states as a comma-separated list of names for editing.
func FormatStatesCSV(cl domain.Record) string {
	return strings.Join(domain.ListStateNames(domain.ChecklistStates(cl, true)), ", ")
}

// BuildEntries collects all non-archived checklists in sidebar display order (default Tasks
// list pinned first, then user-pinned lists, then unpinned custom lists) along with open and
// total task counts per list.
func BuildEntries(s page.Snapshot) []Entry {
	if s == nil {
		return nil
	}
	raw := s.Find("checklist", "")
	if len(raw) == 0 {
		raw = slices.Collect(s.Records("checklist"))
	}
	if len(raw) == 0 {
		return nil
	}

	byID := make(map[string]domain.Record, len(raw))
	statesByList := make(map[string][]domain.ListState, len(raw))
	itemStatesByList := make(map[string][]domain.ListState, len(raw))
	lists := make([]domain.Record, 0, len(raw))
	for _, cl := range raw {
		if cl.ID == "" || cl.BoolProp("archived") {
			continue
		}
		if _, seen := byID[cl.ID]; seen {
			continue
		}
		byID[cl.ID] = cl
		statesByList[cl.ID] = domain.ChecklistStates(cl, true)
		itemStatesByList[cl.ID] = domain.ParseListStates([]string{"open", "done"})
		if cl.Props != nil && cl.Props["states"] != nil {
			itemStatesByList[cl.ID] = domain.ParseListStates(cl.Props["states"])
		}
		lists = append(lists, cl)
	}
	if len(lists) == 0 {
		return nil
	}

	tasks := s.TaskTree()
	if len(tasks) == 0 {
		tasks = slices.Collect(s.Records("task"))
	}
	openCounts := make(map[string]int, len(lists))
	totalCounts := make(map[string]int, len(lists))
	for _, t := range tasks {
		if t.BoolProp("archived") || isSpacer(t) {
			continue
		}
		cid := domain.TaskChecklistID(t)
		totalCounts[cid]++
		states := statesByList[cid]
		if len(states) == 0 {
			states = domain.DefaultTaskStates()
		}
		if !domain.IsTerminalState(states, t.StringProp("status")) {
			openCounts[cid]++
		}
	}
	for it := range s.Records("checklist_item") {
		cid := strings.TrimSpace(it.StringProp("checklistId"))
		if cid == "" || it.BoolProp("archived") || isSpacer(it) || strings.TrimSpace(it.StringProp("migratedToTaskId")) != "" {
			continue
		}
		totalCounts[cid]++
		states := itemStatesByList[cid]
		if len(states) == 0 {
			states = domain.ParseListStates([]string{"open", "done"})
		}
		st := cmp.Or(strings.TrimSpace(it.StringProp("state")), states[0].Name)
		if !domain.IsTerminalState(states, st) {
			openCounts[cid]++
		}
	}

	entries := make([]Entry, 0, len(lists))
	for _, cl := range lists {
		isDef := cl.ID == domain.DefaultTasksChecklistID || cl.BoolProp("isDefault")
		pinned := isDef || cl.BoolProp("pinned")
		entries = append(entries, Entry{
			Record:     cl,
			ID:         cl.ID,
			Title:      TitleOf(cl),
			Icon:       IconOf(cl),
			Color:      ColorOf(cl),
			Pinned:     pinned,
			IsDefault:  isDef,
			Starred:    s.Starred(cl),
			OpenCount:  openCounts[cl.ID],
			TotalCount: totalCounts[cl.ID],
		})
	}

	slices.SortStableFunc(entries, compareEntries)
	return entries
}

func compareEntries(a, b Entry) int {
	if a.IsDefault != b.IsDefault {
		if a.IsDefault {
			return -1
		}
		return 1
	}
	if a.Pinned != b.Pinned {
		if a.Pinned {
			return -1
		}
		return 1
	}
	return cmp.Or(
		cmp.Compare(a.Record.IntProp("order"), b.Record.IntProp("order")),
		strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)),
		cmp.Compare(a.ID, b.ID),
	)
}

func isSpacer(t domain.Record) bool {
	return t.BoolProp("spacer") || (strings.TrimSpace(t.StringProp("title")) == "" && strings.TrimSpace(t.StringProp("body")) == "")
}

// IndexOf returns the index of listID in entries, or 0 if not found and entries is non-empty (-1 if empty).
func IndexOf(entries []Entry, listID string) int {
	if len(entries) == 0 {
		return -1
	}
	want := cmp.Or(strings.TrimSpace(listID), domain.DefaultTasksChecklistID)
	for i, e := range entries {
		if e.ID == want {
			return i
		}
	}
	return 0
}

// PinnedSplitIndex returns the index of the first unpinned entry when both pinned and unpinned
// groups exist, or -1 when no divider should be shown.
func PinnedSplitIndex(entries []Entry) int {
	pinned := 0
	for _, e := range entries {
		if e.Pinned {
			pinned++
		}
	}
	if pinned == 0 || pinned == len(entries) {
		return -1
	}
	return pinned
}

// CountBadge formats the concise open/total count string shown on the right of a sidebar row.
func CountBadge(e Entry) string {
	if e.TotalCount == 0 {
		return "0"
	}
	if e.OpenCount == e.TotalCount {
		return fmt.Sprintf("%d", e.OpenCount)
	}
	return fmt.Sprintf("%d/%d", e.OpenCount, e.TotalCount)
}

// Window computes the inclusive start index and count of visible entries fitting in availRows,
// keeping cur in sight (accounting for an optional divider row at splitIdx).
func Window(total, cur, availRows, splitIdx int) (first, count int) {
	if total <= 0 || availRows <= 0 {
		return 0, 0
	}
	cur = max(0, min(cur, total-1))
	rowsNeeded := func(from, to int) int {
		n := to - from
		if splitIdx > from && splitIdx < to {
			n++
		}
		return n
	}
	first = 0
	for first < cur && rowsNeeded(first, cur+1) > availRows {
		first++
	}
	end := first
	for end < total && rowsNeeded(first, end+1) <= availRows {
		end++
	}
	return first, end - first
}

// FilterTasks returns only tasks belonging to listID (treating unset checklistId as list-tasks).
func FilterTasks(tasks []domain.Record, listID string) []domain.Record {
	want := cmp.Or(strings.TrimSpace(listID), domain.DefaultTasksChecklistID)
	out := make([]domain.Record, 0, len(tasks))
	for _, t := range tasks {
		if domain.TaskChecklistID(t) == want {
			out = append(out, t)
		}
	}
	return out
}

// FilterChecklistItems returns live, unmigrated checklist_item records for listID in depth-first tree order.
func FilterChecklistItems(items []domain.Record, listID string) []domain.Record {
	want := strings.TrimSpace(listID)
	if want == "" || len(items) == 0 {
		return nil
	}
	var raw []domain.Record
	for _, it := range items {
		if !it.BoolProp("archived") && strings.TrimSpace(it.StringProp("migratedToTaskId")) == "" && strings.TrimSpace(it.StringProp("checklistId")) == want {
			raw = append(raw, it)
		}
	}
	if len(raw) == 0 {
		return nil
	}
	slices.SortStableFunc(raw, func(a, b domain.Record) int {
		return cmp.Or(cmp.Compare(a.IntProp("order"), b.IntProp("order")), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	byID, children := make(map[string]bool, len(raw)), make(map[string][]domain.Record, len(raw))
	for _, it := range raw {
		byID[it.ID] = true
	}
	var roots []domain.Record
	for _, it := range raw {
		if pid := strings.TrimSpace(it.StringProp("parentId")); pid != "" && pid != it.ID && byID[pid] {
			children[pid] = append(children[pid], it)
		} else {
			roots = append(roots, it)
		}
	}
	out, seen := make([]domain.Record, 0, len(raw)), make(map[string]bool, len(raw))
	var visit func(domain.Record)
	visit = func(rec domain.Record) {
		if seen[rec.ID] {
			return
		}
		seen[rec.ID] = true
		out = append(out, rec)
		for _, ch := range children[rec.ID] {
			visit(ch)
		}
	}
	for _, r := range append(roots, raw...) {
		visit(r)
	}
	return out
}
