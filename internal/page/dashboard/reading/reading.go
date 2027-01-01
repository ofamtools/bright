// Package reading makes the board of the Dashboard from a frozen snapshot, on a worker.
package reading

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/scoreboard"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-tui/codeform"
)

// longText is the most of one text that the inspector gets, in runes.
const longText = 6000

// entry is one candidate of a list, before it is known whether it is on the page.
type entry struct {
	rec    domain.Record
	call   *domain.AICall
	want   *domain.Want
	queue  domain.Record // of the release that rec is a run of
	at     time.Time
	rank   int
	in     []string // the filters that show it
	unread bool
	status string
	branch board.Branch
	order  int // of an item that keeps its place in its checklist
}

// list is one module while it is worked out. row makes the whole row, only for those shown.
type list struct {
	id, title, tone, newKind, add, empty string
	chips                                []board.Filter
	entries                              []entry
	row                                  func(entry) board.Row
	grow                                 func(shown []entry, filter string) []entry // turns them into a tree
	back                                 string
	lists                                bool
	checklistTree, hasTreeIndent         bool
	preview                              int
}

// Read makes the board from a frozen snapshot. It runs on the worker of the page.
func Read(s page.Snapshot, q board.Query) *board.Board {
	x := newReader(s)
	x.countOpen()
	tasks, opened := x.tasks, ""
	if q.Checklists {
		x.readChecklists()
		opened = x.opened(q)
		if q.Checklist = opened; opened == "" {
			tasks = func(board.Query) list { return x.checklists() }
		} else {
			x.inside(opened)
		}
	}
	agentTasksList := x.agentTasks()
	agentTurnsList := x.agents()
	agentPagesList := x.newFromAgents()
	questionsList := x.questions()
	linksList := x.links()
	unreadList, unreadCounts := x.unread(agentTasksList, agentTurnsList, agentPagesList, questionsList, linksList)

	agentsList := agentTurnsList
	if q.AgentTasks {
		agentsList = agentTasksList
	}
	builders := map[string]func() list{
		board.Unread:        func() list { return unreadList },
		board.Agents:        func() list { return agentsList },
		board.Questions:     func() list { return questionsList },
		board.Panes:         func() list { l := x.panes(); l.previews(q.Response); return l },
		board.Flows:         x.flows,
		board.Tasks:         func() list { return tasks(q) },
		board.Links:         func() list { return linksList },
		board.Helpers:       func() list { return helpers(q.Calls, q.CallErr) },
		board.Prompts:       x.prompts,
		board.Turns:         x.turnsList,
		board.NewFromAgents: func() list { return agentPagesList },
		board.Topics:        x.topics,
	}
	orderRaw := q.SectionOrder
	if orderRaw == "" && s != nil {
		if setting, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.DashboardSectionOrderSetting}); ok {
			orderRaw = domain.FormatValue(setting.Props["value"])
		}
	}
	visibleRaw := q.VisibleSections
	if visibleRaw == "" && s != nil {
		if setting, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.DashboardVisibleSectionsSetting}); ok {
			visibleRaw = domain.FormatValue(setting.Props["value"])
		}
	}
	resolved := domain.ResolveDashboardSections(visibleRaw, orderRaw)
	if !x.flag(domain.DashboardUnreadBoxSetting, true) && !domain.DashboardVisibleIncludes(visibleRaw, board.Unread) {
		resolved = slices.DeleteFunc(resolved, func(id string) bool { return id == board.Unread })
	}
	unreadVisible := slices.Contains(resolved, board.Unread)
	lists := make([]list, 0, len(resolved)+1)
	for _, id := range resolved {
		if build, ok := builders[id]; ok {
			lists = append(lists, build())
		}
	}
	activeFlows := x.activeFlows()
	gauges := scoreboard.Build(scoreboard.Input{
		Snap:          s,
		LivePanes:     x.livePanes(),
		ActiveFlows:   activeFlows,
		Calls:         q.Calls,
		Unread:        unreadCounts,
		UnreadVisible: unreadVisible,
		Found:         x.found,
		Legacy:        x.legacyCounts(lists),
	})
	b := &board.Board{Gauges: gauges, ActiveFlows: activeFlows, TagPrograms: readTagPrograms(s), CodedForms: readCodedForms(s), Opened: x.above(q.Show), Checklist: opened}
	if q.Noise {
		lists = append(lists, x.noise())
	}
	for _, l := range lists {
		b.Sections = append(b.Sections, x.section(l, q))
	}
	b.DotNouns = []string{"view", "noun"}
	if deps, ok := s.(interface{ DotNouns() []string }); ok {
		if nouns := deps.DotNouns(); nouns == nil || len(nouns) > 0 {
			b.DotNouns = nouns
		}
	}
	b.DotStamp = page.Version(s, b.DotNouns...)
	return b
}

