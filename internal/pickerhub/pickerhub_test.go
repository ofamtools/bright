package pickerhub

import (
	"fmt"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/store"
)

// window stands in for the app: it holds the lists that are open and notes what is asked of it.
type window struct {
	recs   []domain.Record
	asks   []picker.Ask
	chosen []func(picker.Item)
	did    []string
}

func rec(kind, id string, props map[string]any) domain.Record {
	return domain.Record{Kind: kind, ID: id, Props: props}
}

func newWindow() *window {
	return &window{recs: []domain.Record{
		rec("noun", "task", map[string]any{"opensOn": "tasks"}),
		rec("noun", "project", nil),
		rec("project", "p1", map[string]any{"title": "Mabuchii"}),
		rec("task", "t1", map[string]any{"title": "Fix it", "done": false}),
		rec("picker", "picker.nouns", map[string]any{"title": "Nouns", "pickerKind": "nouns"}),
		rec("picker", "picker.mine", map[string]any{"title": "Mine", "pickerKind": "records", "targetKind": "task"}),
	}}
}

func (w *window) note(format string, args ...any) {
	w.did = append(w.did, fmt.Sprintf(format, args...))
}

func (w *window) hub() Hub {
	specs := []catalog.ActionSpec{
		{ID: "record.delete", Noun: "record", Params: []catalog.ParamSpec{{Name: "id", Required: true}}},
		{ID: "task.close", Noun: "task", Params: []catalog.ParamSpec{{Name: "id", TargetKind: "task", Required: true}}},
		{ID: "task.assign", Noun: "task", Params: []catalog.ParamSpec{{Name: "id", TargetKind: "task", Required: true}, {Name: "projectId", TargetKind: "project"}}},
	}
	named := func(what string) func(string) { return func(s string) { w.note("%s %s", what, s) } }
	acted := func(what string) func(string, map[string]any) {
		return func(id string, args map[string]any) { w.note("%s %s %v", what, id, args) }
	}
	return New(Host{
		Schemas: func() []domain.NounSchema {
			return []domain.NounSchema{
				{Kind: "task", Plural: "Tasks", Properties: []domain.PropertySpec{{Name: "title", Type: domain.PropString}, {Name: "done", Type: domain.PropBool}}},
				{Kind: "project", Plural: "Projects"},
			}
		},
		Count: func(string) int { return 1 },
		Record: func(ref domain.Ref) (domain.Record, bool) {
			at := slices.IndexFunc(w.recs, func(r domain.Record) bool { return r.Ref() == ref })
			if at < 0 {
				return domain.Record{}, false
			}
			return w.recs[at], true
		},
		Records: func(q domain.Query) (out []domain.Record) {
			for _, r := range w.recs {
				if r.Kind == q.Kind && (q.Filters == nil || r.StringProp("targetKind") == q.Filters["targetKind"]) {
					out = append(out, r)
				}
			}
			return out
		},
		Actions: func() []catalog.ActionSpec { return specs },
		Spec:    func(id string) (catalog.ActionSpec, bool) { return catalog.ActionSpec{ID: id}, true },
		Keys:    func() map[string]string { return map[string]string{"task.close": "x"} },
		Pages: func() []page.PageTarget {
			return []page.PageTarget{{ID: "tasks", Label: "Tasks"}, {ID: "feed", Label: "Feed"}}
		},
		Fields: func(r domain.Record) []form.Field {
			return []form.Field{{Name: "title", Label: "Title", Type: domain.PropString, Value: r.Props["title"]}, {Name: "done", Label: "Done", Type: domain.PropBool, Value: r.Props["done"]}}
		},
		Values:   func(form.Field, bool) []picker.Item { return nil },
		Register: func(string) (domain.RegisterEntry, bool) { return domain.RegisterEntry{}, false },
		Pick: func(ask picker.Ask, _, _ bool, chosen func(picker.Item), _ func(picker.Item, string)) {
			w.asks, w.chosen = append(w.asks, ask), append(w.chosen, chosen)
		},
		Form:    func(ask form.Ask, _ bool, _ func(map[string]any)) { w.note("form %d", ask.StartIdx) },
		Refresh: func() {}, Close: func() { w.note("close") },
		Started: named("started"), Flat: named("flat"), Goto: named("goto"), Custom: named("custom"), Create: named("create"),
		Table: func(at int) { w.note("table %d", at) },
		Home:  func(r domain.Record) { w.note("home %s", r.ID) }, Relate: func(r domain.Record) { w.note("relate %s", r.ID) },
		Act:   func(sp catalog.ActionSpec) { w.note("act %s", sp.ID) },
		ActOn: func(sp catalog.ActionSpec, r domain.Record, _ bool) { w.note("act %s on %s", sp.ID, r.ID) },
		Yank:  func(slot string, r domain.Record, _ bool) { w.note("yank %s %s", slot, r.ID) },
		Ask:   acted("ask"), Bound: acted("bound"),
		Do: func(id string, args map[string]any) error { acted("do")(id, args); return nil },
	})
}

