package bypane

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"bright/internal/domain"
	"bright/internal/page"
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
	closedShown   = 12 // closed panes below the open ones
	messagesRead  = 300
	taskStartText = "Work through the current task"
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

// exchange is one turn: a text that went to the agent, and its answer. from names who sent
// the text when it was not the owner.
type exchange struct {
	rec  domain.Record
	from string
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
	row            paneRow
	found          bool
	taskID, laneID string
	task, lane     string
	laneStatus     string
	branch         string
	note, now      string     // what the lane says it does, and the last line on its screen
	all            []exchange // oldest first
	badges         []badge
}

// records is every list sorted by pane. It is built once after the data changed.
type records struct {
	rows      []paneRow
	turns     map[string][]domain.Record // oldest first
	questions map[string][]domain.Record // the ones that count
	documents map[string][]domain.Record
	prs       map[string][]domain.Record
	services  map[string][]domain.Record
	lanes     map[string]domain.Record
	sentBy    map[string]string // turn ID -> who sent it as a message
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

func load(s page.Snapshot) records {
	r := records{
		turns:     byPane(s.Records("turn"), nil),
		documents: byPane(s.Records("document"), nil),
		prs:       byPane(s.Records("pr"), nil),
		services: byPane(s.Records("service"), func(rec domain.Record) bool {
			return cmp.Or(rec.StringProp("status"), "running") == "running"
		}),
		lanes:  map[string]domain.Record{},
		sentBy: map[string]string{},
	}
	for _, turns := range r.turns {
		slices.SortStableFunc(turns, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
	}
	for _, m := range s.Latest("message", messagesRead) {
		if id := m.StringProp("turnId"); id != "" {
			r.sentBy[id] = cmp.Or(s.PaneTitle(m.StringProp("fromPaneId")), m.StringProp("from"), "another pane")
		}
	}
	r.questions = byPane(s.Records("question"), forOwner)
	for id, qs := range r.questions {
		r.questions[id] = thatCount(qs, r.lastTurn(id))
	}
	for lane := range s.Records("lane") {
		for _, prop := range []string{"orchestratorPaneId", "paneId"} {
			id := lane.StringProp(prop)
			if old, has := r.lanes[id]; id != "" && (!has || laneRank(lane, id) < laneRank(old, id)) {
				r.lanes[id] = lane
			}
		}
	}
	r.rows = r.paneRows(s)
	return r
}

// laneRank prefers the lane that the pane works on itself, and that is worked on now.
func laneRank(lane domain.Record, paneID string) int {
	rank := 3
	switch lane.StringProp("laneStatus") {
	case "running":
		rank = 0
	case "review":
		rank = 1
	case "planned", "parked":
		rank = 2
	}
	if lane.StringProp("paneId") != paneID {
		rank += 10 // it only leads this lane
	}
	return rank
}

// panes gives the rows of the left side, in the order they are shown.
func (r records) panes() []paneRow { return r.rows }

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
		case rec.StringProp("runStatus") == "needs_input":
			row.group, row.need = groupNeedsYou, "waits for you"
		case rec.StringProp("runStatus") == "running":
			row.group = groupWorking
		}
		if n := len(r.questions[rec.ID]); row.open && n > 0 {
			row.group, row.need = groupNeedsYou, plural(n, "question")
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
	var laneID, laneTitle, laneStatus, branch, note, now string
	var all []exchange
	var badges []badge
	lane, hasLane := r.lanes[id]
	if own := row.rec.StringProp("laneId"); own != "" {
		if rec, ok := s.Record(domain.Ref{Kind: "lane", ID: own}); ok {
			lane, hasLane = rec, true
		}
	}
	worktreeID := row.rec.StringProp("worktreeId")
	if hasLane {
		laneID, laneTitle, laneStatus, branch = lane.ID, lane.Title(), lane.StringProp("laneStatus"), lane.StringProp("branch")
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
		all = append(all, exchange{rec: turn, from: r.sender(s, turn)})
	}
	if hasLane {
		note, _, _ = strings.Cut(strings.TrimSpace(lane.StringProp("summary")), "\n")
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
	questions := plural(len(r.questions[id]), "question")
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
		row: row, found: true, taskID: row.taskID, task: s.TaskTitle(row.taskID),
		laneID: laneID, lane: laneTitle, laneStatus: laneStatus, branch: branch,
		note: note, now: now, all: all, badges: badges,
	}
}

// The right side reads a detail through these.
func (d detail) known() bool      { return d.found }
func (d detail) pane() paneRow    { return d.row }
func (d detail) talk() []exchange { return d.all }
func (d detail) chips() []badge   { return d.badges }
func (d detail) taskKey() string  { return d.taskID }
func (d detail) laneKey() string  { return d.laneID }

// sender names who sent a turn's text when it was not the owner.
func (r records) sender(s page.Snapshot, turn domain.Record) string {
	text := strings.TrimSpace(turn.StringProp("prompt"))
	if rest, ok := strings.CutPrefix(text, "[From "); ok {
		if name, _, closed := strings.Cut(rest, "]"); closed && len(name) < 80 {
			id, role, _ := strings.Cut(name, ",")
			if title := s.PaneTitle(strings.TrimSpace(id)); title != "" && title != strings.TrimSpace(id) {
				if strings.Contains(strings.ToLower(title), strings.ToLower(strings.TrimSpace(role))) {
					return title
				}
				return title + "," + role
			}
			return name
		}
	}
	if who := r.sentBy[turn.ID]; who != "" {
		return who
	}
	if strings.HasPrefix(text, taskStartText) {
		return "Bright, to start the task"
	}
	return ""
}

// said is a turn's text without the note of who sent it.
func said(turn domain.Record) string {
	text := strings.TrimSpace(turn.StringProp("prompt"))
	if strings.HasPrefix(text, "[From ") {
		if _, rest, ok := strings.Cut(text, "]"); ok {
			return strings.TrimSpace(rest)
		}
	}
	return text
}

// forOwner is true for an open question that an agent asks the owner.
func forOwner(q domain.Record) bool {
	if q.StringProp("status") != "open" {
		return false
	}
	for _, prop := range []string{"questionKind", "direction"} {
		switch strings.ToLower(strings.TrimSpace(q.StringProp(prop))) {
		case "my_question", "qa", "from_user", "user", "owner":
			return false
		case "for_me", "from_agent", "agent", "decision":
			return true
		}
	}
	return !q.HasTag("my_question") && !q.HasTag("qa")
}

// thatCount leaves out the questions that are only text read off a terminal, unless such a
// text is a whole question, newer than the last text sent to the pane, and not a repeat.
func thatCount(qs []domain.Record, lastTurn time.Time) []domain.Record {
	slices.SortStableFunc(qs, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
	var out []domain.Record
	var seen []string
	for _, q := range qs {
		if asked(q) {
			out = append(out, q)
			continue
		}
		key := letters(q.StringProp("title"))
		repeat := slices.ContainsFunc(seen, func(old string) bool {
			return strings.Contains(old, key) || strings.Contains(key, old)
		})
		if !repeat && wholeQuestion(q.StringProp("title")) && q.CreatedAt.After(lastTurn) {
			out = append(out, q)
			seen = append(seen, key)
		}
	}
	return out
}

// asked is true for a question that came through Bright or with choices, not off the screen.
func asked(q domain.Record) bool {
	if !strings.HasPrefix(q.ID, "qst-") {
		return true
	}
	choices, _ := q.Prop("choices")
	if list, ok := choices.([]any); ok {
		return len(list) > 0
	}
	text, _ := choices.(string)
	return strings.TrimSpace(text) != "" && strings.TrimSpace(text) != "[]"
}

func wholeQuestion(title string) bool {
	title = strings.TrimSpace(title)
	if strings.ContainsAny(title, "\n") || !strings.HasSuffix(title, "?") || len([]rune(title)) < 15 {
		return false
	}
	return unicode.IsUpper([]rune(title)[0])
}

func letters(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, text)
}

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
