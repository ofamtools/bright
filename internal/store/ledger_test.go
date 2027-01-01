package store

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// ledgerStore is a store with the defaults, in a file that a second one can open.
func ledgerStore(t *testing.T) (st *Store, file string) {
	t.Helper()
	file = filepath.Join(t.TempDir(), "bright.db")
	st = openStore(t, file)
	if err := SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	return st, file
}

func openStore(t *testing.T, file string) *Store {
	t.Helper()
	st, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func number(t *testing.T, st *Store, query string) (n int) {
	t.Helper()
	if err := st.db.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func save(t *testing.T, st *Store, ref domain.Ref, props map[string]any) domain.Record {
	t.Helper()
	rec, err := st.Upsert(ByUser(t.Context()), ref.Kind, ref.ID, props)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestSavingTheSameWritesNothing(t *testing.T) {
	st, _ := ledgerStore(t)
	task, project := domain.Ref{Kind: "task", ID: "task-1"}, domain.Ref{Kind: "project", ID: "project-1"}
	type step struct {
		Name string `json:"name"`
		Done bool   `json:"done"`
		At   int64  `json:"at"`
	}
	steps := []step{{"b", true, 1766700000123456789}}
	made := save(t, st, task, map[string]any{"title": "Ship", "steps": steps})
	link, err := st.Relate(t.Context(), task, "in_project", project, map[string]any{"a": 1, "b": "x"})
	if err != nil {
		t.Fatal(err)
	}
	rows, told := number(t, st, `SELECT COUNT(*) FROM events`), 0
	defer st.Subscribe(func(domain.Event) { told++ })()

	again := save(t, st, task, map[string]any{"title": "Ship", "steps": steps, "gone": nil})
	relinked, err := st.Relate(t.Context(), task, "in_project", project, map[string]any{"b": "x", "a": 1})
	if err != nil {
		t.Fatal(err)
	}
	if n := number(t, st, `SELECT COUNT(*) FROM events`); n != rows || told != 0 {
		t.Errorf("%d new rows, %d notices", n-rows, told)
	}
	if !again.UpdatedAt.Equal(made.UpdatedAt) || !relinked.CreatedAt.Equal(link.CreatedAt) {
		t.Error("the record or the link looks newer than it is")
	}
	steps[0].At++ // differs only in a digit that a float cannot hold
	save(t, st, task, map[string]any{"steps": steps})
	if _, err := st.Relate(t.Context(), task, "in_project", project, map[string]any{"a": 2}); err != nil {
		t.Fatal(err)
	}
	if n := number(t, st, `SELECT COUNT(*) FROM events`); n != rows+2 {
		t.Errorf("%d rows for two changes", n-rows)
	}
}

func TestStateLeavesNoHistoryAndOtherProcessesSeeIt(t *testing.T) {
	st, file := ledgerStore(t)
	other := openStore(t, file)
	pane := domain.Ref{Kind: "pane", ID: "pane-1"}
	save(t, st, pane, map[string]any{"title": "Build", "runStatus": "idle"})
	for _, s := range []*Store{st, other} {
		if _, err := s.CheckOutside(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	rows := number(t, st, `SELECT COUNT(*) FROM events`)
	var seen []domain.Ref
	defer other.Subscribe(func(ev domain.Event) { seen = append(seen, ev.Ref) })()
	for i := range 5 {
		save(t, st, pane, map[string]any{"runStatus": []string{"running", "idle"}[i%2], "lastOutput": fmt.Sprint("line ", i)})
		if fresh, err := other.CheckOutside(t.Context()); err != nil || !fresh {
			t.Fatalf("change %d was not seen (%v)", i, err)
		}
	}
	if len(seen) != 5 || seen[4] != pane {
		t.Errorf("the other process heard of %v", seen)
	}
	if rec, _ := other.Get(t.Context(), pane); rec.StringProp("lastOutput") != "line 4" {
		t.Errorf("it reads %v", rec.Props)
	}
	if n := number(t, st, `SELECT COUNT(*) FROM events`); n != rows {
		t.Errorf("%d history rows", n-rows)
	}
	if n := number(t, st, `SELECT COUNT(*) FROM record_signals WHERE ref_kind <> '*'`); n != 1 {
		t.Errorf("%d signal rows for one record", n)
	}
	save(t, other, pane, map[string]any{"lastOutput": "mine"})
	if fresh, _ := other.CheckOutside(t.Context()); fresh {
		t.Error("its own change came back as one from outside")
	}
}

func TestOwnWriteDuringTheFirstLookIsNotFromOutside(t *testing.T) {
	st, _ := ledgerStore(t)
	st.outside.lock()
	_, _, version, event, signal, _, _, _, _, err := st.readOutside(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	save(t, st, domain.Ref{Kind: "task", ID: "task-mine"}, map[string]any{"title": "Mine"})
	st.outside.advance(version, event, signal)
	st.outside.unlock()
	if last := number(t, st, `SELECT MAX(seq) FROM events`); int64(last) <= event || !st.outside.ownEvent(int64(last)) {
		t.Errorf("event %d after %d is not known as our own", last, event)
	}
}

func TestAnEditOfAPaneIsKeptAndUndoneWithoutItsState(t *testing.T) {
	st, _ := ledgerStore(t)
	pane := domain.Ref{Kind: "pane", ID: "pane-1"}
	save(t, st, pane, map[string]any{"title": "Before", "runStatus": "running", "lastOutput": "a"})
	save(t, st, pane, map[string]any{"title": "After", "runStatus": "idle", "lastOutput": "b"})
	save(t, st, pane, map[string]any{"runStatus": "needs_input", "lastOutput": "c"})

	changes, err := st.RecordHistory(t.Context(), pane, 10)
	if err != nil || len(changes) != 2 || len(changes[0].Changes) != 1 || changes[0].Changes[0].Field != "title" {
		t.Fatalf("history: %+v (%v)", changes, err)
	}
	if _, err := st.Undo(t.Context()); err != nil {
		t.Fatal(err)
	}
	rec, err := st.Get(t.Context(), pane)
	if err != nil || rec.Title() != "Before" || rec.StringProp("runStatus") != "needs_input" || rec.StringProp("lastOutput") != "c" {
		t.Errorf("after undo: %v (%v)", rec.Props, err)
	}
}

func TestTheNounAndTheSettingSayWhatIsKept(t *testing.T) {
	t.Parallel()
	st, _ := ledgerStore(t)
	pane, noun := domain.Ref{Kind: "pane", ID: "pane-1"}, domain.Ref{Kind: "noun", ID: "pane"}
	setting := domain.Ref{Kind: "setting", ID: KeepAllHistorySetting}
	save(t, st, pane, map[string]any{"title": "Build", "runStatus": "idle"})
	kept := func(status string) bool {
		save(t, st, pane, map[string]any{"runStatus": status})
		changes, err := st.RecordHistory(t.Context(), pane, 1)
		if err != nil {
			t.Fatal(err)
		}
		return changes[0].EventKind == "record.updated" && changes[0].After.StringProp("runStatus") == status
	}
	if kept("running") {
		t.Error("kept by default")
	}
	save(t, st, setting, map[string]any{"value": true})
	if !kept("idle") {
		t.Error("not kept with the setting on")
	}
	save(t, st, setting, map[string]any{"value": false})

	// The mark belongs to the user: taken out of the noun, it does not come back.
	rec, err := st.Get(t.Context(), noun)
	if err != nil {
		t.Fatal(err)
	}
	props := rec.Props["properties"].([]any)
	for _, p := range props {
		if p := p.(map[string]any); p["name"] == "runStatus" {
			delete(p, "history")
		}
	}
	save(t, st, noun, map[string]any{"properties": props})
	if err := SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	if !kept("needs_input") {
		t.Error("not kept although the noun no longer says so")
	}
}

func TestTheWriteAheadFileHasALimit(t *testing.T) {
	st, _ := ledgerStore(t)
	if n := number(t, st, `PRAGMA journal_size_limit`); n != 16<<20 {
		t.Errorf("limit %d", n)
	}
}

// A question that became a decision is one record under two names.
func TestAMovedQuestionFollowsTheRulesOfADecision(t *testing.T) {
	st, _ := ledgerStore(t)
	ctx := ByUser(t.Context())
	noun, old, now := domain.Ref{Kind: "noun", ID: "decision"}, domain.Ref{Kind: "question", ID: "ques-1"}, domain.Ref{Kind: "decision", ID: "ques-1"}
	pane := domain.Ref{Kind: "pane", ID: "pane-1"}
	rec, err := st.Get(ctx, noun)
	if err != nil {
		t.Fatal(err)
	}
	props := rec.Props["properties"].([]any)
	for _, p := range props {
		if p := p.(map[string]any); p["name"] == "unread" {
			p["history"] = domain.HistoryLatest
		}
	}
	save(t, st, noun, map[string]any{"properties": props})
	save(t, st, old, map[string]any{"title": "Which?", "questionKind": "my_question"})
	save(t, st, old, map[string]any{"title": "Which one?", "unread": false})
	if _, err := st.Relate(ctx, pane, "captured", old, nil); err != nil {
		t.Fatal(err)
	}
	rows := func() int { return number(t, st, `SELECT COUNT(*) FROM events`) }
	expect := func(what string, before, want int) {
		t.Helper()
		if n := rows() - before; n != want {
			t.Errorf("%s: %d history rows, want %d", what, n, want)
		}
	}

	at := rows()
	for range 2 {
		if _, err := st.Patch(ctx, old, map[string]any{"kind": "decision"}); err != nil {
			t.Fatal(err)
		}
	}
	expect("moved twice", at, 1)
	at = rows()
	if _, err := st.Relate(ctx, pane, "captured", old, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Patch(ctx, old, map[string]any{"unread": true}); err != nil {
		t.Fatal(err)
	}
	expect("the same link and a latest-only change, under the old name", at, 0)
	if _, err := st.ArchiveBatch(ctx, []domain.Ref{old}); err != nil {
		t.Fatal(err)
	}
	if c, _ := st.RecordHistory(ctx, now, 1); len(c) != 1 || c[0].After.Props["unread"] != nil {
		t.Errorf("archived under the old name, the history has %+v", c)
	}

	// Undo of the archiving, the move and the new title leaves one record.
	for range 3 {
		if _, err := st.Undo(ctx); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.Get(ctx, now)
	if err != nil || got.Title() != "Which?" || got.BoolProp("archived") {
		t.Errorf("after undo: %v (%v)", got, err)
	}
	if n := number(t, st, `SELECT COUNT(*) FROM records WHERE id='ques-1'`); n != 1 {
		t.Errorf("%d records", n)
	}
}

func TestAnotherStartWritesNoHistory(t *testing.T) {
	t.Parallel()
	st, _ := ledgerStore(t)
	rows := number(t, st, `SELECT COUNT(*) FROM events`)
	if err := SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	if n := number(t, st, `SELECT COUNT(*) FROM events`); n != rows {
		t.Errorf("%d history rows", n-rows)
	}
}

// A database from before the property gets it with its mark: the first batch ran there long ago.
func TestAnOlderDatabaseLeavesOutWhenAPaneLastWorked(t *testing.T) {
	t.Parallel()
	st, _ := ledgerStore(t)
	noun := domain.Ref{Kind: "noun", ID: "pane"}
	rec, err := st.Get(t.Context(), noun)
	if err != nil {
		t.Fatal(err)
	}
	isIt := func(p any) bool { return p.(map[string]any)["name"] == domain.LastWorkProp }
	save(t, st, noun, map[string]any{"properties": slices.DeleteFunc(rec.Props["properties"].([]any), isIt)})
	if _, err := st.db.Exec(`DELETE FROM records WHERE kind='seed' AND id='history-pane-last-work-v1'`); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	if rec, err = st.Get(t.Context(), noun); err != nil {
		t.Fatal(err)
	}
	props := rec.Props["properties"].([]any)
	at := slices.IndexFunc(props, isIt)
	if at < 0 || props[at].(map[string]any)["history"] != domain.HistoryLatest {
		t.Errorf("%s is not marked: %v", domain.LastWorkProp, at)
	}
}
