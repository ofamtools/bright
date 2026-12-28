package bypane

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/bypane/worklinks"
	"bright/internal/page/refpill"
	"bright/internal/page/talk"
	"bright/internal/view"
	"bright/internal/vt"
)

// The groups of the pane list, in the order they are shown.
const (
	groupNeedsYou = iota
	groupWorking
	groupIdle
	groupClosed
)

const (
	closedShown = 12 // closed panes below the open ones
)

// paneRow is one line of the pane list.
type paneRow struct {
	rec      domain.Record
	title    string
	group    int
	open     bool
	need     string // why it needs the owner, such as "2 questions"
	color    vt.Color
	project  string
	assigned bool
	at       time.Time // the last thing that happened in it
	taskID   string
	waiting  int
}

// badge is a count that opens the page for the things it counts.
type badge struct {
	kind   string
	label  string
	urgent bool
	recs   []domain.Record
}

// detail is what the right side shows about one pane.
type detail struct {
	row          paneRow
	found        bool
	tasks, lanes []worklinks.Item // the current one first
	branch       string
	note, now    string          // what the lane says it does, and the last line on its screen
	all          []talk.Exchange // oldest first
	badges       []badge
	topics       talk.Topics
	topicRows    bool
}

// records is every list sorted by pane. It is built once after the data changed.
type records struct {
	rows      []paneRow
	turns     map[string][]domain.Record // oldest first
	questions map[string][]domain.Record // the ones that count
	documents map[string][]domain.Record
	prs       map[string][]domain.Record
	services  map[string][]domain.Record
	work      worklinks.Links
	senders   talk.Senders
	topics    talk.Topics
	topicRows bool
	pills     refpill.Set
	plain     bool // Markdown is switched off
}

func byPane(recs func(yield func(domain.Record) bool), keep func(domain.Record) bool) map[string][]domain.Record {
	out := map[string][]domain.Record{}
	for rec := range recs {
		if id := rec.StringProp("paneId"); id != "" && (keep == nil || keep(rec)) {
			out[id] = append(out[id], rec)
		}
	}
	return out
}

// shelf keeps lists from one load to the next, while the nouns that they are made of are the same.
type shelf map[string]shelved

type shelved struct {
	version string
	made    any
}

func kept[T any](k shelf, name, version string, read func() T) T {
	if had := k[name]; version == "" || had.version != version {
		k[name] = shelved{version, read()}
	}
	return k[name].made.(T)
}

// versionOf changes with the records of these nouns. It is "" when the Snapshot cannot tell.
func versionOf(s page.Snapshot, kinds ...string) (version string) {
	if reads, ok := s.(interface{ RecordsVersion(kind string) int64 }); ok {
		for _, kind := range kinds {
			version += fmt.Sprint(reads.RecordsVersion(kind), " ")
		}
	}
	return version
}

