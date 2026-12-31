package domain

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Settings of the list of pages at the side.
const (
	PagesPageSetting             = "ui.pages_page"
	PagesViewModeSetting         = "ui.pages_view_mode"
	HiddenPagesSetting           = "ui.hidden_pages"
	SideNavCustomPagesSetting    = "ui.side_nav_custom_pages"
	SideNavCustomPagesMaxSetting = "ui.side_nav_custom_pages_max"
	TabsPlaceSetting             = "ui.tabs_place"
	SideTabsOpenSetting          = "ui.side_tabs_open_from"
	SideTabsFoldSetting          = "ui.side_tabs_fold_from"
	SideTabsWidthSetting         = "ui.side_tabs_width"
	SideTabsWideSetting          = "ui.side_tabs_wide"
	SideTabsMiddleSetting        = "ui.side_tabs_middle"
	SideTabsSmallSetting         = "ui.side_tabs_small"
	ZoomCoversSetting            = "ui.zoom_covers"
	NavActivityAnimationSetting  = "ui.nav_activity_animation"
	NavStatusGutterSetting       = "ui.nav_status_gutter"

	TabsAtSide = "side"
	TabsAtTop  = "top"

	SideTabsOpen   = "open"
	SideTabsFolded = "folded"
	SideTabsHidden = "hidden"

	ZoomCoversPage   = "page"
	ZoomCoversWindow = "window"
)

// The groups of the list of pages. A task is under Agents.
const (
	PagesMain   = "main"
	PagesTask   = "task"
	PagesNew    = "new"
	PagesPinned = "pinned" // stable key for Custom pages in saved orders and closed groups
	pagesAway   = "away"   // routed to the restoration picker by PageOrder.Lay
)

// BuiltinPage is a page that comes with Mabuchii. Key is the number of a main page, Token the
// name of its pin, and Setting takes it out of the navigation when it is off.
type BuiltinPage struct {
	ID, Key, Title     string
	Token, Icon, Color string
	Hint, Setting      string
}

// Visible reports whether the page is enabled for navigation, independently of its pin.
func (p BuiltinPage) Visible(off []string, on func(id string) bool) bool {
	return !slices.Contains(off, p.ID) && !slices.Contains(off, cmp.Or(p.Token, p.ID)) && (p.Setting == "" || on(p.Setting))
}

// MainPages are the numbered pages.
func MainPages() []BuiltinPage {
	return []BuiltinPage{
		{ID: "focus", Key: "1", Title: "Focus"},
		{ID: "feed", Key: "2", Title: "Feed"},
		{ID: "agents", Key: "3", Title: "Agents"},
		{ID: "tasks", Key: "4", Title: "Tasks"},
		{ID: "pipelines", Key: "5", Title: "Pipelines"},
		{ID: "data", Key: "6", Title: "Data"},
		{ID: "config", Key: "7", Title: "Config"},
		{ID: "questions", Key: "8", Title: "Decisions"},
	}
}

// WritesPageSetting shows the page Pending writes in the page picker and the pins.
const WritesPageSetting = "ui.writes_page"

