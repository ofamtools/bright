// Package panenav provides the shared nested left-rail pane list and declarative Focus stage
// chrome used by both the Agents and By Pane pages.
package panenav

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// SidebarUnreadPanesSetting controls whether finished panes with unread turns are surfaced
// in an UNREAD section at the top of the left sidebar panes list.
const SidebarUnreadPanesSetting = "ui.sidebar_unread_panes"

// StableSortSetting orders pane listing sections (UNREAD, NEEDS YOU, WORKING, IDLE, CLOSED)
// by last user prompt time (falling back to last turn creation or pane creation) instead of
// mutable pane UpdatedAt so lists do not flicker or jump while panes stream output.
const StableSortSetting = "ui.pane_list_stable_sort"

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
	SecUnread
)

// Item is one selectable row in the nested left rail: either a pane or an EVERYWHERE page jump.
type Item struct {
	Key, PaneID, PageID, PageKey string
	Record                       domain.Record
	Title, Project, Need         string
	Color                        vt.Color
	Assigned, Open               bool
	State                        State
	Section                      Section
	Unread                       int
	At, StateSince               time.Time
}

// IsPage reports whether this row jumps to another Bright page.
func (it Item) IsPage() bool { return it.PageID != "" }

// Options configures which panes and sections are included in the nested rail.
type Options struct {
	TaskFilter, CurrentPageID   string
	IncludeClosed, IncludePages bool
	StablePanes                 bool
	ClosedLimit                 int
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
	case SecUnread:
		return "UNREAD"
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
	return [...]string{"NEEDS YOU", "LIVE", "IDLE", "CLOSED"}[max(0, min(int(st), 3))]
}

// StateTone returns the status glyph and declarative tone token for a pane state.
func StateTone(st State) (string, string) {
	switch st {
	case StateNeedsYou:
		return "?", "orange"
	case StateWorking:
		return "●", "emerald"
	case StateIdle:
		return "○", "slate"
	}
	return "·", "zinc"
}

// ColorTone maps a palette color back to its declarative tone token.
func ColorTone(c vt.Color, pal render.Palette) string {
	for _, p := range []struct {
		col  vt.Color
		name string
	}{
		{pal.Amber, "amber"}, {pal.Orange, "orange"}, {pal.NoProject, "orange"}, {pal.Gold, "gold"},
		{pal.Emerald, "emerald"}, {pal.Jade, "jade"}, {pal.Teal, "teal"}, {pal.Lime, "lime"},
		{pal.Cyan, "cyan"}, {pal.Sky, "sky"}, {pal.Rose, "rose"}, {pal.Crimson, "crimson"},
		{pal.Magenta, "magenta"}, {pal.Orchid, "orchid"}, {pal.Pink, "pink"}, {pal.Blue, "blue"},
		{pal.Indigo, "indigo"}, {pal.Violet, "violet"}, {pal.Accent, "violet"}, {pal.Plum, "plum"},
		{pal.Slate, "slate"}, {pal.Zinc, "zinc"}, {pal.Muted, "muted"}, {pal.Border, "border"}, {pal.Text, "text"},
	} {
		if c == p.col {
			return p.name
		}
	}
	return "dim"
}

// RailWidth returns the responsive width of the nested left rail, or 0 for narrow screens.
func RailWidth(totalW int) int {
	switch {
	case totalW >= 150:
		return 34
	case totalW >= 110:
		return 30
	case totalW >= 80:
		return 26
	}
	return 0
}