func readTagPrograms(s page.Snapshot) []domain.TagProgram {
	if s == nil {
		return nil
	}
	var out []domain.TagProgram
	for rec := range s.Records("tag") {
		if rec.BoolProp("archived") {
			continue
		}
		if tp := rec.TagProgram(); tp.Name() != "" {
			out = append(out, tp)
		}
	}
	return out
}

func readCodedForms(s page.Snapshot) []codeform.Spec {
	if s == nil {
		return nil
	}
	autoInfer := s.Flag(domain.CodedFormsAutoInferSetting, true)
	var out []codeform.Spec
	for rec := range s.Records(domain.CodedFormKind) {
		if rec.BoolProp("archived") {
			continue
		}
		spec := domain.CodedFormSpec(rec, autoInfer)
		if spec.ID != "" {
			out = append(out, spec)
		}
	}
	slices.SortStableFunc(out, func(a, b codeform.Spec) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// section is one page of a list, with what the snapshot knows of the records on it.
func (x *reader) section(l list, q board.Query) board.Section { return l.section(q, x.linked) }

// section cuts one page out of the list. Each row that is shown goes through link.
func (l list) section(q board.Query, link func(board.Row) board.Row) board.Section {
	out := board.Section{
		ID: l.id, Title: l.title, Tone: l.tone, NewKind: l.newKind, Add: l.add, Empty: l.empty,
		Back: l.back, Lists: l.lists, ChecklistTree: l.checklistTree, HasTreeIndent: l.hasTreeIndent,
		Preview: l.preview, At: -1, Filter: cmp.Or(q.Filters[l.id], board.All),
	}
	counts := map[string]int{}
	for _, e := range l.entries {
		for _, id := range e.in {
			counts[id]++
		}
		if e.unread {
			out.Unread++
		}
	}
	counts[board.All] = len(l.entries)
	for _, f := range append([]board.Filter{{ID: board.All, Label: "All"}}, l.chips...) {
		f.Count = counts[f.ID]
		out.Filters = append(out.Filters, f)
	}
	slices.SortStableFunc(l.entries, before)
	wanted := func(e entry) bool { return !q.Show.IsZero() && e.rec.Ref() == q.Show }
	shown := l.filtered(out.Filter)
	at := slices.IndexFunc(shown, wanted)
	if at < 0 && slices.ContainsFunc(l.entries, wanted) {
		out.Filter = board.All
		shown = l.filtered(board.All)
		at = slices.IndexFunc(shown, wanted)
	}
	pages := cut(shown, q.Sizes.Of(l.id), q.Sizes.Tree)
	out.Total, out.Pages = len(shown), len(pages)
	out.Page = min(max(0, q.Pages[l.id]), out.Pages-1)
	for i, rows := range pages {
		if at >= 0 && at < len(rows) {
			out.Page, out.At = i, at
			break
		}
		at -= len(rows)
	}
	for _, e := range pages[out.Page] {
		out.Rows = append(out.Rows, link(l.row(e)))
	}
	return out
}

func before(a, b entry) int {
	return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.order, b.order), b.at.Compare(a.at), cmp.Compare(a.rec.ID, b.rec.ID))
}

func (l *list) put(e entry) { l.entries = append(l.entries, e) }

// drawnBy sets what makes the whole row of an entry.
func (l *list) drawnBy(row func(entry) board.Row) { l.row = row }