// MorePages are the pages without a number. They can be pinned.
func MorePages() []BuiltinPage {
	return []BuiltinPage{
		{Token: "dashboard", ID: "dashboard", Title: "Dashboard", Icon: "◈", Color: "teal", Hint: "Gauges, agent tasks, questions, tasks, panes, pipelines, links, helpers and prompts on one page", Setting: DashboardPageSetting},
		{Token: "pages", ID: "pages", Title: "Pages", Icon: "▤", Color: "cyan", Hint: "Browse, pin, hide and restore built-in and custom pages", Setting: PagesPageSetting},
		{Token: "replay", ID: "replay", Title: "Replay", Icon: "▶", Color: "emerald", Hint: "Prompt Replay Player & Checklist Editor (g R)"},
		{Token: "activity", ID: "activity", Title: "Activity", Icon: "≡", Color: "cyan", Hint: "Unified Chronological Activity & Background History (g x)"},
		{Token: "prompts", ID: "prompts", Title: "Prompts", Icon: "✦", Color: "violet", Hint: "Saved Prompts & Summarize Templates (g S)"},
		{Token: "files", ID: "files", Title: "Files", Icon: "▤", Color: "cyan", Hint: "Browse, inspect, mark & track files and directories (g f)"},
		{Token: "editor", ID: "editor", Title: "Editor", Icon: "✎", Color: "amber", Hint: "Edit JSON, CSV, Markdown and other text files with Vim keys, as a tree, a table or text (i on a file)"},
		{Token: "today", ID: "today", Title: "Today", Icon: "☀", Color: "amber", Hint: "Daily Today Mode & Rollovers (g y)"},
		{Token: "checklists", ID: "checklists", Title: "Checklists", Icon: "☑", Color: "emerald", Hint: "Custom Named Checklists with Per-List States (g O)"},
		{Token: "schedules", ID: "schedules", Title: "Schedules", Icon: "⏱", Color: "cyan", Hint: "Recurring Schedules & Background Monitor (g s)"},
		{Token: "coordination", ID: "coordination", Title: "Coordination", Icon: "⇄", Color: "cyan", Hint: "Who works on what in each repo, overlapping files, release turn (g u)", Setting: CoordinationPageSetting},
		{Token: "whatsnew", ID: "whatsnew", Title: "What's new", Icon: "✦", Color: "sky", Hint: "What each release changed, how to get there and which keys to try", Setting: WhatsNewPageSetting},
		{Token: "by_pane", ID: "by_pane", Title: "Panes", Icon: "◫", Color: "cyan", Hint: "What each pane works on, the conversation with it, live terminal, and what waits there", Setting: ByPanePageSetting},
		{Token: "nouns", ID: "nouns", Title: "Nouns", Icon: "◈", Color: "cyan", Hint: "Every noun on the left; icon, color, opens-on, pages, actions, bindings, mode and missing actions on the right", Setting: NounsPageSetting},
		{Token: "tags", ID: "tags", Title: "Tags", Icon: "#", Color: "pink", Hint: "What each tag does: the values it fills in, the agent it starts, what it makes, and if it leaves the text", Setting: TagsPageSetting},
		{Token: "system", ID: "system", Title: "System", Icon: "▤", Color: "sky", Hint: "What uses the processor, the memory and the disk, and what is safe to stop or free", Setting: SystemPageSetting},
		{Token: "writes", ID: "writes", Title: "Pending writes", Icon: "⇡", Color: "sky", Hint: "Every change of yours that is still being saved, and each that could not be: try it again, give it up, or open the record", Setting: WritesPageSetting},
		{Token: "usage", ID: "usage", Title: "Usage", Icon: "◔", Color: "cyan", Hint: "Live AI provider quota, token totals, turns, and full inspector across Google, Anthropic, and OpenAI", Setting: UsageDashboardPageSetting},
		{Token: "audio", ID: "audio", Title: "Audio", Icon: "♪", Color: "emerald", Hint: "Now Playing media controls, output/input audio devices, volume/mute, and Dictation Bank (g &)", Setting: AudioPageSetting},
		{Token: "helpers", ID: "helpers", Title: "Helpers", Icon: "●", Color: "violet", Hint: "Every AI call that Mabuchii makes by itself: what it was asked, what it answered, how many tokens it used", Setting: HelpersPageSetting},
		{Token: "lanes", ID: "lanes", Title: "Lanes", Icon: "═", Color: "emerald", Hint: "Active workstream lane trees, segmented status progress bars, linked panes, and dossiers"},
		{Token: "releases", ID: "releases", Title: "Releases", Icon: "⬢", Color: "sky", Hint: "Each version with what it brought, how far the next one is, and what is not out yet and why (g Z)", Setting: ReleasesPageSetting},
		{Token: "release_timing", ID: "release_timing", Title: "Release timing", Icon: "⏱", Color: "amber", Hint: "Release & test timing history, wait vs work ratios, and step retry waterfall", Setting: ReleaseTimingPageSetting},
		{Token: "qa_review", ID: "qa_review", Title: "QA Review", Icon: "☑", Color: "emerald", Hint: "Interactive UI/UX QA review checklist with left nav, live Open Screen launcher, and approve/reject workflow", Setting: QAReviewPageSetting},
		{Token: "agent_tasks", ID: "agent_tasks", Title: "Agent tasks", Icon: "◇", Color: "teal", Hint: "What you asked agents for, the prompts it came from, and what they said about it", Setting: AgentTasksPageSetting},
		{Token: "topics", ID: "topics", Title: "Topics", Icon: "◈", Color: "teal", Hint: "What you said about each thing, across all panes", Setting: TopicsPageSetting},
		{Token: "prs", ID: "prs", Title: "Pull requests", Icon: "⑂", Color: "pink", Hint: "Your pull requests, what needs you first (g h)", Setting: PullsPageSetting},
		{Token: "noise", ID: NoisePage, Title: NoiseTitle, Icon: "◉", Color: "orange", Hint: "Noise: what other people want from you, what needs you first (g J)", Setting: NoisePageSetting},
		{Token: "branches", ID: "branches", Title: "Compare", Icon: "⑃", Color: "blue", Hint: "Compare commits and branches as lines of dots: walk along them, pin a range, see the files (g G)", Setting: BranchesPageSetting},
		{Token: "flat_branches", ID: "flat_branches", Title: "Branches", Icon: "⎇", Color: "cyan", Hint: "Inspect local and remote branches in a flat list with Local, Remote, and Both filters", Setting: FlatBranchesPageSetting},
		{Token: "undo_tree", ID: "undo_tree", Title: "Undo tree", Icon: "⎇", Color: "violet", Hint: "Compare-style visual branching undo/redo tree: walk via LCA or undo/redo any single node", Setting: UndoTreePageSetting},
		{Token: "sandbox", ID: "sandbox", Title: "Key Boxes", Icon: "⌨", Color: "cyan", Hint: "Interactive Key Boxes card grid, prefix budgets, open gaps, and live keypress capture"},
		{Token: "my_questions", ID: "my_questions", Title: "My questions", Icon: "?", Color: "cyan", Hint: "What you asked, in your own words, with the answers (g Q)", Setting: DecisionsPageSetting},
	}
}

