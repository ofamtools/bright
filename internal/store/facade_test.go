package store

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// warmStore has a window, so that it answers from memory. other is another process.
func warmStore(t *testing.T) (mine, other *Store, w *Window) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bright.db")
	mine, other = openStore(t, path), openStore(t, path)
	if _, err := mine.CheckOutside(t.Context()); err != nil { // starts the watch
		t.Fatal(err)
	}
	w = mine.NewWindow()
	if _, err := w.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	return mine, other, w
}

// sameAsTables compares what a store answers with what stands in the tables.
func sameAsTables(t *testing.T, s *Store, refs []domain.Ref) {
	t.Helper()
	ctx := t.Context()
	cold := openStore(t, s.Path())
	defer cold.Close()
	same := func(what string, got, want any, err, wantErr error) {
		t.Helper()
		if !reflect.DeepEqual(got, want) || errors.Is(err, ErrNotFound) != errors.Is(wantErr, ErrNotFound) {
			t.Errorf("%s is\n%.900v (%v)\nand the tables have\n%.900v (%v)", what, got, err, want, wantErr)
		}
	}
	for _, ref := range refs {
		got, err := s.Get(ctx, ref)
		want, wantErr := cold.Get(ctx, ref)
		same(ref.String(), got, want, err, wantErr)
		links, err := s.Related(ctx, ref, "")
		wantLinks, wantErr := cold.Related(ctx, ref, "")
		same("what is linked to "+ref.String(), links, wantLinks, err, wantErr)
		graph, err := s.ConnectedGraph(ctx, ref, 2)
		wantGraph, wantErr := cold.ConnectedGraph(ctx, ref, 2)
		same("the graph of "+ref.String(), graph, wantGraph, err, wantErr)
	}
	for _, q := range []domain.Query{{}, {Kind: "task"}, {Kind: "task", IncludeArchived: true, Limit: 3}, {IncludeArchived: true}, {Search: "alpha"}} {
		got, err := s.List(ctx, q)
		want, wantErr := cold.List(ctx, q)
		same(fmt.Sprintf("the list of %+v", q), got, want, err, wantErr)
	}
	counts, err := s.CountByKindOptions(ctx, true)
	wantCounts, wantErr := cold.CountByKindOptions(ctx, true)
	same("the count", counts, wantCounts, err, wantErr)
}

