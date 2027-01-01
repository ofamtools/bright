package store

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func openMirrored(t *testing.T) (mine, other *Store, m *mirror) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bright.db")
	open := func() *Store {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	mine, other = open(), open()
	for i := range 30 {
		if _, err := mine.Create(ByUser(t.Context()), "document", fmt.Sprintf("doc-%02d", i), map[string]any{"title": "Doc", "projectId": "p1"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mine.CheckOutside(t.Context()); err != nil { // starts the watch
		t.Fatal(err)
	}
	m = newMirror(mine)
	if _, err := m.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	return mine, other, m
}

// What a write says of itself decides how much is read after it. Whatever does not say it has
// everything read.
func TestMirrorReadsOnlyWhatAWriteTouched(t *testing.T) {
	t.Parallel()
	doc := domain.Ref{Kind: "document", ID: "doc-03"}
	pipe := domain.Ref{Kind: "pipeline", ID: "pipe"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	patch := func(s *Store, ref domain.Ref, props map[string]any) {
		_, err := s.Patch(context.Background(), ref, props)
		must(err)
	}
	for _, tc := range []struct {
		name    string
		write   func(ctx context.Context, mine, other *Store)
		whole   bool
		records int
	}{
		{"a document", func(_ context.Context, mine, _ *Store) { patch(mine, doc, map[string]any{"body": "new"}) }, false, 1},
		{"a relation", func(ctx context.Context, mine, _ *Store) {
			_, err := mine.Relate(ctx, doc, "tagged", domain.Ref{Kind: "tag", ID: "x"}, nil)
			must(err)
		}, false, 0},
		{"a step and its link", func(ctx context.Context, mine, _ *Store) {
			_, err := mine.Create(ctx, "step", "s1", map[string]any{"pipelineId": pipe.ID})
			must(err)
		}, false, 1},
		{"a check", func(ctx context.Context, mine, _ *Store) { must(mine.MarkCheckSeen(ctx, "none")) }, false, 0},
		{"a document from outside", func(_ context.Context, _, other *Store) { patch(other, doc, map[string]any{"body": "new"}) }, false, 1},
		{"a new name from outside", func(ctx context.Context, _, other *Store) {
			_, err := other.Relink(ctx, doc, domain.Ref{Kind: "document", ID: "renamed"})
			must(err)
		}, false, 1},
		{"an undo from outside", func(ctx context.Context, _, other *Store) {
			_, err := other.Undo(ctx) // takes doc-29 away again
			must(err)
		}, false, 0},
		{"all links from outside", func(ctx context.Context, _, other *Store) { must(other.BackfillRefRelations(ctx)) }, true, 0},
		{"more from outside than is passed on", func(ctx context.Context, _, other *Store) {
			for i := range maxOutsideEvents + 1 {
				patch(other, doc, map[string]any{"body": fmt.Sprint(i)})
			}
		}, true, 0},
		{"an epoch without a name", func(_ context.Context, mine, _ *Store) {
			mine.mu.Lock()
			mine.moveEpochBlindLocked()
			mine.mu.Unlock()
		}, true, 0},
		{"an epoch past the log", func(_ context.Context, mine, _ *Store) {
			mine.epoch.Add(1)
			patch(mine, doc, map[string]any{"body": "new"})
		}, true, 0},
		{"more than the log holds", func(_ context.Context, mine, _ *Store) {
			for i := range maxLogged + 1 {
				mine.mu.Lock()
				mine.moveEpochLocked(wrote(domain.Ref{Kind: "document", ID: fmt.Sprintf("doc-%02d", i%30)}))
				mine.mu.Unlock()
			}
		}, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mine, other, m := openMirrored(t)
			tc.write(t.Context(), mine, other)
			if _, err := mine.CheckOutside(t.Context()); err != nil {
				t.Fatal(err)
			}
			got, err := mine.readSince(t.Context(), m.shown().Epoch(), true, wants{})
			if err != nil {
				t.Fatal(err)
			}
			if _, some := got.touchedOnly(); some == tc.whole || some && len(got.newRows()) != tc.records {
				t.Errorf("read %d records, some=%v; want %d records, whole=%v", len(got.newRows()), some, tc.records, tc.whole)
			}
			if _, err := m.Refresh(t.Context()); err != nil {
				t.Fatal(err)
			}
			sameAsStore(t, mine, m)
		})
	}
}

// sameAsStore compares a mirror with what the store lists.
func sameAsStore(t *testing.T, s *Store, m *mirror) {
	t.Helper()
	kinds, err := s.Kinds(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range append(kinds, "") {
		q := domain.Query{Kind: kind, IncludeArchived: true}
		if want, err := s.List(t.Context(), q); err != nil || !reflect.DeepEqual(m.shown().List(q), want) {
			t.Errorf("the mirror has other records of %q than the store (%v)", kind, err)
		}
	}
	if want, err := s.AllRelations(t.Context()); err != nil || len(want)+len(m.shown().Relations()) > 0 && !reflect.DeepEqual(m.shown().Relations(), want) {
		t.Errorf("the mirror has other relations than the store (%v)", err)
	}
}

// A write that lands while the mirror reads is in it then, or is read the next time.
func TestMirrorLosesNoWriteThatLandsWhileItReads(t *testing.T) {
	t.Parallel()
	mine, other, m := openMirrored(t)
	ctx := t.Context()
	var latest atomic.Pointer[domain.Record]
	var writers sync.WaitGroup
	for w := range 4 {
		writers.Go(func() {
			for i := range 60 {
				ref := domain.Ref{Kind: "document", ID: fmt.Sprintf("doc-%02d", (w*7+i)%30)}
				var err error
				switch i % 4 {
				case 0:
					var rec domain.Record
					if rec, err = mine.Create(ctx, "turn", fmt.Sprintf("turn-%d-%d", w, i), map[string]any{"taskId": "t1"}); err == nil {
						latest.Store(&rec)
					}
				case 1:
					_, err = mine.Patch(ctx, ref, map[string]any{"body": fmt.Sprint(w, i)})
				case 2:
					_, err = mine.Relate(ctx, ref, "references", domain.Ref{Kind: "task", ID: fmt.Sprint(i)}, nil)
				case 3:
					if w == 0 {
						_, err = other.Patch(ctx, ref, map[string]any{"outside": i})
					}
				}
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
	done := make(chan struct{})
	go func() { writers.Wait(); close(done) }()
	for over := false; !over; {
		select {
		case <-done:
			over = true
		default:
		}
		want := latest.Load()
		if _, err := mine.CheckOutside(ctx); err != nil {
			t.Fatal(err)
		}
		if m.shown().Epoch() == mine.Epoch() {
			continue
		}
		if _, err := m.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		if want != nil {
			if _, ok := m.shown().Record(want.Ref()); !ok {
				t.Fatalf("%s was saved before the mirror read, and is not in it", want.Ref())
			}
		}
	}
	sameAsStore(t, mine, m)
}

// SQLite gives the number of a row that was rolled back to the next writer. When that is another
// process, its write must not pass for ours.
func TestMirrorSeesOutsideWritesThatGotTheNumbersOfARollback(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		table string
		props map[string]any
	}{
		{"history", "events", map[string]any{"title": "new"}},
		{"signals", "record_signals", map[string]any{"lastOutput": "new"}},
	} {
		for _, end := range []string{"rollback", "failed commit"} {
			t.Run(tc.name+" after a "+end, func(t *testing.T) {
				mine, file := ledgerStore(t)
				save(t, mine, domain.Ref{Kind: "setting", ID: WindowLazyKindsSetting}, map[string]any{"value": ""})
				other := openStore(t, file)
				a, b, c := domain.Ref{Kind: "pane", ID: "a"}, domain.Ref{Kind: "pane", ID: "b"}, domain.Ref{Kind: "pane", ID: "c"}
				for _, ref := range []domain.Ref{a, b, c} {
					save(t, mine, ref, map[string]any{"title": "old", "lastOutput": "old"})
				}
				if _, err := mine.CheckOutside(t.Context()); err != nil { // starts the watch
					t.Fatal(err)
				}
				m := newMirror(mine)
				if _, err := m.Refresh(t.Context()); err != nil {
					t.Fatal(err)
				}

				lost := loseWrite(t, mine, a, tc.table, end == "failed commit")
				save(t, other, b, tc.props)
				if n := number(t, other, `SELECT MAX(seq) FROM `+tc.table); int64(n) != lost {
					t.Fatalf("the outside write got number %d, want %d as the lost one", n, lost)
				}
				save(t, other, c, tc.props)
				if fresh, err := mine.CheckOutside(t.Context()); err != nil || !fresh {
					t.Fatalf("the outside writes were not seen (%v)", err)
				}
				got, err := m.Refresh(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if want := []domain.Ref{b, c}; got.Whole() || !reflect.DeepEqual(got.Records(), want) {
					t.Errorf("read %v (everything: %v), want %v", got.Records(), got.Whole(), want)
				}
				sameAsStore(t, mine, m)
			})
		}
	}
}

// loseWrite writes a history row and a signal that are not saved, and gives the number that the
// row in this table had.
func loseWrite(t *testing.T, s *Store, ref domain.Ref, table string, atCommit bool) (seq int64) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.appendEventTx(ctx, tx, "record.updated", ref, map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if err := s.signalTx(ctx, tx, ref); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT MAX(seq) FROM `+table).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	if !atCommit {
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		return seq
	}
	cancel()
	if err := s.commitLocked(tx); err == nil {
		t.Fatal("the commit went through")
	}
	return seq
}