// SettingChosen is the value of a setting, or what was last chosen instead of it with a key.
// That is kept apart, as "value>chosen", because the history needs nothing of it, and it ends
// when the value is changed.
func SettingChosen(setting Record) string {
	value := setting.StringProp("value")
	if from, chosen, ok := strings.Cut(setting.StringProp("chosen"), ">"); ok && from == value {
		return chosen
	}
	return value
}

// PinTokens reads the setting with the pinned pages of Mabuchii.
func PinTokens(text string) []string {
	var out []string
	for _, part := range strings.Split(text, ",") {
		if token := strings.TrimSpace(part); token != "" && !slices.Contains(out, token) {
			out = append(out, token)
		}
	}
	return out
}

// WhatsNewInWork is whether What's new is a tab of Work instead of a page of its own.
func WhatsNewInWork(on func(setting string) bool) bool {
	return on(WorkPageSetting) && !on(WhatsNewOwnPageSetting)
}

// StandardMainPages returns the standard core navigation pages for the current settings.
// When AlwaysShowAgentsInNavSetting is on (default), Agents stays visible in the core navigation
// alongside Panes (by_pane). When opted out, PanesReplacesAgentsSetting replaces Agents in the
// core navigation — at position 2 when ByPaneStandardPageSetting is on, or in Agents' slot otherwise.
func StandardMainPages(on func(setting string) bool) []BuiltinPage {
	main := MainPages()
	if on == nil || !on(ByPanePageSetting) {
		return main
	}
	panes := BuiltinPage{Token: "by_pane", ID: "by_pane", Title: "Panes", Icon: "◫", Color: "cyan", Setting: ByPanePageSetting}
	for _, p := range MorePages() {
		if p.ID == "by_pane" {
			panes = p
			break
		}
	}
	replacesAgents := on(PanesReplacesAgentsSetting)
	keepAgents := on(AlwaysShowAgentsInNavSetting)
	switch {
	case on(ByPaneStandardPageSetting):
		if replacesAgents && !keepAgents {
			main = slices.DeleteFunc(main, func(p BuiltinPage) bool { return p.ID == "agents" })
		}
		main = slices.Insert(main, 1, panes)
	case replacesAgents && keepAgents:
		if i := slices.IndexFunc(main, func(p BuiltinPage) bool { return p.ID == "agents" }); i >= 0 {
			main = slices.Insert(main, i, panes)
		}
	case replacesAgents:
		if i := slices.IndexFunc(main, func(p BuiltinPage) bool { return p.ID == "agents" }); i >= 0 {
			main[i] = panes
		}
	default:
		return main
	}
	for i := range main {
		if i < 9 {
			main[i].Key = string(rune('1' + i))
		} else {
			main[i].Key = ""
		}
	}
	return main
}

