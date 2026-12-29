package view

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func layoutOf(t *testing.T, text string) Layout {
	t.Helper()
	l, err := ReadLayout(text)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

const twoBranches = `{"show":"stack","parts":[
	{"name":"heading","show":"line","parts":[{"name":"title","value":"title"},{"name":"branch","text":"on {defaultBranch}"}]},
	{"name":"rows","show":"section","each":{"kind":"worktree"},"parts":[{"show":"line","parts":[{"show":"glyph"},{"name":"branch","value":"branch"}]}]}]}`

// Every node of every built-in view has an address that finds it and only it, and every
// built-in slot has a name.
func TestEverySlotHasAnAddress(t *testing.T) {
	for _, v := range catalog.BuiltinViews() {
		l, err := ReadLayout(v.Props()["layout"])
		if err != nil {
			t.Fatal(err)
		}
		all := l.spots()
		for i, s := range all {
			address := addressOf(all, i)
			if at := find(all, address); !slices.Equal(at, []int{i}) {
				t.Errorf("%s: %q finds %v, want only %d", v.ID, address, at, i)
			}
			if s.parent >= 0 && s.node["name"] == nil {
				t.Errorf("%s: slot %s has no name", v.ID, address)
			}
		}
	}
	l := layoutOf(t, twoBranches)
	all := l.spots()
	want := []string{"layout", "heading", "title", "heading.branch", "rows", "rows.1", "rows.1.1", "rows.branch"}
	if got := addresses(all); !slices.Equal(got, want) {
		t.Fatalf("addresses %v, want %v", got, want)
	}
	if _, err := l.Address("branch"); err == nil || !strings.Contains(err.Error(), "heading.branch, rows.branch") {
		t.Fatalf("an address that fits two slots: %v", err)
	}
}

// A slot turns into a field, a text, a group or another view, keeps its name, when and
// style, and loses what it can no longer use. A section keeps its rows.
func TestSetTurnsASlotIntoSomethingElse(t *testing.T) {
	for _, tc := range []struct{ slot, change, want string }{
		{"title", `{"value":["response","summary"]}`, `{"name":"title","value":["response","summary"]}`},
		{"title", `{"text":"{title}!","style":{"bold":true}}`, `{"name":"title","style":{"bold":true},"text":"{title}!"}`},
		{"title", `{"parts":[{"value":"id"}]}`, `{"name":"title","parts":[{"value":"id"}],"show":"line"}`},
		{"heading", `{"value":"title"}`, `{"name":"heading","value":"title"}`},
		{"heading", `{"use":"record.hero"}`, `{"name":"heading","use":"record.hero"}`},
		{"rows.1", `{"text":"x"}`, `{"text":"x"}`},
	} {
		l := layoutOf(t, twoBranches)
		var change map[string]any
		_ = json.Unmarshal([]byte(tc.change), &change)
		if _, err := l.Set(tc.slot, change, nil); err != nil {
			t.Fatal(err)
		}
		node, _ := l.Node(tc.slot)
		if got, _ := json.Marshal(node); string(got) != tc.want {
			t.Errorf("%s %s = %s, want %s", tc.slot, tc.change, got, tc.want)
		}
	}
	l := layoutOf(t, twoBranches)
	if _, err := l.Set("rows", map[string]any{"text": "ROWS"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Address("rows.branch"); err != nil {
		t.Errorf("a new title took the rows of the section: %v", err)
	}
}

func TestAddMoveRemoveAndRestore(t *testing.T) {
	l, came := layoutOf(t, twoBranches), layoutOf(t, twoBranches)
	check := func(what string, err error, want ...string) {
		t.Helper()
		if got := addresses(l.spots()); err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s: %v (%v), want %v", what, got, err, want)
		}
	}
	at, err := l.Add(Target{Before: "title"}, map[string]any{"name": "new", "value": "id"})
	if at != "new" {
		t.Fatalf("added %q", at)
	}
	check("add", err, "layout", "heading", "new", "title", "heading.branch", "rows", "rows.1", "rows.1.1", "rows.branch")
	_, err = l.Move("new", Target{After: "heading.branch"})
	check("move", err, "layout", "heading", "title", "heading.branch", "new", "rows", "rows.1", "rows.1.1", "rows.branch")
	if _, err := l.Move("heading", Target{Into: "heading"}); err == nil {
		t.Fatal("a slot moved into itself")
	}
	_, err = l.Remove("heading.branch")
	check("remove", err, "layout", "heading", "title", "new", "rows", "rows.1", "rows.1.1", "branch")
	check("restore", l.Restore("heading.branch", came), "layout", "heading", "title", "heading.branch", "new", "rows", "rows.1", "rows.1.1", "rows.branch")
}

// lib is a Library with two nouns, whose records also have one property nobody declares.
type lib struct{ views map[string]domain.Record }

func (l lib) Schemas() []domain.NounSchema {
	return []domain.NounSchema{
		{Kind: "turn", Properties: []domain.PropertySpec{{Name: "response"}, {Name: "summary"}, {Name: "taskId", Type: domain.PropRef, TargetKind: "task"}}},
		{Kind: "task", Properties: []domain.PropertySpec{{Name: "title"}, {Name: "priority"}}},
	}
}
func (l lib) View(id string) (domain.Record, bool) { rec, ok := l.views[id]; return rec, ok }
func (l lib) ViewIDs() []string                    { return []string{"record.hero", "part"} }
func (l lib) Holds(_ []string, prop string) bool   { return prop == "mood" }
func (l lib) Actions() []string                    { return []string{"task.cycle_status"} }

// A bad slot is named with what is possible, the closest first. What only looks odd is a note.
func TestCheckNamesWhatIsWrong(t *testing.T) {
	l := lib{views: map[string]domain.Record{
		"part": stored("part", map[string]any{"name": "back", "use": "mine"}), "record.hero": stored("record.hero", map[string]any{"value": "title"}),
	}}
	for slot, want := range map[string]string{
		`{"value":"respnse"}`:                        `unknown property "respnse" of turn. Possible: response, `,
		`{"value":"summary.title"}`:                  `"summary.title" leads nowhere: summary is not a reference. Possible: taskId`,
		`{"value":"taskId.prority"}`:                 `unknown property "prority" of task. Possible: priority, `,
		`{"value":"@lable"}`:                         `there is no @lable. Possible: @label, `,
		`{"show":"bagde","value":"response"}`:        `unknown component "bagde". Possible: badge, `,
		`{"use":"record.hro"}`:                       `there is no view "record.hro". Possible: record.hero, `,
		`{"use":"part"}`:                             `view "mine" would use itself (mine > part > mine)`,
		`{"text":"by {response"}`:                    `opens a { without a } after it`,
		`{"value":"response","when":"summary=x"}`:    `when "summary=x" cannot be read`,
		`{"value":"response","when":"summary &&"}`:   `when "summary &&" cannot be read`,
		`{"value":"response","style":{"colr":"x"}}`:  `style has no "colr". Possible: color, `,
		`{"value":"response","style":{"color":"x"}}`: `unknown colour "x"`,
		`{"vaule":"response"}`:                       `a slot has no "vaule". Possible: value, `,
		`{"value":"response","each":{"of":"tag"}}`:   `each cannot list "tag". Possible: tags, `,
		`{"value":"response","on":{"enter":"task"}}`: `there is no action "task". Possible: task.cycle_status`,
	} {
		rec := stored("mine", `{"show":"stack","parts":[{"value":"response"},`+slot+`]}`)
		rec.Props["noun"] = "turn"
		if err := Check(rec, l).Added(Report{}); err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "2: ") {
			t.Errorf("%s\n got: %v\nwant: 2: … %s", slot, err, want)
		}
	}
	rec := stored("mine", `{"show":"stack","parts":[{"value":"mood"},{"value":"priority"},{"text":"{'a word'}{taskId.title}","when":"!summary && {@label}!=x || focused"}]}`)
	rec.Props["noun"] = "turn"
	report := Check(rec, l)
	if err := report.Added(Report{}); err != nil {
		t.Errorf("refused: %v", err)
	}
	if notes := report.NotesOn(Whole); len(notes) != 2 || !strings.Contains(notes[0], "records have it") || !strings.Contains(notes[1], "declared by task") {
		t.Errorf("notes: %q", notes)
	}
}

// The check knows the @values that each source gives. A new source needs a row in offers.
func TestCheckKnowsEverySource(t *testing.T) {
	root := domain.Record{Kind: "view", ID: "v", Props: map[string]any{"title": "V", "tags": []any{"x"}, "layout": map[string]any{"value": "title"}}}
	src := fake{links: []Link{{Record: root, Live: true}}, graph: page.Graph{Root: root, Direct: []page.Neighbor{{Record: root}}, Indirect: []page.Neighbor{{Record: root}}, History: []domain.ChangeSet{{Undone: true}}}}
	for _, of := range sources {
		o, ok := offers[of]
		if !ok {
			t.Errorf("offers has no %q", of)
		}
		for _, g := range newBinder(src, domain.Facts{}, root, false).each(of, nil, "", item{rec: root}) {
			for name := range g.vars {
				if !slices.Contains(o.title, name) {
					t.Errorf("%s: the title offers @%s, which offers does not list", of, name)
				}
			}
			for _, it := range g.items {
				for name := range it.vars {
					if !slices.Contains(o.vars, name) {
						t.Errorf("%s: an item offers @%s, which offers does not list", of, name)
					}
				}
			}
		}
	}
}

// Format is read back as the same view.
func TestFormatKeepsTheView(t *testing.T) {
	for _, v := range catalog.BuiltinViews() {
		var back map[string]any
		if err := json.Unmarshal([]byte(Format(v.Props())), &back); err != nil {
			t.Fatalf("%s: %v\n%s", v.ID, err, Format(v.Props()))
		}
		back["seeded"] = "x"
		if catalog.ViewMark(back) != v.Mark() {
			t.Errorf("%s is another view after Format", v.ID)
		}
	}
}
