package topics

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/page/talk"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-tui/value"
)

type row struct {
	id    string
	depth int
	count int
	last  time.Time
	score int
}

func (r row) topicID() string { return r.id }
func (r row) found() bool     { return r.score > 0 }
func (r row) rank() int       { return r.score }

func (r row) line(rec domain.Record, about talk.Topics, s page.Snapshot) declarative.Line {
	return declarative.Line{Key: r.id, Record: rec, Values: func() []value.Field {
		age := "-"
		if r.count > 0 {
			age = domain.AgeSince(r.last, s.Now())
		}
		return []value.Field{
			declarative.Flag("starred", s.Starred(rec)),
			{Name: "indent", Value: value.IntOf(2 * min(r.depth, 6))},
			declarative.Toned("mark", about.Mark(r.id), cmp.Or(rec.StringProp("color"), "teal")),
			declarative.Text("title", rec.Title()),
			declarative.Flag("dimRow", r.score == 0 || r.count == 0),
			declarative.Text("countStr", fmt.Sprintf("%4d", r.count)),
			declarative.Text("ageStr", fmt.Sprintf("%4s", age)),
		}
	}}
}

type badge struct {
	kind, label string
	recs        []domain.Record
}

func (b badge) kindName() string         { return b.kind }
func (b badge) title() string            { return b.label }
func (b badge) records() []domain.Record { return b.recs }

type aboutLine struct{ label, text string }

func (a aboutLine) parts() (string, string) { return a.label, a.text }

type records struct {
	about  talk.Topics
	rows   []row
	said   map[string][]talk.Exchange
	linked map[string][]badge
	panes  map[string]string
	pills  refpill.Set
	style  view.MarkdownStyle
}

func (r records) names() refpill.Set                       { return r.pills }
func (r records) writtenIn() view.MarkdownStyle            { return r.style }
func (r records) topics() talk.Topics                      { return r.about }
func (r records) tree() []row                              { return r.rows }
func (r records) saidAbout(topicID string) []talk.Exchange { return r.said[topicID] }
func (r records) linkedTo(topicID string) []badge          { return r.linked[topicID] }
func (r records) whereSaid(ex talk.Exchange) string        { return r.panes[ex.Turn().StringProp("paneId")] }
func (r records) rowOf(topicID string) int {
	return slices.IndexFunc(r.rows, func(x row) bool { return x.topicID() == topicID })
}

func (r records) bestMatch() int {
	best := 0
	for i, x := range r.rows {
		if x.rank() > r.rows[best].rank() {
			best = i
		}
	}
	return best
}

func load(s page.Snapshot, match domain.FilterMatcher) records {
	r := records{about: talk.LoadTopics(s), said: map[string][]talk.Exchange{}, linked: map[string][]badge{}, panes: map[string]string{}, pills: refpill.For(s).Names(), style: view.StyleOf(s)}
	topics := r.about.All()
	if len(topics) == 0 {
		return r
	}
	senders := talk.LoadSenders(s)
	var all []talk.Exchange
	for turn := range s.Records("turn") {
		if len(r.about.Of(turn.ID)) > 0 {
			all = append(all, senders.Exchange(s, turn))
			if id := turn.StringProp("paneId"); id != "" && r.panes[id] == "" {
				r.panes[id] = s.PaneTitle(id)
			}
		}
	}
	slices.SortStableFunc(all, func(a, b talk.Exchange) int { return a.Turn().CreatedAt.Compare(b.Turn().CreatedAt) })
	direct := map[string][]domain.Ref{}
	for _, rel := range s.Relations("") {
		for _, ends := range [][2]domain.Ref{{rel.From, rel.To}, {rel.To, rel.From}} {
			if topic, other := ends[0], ends[1]; topic.Kind == "topic" && other.Kind != "topic" && other.Kind != "turn" {
				direct[topic.ID] = append(direct[topic.ID], other)
			}
		}
	}
	for _, rec := range topics {
		said := r.about.Only(all, rec.ID)
		r.said[rec.ID] = said
		r.linked[rec.ID] = badges(s, rec, said, direct[rec.ID])
	}
	r.rows = r.treeRows(topics, r.about.AllUses(all), match)
	return r
}

func badges(s page.Snapshot, topic domain.Record, said []talk.Exchange, direct []domain.Ref) []badge {
	order, found, seen := []string{"pane", "task", "lane", "project"}, map[string][]domain.Record{}, map[domain.Ref]bool{}
	add := func(ref domain.Ref) {
		if ref.ID == "" || seen[ref] {
			return
		}
		seen[ref] = true
		rec, ok := s.Current(ref)
		if !ok {
			return
		}
		if !slices.Contains(order, ref.Kind) {
			order = append(order, ref.Kind)
		}
		found[ref.Kind] = append(found[ref.Kind], rec)
	}
	add(domain.Ref{Kind: "project", ID: topic.StringProp("projectId")})
	for _, ref := range direct {
		add(ref)
	}
	for _, ex := range slices.Backward(said) {
		for _, kind := range order[:3] {
			add(domain.Ref{Kind: kind, ID: ex.Turn().StringProp(kind + "Id")})
		}
	}
	var out []badge
	for _, kind := range order {
		if recs := found[kind]; len(recs) > 0 {
			out = append(out, badge{kind: kind, label: plural(len(recs), strings.ReplaceAll(kind, "_", " ")), recs: recs})
		}
	}
	return out
}

func (r records) treeRows(topics []domain.Record, uses []talk.Use, match domain.FilterMatcher) []row {
	used, below := map[string]talk.Use{}, map[string][]string{}
	for _, u := range uses {
		used[u.TopicID()] = u
	}
	for _, rec := range topics {
		parent := r.about.Parent(rec.ID)
		if r.about.Within(parent, rec.ID) {
			parent = ""
		}
		below[parent] = append(below[parent], rec.ID)
	}
	var out []row
	var walk func(parent string, depth int) bool
	walk = func(parent string, depth int) bool {
		ids := below[parent]
		slices.SortStableFunc(ids, func(a, b string) int { return used[b].Last().Compare(used[a].Last()) })
		any := false
		for _, id := range ids {
			at := len(out)
			out = append(out, row{id: id, depth: depth, count: used[id].Count(), last: used[id].Last(), score: r.score(id, match)})
			inside := walk(id, depth+1)
			if !out[at].found() && !inside {
				out = out[:at]
				continue
			}
			any = true
		}
		return any
	}
	walk("", 0)
	return out
}

func (r records) score(id string, match domain.FilterMatcher) int {
	rec, _ := r.about.Get(id)
	names := strings.Join(domain.TopicNames(rec), " · ")
	score, ok := match.MatchFields(rec.Title(), "", names+" "+rec.StringProp("description"))
	if !ok {
		return 0
	}
	return max(1, score)
}

func (r records) aboutLines(id string) []aboutLine {
	rec, ok := r.about.Get(id)
	if !ok {
		return nil
	}
	var parts []string
	for _, other := range r.about.All() {
		if r.about.Parent(other.ID) == id {
			parts = append(parts, other.Title())
		}
	}
	var out []aboutLine
	for _, line := range []aboutLine{
		{"", cmp.Or(strings.Join(strings.Fields(rec.StringProp("description")), " "), "No description yet. enter writes one.")},
		{"Also", strings.Join(domain.SplitTopicNames(rec.StringProp("otherNames")), ", ")},
		{"Part of", r.about.Title(r.about.Parent(id))},
		{"Parts", strings.Join(parts, ", ")},
	} {
		if _, txt := line.parts(); txt != "" {
			out = append(out, line)
		}
	}
	return out
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