// ListedPages are the pages of Mabuchii that the list shows: the main ones with Today and Work,
// and those that are pinned. on tells whether a setting is on.
// What's new stands below them, unless it is pinned or a tab of Work.
func ListedPages(pins []string, on func(setting string) bool) (main, pinned []BuiltinPage) {
	var last []BuiltinPage
	main = StandardMainPages(on)
	for i := range main {
		if main[i].ID == "questions" && !on(DecisionsPageSetting) {
			main[i].Title = "Questions"
		}
	}
	// A displaced numbered page can still be brought into the list with a pin.
	for _, p := range MainPages() {
		if slices.Contains(pins, p.ID) && !slices.ContainsFunc(main, func(m BuiltinPage) bool { return p.ID == m.ID }) {
			p.Key = ""
			pinned = append(pinned, p)
		}
	}
	for _, p := range MorePages() {
		if slices.ContainsFunc(main, func(m BuiltinPage) bool { return m.ID == p.ID }) {
			continue
		}
		shown := p.Setting == "" || on(p.Setting)
		if p.ID == "lanes" && !on(PipelinesPageSetting) && !on(LanesOwnPageSetting) {
			shown = false // the page as it was has the lanes above its runs
		}
		if p.ID == "coordination" && on(WorkPageSetting) {
			p.Title = "Work"
		}
		switch {
		case !shown:
		case p.Token == "dashboard" || p.Token == "pages" || p.Token == "today" || p.Token == "coordination" || p.Token == "branches" || p.Token == "flat_branches" || p.Token == "release_timing" || p.Token == "undo_tree" || p.Token == "sandbox" || p.Token == "prs" || p.Token == "noise" && on(PullsPageSetting):
			main = append(main, p)
		case p.Token == "lanes" && on(LanesOwnPageSetting):
			main = append(main, p)
		case slices.Contains(pins, p.Token):
			pinned = append(pinned, p)
		case p.Token == "whatsnew" && !WhatsNewInWork(on):
			last = append(last, p)
		}
	}
	return append(main, last...), pinned
}

// NavStatus summarizes live lifecycle state for a navigation page:
// Active drives activity animation; Waiting and Done drive the status gutter.
type NavStatus struct {
	Active  int `json:"active,omitempty"`
	Waiting int `json:"waiting,omitempty"`
	Done    int `json:"done,omitempty"`
}

// PageRow is one row of the list of pages. Sign says what an agent did that you have not looked
// at. Working and Waiting count panes, or on Decisions what waits for your answer, on Pipelines
// the runs that need you, and on Work the dirty files that nobody is working on.
type PageRow struct {
	Group   string    `json:"group"`
	ID      string    `json:"id"`
	Kind    string    `json:"kind"` // page (made in Mabuchii), builtin or task
	Title   string    `json:"title"`
	Icon    string    `json:"icon,omitempty"`
	Key     string    `json:"key,omitempty"`
	Token   string    `json:"pin,omitempty"` // the name of its pin
	Pinned  bool      `json:"pinned,omitempty"`
	Sign    string    `json:"sign,omitempty"`
	Working int       `json:"working,omitempty"`
	Waiting int       `json:"waiting,omitempty"`
	Status  NavStatus `json:"status,omitempty"`
	New     int       `json:"new,omitempty"`   // how many of Waiting you have not seen
	From    string    `json:"from,omitempty"`  // the group that it is in without your own order
	Later   bool      `json:"later,omitempty"` // it came with a later release, and you have not placed it
}

// PaneWork is what the list needs to know of a pane.
type PaneWork struct{ Task, Status string }

// PageListInput is what the list is made of. Reading is a page that was new when it was opened
// and is still on the screen: it keeps its place until you leave it.
type PageListInput struct {
	Main, Pinned    []BuiltinPage // as they are named now, without those that are off
	Pages           []Record
	Panes           []PaneWork
	TaskTitle       func(id string) string // nil: without the tasks
	Asks, NewAsks   int
	Pulls, NewPulls int // your pull requests that need you, and how many of those are new
	Wants, NewWants int // what others want that needs you
	Runs            int // of pipelines, that need you
	Dirty           int // files that nobody is working on
	NavStatuses     map[string]NavStatus
	Now             time.Time
	Keep            time.Duration
	NewTabs         bool
	Here, Reading   string
	CustomMode      string
	CustomMax       int
	pins            []string
	away            []PageRow
	savedAway       map[string]bool
}