// Build constructs the grouped nested rail rows from the current Snapshot.
func Build(s page.Snapshot, opts Options, pal render.Palette) List {
	out := List{SectionCounts: map[Section]int{}}
	if s == nil {
		return out
	}
	closedLimit := cmp.Or(opts.ClosedLimit, 12)
	asksByPane := map[string]int{}
	for rec := range page.Asks(s) {
		if domain.NeedsAnswer(rec) {
			if pid := strings.TrimSpace(rec.StringProp("paneId")); pid != "" {
				asksByPane[pid]++
			}
		}
	}
	showUnread := s.Flag(SidebarUnreadPanesSetting, true)
	stableSort := s.Flag(StableSortSetting, true)
	var fallbackTurns map[string]time.Time
	if _, hasCap := s.(page.PaneTurns); !hasCap {
		fallbackTurns = latestPromptTimes(s)
	}
	activeOnly := page.NewActivePanes(s)
	_, scoped := page.ActiveScope(s)
	searchText := strings.TrimSpace(s.Search())
	matcher := domain.CompileFilterMode(s.FilterMode("pane"), searchText)

	if opts.IncludeClosed {
		out.Filters = append(out.Filters, "[all]")
	} else {
		out.Filters = append(out.Filters, "[live]")
	}
	if activeOnly.Only() {
		out.Filters = append(out.Filters, "[active]")
	}
	if opts.TaskFilter != "" {
		out.Filters = append(out.Filters, "[task:"+cmp.Or(s.TaskTitle(opts.TaskFilter), opts.TaskFilter)+"]")
	}
	if searchText != "" {
		out.Filters = append(out.Filters, "[/"+searchText+"]")
	}

	isHidden := func(rec domain.Record) bool {
		if rec.ID == "" || rec.BoolProp("archived") || rec.BoolProp("pendingArchive") {
			return true
		}
		if st, ok := s.Record(rec.Ref()); ok && (st.BoolProp("archived") || st.BoolProp("pendingArchive")) {
			return true
		}
		return scoped && !page.ScopeMatches(s, rec)
	}
	var openItems, closedItems []Item
	seen := map[string]bool{}
	for _, wp := range s.Workspace(opts.TaskFilter) {
		rec := wp.Record
		if isHidden(rec) {
			continue
		}
		seen[rec.ID] = true
		open := rec.StringProp("runStatus") != "exited"
		if !open && !opts.IncludeClosed {
			continue
		}
		it := makePaneItem(s, rec, wp, asksByPane[rec.ID], open, pal, stableSort, fallbackTurns)
		if !open {
			if matcher.IsEmpty() || matchesSearch(it, matcher) {
				closedItems = append(closedItems, it)
			}
			continue
		}
		if (!activeOnly.Only() || it.State == StateNeedsYou || activeOnly.Shows(rec)) && (matcher.IsEmpty() || matchesSearch(it, matcher)) {
			openItems = append(openItems, it)
		}
	}
	if showUnread {
		attachUnreadCounts(s, openItems)
	}
	if opts.IncludeClosed {
		live := map[string]bool{}
		for rec := range s.LivePanes() {
			live[rec.ID] = rec.StringProp("runStatus") != "exited"
		}
		for rec := range s.Records("pane") {
			if seen[rec.ID] || live[rec.ID] || isHidden(rec) || !onTask(s, rec, opts.TaskFilter) {
				continue
			}
			it := makePaneItem(s, rec, page.Pane{Record: rec}, asksByPane[rec.ID], false, pal, stableSort, fallbackTurns)
			if matcher.IsEmpty() || matchesSearch(it, matcher) {
				closedItems = append(closedItems, it)
			}
		}
		slices.SortStableFunc(closedItems, func(a, b Item) int { return b.At.Compare(a.At) })
		closedItems = closedItems[:min(len(closedItems), closedLimit)]
	}
	out.OpenCount = len(openItems)

	var unread, needs, working, stable, idle []Item
	add := func(dst *[]Item, it Item, sec Section, prefix string) {
		it.Section, it.Key = sec, prefix+it.PaneID
		*dst = append(*dst, it)
	}
	for _, it := range openItems {
		switch {
		case it.State == StateNeedsYou:
			add(&needs, it, SecNeedsYou, "needs:")
		case it.State == StateWorking:
			add(&working, it, SecWorking, "working:")
		case showUnread && it.State == StateIdle && it.Unread > 0:
			u := it
			if u.Need == "" {
				u.Need = fmt.Sprintf("%d new", u.Unread)
			}
			add(&unread, u, SecUnread, "unread:")
		default:
			add(&idle, it, SecPanes, "panes:")
		}
		if opts.StablePanes {
			add(&stable, it, SecPanes, "panes:")
		}
	}
	newest := func(a, b Item) int {
		return cmp.Or(b.At.Compare(a.At), cmp.Compare(a.PaneID, b.PaneID))
	}
	slices.SortStableFunc(unread, newest)
	slices.SortStableFunc(needs, newest)
	slices.SortStableFunc(working, newest)
	if opts.StablePanes {
		slices.SortStableFunc(stable, func(a, b Item) int {
			if !a.Record.CreatedAt.IsZero() && !b.Record.CreatedAt.IsZero() {
				if d := a.Record.CreatedAt.Compare(b.Record.CreatedAt); d != 0 {
					return d
				}
			}
			return cmp.Compare(a.PaneID, b.PaneID)
		})
	} else {
		slices.SortStableFunc(idle, newest)
	}
	panesSec := idle
	if opts.StablePanes {
		panesSec = stable
	}
	for i := range closedItems {
		closedItems[i].Section, closedItems[i].Key = SecClosed, "closed:"+closedItems[i].PaneID
	}
	out.Items = slices.Concat(unread, needs, working, panesSec, closedItems)
	out.SectionCounts[SecUnread], out.SectionCounts[SecNeedsYou], out.SectionCounts[SecWorking], out.SectionCounts[SecPanes], out.SectionCounts[SecClosed] = len(unread), len(needs), len(working), len(panesSec), len(closedItems)
	if opts.IncludePages {
		pages := BuildPageItems(s, opts.CurrentPageID, pal)
		out.Items = append(out.Items, pages...)
		out.SectionCounts[SecPages] = len(pages)
	}
	return out
}