// rowOf makes the whole row of an entry, or a plain one when the list has nothing that draws it.
func (l list) rowOf(e entry) board.Row {
	if l.row == nil {
		return board.Row{Record: e.rec, Title: e.rec.Title(), Since: e.at, Share: -1}
	}
	return l.row(e)
}

// unreadEntries are the entries of records that are not read yet, in the order of the list.
func (l list) unreadEntries() []entry {
	var out []entry
	for _, e := range l.entries {
		if e.unread && e.rec.ID != "" {
			out = append(out, e)
		}
	}
	return out
}

// grownBy sets what turns the shown entries into a tree.
func (l *list) grownBy(grow func(shown []entry, filter string) []entry) { l.grow = grow }

// standsIn names the list after what it is the inside of, and says where the way back leads.
func (l *list) standsIn(title, back string) { l.title, l.back = title, back }

// previews sets how many lines of the last answer a row shows.
func (l *list) previews(n int) { l.preview = n }

func (l list) is(id string) bool { return l.id == id }

// makes tells whether a new record of the list is of this kind.
func (l list) makes(kind string) bool { return l.newKind == kind }

// count is how many entries a filter leaves, before any tree is made of them.
func (l list) count(filter string) (n int) {
	for _, e := range l.entries {
		if passes(e, filter) {
			n++
		}
	}
	return n
}

// filtered are the entries that a filter leaves, as a tree where the list is one.
func (l list) filtered(filter string) []entry {
	var out []entry
	for _, e := range l.entries {
		if passes(e, filter) {
			out = append(out, e)
		}
	}
	if l.grow != nil {
		return l.grow(out, filter)
	}
	return out
}

// cut makes the pages, at least one. A page has size rows, and what is unfolded below them comes on
// top, so a list grows when it unfolds. After most rows even a tree goes on with the next page.
func cut(shown []entry, size, most int) [][]entry {
	most = max(size, most)
	var out [][]entry
	from, roots := 0, 0
	for i, e := range shown {
		root := e.branch.Depth == 0
		if root && roots == size || i-from == most {
			out, from, roots = append(out, shown[from:i]), i, 0
		}
		if root {
			roots++
		}
	}
	return append(out, shown[from:])
}

func passes(e entry, filter string) bool {
	return filter == board.All || slices.Contains(e.in, filter)
}

func (x *reader) linked(row board.Row) board.Row {
	if row.Record.ID == "" {
		return row
	}
	row.Starred, row.Pinned = x.snap.Starred(row.Record), row.Record.BoolProp("pinned")
	row.Dots, row.Style = x.snap.Dots(row.Record)
	if mark := x.snap.ProjectMark(row.Record); mark.Assigned {
		row.Body = append([]board.Line{{Text: mark.Title, Tone: "muted"}}, row.Body...)
	}
	return row
}

// reader is the frozen data with what several lists need of it.
type reader struct {
	snap                 page.Snapshot
	now                  time.Time
	search               string
	match                domain.FilterMatcher
	paneByID             map[string]domain.Record
	live                 []domain.Record
	turns                []domain.Record          // the newest turn of each agent
	prevAnswered         map[string]domain.Record // the newest answered turn of each pane
	prevTurnWhileWaiting bool
	paneNews             map[string][]string // the unread turns
	taskNews             map[string]int
	pipeline             map[string]string
	forest               domain.LaneForest
	tree                 domain.TaskTreeIndex // the tasks, or only what is in the checklist that is open
	// Only when the tasks are shown by checklist:
	checklist map[string]domain.Record
	items     []domain.Record // the items of all checklists, in their order
	ranks     map[string]int  // the place of all that is in the open one
	openTasks int
}

