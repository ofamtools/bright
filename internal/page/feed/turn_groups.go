package feed

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// turnGroups is the turns that Feed lists, by pane. It is kept from frame to frame and
// worked out again only when something that it was made of has changed. Which turn a card
// shows is no part of it: paging and replying only pick another turn of a group.
type turnGroups struct {
	built   bool
	from    groupInputs
	outside bool // a pane was looked up that is not among the loaded ones
	single  []domain.Record
	panes   []string
	byPane  map[string][]domain.Record // the newest turn first; shared, so never written to
	latest  map[string]time.Time

	ordered []domain.Record
	offsets map[string]int
	reply   domain.Ref
}

// groupInputs is everything that decides what the groups are. What a filter does not read
// stays empty, so that a change of it does no harm.
type groupInputs struct {
	filter turnFilter
	scoped bool
	turns  int64      // version of the turns
	panes  int64      // version of the saved panes
	data   int64      // version of what a scope judges by; it counts only for a scope, or with outside
	scope  string     // the active one, and whether it keeps what has no project
	alive  []string   // the panes that run, for the Live filter
	live   []livePane // what the running panes say of themselves
}

type livePane struct{ id, status, task string }

// TurnReads is an optional Snapshot capability that saves Feed from making its groups again.
type TurnReads interface {
	// AlivePanes are the IDs of all panes for which PaneAlive is true, sorted.
	AlivePanes() []string
	// RecordsVersion changes only when the records of one noun have: those of Records, and
	// for "turn" also those behind PaneLatestTurn. Writes to other nouns do not move it.
	RecordsVersion(kind string) int64
}

// coarseReads answers from what every Snapshot has, so that each write makes the groups again.
type coarseReads struct{ page.Snapshot }

func (c coarseReads) RecordsVersion(string) int64 { return c.Version() }

func (c coarseReads) AlivePanes() []string {
	var out []string
	for rec := range c.LivePanes() {
		if c.PaneAlive(rec.ID) {
			out = append(out, rec.ID)
		}
	}
	return out
}

// scopeNouns say whether a turn is in a scope. The turns themselves are counted apart.
var scopeNouns = append([]string{"scope", "tag"}, page.ProjectNouns...)

func newGroupInputs(f turnFilter, s page.Snapshot) groupInputs {
	reads, ok := s.(TurnReads)
	if !ok {
		reads = coarseReads{s}
	}
	sc, scoped := page.ActiveScope(s)
	in := groupInputs{filter: f, scoped: scoped && !sc.IsEmpty(), turns: reads.RecordsVersion("turn"), data: page.Version(s, scopeNouns...)}
	if in.scoped {
		in.scope = fmt.Sprint(sc.ID, s.Flag("ui.project_filter_keep_unassigned", true))
	}
	if f.readsAlive() {
		in.alive = reads.AlivePanes()
	}
	if in.scoped || f.readsPanes() {
		in.panes = reads.RecordsVersion("pane")
		for rec := range s.LivePanes() {
			in.live = append(in.live, livePane{id: rec.ID, status: rec.StringProp("runStatus"), task: rec.StringProp("taskId")})
		}
	}
	return in
}

func (in groupInputs) same(now groupInputs, outside bool) bool {
	return in.filter == now.filter && in.scoped == now.scoped && in.scope == now.scope &&
		in.turns == now.turns && in.panes == now.panes &&
		(in.data == now.data || !in.scoped && !outside) &&
		slices.Equal(in.alive, now.alive) && slices.Equal(in.live, now.live)
}

func (in groupInputs) lists(tr domain.Record, panes paneSource, s page.Snapshot) bool {
	if in.filter.shows(tr) {
		return true
	}
	if !in.filter.admits(tr, in.alive, panes) {
		return false
	}
	return !in.scoped || page.ScopeMatches(s, turnRecordForScope(tr, panes))
}

// turnFilter is what the owner chose to see in Feed.
type turnFilter struct {
	unread, starred, active, live bool
	task                          string     // "" is any task
	shown                         domain.Ref // the pane or turn that is listed whatever the filter
}

// readsAlive is true when only the turns of running panes are listed.
func (f turnFilter) readsAlive() bool { return f.live }

// readsPanes is true when a turn is judged by its pane as well.
func (f turnFilter) readsPanes() bool { return f.starred || f.active || f.task != "" }

// shows is true for the turn that enter went to, and for the turns of such a pane.
func (f turnFilter) shows(tr domain.Record) bool {
	switch f.shown.Kind {
	case "turn":
		return tr.ID == f.shown.ID
	case "pane":
		return tr.StringProp("paneId") == f.shown.ID
	}
	return false
}