// onTask is whether a pane belongs to a task, as Snapshot.Workspace decides it. Without a task every pane does.
func onTask(s page.Snapshot, rec domain.Record, taskID string) bool {
	return taskID == "" || rec.StringProp("taskId") == taskID || slices.Contains(s.LinkedTasks(rec.Ref()), taskID)
}

// IsFinishedUnreadTurn reports whether a turn record is a completed non-shell agent turn
// that the owner has not read yet.
func IsFinishedUnreadTurn(tr domain.Record) bool {
	if !tr.BoolProp("unread") || domain.IsShellHarness(tr.StringProp("harness")) {
		return false
	}
	st := strings.ToLower(strings.TrimSpace(tr.StringProp("status")))
	if st == "working" || st == "running" {
		return false
	}
	if st == "done" || st == "answered" {
		return true
	}
	return domain.TurnHasAnswer(tr)
}

// UnreadFinishedPanes counts unread completed non-shell turns per pane ID.
func UnreadFinishedPanes(s page.Snapshot) map[string]int {
	counts := map[string]int{}
	if s == nil {
		return counts
	}
	for tr := range s.Records("turn") {
		if !IsFinishedUnreadTurn(tr) {
			continue
		}
		if pid := strings.TrimSpace(tr.StringProp("paneId")); pid != "" {
			counts[pid]++
		}
	}
	return counts
}

// attachUnreadCounts populates Unread on open idle panes, short-circuiting when none exist
// and using the cached Snapshot capability when available.
func attachUnreadCounts(s page.Snapshot, openItems []Item) {
	var idleIdx []int
	for i := range openItems {
		if openItems[i].Open && openItems[i].State == StateIdle {
			idleIdx = append(idleIdx, i)
		}
	}
	if len(idleIdx) == 0 {
		return
	}
	if u, ok := s.(page.PaneUnreadTurns); ok {
		for _, i := range idleIdx {
			n := u.PaneUnreadTurns(openItems[i].PaneID)
			if n == 0 && openItems[i].Record.BoolProp("unread") {
				n = 1
			}
			openItems[i].Unread = n
		}
		return
	}
	want := make(map[string]bool, len(idleIdx))
	for _, i := range idleIdx {
		want[openItems[i].PaneID] = true
	}
	counts := make(map[string]int, len(idleIdx))
	for tr := range s.Records("turn") {
		pid := strings.TrimSpace(tr.StringProp("paneId"))
		if pid == "" || !want[pid] || !IsFinishedUnreadTurn(tr) {
			continue
		}
		counts[pid]++
	}
	for _, i := range idleIdx {
		n := counts[openItems[i].PaneID]
		if n == 0 && openItems[i].Record.BoolProp("unread") {
			n = 1
		}
		openItems[i].Unread = n
	}
}

