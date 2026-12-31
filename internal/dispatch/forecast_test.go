package dispatch_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

type forecastBench struct {
	*testing.T
	st *store.Store
	d  *dispatch.Dispatcher
}

func newForecastBench(t *testing.T) forecastBench {
	t.Helper()
	for _, name := range []string{"PANE_ID", "PROJECT_ID"} { // the tests can run in a pane
		for _, prefix := range []string{"MABUCHII_", "MAB_", "BRIGHT_"} {
			t.Setenv(prefix+name, "")
		}
	}
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	for ref, props := range map[domain.Ref]map[string]any{
		{Kind: "project", ID: "p"}: {"title": "Laundry"},
		{Kind: "task", ID: "top"}:  {"title": "Wash", "status": "todo", "priority": "p2", "level": 1, "projectId": "p"},
		{Kind: "task", ID: "sub"}:  {"title": "Dry", "status": "todo", "priority": "p2", "level": 2, "parentId": "top"},
		{Kind: "lane", ID: "l"}:    {"title": "Lane", "status": "planned"},
		{Kind: "lane", ID: "m"}:    {"title": "Merged", "laneStatus": "merged", "marked": true},
		{Kind: "lane", ID: "n"}:    {"title": "Merged below", "laneStatus": "merged", "parentId": "m"},
	} {
		if _, err := st.Create(ctx, ref.Kind, ref.ID, props); err != nil {
			t.Fatal(err)
		}
	}
	b := forecastBench{T: t, st: st, d: dispatch.New(st, catalog.NewDefault(), nil, nil)}
	b.refresh()
	return b
}

func (b forecastBench) refresh() {
	b.Helper()
	if _, err := b.st.NewWindow().Refresh(context.Background()); err != nil {
		b.Fatal(err)
	}
}

// asSaved writes a value as the store keeps it. Nothing, an empty text and off are the same.
func asSaved(t *testing.T, value any) string {
	t.Helper()
	if value == "" || value == false {
		value = nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// What the owner sees before an action has run is what it then does.
func TestForecastIsWhatTheActionDoes(t *testing.T) {
	for _, c := range []struct {
		action string
		args   map[string]any
	}{
		{"record.toggle_star", map[string]any{"kind": "task", "id": "top"}},
		{"record.set", map[string]any{"kind": "task", "id": "top", "key": "status", "value": "done"}},
		{"record.set", map[string]any{"kind": "task", "id": "top", "key": "priority", "value": "p0"}},
		{"task.cycle_status", map[string]any{"id": "sub"}},
		{"task.complete", map[string]any{"id": "top"}},
		{"task.mark_today", map[string]any{"id": "sub"}},
		{"task.create", map[string]any{"title": "Iron", "projectId": "p"}},
		{"task.add_subtask", map[string]any{"id": "top", "title": "Fold"}},
		{"comment.add", map[string]any{"body": "Mind the wool", "taskId": "top"}},
		{"tag.add", map[string]any{"kind": "task", "id": "top", "tag": "soon"}},
		{"relation.add", map[string]any{"fromKind": "task", "fromId": "sub", "edge": "blocks", "toKind": "task", "toId": "top"}},
		{"record.delete", map[string]any{"kind": "task", "id": "sub"}},
		{"bulk.archive", nil},
		{"bulk.archive", map[string]any{"refs": "task:top,lane:m", "clearMarks": false}},
		{"lane.archive_finished", nil},
		{"lane.archive_finished", map[string]any{"id": "m"}},
	} {
		t.Run(c.action, func(t *testing.T) {
			b, ctx := newForecastBench(t), context.Background()
			f, ok := b.d.Forecast(c.action, c.args, b.st.Latest())
			if !ok {
				t.Fatal("nothing is known beforehand")
			}
			if _, err := b.d.Execute(ctx, c.action, f.Args()); err != nil {
				t.Fatal(err)
			}
			for _, p := range f.Change().Parts() {
				rec, err := b.st.Get(ctx, p.Ref())
				if err != nil {
					t.Fatal(err)
				}
				for name, want := range p.Patch() {
					if name == "archivedAt" {
						continue // the action looks at the clock itself
					}
					is, _ := rec.Prop(name)
					if got, want := asSaved(t, is), asSaved(t, want); got != want {
						t.Errorf("%s of %s is %s, foreseen was %s", name, p.Ref(), got, want)
					}
				}
			}
			for _, l := range f.Change().Links() {
				from, edge, to := l.Ends()
				links, err := b.st.Related(ctx, from, edge)
				if err != nil {
					t.Fatal(err)
				}
				there := false
				for _, r := range links {
					there = there || r.From == from && r.To == to
				}
				if there == l.Gone() {
					t.Errorf("%s %s %s: there is %v", from, edge, to, there)
				}
			}
		})
	}
}

func TestWhatStartsOrStopsWorkWaitsToBeSaved(t *testing.T) {
	b := newForecastBench(t)
	set := func(kind, id, key string, value any) (string, map[string]any) {
		return "record.set", map[string]any{"kind": kind, "id": id, "key": key, "value": value}
	}
	for i, known := range []func() (string, map[string]any){
		func() (string, map[string]any) { return set("lane", "l", "status", "running") },
		func() (string, map[string]any) { return "pane.spawn", map[string]any{"harness": "shell"} },
		func() (string, map[string]any) { return "record.undo", nil },
	} {
		action, args := known()
		if _, ok := b.d.Forecast(action, args, b.st.Latest()); ok {
			t.Errorf("%d: %s is shown before it is saved", i, fmt.Sprint(action, args))
		}
	}
	action, args := set("lane", "l", "title", "Another name")
	if _, ok := b.d.Forecast(action, args, b.st.Latest()); !ok {
		t.Error("the title of a lane has to wait")
	}
	if _, err := b.st.Upsert(context.Background(), "setting", dispatch.ConfirmFirstSetting, map[string]any{"value": "lane.title"}); err != nil {
		t.Fatal(err)
	}
	b.refresh()
	if _, ok := b.d.Forecast(action, args, b.st.Latest()); ok {
		t.Error("the setting is not heard")
	}
}
