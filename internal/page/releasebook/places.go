package releasebook

import (
	"cmp"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// work is one branch as it was handed in: its entry as it stands now, those that it was handed in
// instead of, and what became of them in each try. Work that is out is not mixed with what the same
// branch brings later.
type work struct {
	entry domain.Record // none for a release that no queue made
	parts []Part        // the oldest first
	where Where
}

func (w *work) entered() domain.Record { return w.entry }
func (w *work) all() []Part            { return w.parts }
func (w *work) at() Where              { return w.where }
func (w *work) isOut() bool            { return w.at().Way() == IsOut }

// counts is false for what was given up, and for a branch of which nothing is known any more.
func (w *work) counts() bool { return w.at().Way() != GivenUp && w.at().Way() != Unknown }

// tried notes what became of it, and stands where it is now.
func (w *work) tried(parts []Part)          { w.parts = append(w.parts, parts...) }
func (w *work) stands(where Where)          { w.where = where }
func (w *work) sort(by func(x, y Part) int) { slices.SortStableFunc(w.parts, by) }

func (w *work) last() Part {
	if len(w.parts) == 0 {
		return Part{}
	}
	return w.parts[len(w.parts)-1]
}

func (w *work) title() string {
	if w.entry.ID != "" {
		return FirstLine(w.entry.Title())
	}
	return w.last().Title()
}

// opens is the record of the branch itself.
func (w *work) opens() domain.Ref {
	if w.entry.ID != "" {
		return w.entry.Ref()
	}
	return w.last().Record().Ref()
}

// Places finds the releases of any record: a task, a lane, a pane, a worktree or an entry of a queue.
// It goes along the links of the records only, and works them out once.
type Places struct {
	book *Book
	of   map[domain.Ref][]*work
}

// PlacesOf reads the records.
func PlacesOf(s Source) *Places {
	p := &Places{book: Read(s), of: map[domain.Ref][]*work{}}
	p.read(readLinks(s))
	return p
}

func (p *Places) read(l links) {
	done := map[string]bool{}      // the parts that belong to an entry
	branches := map[string]*work{} // by release and branch
	key := func(r Release, branch string) string { return r.ID() + " " + branch }
	for _, e := range p.book.speaking() {
		w := &work{entry: e}
		w.stands(p.book.stands(e))
		for _, e := range p.book.instead(e) {
			w.tried(p.book.partsOf(e.ID))
			p.add(w, l.from(e))
		}
		w.sort(p.book.older)
		for _, part := range w.all() {
			done[part.Record().ID] = true
			p.add(w, l.from(part.Record()))
		}
		if in := w.at().Release(); in.ID() != "" {
			branches[key(in, e.StringProp("branch"))] = w
		}
	}
	for _, r := range p.book.Releases() {
		for _, part := range r.all() {
			if done[part.Record().ID] {
				continue
			}
			w := branches[key(r, part.branch())]
			if w == nil || part.branch() == "" {
				w = &work{}
				branches[key(r, part.branch())] = w
			}
			if w.entered().ID == "" {
				w.tried([]Part{part})
				where, _ := p.book.ofParts(w.all(), r.At())
				w.stands(where)
			}
			p.add(w, l.from(part.Record()))
		}
	}
	for _, all := range p.of {
		slices.SortFunc(all, newest)
	}
}

func (p *Places) add(w *work, refs []domain.Ref) {
	for _, ref := range refs {
		if !slices.Contains(p.of[ref], w) {
			p.of[ref] = append(p.of[ref], w)
		}
	}
}

// finished is true for an entry that went its way to the end. What replaces it is new work.
func finished(e domain.Record) bool { return e.StringProp("state") == domain.EntryDone }

// speaking are the entries that no other speaks for: the last one of a branch, and each that went out.
func (b *Book) speaking() []domain.Record {
	var out []domain.Record
	for id, e := range b.entries {
		if next, ok := b.entries[b.newer[id]]; !ok || finished(e) || next.ID == id {
			out = append(out, e)
		}
	}
	return out
}

// instead is an entry and those that it was handed in instead of, back to one that went out.
func (b *Book) instead(e domain.Record) []domain.Record {
	var out []domain.Record
	for e.ID != "" && len(out) < 100 {
		out = append(out, e)
		if e = b.entries[e.StringProp("replacesId")]; finished(e) {
			break
		}
	}
	return out
}

func (b *Book) partsOf(entryID string) []Part { return b.parts[entryID] }

// older puts parts in the order in which they were tried.
func (b *Book) older(x, y Part) int {
	return cmp.Or(cmp.Compare(b.place[y.releaseID()], b.place[x.releaseID()]), x.before(y))
}

// newest puts the work that went out or was handed in last first.
func newest(x, y *work) int {
	at := func(w *work) int64 {
		if in := w.at().Release(); in.ID() != "" {
			return in.At().UnixNano()
		}
		return domain.EntryTime(w.entered(), "handedInAt").UnixNano()
	}
	return cmp.Or(cmp.Compare(at(y), at(x)), cmp.Compare(x.opens().ID, y.opens().ID))
}

// Tracker is an optional Source capability: the tasks that a lane is linked to besides its own.
type Tracker interface {
	TrackedTasks(lane domain.Ref) []string
}

// links are the ways from what was handed in to the records that it is for.
type links struct {
	src   Source
	lanes map[string]domain.Record
	trees map[string]string   // by folder and branch
	has   map[string]string   // the branch of a worktree
	in    map[string][]string // the lanes that work in a worktree
}

func readLinks(s Source) links {
	l := links{src: s, lanes: map[string]domain.Record{}, trees: map[string]string{}, has: map[string]string{}, in: map[string][]string{}}
	for lane := range s.Records("lane") {
		l.lanes[lane.ID] = lane
		if wt := lane.StringProp("worktreeId"); wt != "" {
			l.in[wt] = append(l.in[wt], lane.ID)
		}
	}
	for wt := range s.Records("worktree") {
		l.trees[wt.StringProp("path")+"\x00"+wt.StringProp("branch")] = wt.ID
		l.has[wt.ID] = wt.StringProp("branch")
	}
	return l
}

// from are the records that an entry or a part is for: itself, what it names, its lanes with those above
// them, and the tasks of these. Its lanes are the one it names, which can be that of the agent who handed
// it in for another, and those that work in its worktree.
func (l links) from(rec domain.Record) []domain.Ref {
	refs := []domain.Ref{rec.Ref()}
	add := func(kind string, ids ...string) {
		for _, id := range ids {
			if id != "" {
				refs = append(refs, domain.Ref{Kind: kind, ID: id})
			}
		}
	}
	trees := l.treesOf(rec)
	add("task", rec.StringProp("taskId"))
	add("pane", rec.StringProp("paneId"))
	add("worktree", trees...)
	for _, lane := range l.lanesOf(rec, trees) {
		lanes, tasks := l.above(lane)
		add("lane", lanes...)
		add("task", tasks...)
	}
	return refs
}

func (l links) treesOf(rec domain.Record) []string {
	trees := []string{rec.StringProp("worktreeId")}
	if path := rec.StringProp("path"); path != "" {
		trees = append(trees, l.trees[path+"\x00"+rec.StringProp("branch")])
	}
	return trees
}

// lanesOf leaves out the lanes of a worktree that has another branch now.
func (l links) lanesOf(rec domain.Record, trees []string) []string {
	lanes := []string{rec.StringProp("laneId")}
	for _, wt := range trees {
		if branch := rec.StringProp("branch"); branch != "" && l.has[wt] == branch {
			lanes = append(lanes, l.in[wt]...)
		}
	}
	return lanes
}

// above are a lane and those that it is under, and the tasks that the nearest of them is for.
func (l links) above(id string) (lanes, tasks []string) {
	for id != "" && !slices.Contains(lanes, id) {
		lanes = append(lanes, id)
		if len(tasks) == 0 {
			tasks = l.tasksOf(id)
		}
		id = l.lanes[id].StringProp("parentId")
	}
	return lanes, tasks
}

func (l links) tasksOf(laneID string) []string {
	var out []string
	if id := l.lanes[laneID].StringProp("taskId"); id != "" {
		out = append(out, id)
	}
	if t, ok := l.src.(Tracker); ok {
		out = append(out, t.TrackedTasks(domain.Ref{Kind: "lane", ID: laneID})...)
	}
	return out
}