func latestPromptTimes(s page.Snapshot) map[string]time.Time {
	promptAt := map[string]time.Time{}
	anyAt := map[string]time.Time{}
	for tr := range s.Records("turn") {
		pid := strings.TrimSpace(tr.StringProp("paneId"))
		if pid == "" || tr.CreatedAt.IsZero() {
			continue
		}
		if tr.CreatedAt.After(anyAt[pid]) {
			anyAt[pid] = tr.CreatedAt
		}
		if strings.TrimSpace(tr.StringProp("prompt")) != "" && tr.CreatedAt.After(promptAt[pid]) {
			promptAt[pid] = tr.CreatedAt
		}
	}
	for pid, ts := range anyAt {
		if promptAt[pid].IsZero() {
			promptAt[pid] = ts
		}
	}
	return promptAt
}

func paneSortTime(rec domain.Record, lt time.Time, stableSort bool) time.Time {
	if stableSort {
		if !lt.IsZero() {
			return lt
		}
		if !rec.CreatedAt.IsZero() {
			return rec.CreatedAt
		}
		return rec.UpdatedAt
	}
	at := rec.UpdatedAt
	if lt.After(at) {
		at = lt
	}
	if at.IsZero() {
		at = rec.CreatedAt
	}
	return at
}

// paneStateSince is independent of sort order. Older panes use activity
// evidence until the next status transition starts their own clock.
func paneStateSince(s page.Snapshot, rec domain.Record, turn time.Time, state State) time.Time {
	if since, ok := domain.RecordDateTime(rec, domain.RunStatusSinceProp); ok {
		return since
	}
	stopped, _ := domain.RecordDateTime(rec, domain.LastWorkProp)
	fallback := cmp.Or(rec.UpdatedAt, rec.CreatedAt)
	switch state {
	case StateClosed:
		exited, _ := domain.RecordDateTime(rec, "exitedAt")
		return cmp.Or(exited, stopped, fallback)
	case StateWorking:
		// A startup stop can arrive just after the prompt. Heartbeats
		// advance UpdatedAt throughout a turn, so it cannot date work.
		if !turn.IsZero() {
			if !turn.Before(stopped) {
				return turn
			}
			grace := 30 * time.Second
			if setting, ok := s.Record(domain.Ref{Kind: "setting", ID: "ui.pane_startup_grace_seconds"}); ok {
				grace = time.Duration(setting.IntProp("value")) * time.Second
			}
			if stopped.Sub(turn) <= grace {
				return turn
			}
		}
		return cmp.Or(stopped, rec.CreatedAt)
	}
	hook, _ := domain.RecordDateTime(rec, "lastHookAt")
	if hook.After(stopped) {
		stopped = hook
	}
	if turn.After(stopped) {
		return turn
	}
	return cmp.Or(stopped, fallback)
}

func makePaneItem(s page.Snapshot, rec domain.Record, wp page.Pane, askCount int, open bool, pal render.Palette, stableSort bool, fallbackTurns map[string]time.Time) Item {
	mark := s.ProjectMark(rec)
	col := pal.NoProject
	if mark.Assigned {
		col = mark.Color
	}
	unreadCount := 0
	waiting := max(wp.Waiting.Count, rec.IntProp("waitingMessages"))
	st, need := StateIdle, ""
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
	if open && st == StateIdle && rec.BoolProp("unread") {
		unreadCount = 1
	}
	turn := cmp.Or(page.PaneLatestTurn(s, rec.ID), fallbackTurns[rec.ID])
	return Item{
		PaneID: rec.ID, Record: rec, Title: cmp.Or(strings.TrimSpace(rec.Title()), strings.TrimSpace(rec.StringProp("harness")), rec.ID),
		Project: mark.Title, Color: col, Assigned: mark.Assigned, State: st, Open: open, Need: need, Unread: unreadCount,
		At: paneSortTime(rec, turn, stableSort), StateSince: paneStateSince(s, rec, turn, st),
	}
}

