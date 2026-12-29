// Package worklinks says which lanes and tasks a pane works on, or did. By pane shows them.
package worklinks

import (
	"cmp"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// How a pane has to do with a lane, the closest first.
const (
	worksIn  = iota // it is the lane's own pane, took the lane, or had a turn in it
	linkedTo        // it works on a lane below this one, or is linked in another way
	leads           // it only leads the lane
)

// Item is a task or a lane that a pane works on, or did.
type Item struct {
	rec    domain.Record
	title  string
	status string
	part   string // "current", "last", "leads" or nothing
}

func (w Item) ID() string            { return w.rec.Ref().String() }
func (w Item) At() time.Time         { return w.rec.UpdatedAt }
func (w Item) Record() domain.Record { return w.rec }
func (w Item) Name() string          { return w.title }
func (w Item) State() string         { return w.status }
func (w Item) Role() string          { return w.part }

func (w Item) as(part string) Item {
	w.part = part
	return w
}

// FirstID is the current one, or "".
func FirstID(items []Item) string {
	if len(items) == 0 {
		return ""
	}
	return items[0].Record().ID
}

// Links is what is stored about who works on what: the panes that lanes name, the lanes
// and tasks that panes and turns name, and the links between them.
type Links struct {
	recs      map[string]domain.Record
	lanes     map[string]map[string]int  // by pane, then lane: worksIn, linkedTo or leads
	tasks     map[string]map[string]bool // by pane
	laneTasks map[string]map[string]bool // by lane
	links     []domain.Relation          // held, so that no other slice gets its address
}

// Load reads the lanes, the turns by pane, and the links between any records.
func Load(s page.Snapshot, turns map[string][]domain.Record, links []domain.Relation) Links {
	w := Links{
		links: links, recs: map[string]domain.Record{},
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
	for _, rel := range links {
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

func (w Links) lane(pane, lane string, how int) {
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

// LanesOf is the lanes of a pane: the one it says it is in, or else its closest one that is
// worked on now, and then the others, those worked on now before the finished ones. Without all
// it is only the first.
func (w Links) LanesOf(s page.Snapshot, pane domain.Record, all bool) []Item {
	how := map[string]int{}
	for id, h := range w.lanes[pane.ID] {
		how[id] = h
	}
	own := pane.StringProp("laneId")
	if own != "" {
		how[own] = worksIn
	}
	var out []Item
	for id := range how {
		rec, ok := w.recs[id]
		if !ok {
			if rec, ok = s.Record(domain.Ref{Kind: "lane", ID: id}); !ok {
				continue
			}
		}
		out = append(out, Item{rec: rec, title: rec.Title(), status: rec.StringProp("laneStatus")})
	}
	if len(out) == 0 {
		return nil
	}
	first := slices.MinFunc(out, func(a, b Item) int {
		return cmp.Or(
			cmp.Compare(rank(a.Record().ID != own), rank(b.Record().ID != own)),
			cmp.Compare(rank(how[a.Record().ID] == leads), rank(how[b.Record().ID] == leads)),
			cmp.Compare(laneRank(a.State()), laneRank(b.State())),
			cmp.Compare(how[a.Record().ID], how[b.Record().ID]),
			newer(a, b))
	})
	slices.SortFunc(out, func(a, b Item) int {
		return cmp.Or(
			cmp.Compare(rank(a.Record().ID != first.Record().ID), rank(b.Record().ID != first.Record().ID)),
			cmp.Compare(laneRank(a.State()), laneRank(b.State())),
			cmp.Compare(how[a.Record().ID], how[b.Record().ID]),
			newer(a, b))
	})
	for i := range out {
		if how[out[i].Record().ID] == leads {
			out[i] = out[i].as("leads")
		}
	}
	if out[0] = out[0].as("current"); laneRank(out[0].State()) == 3 {
		out[0] = out[0].as("last")
	}
	if !all {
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

func newer(a, b Item) int {
	return cmp.Or(b.At().Compare(a.At()), cmp.Compare(a.Record().ID, b.Record().ID))
}

// TasksOf is the tasks of a pane: the one it is on, and then those
// of its links, its turns and its lanes, the last changed first.
func (w Links) TasksOf(s page.Snapshot, pane domain.Record, taskID string, lanes []Item, all bool) []Item {
	ids := map[string]bool{}
	for id := range w.tasks[pane.ID] {
		ids[id] = true
	}
	// A live pane without a task of its own is given one of those it is linked to. The task of
	// the lane it is in says more.
	stored, _ := s.Record(pane.Ref())
	own := stored.StringProp("taskId")
	if own == "" && len(lanes) > 0 && lanes[0].Role() == "current" {
		own = lanes[0].Record().StringProp("taskId")
	}
	own = cmp.Or(own, taskID)
	for _, lane := range lanes {
		for id := range w.laneTasks[lane.Record().ID] {
			ids[id] = true
		}
	}
	var out []Item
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
		out = append(out, Item{rec: rec, title: title, status: rec.StringProp("status"), part: part})
	}
	if own != "" {
		add(own, "current")
		delete(ids, own)
	}
	if !all {
		return out
	}
	at := len(out)
	for id := range ids {
		add(id, "")
	}
	slices.SortFunc(out[at:], newer)
	return out
}