func oldestFirst(lists map[string][]domain.Record) map[string][]domain.Record {
	for _, recs := range lists {
		slices.SortStableFunc(recs, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
	}
	return lists
}

func load(s page.Snapshot, k shelf) records {
	type lists = map[string][]domain.Record
	sorted := func(kind string, keep func(domain.Record) bool) lists {
		return kept(k, kind, versionOf(s, kind), func() lists { return byPane(s.Records(kind), keep) })
	}
	r := records{
		turns: kept(k, "turn", versionOf(s, "turn"), func() lists { return oldestFirst(byPane(s.Records("turn"), nil)) }),
		questions: kept(k, "asks", versionOf(s, "decision", "question"), func() lists {
			return oldestFirst(byPane(page.Asks(s), domain.NeedsAnswer))
		}),
		documents: sorted("document", func(rec domain.Record) bool { return !domain.ShouldFileAsCodeFile(rec) }),
		prs:       sorted("pr", nil),
		services: sorted("service", func(rec domain.Record) bool {
			return cmp.Or(rec.StringProp("status"), "running") == "running"
		}),
		pills:     refpill.For(s).Names(),
		plain:     !view.MarkdownOn(s),
		senders:   talk.LoadSenders(s),
		topicRows: s.Flag(domain.ByPaneTopicRowsSetting, true),
	}
	if s.Flag(domain.CodeFileInArtifactsSetting, false) {
		r.documents = kept(k, "files", versionOf(s, "document", domain.CodeFileKind), func() lists {
			all := byPane(s.Records("document"), nil)
			for paneID, recs := range byPane(s.Records(domain.CodeFileKind), nil) {
				all[paneID] = append(all[paneID], recs...)
			}
			return all
		})
	}
	if s.Flag(domain.ByPaneTopicsSetting, true) {
		r.topics = talk.LoadTopics(s)
	}
	links, version := s.Relations(""), versionOf(s, "lane", "turn")
	if version != "" { // the app makes a new slice when a link changes, and worklinks holds this one
		version += fmt.Sprintf("%p %d", links, len(links))
	}
	r.work = kept(k, "work", version, func() worklinks.Links { return worklinks.Load(s, r.turns, links) })
	r.rows = r.paneRows(s)
	return r
}

// names shows the references and files in what was said.
func (r records) names() refpill.Set { return r.pills }

// asWritten is true while Markdown is switched off.
func (r records) asWritten() bool { return r.plain }

// panes gives the rows of the left side, in the order they are shown.
func (r records) panes() []paneRow { return r.rows }

func (r records) rowOf(paneID string) int {
	return slices.IndexFunc(r.rows, func(row paneRow) bool { return row.rec.ID == paneID })
}

// onlyActive leaves out the panes that are not in use while the owner wants that, but never one
// that waits for the owner, nor the chosen one.
func (r records) onlyActive(s page.Snapshot, chosen string) records {
	if active := page.NewActivePanes(s); active.Only() {
		r.rows = slices.DeleteFunc(slices.Clone(r.rows), func(row paneRow) bool {
			return row.group != groupNeedsYou && row.rec.ID != chosen && !active.Shows(row.rec)
		})
	}
	return r
}

func (r records) lastTurn(paneID string) time.Time {
	if turns := r.turns[paneID]; len(turns) > 0 {
		return turns[len(turns)-1].CreatedAt
	}
	return time.Time{}
}

func (r records) paneRows(s page.Snapshot) []paneRow {
	var rows []paneRow
	live := map[string]bool{}
	for _, p := range s.Workspace("") {
		rec := p.Record
		live[rec.ID] = true
		if rec.StringProp("parentId") != "" && len(r.turns[rec.ID]) == 0 {
			continue // a side shell
		}
		row := r.row(s, rec, cmp.Or(p.Task, rec.StringProp("taskId")))
		row.open = rec.StringProp("runStatus") != "exited"
		row.waiting = max(p.Waiting.Count, rec.IntProp("waitingMessages"))
		row.group = groupIdle
		switch {
		case !row.open:
			row.group = groupClosed
		case rec.StringProp("runStatus") == "needs_input" && !domain.IsShellHarness(rec.StringProp("harness")):
			row.group, row.need = groupNeedsYou, "waits for you"
		case rec.StringProp("runStatus") == "running":
			row.group = groupWorking
		}
		if n := len(r.questions[rec.ID]); row.open && n > 0 {
			row.group, row.need = groupNeedsYou, plural(n, "decision")
		} else if row.open && row.waiting > 0 {
			row.group, row.need = groupNeedsYou, plural(row.waiting, "message")
		}
		rows = append(rows, row)
	}
	var closed []paneRow
	for rec := range s.Records("pane") {
		if !live[rec.ID] && len(r.turns[rec.ID]) > 0 {
			row := r.row(s, rec, rec.StringProp("taskId"))
			row.group = groupClosed
			closed = append(closed, row)
		}
	}
	newest := func(a, b paneRow) int { return cmp.Or(b.at.Compare(a.at), cmp.Compare(a.rec.ID, b.rec.ID)) }
	slices.SortStableFunc(closed, newest)
	rows = append(rows, closed[:min(len(closed), closedShown)]...)
	slices.SortStableFunc(rows, func(a, b paneRow) int { return cmp.Or(cmp.Compare(a.group, b.group), newest(a, b)) })
	return rows
}

func (r records) row(s page.Snapshot, rec domain.Record, taskID string) paneRow {
	mark := s.ProjectMark(rec)
	row := paneRow{
		rec: rec, title: cmp.Or(strings.TrimSpace(rec.StringProp("title")), rec.StringProp("harness"), "pane"),
		color: mark.Color, project: mark.Title, assigned: mark.Assigned, taskID: taskID, at: rec.UpdatedAt,
	}
	if last := r.lastTurn(rec.ID); last.After(row.at) {
		row.at = last
	}
	return row
}

// detail collects what the right side shows about one pane.
func (r records) detail(s page.Snapshot, row paneRow) detail {
	id := row.rec.ID
	var branch, note, now string
	var all []talk.Exchange
	var badges []badge
	allWork := s.Flag(domain.ByPaneAllLanesSetting, true)
	lanes := r.work.LanesOf(s, row.rec, allWork)
	tasks := r.work.TasksOf(s, row.rec, row.taskID, lanes, allWork)
	worktreeID := row.rec.StringProp("worktreeId")
	if len(lanes) > 0 {
		lane := lanes[0].Record()
		branch = lane.StringProp("branch")
		note, _, _ = strings.Cut(strings.TrimSpace(lane.StringProp("summary")), "\n")
		if lane.StringProp("paneId") == id {
			worktreeID = cmp.Or(worktreeID, lane.StringProp("worktreeId"))
		}
	}
	var worktree domain.Record
	if worktreeID != "" {
		worktree, _ = s.Record(domain.Ref{Kind: "worktree", ID: worktreeID})
		branch = cmp.Or(branch, worktree.StringProp("branch"))
	}
	for _, turn := range r.turns[id] {
		all = append(all, r.senders.Exchange(s, turn))
	}
	if row.group == groupWorking {
		if lines := s.RecentLines(id, 1); len(lines) > 0 {
			now = oneLine(lines[len(lines)-1])
		}
	}
	add := func(kind, label string, urgent bool, recs []domain.Record) {
		if len(recs) > 0 {
			badges = append(badges, badge{kind: kind, label: label, urgent: urgent, recs: recs})
		}
	}
	questions := plural(len(r.questions[id]), "decision")
	if n := len(questionGroups(r.questions[id])); n > 1 {
		questions += fmt.Sprintf(" in %d groups", n)
	}
	add("questions", questions, true, r.questions[id])
	if row.waiting > 0 {
		add("messages", plural(row.waiting, "message")+" waiting", true, []domain.Record{row.rec})
	}
	if worktree.BoolProp("dirty") {
		add("files", "changed files", false, []domain.Record{worktree})
	}
	add("documents", plural(len(r.documents[id]), "document"), false, r.documents[id])
	add("prs", plural(len(r.prs[id]), "PR"), false, r.prs[id])
	add("services", plural(len(r.services[id]), "running service"), false, r.services[id])
	return detail{
		row: row, found: true, tasks: tasks, lanes: lanes, branch: branch,
		note: note, now: now, all: all, badges: badges, topics: r.topics, topicRows: r.topicRows,
	}
}

// The right side reads a detail through these.
func (d detail) known() bool               { return d.found }
func (d detail) pane() paneRow             { return d.row }
func (d detail) said() []talk.Exchange     { return d.all }
func (d detail) about() talk.Topics        { return d.topics }
func (d detail) chips() []badge            { return d.badges }
func (d detail) asRows() bool              { return d.topicRows }
func (d detail) onTasks() []worklinks.Item { return d.tasks }
func (d detail) inLanes() []worklinks.Item { return d.lanes }
func (d detail) taskKey() string           { return worklinks.FirstID(d.tasks) }
func (d detail) laneKey() string           { return worklinks.FirstID(d.lanes) }

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// questionGroups splits questions the way the Questions page groups them, in their order.
func questionGroups(qs []domain.Record) [][]domain.Record {
	at := map[string]int{}
	var out [][]domain.Record
	for _, q := range qs {
		key := cmp.Or(strings.TrimSpace(q.StringProp("batchId")), strings.TrimSpace(q.StringProp("groupId")), "task:"+q.StringProp("taskId"))
		i, ok := at[key]
		if !ok {
			i, at[key] = len(out), len(out)
			out = append(out, nil)
		}
		out[i] = append(out[i], q)
	}
	return out
}

func questionGroupTitle(q domain.Record) string {
	return cmp.Or(strings.TrimSpace(q.StringProp("batchTitle")), strings.TrimSpace(q.StringProp("groupTitle")), "Other questions")
}
