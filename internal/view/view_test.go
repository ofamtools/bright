package view

import (
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

// fake is a Source with a few stored views and tasks.
type fake struct{ views, tasks []domain.Record }

func (f fake) Records(kind string) iter.Seq[domain.Record] {
	if kind == "view" {
		return slices.Values(f.views)
	}
	return slices.Values([]domain.Record(nil))
}
func (f fake) Find(kind, _ string) []domain.Record {
	if kind == "task" {
		return f.tasks
	}
	return nil
}
func (f fake) Record(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }
func (f fake) Schemas() []domain.NounSchema            { return nil }
func (f fake) Style(string) (string, string)           { return "◆", "cyan" }
func (f fake) Label(ref domain.Ref) string             { return ref.ID }
func (f fake) Projects(domain.Ref) []domain.Record     { return nil }
func (f fake) Graph(domain.Ref, int) page.Graph        { return page.Graph{} }
func (f fake) Flag(_ string, fallback bool) bool       { return fallback }

func stored(id string, layout any) domain.Record {
	return domain.Record{Kind: "view", ID: id, Props: map[string]any{"layout": layout}}
}

func section(parts ...any) map[string]any {
	return map[string]any{"show": "section", "text": "ROWS", "parts": parts}
}

// when uses the key bindings' evaluator over the record's own properties, the item's
// @names and focused; each repeats a node for the records a query finds.
func TestWhenAndEach(t *testing.T) {
	root := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Root", "status": "blocked"}}
	src := fake{tasks: []domain.Record{
		{Kind: "task", ID: "t2", Props: map[string]any{"title": "Mine", "parentId": "t1", "status": "done"}},
		{Kind: "task", ID: "t3", Props: map[string]any{"title": "Mine too", "parentId": "t1"}},
		{Kind: "task", ID: "t4", Props: map[string]any{"title": "Someone else's", "parentId": "t9"}},
	}}
	text := func(name, when string) any {
		return map[string]any{"show": "text", "text": name, "when": when}
	}
	v, err := Parse(stored("mine", section(
		text("shown: status", "status==blocked"),
		text("hidden: status", "status!=blocked"),
		text("shown: no such property", "!nothing"),
		text("shown: focused", "focused && page==show"),
		text("hidden: two clauses", "status==blocked && nothing"),
		map[string]any{"show": "text", "value": "title", "each": map[string]any{"kind": "task", "filters": map[string]any{"parentId": "$id"}}, "when": "!status"},
	)))
	if err != nil {
		t.Fatal(err)
	}
	facts := domain.Facts{Page: "show", FocusedKind: "task", FocusedID: "t1", HasFocus: true}
	b, err := v.Bind(root, src, facts)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, sp := range b.Spots() {
		got = append(got, sp.Record().ID)
	}
	// Three rows of the root that hold, then the one child without a status.
	if want := []string{"t1", "t1", "t1", "t3"}; !slices.Equal(got, want) {
		t.Fatalf("spots are of %v, want %v", got, want)
	}
	if to := b.Spots()[3].Opens(); to.ID != "t3" {
		t.Fatalf("enter on a found record opens %v, want t3", to)
	}

	// A sorted query compares numbers as numbers (20 before 100), puts records without the
	// value last, and breaks ties by creation time, then ID.
	at := func(sec int) time.Time { return time.Date(2026, 1, 1, 0, 0, sec, 0, time.UTC) }
	kid := func(id string, order any, made int) domain.Record {
		return domain.Record{Kind: "task", ID: id, CreatedAt: at(made), Props: map[string]any{"parentId": "t1", "order": order}}
	}
	src = fake{tasks: []domain.Record{kid("none", nil, 1), kid("hundred", 100, 2), kid("tieB", 30, 5), kid("zero", 0, 0), kid("tieA", 30, 5), kid("twenty", 20, 9), kid("early", 30, 4)}}
	v, err = Parse(stored("sorted", section(map[string]any{"show": "text", "value": "id", "each": map[string]any{
		"kind": "task", "filters": map[string]any{"parentId": "$id"}, "sortBy": "order",
	}})))
	if err != nil {
		t.Fatal(err)
	}
	b, _ = v.Bind(root, src, facts)
	got = nil
	for _, sp := range b.Spots() {
		got = append(got, sp.Record().ID)
	}
	if want := []string{"twenty", "early", "tieA", "tieB", "hundred", "zero", "none"}; !slices.Equal(got, want) {
		t.Fatalf("sorted by order: %v, want %v", got, want)
	}
}

// A layout that cannot be drawn never leaves the place blank: the generic view is drawn,
// and the problem names the node.
func TestBrokenViewsFallBackAndSayWhy(t *testing.T) {
	root := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Root"}}
	use := func(id string) map[string]any {
		return map[string]any{"show": "stack", "parts": []any{map[string]any{"use": id}}}
	}
	for name, tc := range map[string]struct {
		views []domain.Record
		want  string
	}{
		"a view that uses itself through another": {
			[]domain.Record{stored("a", use("b")), stored("b", use("a"))}, `view "a" uses itself (a > b > a)`,
		},
		"a use of a view that does not exist": {
			[]domain.Record{stored("a", use("gone"))}, `layout.parts[0]: there is no view "gone" to use`,
		},
		"a layout that is not JSON": {
			[]domain.Record{stored("a", `{"show": "stack", `)}, "view a: layout: bad JSON",
		},
		"a component that is not built yet": {
			[]domain.Record{stored("a", map[string]any{"show": "tabs"})}, `view a: layout: "tabs" is not built yet`,
		},
		"a missing view": {nil, `there is no view "a"`},
	} {
		b := For(fake{views: tc.views}, root, "show", "a", domain.Facts{})
		if !strings.Contains(b.Problem(), tc.want) {
			t.Errorf("%s: problem %q, want it to say %q", name, b.Problem(), tc.want)
		}
		if b.View() != Generic || b.Len() == 0 {
			t.Errorf("%s: drew %q with %d spots, want the generic view", name, b.View(), b.Len())
		}
	}
}

// Every built-in view parses, and binds for a record of a noun it was not made for.
func TestBuiltinsDrawAnyRecord(t *testing.T) {
	rec := domain.Record{Kind: "widget", ID: "w1", Props: map[string]any{"name": "A widget"}}
	for _, id := range []string{"record.show", "record.hero", "record.details", "task.show"} {
		if b := For(fake{}, rec, "show", id, domain.Facts{}); b.Problem() != "" || b.View() != id {
			t.Errorf("%s: drew %q, problem %q", id, b.View(), b.Problem())
		}
	}
}
