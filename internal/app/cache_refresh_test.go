package app

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// wroteEverything is what another process says that wrote more than it can name.
func wroteEverything(ctx context.Context, raw *sql.DB, st *store.Store) error {
	if _, err := raw.ExecContext(ctx, `INSERT OR REPLACE INTO record_signals(ref_kind, ref_id) VALUES('*', '*')`); err != nil {
		return err
	}
	_, err := st.CheckOutside(ctx)
	return err
}

// shownOf is all that the refresh makes, without how it keeps count.
func shownOf(a *App) map[string]any {
	out := map[string]any{
		"task links": a.taskIndex.links, "projects": a.projectIdx.projects, "in project": a.projectIdx.inProject,
		"keys": a.keymap.AllBindings(),
	}
	for _, key := range listKeys() {
		out["list "+string(key)] = a.ui.listOf(key)
	}
	for _, l := range cachedLists {
		if l.waits() {
			out["list "+l.noun()], _ = a.ui.pageList(l.noun(), false)
		}
	}
	c := reflect.ValueOf(&a.ui.cache).Elem()
	for i := range c.NumField() {
		switch name := c.Type().Field(i).Name; name {
		case "lists", "stored", "listed", "viewed", "reworded", "epoch", "pipeSteps", "belongs": // two funcs are never equal
		default:
			out[name] = reflect.NewAt(c.Field(i).Type(), c.Field(i).Addr().UnsafePointer()).Elem().Interface()
		}
	}
	return out
}