// ConfigureNavigation resolves settings once, from the same snapshot as the pages.
// Remember disabled rows for restoration even when no longer eligible for the rail.
func (in *PageListInput) ConfigureNavigation(pins []string, value func(string) string) {
	in.pins = pins
	in.CustomMode = value(SideNavCustomPagesSetting)
	n, err := strconv.Atoi(value(SideNavCustomPagesMaxSetting))
	if err != nil || n < 0 {
		n = 20
	}
	in.CustomMax = n
	if value(TabsPlaceSetting) == TabsAtTop {
		in.CustomMode, in.CustomMax = "pinned_only", 0
	}
	off := PinTokens(value(HiddenPagesSetting))
	on := func(id string) bool { return value(id) != "false" }
	in.away = nil
	for _, p := range append(MainPages(), MorePages()...) {
		if !p.Visible(off, on) {
			in.away = append(in.away, PageRow{Group: pagesAway, Kind: "builtin", ID: p.ID, Token: p.Token, Title: p.Title, Icon: p.Icon, Pinned: slices.Contains(pins, cmp.Or(p.Token, p.ID))})
		}
	}
	// Saved hidden rows cannot consume a slot ahead of a visible page.
	in.savedAway = nil
	if on(PageOwnOrderSetting) {
		in.savedAway = ParsePageOrder(value(PageOrderSetting)).customPagesAway()
	}
	for _, rec := range in.Pages {
		if (rec.BoolProp("hidden") || in.savedAway[rec.ID]) && !rec.BoolProp("archived") {
			in.away = append(in.away, customRow(pagesAway, rec, in.NewTabs))
		}
	}
}

// OrderRows includes the restoration picker entries alongside the visible pages.
func (in PageListInput) OrderRows() []PageRow {
	return append(PageList(in), in.away...)
}

func (in PageListInput) awayRows() []PageRow       { return in.away }
func (in PageListInput) isPinned(name string) bool { return slices.Contains(in.pins, name) }

// PageList is the list of pages in the order in which it is shown.
func PageList(in PageListInput) []PageRow {
	rows := make([]PageRow, 0, len(in.Main)+len(in.Pinned)+16)
	// Both sets belong in the same section; the pin is an attribute of a row.
	seen := make(map[string]bool, len(in.Main)+len(in.Pinned))
	for _, row := range in.awayRows() {
		if row.Kind == "builtin" {
			seen[RowName(row)] = true
		}
	}
	for i, p := range slices.Concat(in.Main, in.Pinned) {
		token := cmp.Or(p.Token, p.ID)
		if seen[token] {
			continue
		}
		seen[token] = true
		row := PageRow{Group: PagesMain, Kind: "builtin", ID: p.ID, Title: p.Title, Icon: p.Icon, Key: p.Key, Token: p.Token}
		row.Pinned = i >= len(in.Main) || in.isPinned(RowName(row))
		switch p.ID {
		case "agents":
			row.Working, row.Waiting = countPanes(in.Panes, func(PaneWork) bool { return true })
		case "questions":
			row.Waiting, row.New = in.Asks, in.NewAsks
		case "pipelines":
			row.Waiting = in.Runs
		case "prs":
			row.Waiting, row.New = in.Pulls, in.NewPulls
		case NoisePage:
			row.Waiting, row.New = in.Wants, in.NewWants
		}
		if p.Token == "coordination" {
			row.Waiting = in.Dirty
		}
		if st, ok := in.NavStatuses[p.ID]; ok {
			row.Status = st
		}
		if row.Working > row.Status.Active {
			row.Status.Active = row.Working
		}
		if row.Waiting > row.Status.Waiting {
			row.Status.Waiting = row.Waiting
		}
		rows = append(rows, row)
		if p.ID == "agents" && in.TaskTitle != nil {
			rows = append(rows, taskRows(in)...)
		}
	}
	fresh := in.newPageRows()
	rows = append(rows, fresh...)
	rows = append(rows, in.customPageRows(fresh)...)
	return rows
}

// PageVisible reports whether a custom page is available for navigation.
func PageVisible(rec Record) bool {
	return !rec.BoolProp("hidden") && !rec.BoolProp("archived")
}

