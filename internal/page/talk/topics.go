// Package talk is a conversation with an agent, one exchange at a time, and the topics that
// its parts are about. By pane and Topics both show conversations with it.
package talk

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Topics is every topic and which exchanges are about it.
type Topics struct {
	byID   map[string]domain.Record
	byTurn map[string][]domain.TopicLink // in the order of the text
}

func LoadTopics(s page.Snapshot) Topics {
	t := Topics{byID: map[string]domain.Record{}, byTurn: map[string][]domain.TopicLink{}}
	for _, rec := range s.Find("topic", "") {
		t.byID[rec.ID] = rec
	}
	if len(t.byID) == 0 {
		return t
	}
	for _, rel := range s.Relations(domain.TopicEdge) {
		if link, ok := domain.ReadTopicLink(rel); ok && t.byID[link.TopicID].ID != "" {
			t.byTurn[link.TurnID] = append(t.byTurn[link.TurnID], link)
		}
	}
	for _, links := range t.byTurn {
		slices.SortFunc(links, func(a, b domain.TopicLink) int {
			return cmp.Or(cmp.Compare(startOf(a), startOf(b)), cmp.Compare(a.TopicID, b.TopicID))
		})
	}
	return t
}

func startOf(link domain.TopicLink) int {
	for _, part := range link.Parts {
		if part.In == "prompt" {
			return part.At
		}
	}
	return 0
}

func (t Topics) Get(id string) (domain.Record, bool) {
	rec, ok := t.byID[id]
	return rec, ok
}

func (t Topics) Title(id string) string { return t.byID[id].Title() }

// All is every topic, by name.
func (t Topics) All() []domain.Record {
	out := make([]domain.Record, 0, len(t.byID))
	for _, rec := range t.byID {
		out = append(out, rec)
	}
	slices.SortFunc(out, func(a, b domain.Record) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Title()), strings.ToLower(b.Title())), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Of is the topics of a turn.
func (t Topics) Of(turnID string) []domain.TopicLink { return t.byTurn[turnID] }

// Parent is the topic that a topic is part of, or "" when it stands alone.
func (t Topics) Parent(id string) string {
	parent := t.byID[id].StringProp("parentId")
	if t.byID[parent].ID == "" || parent == id {
		return ""
	}
	return parent
}

// Within reports whether a topic is another one or a part of it, at any depth.
func (t Topics) Within(id, above string) bool {
	for range len(t.byID) + 1 {
		if id == above {
			return id != ""
		}
		if id = t.Parent(id); id == "" {
			return false
		}
	}
	return false
}

// About says which parts of a turn are about a topic or a part of it. No parts means all.
func (t Topics) About(turnID, topicID string) (parts []domain.TopicPart, ok bool) {
	whole := false
	for _, link := range t.byTurn[turnID] {
		if t.Within(link.TopicID, topicID) {
			ok, whole = true, whole || len(link.Parts) == 0
			parts = append(parts, link.Parts...)
		}
	}
	if whole {
		return nil, true
	}
	return parts, ok
}

// Use is how often a topic is spoken of in some exchanges, and when last.
type Use struct {
	id    string
	count int
	last  time.Time
}

func (u Use) TopicID() string { return u.id }
func (u Use) Count() int      { return u.count }
func (u Use) Last() time.Time { return u.last }

// UseOf counts exchanges as one use, under any name.
func UseOf(id string, list []Exchange) Use {
	u := Use{id: id}
	for _, ex := range list {
		u.add(ex.Turn().CreatedAt)
	}
	return u
}

// Uses counts the topics that these exchanges are about, the last one first. A topic counts
// its parts too, as choosing it shows them.
func (t Topics) Uses(list []Exchange) []Use {
	direct := map[string]bool{}
	for _, ex := range list {
		for _, link := range t.byTurn[ex.Turn().ID] {
			direct[link.TopicID] = true
		}
	}
	return t.count(list, func(id string) bool { return direct[id] })
}

// AllUses also counts the topics that only have parts which are spoken of.
func (t Topics) AllUses(list []Exchange) []Use {
	return t.count(list, func(string) bool { return true })
}

func (t Topics) count(list []Exchange, keep func(id string) bool) []Use {
	uses := map[string]*Use{}
	for _, ex := range list {
		seen := map[string]bool{}
		for _, link := range t.byTurn[ex.Turn().ID] {
			for id := link.TopicID; id != "" && !seen[id]; id = t.Parent(id) {
				seen[id] = true
				if !keep(id) {
					continue
				}
				if uses[id] == nil {
					uses[id] = &Use{id: id}
				}
				uses[id].add(ex.Turn().CreatedAt)
			}
		}
	}
	out := make([]Use, 0, len(uses))
	for _, u := range uses {
		out = append(out, *u)
	}
	slices.SortFunc(out, func(a, b Use) int {
		return cmp.Or(b.Last().Compare(a.Last()), cmp.Compare(b.Count(), a.Count()), cmp.Compare(a.TopicID(), b.TopicID()))
	})
	return out
}

func (u *Use) add(at time.Time) {
	u.count++
	if at.After(u.last) {
		u.last = at
	}
}

// Only keeps the exchanges about a topic; all of them without one.
func (t Topics) Only(list []Exchange, topicID string) []Exchange {
	if topicID == "" {
		return list
	}
	var out []Exchange
	for _, ex := range list {
		if _, ok := t.About(ex.Turn().ID, topicID); ok {
			out = append(out, ex)
		}
	}
	return out
}

// Without keeps the exchanges that have no topic.
func (t Topics) Without(list []Exchange) []Exchange {
	return slices.DeleteFunc(slices.Clone(list), func(ex Exchange) bool { return len(t.byTurn[ex.Turn().ID]) > 0 })
}

func (t Topics) colorName(id string) string { return t.byID[id].StringProp("color") }

// Color is the colour of a topic, and Mark its icon.
func (t Topics) Color(id string, pal render.Palette) vt.Color {
	return pal.SemanticColor(cmp.Or(t.colorName(id), "teal"))
}

func (t Topics) Mark(id string) string { return cmp.Or(t.byID[id].StringProp("icon"), "◈") }
