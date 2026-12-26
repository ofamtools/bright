package bypane

import (
	"cmp"
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

// How a pane has to do with a lane, the closest first.
const (
	worksIn  = iota // it is the lane's own pane, took the lane, or had a turn in it
	linkedTo        // it works on a lane below this one, or is linked in another way
	leads           // it only leads the lane
)

// workItem is a task or a lane that a pane works on, or did.
type workItem struct {
	rec    domain.Record
	title  string
	status string
	part   string // "current", "last", "leads" or nothing
}

func (w workItem) id() string            { return w.rec.Ref().String() }
func (w workItem) at() time.Time         { return w.rec.UpdatedAt }
func (w workItem) record() domain.Record { return w.rec }
func (w workItem) name() string          { return w.title }
func (w workItem) state() string         { return w.status }
func (w workItem) role() string          { return w.part }

func (w workItem) as(part string) workItem {
	w.part = part
	return w
}

func firstID(items []workItem) string {
	if len(items) == 0 {
		return ""
	}
	return items[0].record().ID
}

// workLinks is what is stored about who works on what: the panes that lanes name, the lanes
// and tasks that panes and turns name, and the links between them.
type workLinks struct {
	all       bool // list every one, not only the current one
	recs      map[string]domain.Record
	lanes     map[string]map[string]int  // by pane, then lane: worksIn, linkedTo or leads
	tasks     map[string]map[string]bool // by pane
	laneTasks map[string]map[string]bool // by lane
}

func loadWork(s page.Snapshot, turns map[string][]domain.Record) workLinks {
	w := workLinks{
		all: s.Flag(domain.ByPaneAllLanesSetting, true), recs: map[string]domain.Record{},
		lanes: map[string]map[string]int{}, tasks: map[string]map[string]bool{}, laneTasks: map[string]map[string]bool{},
	}
	for lane := range s.Records("lane") {
		w.recs[lane.ID] = lane
		w.lane(lane.StringProp("paneId"), lane.ID, worksIn)
		w.lane(lane.StringProp("orchestratorPaneId"), lane.ID, leads)
		mark(w.laneTasks, lane.ID, lane.StringProp("taskId"))
	}
	for pane, list := range turns {
		for _, turn := range list {
			w.lane(pane, turn.StringProp("laneId"), worksIn)
			mark(w.tasks, pane, turn.StringProp("taskId"))
		}
	}
	// The links also know archived lanes, and the panes that had a lane before.
	for _, rel := range s.Relations("") {
		from, to := rel.From, rel.To
		if to.Kind == "pane" || to.Kind == "lane" && from.Kind == "task" {
			from, to = to, from
		}
		switch {
		case from.Kind == "pane" && to.Kind == "lane":
			how := linkedTo
			switch rel.Edge {
			case "paneId", "laneId", "claims":
				how = worksIn
			case "orchestratorPaneId", "orchestrates":
				how = leads
			}
			w.lane(from.ID, to.ID, how)
		case from.Kind == "pane" && to.Kind == "task":
			mark(w.tasks, from.ID, to.ID)
		case from.Kind == "lane" && to.Kind == "task":
			mark(w.laneTasks, from.ID, to.ID)
		}
	}
	return w
}

func mark(in map[string]map[string]bool, key, id string) {
	if key == "" || id == "" {
		return
	}
	if in[key] == nil {
		in[key] = map[string]bool{}
	}
	in[key][id] = true
}

func (w workLinks) lane(pane, lane string, how int) {
	if pane == "" || lane == "" {
		return
	}
	if w.lanes[pane] == nil {
		w.lanes[pane] = map[string]int{}
	}
	if old, has := w.lanes[pane][lane]; !has || how < old {
		w.lanes[pane][lane] = how
	}
}

// laneRank puts what is worked on now first.
func laneRank(status string) int {
	switch status {
	case "running":
		return 0
	case "review", "blocked":
		return 1
	case "planned", "parked":
		return 2
	}
	return 3
}

// lanesOf is the lanes of a pane: the one it says it is in, or else its closest one that is
// worked on now, and then the others, those worked on now before the finished ones.
func (w workLinks) lanesOf(s page.Snapshot, pane domain.Record) []workItem {
	how := map[string]int{}
	for id, h := range w.lanes[pane.ID] {
		how[id] = h
	}
	own := pane.StringProp("laneId")
	if own != "" {
		how[own] = worksIn
	}
	var out []workItem
	for id := range how {
		rec, ok := w.recs[id]
		if !ok {
			if rec, ok = s.Record(domain.Ref{Kind: "lane", ID: id}); !ok {
				continue
			}
		}
		out = append(out, workItem{rec: rec, title: rec.Title(), status: rec.StringProp("laneStatus")})
	}
	if len(out) == 0 {
		return nil
	}
	first := slices.MinFunc(out, func(a, b workItem) int {
		return cmp.Or(
			cmp.Compare(rank(a.record().ID != own), rank(b.record().ID != own)),
			cmp.Compare(rank(how[a.record().ID] == leads), rank(how[b.record().ID] == leads)),
			cmp.Compare(laneRank(a.state()), laneRank(b.state())),
			cmp.Compare(how[a.record().ID], how[b.record().ID]),
			newer(a, b))
	})
	slices.SortFunc(out, func(a, b workItem) int {
		return cmp.Or(
			cmp.Compare(rank(a.record().ID != first.record().ID), rank(b.record().ID != first.record().ID)),
			cmp.Compare(laneRank(a.state()), laneRank(b.state())),
			cmp.Compare(how[a.record().ID], how[b.record().ID]),
			newer(a, b))
	})
	for i := range out {
		if how[out[i].record().ID] == leads {
			out[i] = out[i].as("leads")
		}
	}
	if out[0] = out[0].as("current"); laneRank(out[0].state()) == 3 {
		out[0] = out[0].as("last")
	}
	if !w.all {
		return out[:1]
	}
	return out
}

func rank(later bool) int {
	if later {
		return 1
	}
	return 0
}

func newer(a, b workItem) int {
	return cmp.Or(b.at().Compare(a.at()), cmp.Compare(a.record().ID, b.record().ID))
}

// tasksOf is the tasks of a pane: the one it is on, and then those
// of its links, its turns and its lanes, the last changed first.
func (w workLinks) tasksOf(s page.Snapshot, row paneRow, lanes []workItem) []workItem {
	ids := map[string]bool{}
	for id := range w.tasks[row.rec.ID] {
		ids[id] = true
	}
	// A live pane without a task of its own is given one of those it is linked to. The task of
	// the lane it is in says more.
	stored, _ := s.Record(row.rec.Ref())
	own := stored.StringProp("taskId")
	if own == "" && len(lanes) > 0 && lanes[0].role() == "current" {
		own = lanes[0].record().StringProp("taskId")
	}
	own = cmp.Or(own, row.taskID)
	for _, lane := range lanes {
		for id := range w.laneTasks[lane.record().ID] {
			ids[id] = true
		}
	}
	var out []workItem
	add := func(id, part string) {
		rec, ok := s.Record(domain.Ref{Kind: "task", ID: id})
		title := rec.Title()
		if !ok {
			// A live pane may name a task that was not loaded yet.
			if title = s.TaskTitle(id); title == "" || title == id {
				return
			}
			rec = domain.Record{Kind: "task", ID: id}
		}
		out = append(out, workItem{rec: rec, title: title, status: rec.StringProp("status"), part: part})
	}
	if own != "" {
		add(own, "current")
		delete(ids, own)
	}
	if !w.all {
		return out
	}
	at := len(out)
	for id := range ids {
		add(id, "")
	}
	slices.SortFunc(out[at:], newer)
	return out
}