// customPageRows fills the optional section only after reserving the agent tabs.
func (in PageListInput) customPageRows(fresh []PageRow) []PageRow {
	if in.CustomMode != "pinned_only" && in.CustomMode != "pinned_then_recent" {
		return nil
	}
	seen := make(map[string]bool, len(fresh))
	for _, row := range fresh {
		seen[row.ID] = true
	}
	var pins, recent []Record
	for _, rec := range in.Pages {
		if seen[rec.ID] || in.savedAway[rec.ID] || !PageVisible(rec) {
			continue
		}
		if rec.BoolProp("pinned") {
			pins = append(pins, rec)
		} else if in.CustomMode == "pinned_then_recent" {
			recent = append(recent, rec)
		}
	}
	SortPinnedPages(pins)
	slices.SortFunc(recent, func(a, b Record) int { return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.ID, b.ID)) })
	pages := append(pins, recent...)
	if in.CustomMax > 0 {
		pages = pages[:min(in.CustomMax, len(pages))]
	}
	rows := make([]PageRow, 0, len(pages))
	for _, rec := range pages {
		rows = append(rows, customRow(PagesPinned, rec, in.NewTabs))
	}
	return rows
}

// SortPinnedPages puts pages in the order they were made, so that an update does not move them.
func SortPinnedPages(pages []Record) {
	slices.SortFunc(pages, func(x, y Record) int {
		return cmp.Or(x.CreatedAt.Compare(y.CreatedAt), cmp.Compare(x.ID, y.ID))
	})
}

func customRow(group string, rec Record, signs bool) PageRow {
	row := PageRow{Group: group, Kind: "page", ID: rec.ID, Title: cmp.Or(rec.Title(), rec.ID), Icon: "▤", Token: "page:" + rec.ID, Pinned: rec.BoolProp("pinned")}
	if signs {
		row.Sign = PageSign(rec)
	}
	return row
}

// newPageRows are the pages of agents: what you have not opened first, the newest on top.
func (in PageListInput) newPageRows() []PageRow {
	if !in.NewTabs {
		return nil
	}
	var pages []Record
	for _, rec := range in.Pages {
		_, shown := PageTabUntil(rec, in.Now, in.Keep)
		if !in.savedAway[rec.ID] && PageVisible(rec) && !rec.BoolProp("pinned") && (shown || rec.ID == in.Here && !PageNewsAt(rec).IsZero()) {
			pages = append(pages, rec)
		}
	}
	read := func(rec Record) int {
		if PageSign(rec) != "" || rec.ID == in.Reading {
			return 0
		}
		return 1
	}
	slices.SortFunc(pages, func(x, y Record) int {
		return cmp.Or(cmp.Compare(read(x), read(y)), PageNewsAt(y).Compare(PageNewsAt(x)), cmp.Compare(x.ID, y.ID))
	})
	rows := make([]PageRow, 0, len(pages))
	for _, rec := range pages {
		rows = append(rows, customRow(PagesNew, rec, true))
	}
	return rows
}

// taskRows are the tasks that have panes, in the order of their first pane.
func taskRows(in PageListInput) []PageRow {
	var rows []PageRow
	for _, pane := range in.Panes {
		if pane.Task == "" || slices.ContainsFunc(rows, func(r PageRow) bool { return r.ID == pane.Task }) {
			continue
		}
		row := PageRow{Group: PagesTask, Kind: "task", ID: pane.Task, Title: cmp.Or(in.TaskTitle(pane.Task), pane.Task)}
		row.Working, row.Waiting = countPanes(in.Panes, func(p PaneWork) bool { return p.Task == pane.Task })
		row.Status = NavStatus{
			Active:  row.Working,
			Waiting: row.Waiting,
			Done:    countDonePanes(in.Panes, func(p PaneWork) bool { return p.Task == pane.Task }),
		}
		rows = append(rows, row)
	}
	return rows
}

func countPanes(panes []PaneWork, of func(PaneWork) bool) (working, waiting int) {
	for _, p := range panes {
		switch {
		case !of(p):
		case p.Status == "running":
			working++
		case p.Status == "needs_input":
			waiting++
		}
	}
	return working, waiting
}

func countDonePanes(panes []PaneWork, of func(PaneWork) bool) (done int) {
	for _, p := range panes {
		if !of(p) {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(p.Status)) {
		case "idle", "done", "completed":
			done++
		}
	}
	return done
}