func (w *window) ids() (out []string) {
	for _, it := range w.asks[len(w.asks)-1].Items {
		out = append(out, it.ID)
	}
	return out
}

// choose picks rows one after the other, each in the list that the one before opened.
func (w *window) choose(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if !slices.Contains(w.ids(), id) {
			t.Fatalf("no row %q in %q: %v", id, w.asks[len(w.asks)-1].Title, w.ids())
		}
		w.chosen[len(w.chosen)-1](picker.Item{ID: id})
	}
}

func (w *window) wantRows(t *testing.T, want ...string) {
	t.Helper()
	if got := w.ids(); !slices.Equal(got, want) {
		t.Errorf("%q has the rows %v, want %v", w.asks[len(w.asks)-1].Title, got, want)
	}
}

func (w *window) wantDid(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(w.did, want) {
		t.Errorf("did %q, want %q", w.did, want)
	}
}

func TestHowAPickerStarts(t *testing.T) {
	conf := func(mode string, least int) *domain.Record {
		r := rec("picker", "p", map[string]any{"startMode": mode, "autoFilterMin": least})
		return &r
	}
	for _, tc := range []struct {
		name             string
		own, fallback    *domain.Record
		globalMin, items int
		want             bool
	}{
		{"10 rows", nil, nil, 11, 10, false},
		{"11 rows", nil, nil, 11, 11, true},
		{"no least number", nil, nil, 0, 1, true},
		{"always normal", conf("normal", 0), conf("filter", 0), 0, 99, false},
		{"always filter", conf("filter", 0), nil, 11, 1, true},
		{"the default picker says normal", nil, conf("normal", 0), 11, 99, false},
		{"auto wins over the default picker", conf("auto", 0), conf("normal", 0), 11, 11, true},
		{"its own number", conf("auto", 5), conf("auto", 20), 11, 5, true},
		{"the number of the default picker", conf("", 0), conf("auto", 20), 0, 19, false},
	} {
		if got := ResolveStartsInFilter(tc.own, tc.fallback, tc.globalMin, tc.items); got != tc.want {
			t.Errorf("%s: starts in the filter = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestChangeSavesTheNextModeAndMakesTheRecord(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	args := map[string]any{"id": "picker.jump"}
	for _, want := range []string{StartNormal, StartFilter, StartAuto} {
		got, _, err := Change(t.Context(), st, cycleStartMode, "Jump", args)
		if err != nil || got.StringProp("startMode") != want || got.Title() != "Jump" {
			t.Fatalf("got %q (%q, %v), want %q", got.StringProp("startMode"), got.Title(), err, want)
		}
	}
	if _, _, err := Change(t.Context(), st, cycleStartMode, "", map[string]any{"mode": "sideways"}); err == nil {
		t.Error("a mode that does not exist was saved")
	}
	if got, _, err := Change(t.Context(), st, toggleNounView, "", map[string]any{"scope": "help"}); err != nil || got.ID != "picker.help" || got.StringProp("defaultView") != byNoun {
		t.Errorf("help opens with %q (%v)", got.StringProp("defaultView"), err)
	}
}

// The open picker is meant, not the picker record below it, unless another one is named.
func TestWhichPickerChangesItsMode(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	below := rec("picker", "picker.below", nil)
	for _, tc := range []struct {
		id, want string
		at       Place
	}{
		{"picker.below", "picker.jump", Place{Overlay: "picker", PickerID: "picker.jump", Focused: below}},
		{"picker.below", "picker.palette", Place{Overlay: "palette", Focused: below}},
		{"picker.other", "picker.other", Place{Overlay: "palette", Focused: below}},
		{"", "picker.below", Place{Focused: below}},
		{"", defaultID, Place{}},
	} {
		if _, err := newWindow().hub().Run(t.Context(), st, cycleStartMode, map[string]any{"id": tc.id, "mode": StartNormal}, tc.at); err != nil {
			t.Fatal(err)
		}
		got, err := st.Get(t.Context(), pickerRef(tc.want))
		if err != nil || got.StringProp("startMode") != StartNormal {
			t.Errorf("%+v with %q did not change %s (%v)", tc.at, tc.id, tc.want, err)
		}
		_, _ = st.Upsert(t.Context(), "picker", tc.want, map[string]any{"startMode": StartAuto})
	}
}

func TestTheHubOfANoun(t *testing.T) {
	w := newWindow()
	w.hub().Nouns("")
	w.wantRows(t, "manage:", "history:", "project", "task")
	w.choose(t, "task")
	w.wantRows(t, "records", "actions", "bindings", "pages", "props", "schema", "list", "picker.mine")
	if !w.asks[1].HasParent || !w.asks[1].CanDrill {
		t.Error("the hub does not go back to the nouns")
	}
	w.choose(t, "actions")
	w.wantRows(t, "task.close", "task.assign", "record.delete")
	w.choose(t, "task.close", "t1") // it needs a task, so that is asked first
	w.wantDid(t, "close", "act task.close on t1")
}

func TestTheNounFirstViewGoesBackToTheFlatList(t *testing.T) {
	w := newWindow()
	w.hub().Nouns("help")
	w.wantRows(t, "flat:", "project", "task")
	w.choose(t, "flat:")
	w.wantDid(t, "close", "flat help")
}

func TestPagesThatNeedARecordAskForIt(t *testing.T) {
	for row, want := range map[string]string{"show:": "bound record.show map[id:t1 kind:task]", "edit:": "act record.set on t1"} {
		w := newWindow()
		w.hub().section("task", "pages", false)
		w.wantRows(t, "show:", "edit:", "tasks", dataPage)
		w.choose(t, row, "t1")
		w.wantDid(t, "close", want)
	}
}

func TestWhatToDoWithARecord(t *testing.T) {
	w := newWindow()
	w.hub().section("project", "records", false)
	w.choose(t, "p1")
	w.wantRows(t, "show", "edit", "delete", "on_it", "by_it", "edits", "yank") // a project has no page of its own
	w.choose(t, "by_it")
	w.wantRows(t, "relate:", "task.assign")
	w.choose(t, "task.assign")
	w.wantDid(t, "close", "ask task.assign map[projectId:p1]")
	w.did = nil
	w.hub().list("by_it", subject{kind: "project", rec: w.recs[2]}, false)
	w.choose(t, "relate:")
	w.wantDid(t, "close", "relate p1")

	w = newWindow()
	w.hub().section("task", "records", false)
	w.choose(t, "t1")
	w.wantRows(t, "show", "home", "edit", "delete", "on_it", "by_it", "edits", "yank")
	w.choose(t, "edits", "property", "done")
	w.wantDid(t, "do record.set map[id:t1 key:done kind:task value:true]")
}