// The memory is never told to read everything here, and still has what the tables have, whoever
// wrote. A write of another process counts before CheckOutside has seen it.
func TestTheStoreAnswersFromMemoryWhatStandsInTheTables(t *testing.T) {
	t.Parallel()
	mine, other, w := warmStore(t)
	ctx := t.Context()
	r := rand.New(rand.NewPCG(1, 2))
	var refs []domain.Ref
	for _, kind := range []string{"task", "document", "setting", "question", "decision"} {
		for i := range 4 {
			refs = append(refs, domain.Ref{Kind: kind, ID: fmt.Sprintf("%s-%d", kind, i)})
		}
	}
	pick := func() domain.Ref { return refs[r.IntN(len(refs))] }
	for step := range 150 {
		s, x, y := mine, pick(), pick()
		if r.IntN(3) == 0 {
			s = other
		}
		// Many of these fail, because the record is not there. That is fine: nothing may change then.
		switch r.IntN(8) {
		case 0, 1:
			_, _ = s.Create(ctx, x.Kind, x.ID, map[string]any{"title": "Alpha", "value": step, "parentId": y.ID, "tags": []any{"a"}})
		case 2, 3:
			_, _ = s.Patch(ctx, x, map[string]any{"title": fmt.Sprint("Beta ", step), "projectId": y.ID})
		case 4:
			_, _ = s.Relate(ctx, x, "references", y, map[string]any{"n": step})
		case 5:
			_ = s.Delete(ctx, x)
		case 6:
			_, _ = s.Archive(ctx, x)
		case 7:
			_, _ = s.Undo(ctx)
		}
		if step%5 == 0 {
			if _, err := mine.CheckOutside(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if step%11 == 0 {
			if _, err := w.Refresh(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if step%3 == 0 {
			sameAsTables(t, mine, []domain.Ref{x, y})
		}
		if t.Failed() {
			t.Fatalf("step %d", step)
		}
	}
	sameAsTables(t, mine, refs)
}

func TestAWindowShowsAFrozenListAndEveryOwnWrite(t *testing.T) {
	mine, _, w := warmStore(t)
	ctx := t.Context()
	ref := domain.Ref{Kind: "task", ID: "new"}
	if _, err := w.Get(ctx, ref); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a record that is not there: %v", err)
	}
	if _, err := mine.Create(ctx, "task", "new", map[string]any{"title": "New", "tags": []any{"a"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Get(ctx, ref); err != nil {
		t.Errorf("the window does not know the new record: %v", err)
	}
	if n := len(w.List(domain.Query{Kind: "task"})); n != 0 {
		t.Errorf("the list has %d tasks before the window was refreshed", n)
	}
	changed, err := w.Refresh(ctx)
	if err != nil || changed.Whole() || !changed.Kind("task") {
		t.Errorf("the refresh says %+v (%v)", changed, err)
	}
	if n := len(w.List(domain.Query{Kind: "task"})); n != 1 {
		t.Errorf("the list has %d tasks after the refresh", n)
	}
	got, err := mine.Get(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	got.Props["title"], got.Props["tags"].([]any)[0] = "changed by the caller", "b"
	if again, _ := mine.Get(ctx, ref); again.Title() != "New" || again.Props["tags"].([]any)[0] != "a" {
		t.Errorf("a caller changed the memory: %v", again.Props)
	}
}

func TestAWindowLearnsOfReadsAndLinksThatWere(t *testing.T) {
	mine, other, w := warmStore(t)
	ctx := t.Context()
	pipe, step := domain.Ref{Kind: "pipeline", ID: "p1"}, domain.Ref{Kind: "step", ID: "s1"}
	save(t, mine, pipe, map[string]any{"title": "one"})
	save(t, mine, step, map[string]any{"title": "one"})
	for i, st := range []*Store{mine, other, mine} {
		if err := st.AddSourceRead(ctx, domain.SourceRead{Source: domain.PullsSource, Items: i}); err != nil {
			t.Fatal(err)
		}
		if _, err := mine.CheckOutside(ctx); err != nil {
			t.Fatal(err)
		}
		if reads, err := w.SourceReads(ctx, domain.PullsSource, 2); err != nil || len(reads) != min(i+1, 2) || reads[0].Items != i {
			t.Errorf("after read %d the window has %v (%v)", i, reads, err)
		}
	}
	for _, tc := range []struct {
		name  string
		write func() error
		want  bool
	}{
		{"never linked", func() error { return nil }, false},
		{"linked", func() error { _, err := mine.Relate(ctx, pipe, "has_step", step, nil); return err }, true},
		{"taken out", func() error { return mine.Unrelate(ctx, pipe, "has_step", step) }, true},
	} {
		if err := tc.write(); err != nil {
			t.Fatal(err)
		}
		if got, err := w.EverLinked(ctx, pipe, "has_step"); err != nil || got != tc.want {
			t.Errorf("%s: %v (%v), want %v", tc.name, got, err, tc.want)
		}
	}
}

func TestAWindowKeepsSideRowsAndHistoryUntilTheyChange(t *testing.T) {
	mine, _, w := warmStore(t)
	ctx := t.Context()
	ref := domain.Ref{Kind: "task", ID: "t1"}
	save(t, mine, ref, map[string]any{"title": "one"})
	for i, title := range []string{"two", "one", "two"} {
		save(t, mine, ref, map[string]any{"title": title})
		if err := mine.SaveCheck(ctx, MessageCheck{MessageID: fmt.Sprint("m", i), Kind: "x"}); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			past, err := w.RecordHistory(ctx, ref, 30)
			want, wantErr := mine.RecordHistory(ctx, ref, 30)
			if err != nil || wantErr != nil || !reflect.DeepEqual(past, want) {
				t.Errorf("the history has %d changes, want %d (%v, %v)", len(past), len(want), err, wantErr)
			}
			if checks, err := w.OpenChecks(ctx); err != nil || len(checks) != i+1 {
				t.Errorf("%d checks, want %d (%v)", len(checks), i+1, err)
			}
		}
	}
}