func newReader(s page.Snapshot) *reader {
	x := &reader{snap: s, now: s.Now(), search: s.Search(), paneByID: map[string]domain.Record{},
		paneNews: map[string][]string{}, taskNews: map[string]int{}, pipeline: map[string]string{}}
	x.match = domain.CompileFilterMode(searchbox.Mode(s, "*"), x.search)
	for rec := range s.Records("pane") {
		x.paneByID[rec.ID] = rec
	}
	for rec := range s.LivePanes() {
		if now, ok := s.Current(rec.Ref()); ok { // with what is saved of it
			rec = now
		}
		x.paneByID[rec.ID] = rec
	}
	for _, rec := range x.paneByID {
		if !rec.BoolProp("archived") && paneStatus(rec) != "exited" && s.PaneAlive(rec.ID) {
			x.live = append(x.live, rec)
		}
	}
	for rec := range s.Records("pipeline") {
		x.pipeline[rec.ID] = rec.Title()
	}
	x.forest = domain.BuildLaneForest(slices.Collect(s.Records("lane")))
	x.tree = taskTree(s)
	x.readTurns()
	return x
}

// livePanes are the panes that still run.
func (x *reader) livePanes() []domain.Record { return slices.Clone(x.live) }

// countOpen counts the tasks that are still to do, in all checklists.
func (x *reader) countOpen() {
	x.openTasks = 0
	for _, rec := range x.tree.Records() {
		if !taskDone(rec) && x.found(rec.Title(), rec.StringProp("body"), rec.StringProp("description")) {
			x.openTasks++
		}
	}
}

// readTurns keeps the newest turn of each agent, the newest answered turn of each pane, and
// counts the unread answers of all turns.
func (x *reader) readTurns() {
	newest := map[string]domain.Record{}
	x.prevAnswered = map[string]domain.Record{}
	x.prevTurnWhileWaiting = x.flag(domain.DashboardInspectorPrevTurnWhileWaitingSetting, true)
	for turn := range x.snap.Records("turn") {
		if turn.BoolProp("archived") || domain.IsShellHarness(turn.StringProp("harness")) {
			continue
		}
		pane := turn.StringProp("paneId")
		if panenav.IsFinishedUnreadTurn(turn) {
			if pane != "" { // turns without a pane are each their own job
				x.paneNews[pane] = append(x.paneNews[pane], turn.ID)
			}
			if task := turn.StringProp("taskId"); task != "" {
				x.taskNews[task]++
			}
		}
		job := cmp.Or(pane, turn.ID)
		if was, ok := newest[job]; !ok || turn.CreatedAt.After(was.CreatedAt) {
			newest[job] = turn
		}
		if pane != "" && strings.TrimSpace(turn.StringProp("response")) != "" {
			if was, ok := x.prevAnswered[pane]; !ok || turn.CreatedAt.After(was.CreatedAt) {
				x.prevAnswered[pane] = turn
			}
		}
	}
	for _, turn := range newest {
		x.turns = append(x.turns, turn)
	}
}

func busy(status string) bool { return status == "working" || status == "queued" }

func paneStatus(pane domain.Record) string {
	return cmp.Or(pane.StringProp("runStatus"), pane.StringProp("status"))
}

func (x *reader) found(title string, more ...string) bool {
	return x.search == "" || searchbox.Matches(x.match, x.search, title, more...)
}

func (x *reader) flag(id string, fallback bool) bool {
	if x.snap == nil {
		return fallback
	}
	return x.snap.Flag(id, fallback)
}

func shorten(text string) string {
	if r := []rune(text); len(r) > longText {
		return string(r[:longText]) + "…"
	}
	return text
}

// body puts one text below a heading, and nothing at all when there is no text.
func body(head, tone, text string) []board.Line {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return []board.Line{{Text: head, Tone: tone, Head: true}, {Text: shorten(domain.ShowControls(strings.TrimSpace(text)))}}
}

func percent(done, total int) int {
	if total <= 0 {
		return -1
	}
	return done * 100 / total
}

// oneLine is a text without its line breaks, and with one space between two words.
func oneLine(text string) string {
	return strings.Join(strings.Fields(domain.ShowControls(shorten(text))), " ")
}

// lines are the lines of a text that say something.
func lines(text string) string {
	var out []string
	for line := range strings.SplitSeq(domain.ShowControls(shorten(text)), "\n") {
		if line = strings.TrimSpace(strings.ReplaceAll(line, "\t", "  ")); line != "" && !strings.HasPrefix(line, "```") {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