// NeedJumpEffects returns direct-navigation effects for a NEEDS YOU pane item so pressing Enter
// jumps straight to what needs the owner (open decision/question -> Follow; live needs_input -> Attach).
func NeedJumpEffects(s page.Snapshot, it Item) []page.Effect {
	if s == nil || it.PaneID == "" || it.Section != SecNeedsYou {
		return nil
	}
	var openAsk domain.Record
	for rec := range page.Asks(s) {
		if rec.StringProp("paneId") != it.PaneID || !domain.NeedsAnswer(rec) {
			continue
		}
		if openAsk.ID == "" || rec.UpdatedAt.After(openAsk.UpdatedAt) {
			openAsk = rec
		}
	}
	if openAsk.ID != "" {
		return []page.Effect{page.Follow{Record: openAsk}}
	}
	if it.Open && it.Record.StringProp("runStatus") == "needs_input" && !domain.IsShellHarness(it.Record.StringProp("harness")) {
		return []page.Effect{page.Attach{Pane: it.PaneID, OnAgents: false}}
	}
	return nil
}

// matchesSearch asks once, about the record together with what its row shows beside it. A second
// look at the plain text would let in what !key:val or key:val has just ruled out.
func matchesSearch(it Item, matcher domain.FilterMatcher) bool {
	if it.Record.ID == "" {
		_, ok := matcher.MatchFields(it.Title, it.PaneID, it.Title+" "+it.Project+" "+it.Need)
		return ok
	}
	rec := it.Record
	rec.Props = maps.Clone(rec.Props)
	if rec.Props == nil {
		rec.Props = map[string]any{}
	}
	for name, shown := range map[string]string{"projectTitle": it.Project, "need": it.Need} {
		if shown != "" {
			rec.Props[name] = shown
		}
	}
	_, ok := matcher.MatchRecord(rec, "title")
	return ok
}

// BuildPageItems resolves the shell-owned page directory independently of pane records.
func BuildPageItems(s page.Snapshot, currentPageID string, pal render.Palette) []Item {
	byLabel := map[string]string{}
	if dir, ok := s.(page.PageDirectory); ok {
		for _, pt := range dir.PageTargets() {
			if !pt.Custom {
				byLabel[strings.ToLower(pt.Label)] = pt.ID
			}
		}
	}
	fallback := map[string]string{
		"focus": "focus", "panes": "by_pane", "by pane": "by_pane", "agents": "agents", "tasks": "tasks", "today": "today",
		"feed": "feed", "decisions": "questions", "data": "data", "work": "coordination",
		"pipelines": "pipelines", "checklists": "checklists", "config": "config",
	}
	var out []Item
	seen := map[string]bool{}
	for key, title := range s.Pages() {
		id := cmp.Or(byLabel[strings.ToLower(title)], fallback[strings.ToLower(strings.TrimSpace(title))])
		if id == "" || id == currentPageID || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, Item{Key: "page:" + id, Section: SecPages, PageID: id, PageKey: key, Title: title, Color: pal.Muted})
	}
	return out
}

// UnreadPrefix is the shell target for opening an unread pane and marking it read.
const UnreadPrefix = "unread_pane:"

// UnreadSection reuses the same sorted, filtered pane items as the rest of the rail.
func UnreadSection(list List, activeID string, pal render.Palette) (page.SideNavSection, bool) {
	var items []page.SideNavItem
	for _, it := range list.Items {
		if it.Section != SecUnread || it.IsPage() {
			continue
		}
		items = append(items, page.SideNavItem{
			ID:        UnreadPrefix + it.PaneID,
			Label:     it.Title,
			Icon:      "●",
			Tone:      "gold",
			BarTone:   ColorTone(it.Color, pal),
			Badge:     fmt.Sprintf("◆%d", it.Unread),
			BadgeTone: "gold",
			Active:    it.PaneID != "" && it.PaneID == activeID,
			Record:    it.Record,
		})
	}
	if len(items) == 0 {
		return page.SideNavSection{}, false
	}
	return page.SideNavSection{
		ID:    "unread",
		Title: SectionName(SecUnread, true),
		Tone:  "gold",
		Count: len(items),
		Items: items,
	}, true
}