func (f turnFilter) admits(tr domain.Record, alive []string, panes paneSource) bool {
	if pid := tr.StringProp("paneId"); f.live && pid != "" && !slices.Contains(alive, pid) {
		return false
	}
	if f.unread && !tr.BoolProp("unread") {
		return false
	}
	if f.starred && !isTurnOrPaneStarred(tr, panes) {
		return false
	}
	if f.active {
		switch effectiveCardStatus(tr, panes) {
		case "running", "working", "needs_input", "queued":
		default:
			return false
		}
	}
	return f.task == "" || effectiveTurnTaskID(tr, panes) == f.task
}

// update makes the groups fit what s has now, and does nothing while they do.
func (g *turnGroups) update(f turnFilter, s page.Snapshot) {
	now := newGroupInputs(f, s)
	if g.built && g.from.same(now, g.outside) {
		return
	}
	panes := newPaneScan(s)
	g.single, g.panes, g.ordered = nil, nil, nil
	g.byPane, g.latest = map[string][]domain.Record{}, map[string]time.Time{}
	for tr := range s.Records("turn") {
		if !now.lists(tr, panes, s) {
			continue
		}
		pid := tr.StringProp("paneId")
		if pid == "" {
			g.single = append(g.single, tr)
			continue
		}
		if _, seen := g.byPane[pid]; !seen {
			g.panes = append(g.panes, pid)
		}
		g.byPane[pid] = append(g.byPane[pid], tr)
	}
	for pid, group := range g.byPane {
		slices.SortStableFunc(group, newestFirst)
		g.byPane[pid] = slices.Clip(group)
		g.latest[pid] = page.PaneLatestTurn(s, pid)
		if at := group[0].CreatedAt; at.After(g.latest[pid]) {
			g.latest[pid] = at
		}
	}
	g.built, g.from, g.outside = true, now, panes.wentOutside()
}

// of is the listed turns of a pane, the newest first.
func (g *turnGroups) of(paneID string) []domain.Record { return g.byPane[paneID] }

// resetOrder drops the cached card order so the next cards() call recomputes offsets cleanly.
func (g *turnGroups) resetOrder() { g.ordered = nil }

// cards is one turn of each pane, which pick chooses, and every turn without a pane. The
// pane with the newest turn is first, whichever of its turns is shown.
func (g *turnGroups) cards(offsets map[string]int, reply domain.Ref, pick func(paneID string, group []domain.Record) int) []domain.Record {
	if g.ordered != nil && g.reply == reply && maps.Equal(offsets, g.offsets) {
		return g.ordered
	}
	out := make([]domain.Record, 0, len(g.single)+len(g.panes))
	out = append(out, g.single...)
	for _, pid := range g.panes {
		group := g.byPane[pid]
		out = append(out, group[pick(pid, group)])
	}
	at := func(tr domain.Record) time.Time {
		if ts := g.latest[tr.StringProp("paneId")]; !ts.IsZero() {
			return ts
		}
		return tr.CreatedAt
	}
	slices.SortStableFunc(out, func(x, y domain.Record) int {
		if c := at(y).Compare(at(x)); c != 0 {
			return c
		}
		return cmp.Or(
			y.CreatedAt.Compare(x.CreatedAt),
			cmp.Compare(x.StringProp("paneId"), y.StringProp("paneId")),
			cmp.Compare(x.ID, y.ID),
		)
	})
	g.ordered, g.reply, g.offsets = out, reply, maps.Clone(offsets)
	return out
}

func newestFirst(x, y domain.Record) int {
	return cmp.Or(y.CreatedAt.Compare(x.CreatedAt), cmp.Compare(x.ID, y.ID))
}

// paneSource is where the pane of a turn is looked up: a Snapshot, or a paneScan.
type paneSource interface {
	Records(kind string) iter.Seq[domain.Record]
	Record(ref domain.Ref) (domain.Record, bool)
	LivePanes() iter.Seq[domain.Record]
}

// paneScan reads the live panes once for all turns, and notes when a pane is not among the
// loaded ones (an archived one, for example): the version of the panes does not cover those.
type paneScan struct {
	from    page.Snapshot
	live    []domain.Record
	outside bool
}

func newPaneScan(s page.Snapshot) *paneScan {
	return &paneScan{from: s, live: slices.Collect(s.LivePanes())}
}

func (p *paneScan) Records(kind string) iter.Seq[domain.Record] { return p.from.Records(kind) }
func (p *paneScan) LivePanes() iter.Seq[domain.Record]          { return slices.Values(p.live) }
func (p *paneScan) Record(ref domain.Ref) (domain.Record, bool) {
	p.outside = true
	return p.from.Record(ref)
}
func (p *paneScan) wentOutside() bool { return p.outside }
