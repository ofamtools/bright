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
	"ofam.dev/mabuchii/internal/page/searchbox"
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
}

// list is one module while it is worked out. row makes the whole row, only for those shown.
type list struct {
	id, title, tone, newKind, add, empty string
	chips                                []board.Filter
	entries                              []entry
	row                                  func(entry) board.Row
}

// Read makes the board from a frozen snapshot. It runs on the worker of the page.
func Read(s page.Snapshot, q board.Query) *board.Board {
	x := newReader(s)
	lists := []list{x.agents(), x.questions(), x.tasks(), x.flows(), x.panes(), x.links(), helpers(q.Calls, q.CallErr)}
	b := &board.Board{Gauges: x.gauges(lists, q.Calls)}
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

// section cuts one page out of a list.
func (x *reader) section(l list, q board.Query) board.Section {
	out := board.Section{ID: l.id, Title: l.title, Tone: l.tone, NewKind: l.newKind, Add: l.add, Empty: l.empty, At: -1, Filter: cmp.Or(q.Filters[l.id], board.All)}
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
	slices.SortStableFunc(l.entries, func(a, b entry) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), b.at.Compare(a.at), cmp.Compare(a.rec.ID, b.rec.ID))
	})
	shown := l.entries
	if !q.Show.IsZero() && !slices.ContainsFunc(l.entries, func(e entry) bool { return shows(e, q.Show) && passes(e, out.Filter) }) &&
		slices.ContainsFunc(l.entries, func(e entry) bool { return shows(e, q.Show) }) {
		out.Filter = board.All
	}
	if out.Filter != board.All {
		shown = nil
		for _, e := range l.entries {
			if passes(e, out.Filter) {
				shown = append(shown, e)
			}
		}
	}
	size := max(1, q.Size)
	out.Total, out.Pages = len(shown), max(1, (len(shown)+size-1)/size)
	out.Page = min(max(0, q.Pages[l.id]), out.Pages-1)
	at := -1
	if !q.Show.IsZero() {
		at = slices.IndexFunc(shown, func(e entry) bool { return shows(e, q.Show) })
	}
	if at >= 0 {
		out.Page, out.At = at/size, at%size
	}
	from := out.Page * size
	for _, e := range shown[from:min(from+size, len(shown))] {
		out.Rows = append(out.Rows, x.linked(l.row(e)))
	}
	return out
}

func passes(e entry, filter string) bool {
	return filter == board.All || slices.Contains(e.in, filter)
}

func shows(e entry, ref domain.Ref) bool { return e.rec.Ref() == ref }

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
	snap     page.Snapshot
	now      time.Time
	search   string
	match    domain.FilterMatcher
	paneByID map[string]domain.Record
	live     []domain.Record
	turns    []domain.Record     // the newest turn of each agent
	paneNews map[string][]string // the unread turns
	taskNews map[string]int
	pipeline map[string]string
	forest   domain.LaneForest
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
	x.readTurns()
	return x
}

// readTurns keeps the newest turn of each agent, and counts the unread answers of all turns.
func (x *reader) readTurns() {
	newest := map[string]domain.Record{}
	for turn := range x.snap.Records("turn") {
		if turn.BoolProp("archived") || domain.IsShellHarness(turn.StringProp("harness")) {
			continue
		}
		pane := turn.StringProp("paneId")
		if turn.BoolProp("unread") && !busy(turn.StringProp("status")) {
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