// A window that took in one write after another shows what a new window shows that reads
// everything, and the lists are those that the store gives.
func TestRefreshAfterWritesEqualsAFullLoad(t *testing.T) {
	seed := uint64(time.Now().UnixNano())
	r := rand.New(rand.NewPCG(seed, 1))
	var done []string
	defer func() {
		if t.Failed() {
			t.Logf("seed %d, last steps:\n%s", seed, strings.Join(done[max(0, len(done)-12):], "\n"))
		}
	}()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "bright.db")
	stores := make([]*store.Store, 2)
	for i := range stores {
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		stores[i] = st
	}
	mine := stores[0]
	if _, err := mine.CheckOutside(ctx); err != nil { // starts the watch
		t.Fatal(err)
	}
	cat := catalog.NewDefault()
	a := New(Options{Store: mine, Catalog: cat})

	kinds := []string{"task", "task", "document", "turn", "turn", "lane", "run", "project", "pane", "step", "pipeline", "checklist", "checklist_item", "binding", "theme", "tag", "noun", "noun", "question", "decision", "made_up"}
	pick := func(from ...string) string { return from[r.IntN(len(from))] }
	id := func(kind string) string {
		if kind == "noun" {
			return pick("task", "turn", "document", "made_up")
		}
		return fmt.Sprintf("%s-%d", kind, r.IntN(7))
	}
	ref := func() domain.Ref { k := kinds[r.IntN(len(kinds))]; return domain.Ref{Kind: k, ID: id(k)} }
	props := func(kind string) map[string]any {
		all := map[string]any{
			"title": pick("Alpha", "beta", "Gamma ray", "alpha", "Delta #urgent"), "body": pick("x", "alpha", ""), "projectId": id("project"), "taskId": id("task"),
			"parentId": id(kind), "paneId": id("pane"), "laneId": id("lane"), "pipelineId": id("pipeline"), "checklistId": id("checklist"),
			"tags": []string{pick("red", "blue")}, "order": r.IntN(4), "status": pick("todo", "done", "running"), "response": pick("one", "two"),
			"captureSource": "hook", "key": pick("x", "g x", "z z"), "action": "ui.page.goto", "mode": pick("normal", "insert"), "color": "red",
			"labelProp": pick("title", "body"), "themeId": id("theme"), "prompt": "say", "marked": r.IntN(2) == 0,
		}
		if kind == "task" || kind == "project" {
			delete(all, "parentId") // a circle is no tree
		}
		for k := range all {
			if r.IntN(3) == 0 {
				delete(all, k)
			} else if r.IntN(8) == 0 {
				all[k] = nil
			}
		}
		return all
	}
	settings := map[string][]any{
		"ui.show_archived": {true, false, false}, "ui.theme": {"theme-1", "theme-2"}, domain.AllRepliesSetting: {true, false},
		"ui.modal_filter_mode": {"fuzzy", "substring", "exact"}, "ui.inline_autotag": {true, false},
	}
	edges := []string{"tracks", "in_project", "references", "claims", "tagged", "projectId", "has_step"}
	write := func(st *store.Store) string {
		x, y := ref(), ref()
		var err error
		var what string
		switch op := r.IntN(22); op {
		case 0, 1, 2, 3, 4:
			what = "create " + x.String()
			_, err = st.Create(ctx, x.Kind, x.ID, props(x.Kind))
		case 5, 6, 7:
			what = "patch " + x.String()
			_, err = st.Patch(ctx, x, props(x.Kind))
		case 8:
			what = "archive " + x.String()
			_, err = st.Archive(ctx, x)
		case 9:
			what = "unarchive " + x.String()
			_, err = st.Unarchive(ctx, x)
		case 10:
			what = "delete " + x.String()
			err = st.Delete(ctx, x)
		case 11, 12, 13:
			edge := pick(edges...)
			what = fmt.Sprintf("relate %s %s %s", x, edge, y)
			_, err = st.Relate(ctx, x, edge, y, map[string]any{"n": r.IntN(2)})
		case 14:
			if rels, _ := st.AllRelations(ctx); len(rels) > 0 {
				rel := rels[r.IntN(len(rels))]
				what = fmt.Sprintf("unrelate %s %s %s", rel.From, rel.Edge, rel.To)
				err = st.Unrelate(ctx, rel.From, rel.Edge, rel.To)
			}
		case 15:
			what = fmt.Sprintf("relink %s %s", x, y)
			_, err = st.Relink(ctx, x, y)
		case 16:
			what = fmt.Sprintf("rename %s %s", x, y)
			_, err = st.Patch(ctx, x, map[string]any{"id": y.ID, "kind": y.Kind})
		case 17:
			what = "archive together"
			all, _ := st.List(ctx, domain.Query{Kind: x.Kind})
			var refs []domain.Ref
			for _, rec := range all[:min(3, len(all))] {
				refs = append(refs, rec.Ref())
			}
			_, err = st.ArchiveBatch(ctx, refs)
		case 18:
			what = "undo"
			_, err = st.Undo(ctx)
		case 19, 20:
			key := pick("ui.show_archived", "ui.theme", domain.AllRepliesSetting, "ui.modal_filter_mode", "ui.inline_autotag")
			value := settings[key][r.IntN(len(settings[key]))]
			what = fmt.Sprintf("set %s %v", key, value)
			_, err = st.Upsert(ctx, "setting", key, map[string]any{"value": value})
		case 21:
			if r.IntN(3) > 0 {
				what = "settle turns"
				_, err = st.SettleTurns(ctx, "")
			} else {
				what = "make all links again"
				err = st.BackfillRefRelations(ctx)
			}
		}
		return fmt.Sprintf("%s (%v)", what, err)
	}
	look := func(on *App, tag, project, search string) {
		on.ui.activeTagFilter, on.ui.activeProjectFilter = tag, project
		on.ui.searchBuf.Set(search)
	}
	var tag, project, search string
	partial := 0
	for step := range 500 {
		switch n := r.IntN(20); {
		case n < 13:
			done = append(done, "here: "+write(mine))
		case n < 18:
			done = append(done, "outside: "+write(stores[1]))
			if _, err := mine.CheckOutside(ctx); err != nil {
				t.Fatal(err)
			}
		case n == 18:
			tag, project, search = pick("", "", "", "red"), pick("", "", "", "project-1", "project-2"), pick("", "alpha", "alpha", "x")
			done = append(done, fmt.Sprintf("look at tag %q project %q search %q", tag, project, search))
			a.ui.cache.epoch = -1 // as the tag filter does
		case n == 19:
			done = append(done, fmt.Sprintf("an epoch without a name (%v)", mine.BackfillRefRelations(ctx)))
		}
		if r.IntN(8) == 0 {
			project = "" // with one, every list is made again
		}
		if step > 20 && r.IntN(4) == 0 {
			continue // several writes in one refresh
		}
		look(a, tag, project, search)
		before := a.lib.dataVersion()
		a.refreshCacheIfNeeded()
		if a.lib.dataVersion() != before && a.ui.listedAt("nothing") != a.lib.dataVersion() {
			partial++
		}
		cold, err := store.Open(mine.Path()) // it has nothing in memory, so that its lists come from the tables
		if err != nil {
			t.Fatal(err)
		}
		inTables := map[string][]domain.Record{}
		for _, kind := range []string{"task", "document", "turn", "lane", "noun", ""} {
			q := domain.Query{Kind: kind, Search: search, Mode: a.search.filterModeFor("*"), Tag: tag, IncludeArchived: a.ui.settingBool("ui.show_archived", false)}
			if inTables[kind], err = cold.List(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		rels, err := cold.AllRelations(ctx)
		if err != nil {
			t.Fatal(err)
		}
		b := New(Options{Store: cold, Catalog: cat})
		look(b, tag, project, search)
		b.refreshCacheIfNeeded()
		got, want := shownOf(a), shownOf(b)
		for name := range want {
			if !reflect.DeepEqual(got[name], want[name]) {
				t.Errorf("step %d: %s is\n%.1500v\nafter a full load it is\n%.1500v", step, name, got[name], want[name])
			}
		}
		archived := a.ui.settingBool("ui.show_archived", false)
		for _, kind := range []string{"task", "document", "turn", "lane", "noun", ""} {
			q := domain.Query{Kind: kind, Search: search, Mode: a.search.filterModeFor("*"), Tag: tag, IncludeArchived: archived}
			if !reflect.DeepEqual(a.ui.cache.stored.List(q), inTables[kind]) {
				t.Errorf("step %d: the list of %q is not the one of the tables", step, kind)
			}
		}
		_ = cold.Close()
		if len(rels)+len(a.ui.cache.dotRels) > 0 && !reflect.DeepEqual(a.ui.cache.dotRels, rels) {
			t.Errorf("step %d: the relations are not those of the store", step)
		}
		if t.Failed() {
			return
		}
	}
	if partial < 50 {
		t.Errorf("only %d refreshes were partial", partial)
	}
}

// BenchmarkRefresh is what a window does after one write, with 5,000 records and 23,000 relations.
func BenchmarkRefresh(b *testing.B) {
	ctx := context.Background()
	path := filepath.Join(b.TempDir(), "bright.db")
	st, err := store.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	if err := store.SeedDefaults(ctx, st); err != nil {
		b.Fatal(err)
	}
	seeded, _ := st.List(ctx, domain.Query{IncludeArchived: true})
	_ = st.Close()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		b.Fatal(err)
	}
	tx, err := raw.Begin()
	if err != nil {
		b.Fatal(err)
	}
	at := func(i int) string {
		return time.Date(2026, 1, 1, 0, 0, i, i*1000, time.UTC).Format(time.RFC3339Nano)
	}
	exec := func(query string, args ...any) {
		if _, err := tx.Exec(query, args...); err != nil {
			b.Fatal(err)
		}
	}
	kinds := []string{"turn", "document", "turn", "pane", "task", "worktree", "turn", "lane", "context", "run"}
	text := strings.Repeat("What was done and why. ", 40)
	for i := range 5000 - len(seeded) {
		exec(`INSERT INTO records VALUES(?,?,?,?,?,?)`, kinds[i%10], fmt.Sprintf("b-%d", i),
			fmt.Sprintf(`{"title":"Record %d","status":"done","body":%q,"response":%q,"captureSource":"hook","taskId":"b-%d","projectId":"proj-%d","tags":["a","b"]}`, i, text, text, i%400*10+4, i%12), at(i), at(i), i)
	}
	for i := range 12 {
		exec(`INSERT INTO records VALUES('project',?,?,?,?,1)`, fmt.Sprintf("proj-%d", i), fmt.Sprintf(`{"title":"Project %d"}`, i), at(i), at(i))
	}
	edges := []string{"taskId", "projectId", "tracks", "references", "tagged", "paneId", "in_project", "claims"}
	for i := range 23000 {
		from, to, id := i%4000, (i+i/4000)%400*10+4, "b-%d"
		kind := "task"
		if e := edges[i%8]; e == "projectId" || e == "in_project" {
			kind, to, id = "project", (i+i/4000)%12, "proj-%d"
		}
		exec(`INSERT OR REPLACE INTO relations VALUES(?,?,?,?,?,'{"auto":true}',?)`, kinds[from%10], fmt.Sprintf("b-%d", from), edges[i%8]+strings.Repeat("_", i/8000), kind, fmt.Sprintf(id, to), at(i))
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	_ = raw.Close()
	if st, err = store.Open(path); err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	if raw, err = sql.Open("sqlite", path); err != nil {
		b.Fatal(err)
	}
	defer raw.Close()
	rels, _ := st.AllRelations(ctx)
	if len(rels) < 22000 {
		b.Fatalf("only %d relations", len(rels))
	}
	a := New(Options{Store: st, Catalog: catalog.NewDefault()})
	a.refreshCacheIfNeeded()
	n := 0
	for _, bench := range []struct {
		name    string
		project string
		write   func() error
	}{
		{"everything", "", func() error { return wroteEverything(ctx, raw, st) }},
		{"document updated", "", func() error {
			_, err := st.Patch(ctx, domain.Ref{Kind: "document", ID: "b-101"}, map[string]any{"body": fmt.Sprint(n)})
			return err
		}},
		{"turn updated", "", func() error {
			_, err := st.Patch(ctx, domain.Ref{Kind: "turn", ID: "b-102"}, map[string]any{"response": fmt.Sprint(n)})
			return err
		}},
		{"document updated, in a project", "proj-1", func() error {
			_, err := st.Patch(ctx, domain.Ref{Kind: "document", ID: "b-101"}, map[string]any{"body": fmt.Sprint("p", n)})
			return err
		}},
		{"turn created", "", func() error {
			_, err := st.Create(ctx, "turn", "", map[string]any{"prompt": "x", "response": "y", "captureSource": "hook", "taskId": "b-4", "projectId": "proj-1"})
			return err
		}},
		{"relation created", "", func() error {
			_, err := st.Relate(ctx, domain.Ref{Kind: "lane", ID: "b-7"}, "tracks", domain.Ref{Kind: "task", ID: fmt.Sprint("n-", n)}, nil)
			return err
		}},
	} {
		b.Run(bench.name, func(b *testing.B) {
			b.ReportAllocs()
			a.ui.activeProjectFilter = bench.project
			a.refreshCacheIfNeeded()
			for range b.N {
				b.StopTimer()
				n++
				if err := bench.write(); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				a.refreshCacheIfNeeded()
			}
		})
	}
}
