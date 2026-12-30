package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

// writeBench is a store in a file with some tasks and one window.
type writeBench struct {
	*testing.T
	st   *Store
	path string
	win  *Window
	got  chan optimistic.Receipt
}

func newWriteBench(t *testing.T, settings map[string]any) *writeBench {
	t.Helper()
	b := &writeBench{T: t, path: filepath.Join(t.TempDir(), "w.db"), got: make(chan optimistic.Receipt, 16)}
	b.open()
	t.Cleanup(func() { _ = b.st.Close() })
	for id, value := range settings {
		b.create("setting", id, map[string]any{"value": value})
	}
	for i := range 4 {
		b.create("task", fmt.Sprint("t", i), map[string]any{"title": fmt.Sprint("Task ", i), "status": "todo"})
	}
	b.win = b.st.NewWindow()
	if _, err := b.win.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *writeBench) open() {
	b.Helper()
	var err error
	if b.st, err = Open(b.path); err != nil {
		b.Fatal(err)
	}
}

func (b *writeBench) create(kind, id string, props map[string]any) {
	b.Helper()
	if _, err := b.st.Create(context.Background(), kind, id, props); err != nil {
		b.Fatal(err)
	}
}

func (b *writeBench) write(id string, set map[string]any, save func(context.Context) error) {
	b.Helper()
	if _, err := b.st.Write(context.Background(), taskNamed(id), set, save, func(r optimistic.Receipt) { b.got <- r }); err != nil {
		b.Fatal(err)
	}
}

func (b *writeBench) saved(id string) domain.Record {
	b.Helper()
	rec, err := b.st.Get(context.Background(), taskNamed(id))
	if err != nil {
		b.Fatal(err)
	}
	return rec
}

func (b *writeBench) shown(id string) domain.Record {
	rec, _ := b.win.Record(taskNamed(id))
	return rec
}

func taskNamed(id string) domain.Ref { return domain.Ref{Kind: "task", ID: id} }

func TestWriteIsShownAtOnceAndLandsWithoutFlicker(t *testing.T) {
	b := newWriteBench(t, nil)
	hold, set := make(chan struct{}), map[string]any{"status": "done", "starred": true}
	version := b.win.Version("task")
	b.write("t1", set, func(ctx context.Context) error {
		<-hold
		_, err := b.st.Patch(ctx, taskNamed("t1"), set)
		return err
	})
	changed, err := b.win.Show(context.Background())
	if err != nil || len(changed.Records()) != 1 || b.win.Version("task") == version {
		t.Errorf("the window does not know what is another: %+v, %v", changed, err)
	}
	if first := b.win.List(domain.Query{Kind: "task"})[0]; first.ID != "t1" || !first.BoolProp("starred") {
		t.Errorf("the list has %v first", first)
	}
	was := b.shown("t1")
	if b.saved("t1").BoolProp("starred") {
		t.Error("Get gives what is not saved")
	}
	done := make(chan int)
	go func() { // every snapshot from here on has it
		others := 0
		for len(b.st.Writes()) > 0 {
			now := b.shown("t1")
			if !now.BoolProp("starred") || now.StringProp("completedAt") != was.StringProp("completedAt") || !now.UpdatedAt.Equal(was.UpdatedAt) {
				others++
			}
		}
		done <- others
	}()
	close(hold)
	if r := <-b.got; r.Err() != nil {
		t.Fatal(r.Err())
	}
	if others := <-done; others > 0 {
		t.Errorf("%d times it was another", others)
	}
	if now := b.saved("t1"); !now.UpdatedAt.Equal(was.UpdatedAt) || now.StringProp("completedAt") != was.StringProp("completedAt") {
		t.Errorf("saved %+v, shown %+v", now, was)
	}
}

func TestWriteIsRefusedWhenSomebodyElseChangedTheSame(t *testing.T) {
	b := newWriteBench(t, nil)
	b.write("t1", map[string]any{"status": "done"}, func(ctx context.Context) error {
		if _, err := b.st.Patch(context.Background(), taskNamed("t1"), map[string]any{"status": "blocked"}); err != nil {
			return err
		}
		_, err := b.st.Patch(ctx, taskNamed("t1"), map[string]any{"status": "done"})
		return err
	})
	var other *ConflictError
	if r := <-b.got; !errors.As(r.Err(), &other) || other.Now().StringProp("status") != "blocked" {
		t.Fatalf("got %v", r.Err())
	}
	if got := b.shown("t1").StringProp("status"); got != "blocked" {
		t.Errorf("the window shows %q", got)
	}
}

func TestChangesSavedTogetherStayApart(t *testing.T) {
	b := newWriteBench(t, map[string]any{WriteBatchSetting: 60_000})
	b.write("t0", map[string]any{"pinned": true}, nil)
	b.write("t1", map[string]any{"createdAt": "no time"}, nil)
	b.write("t2", map[string]any{"pinned": true}, nil)
	if err := b.st.Flush(context.Background()); err != nil { // does not wait for the minute
		t.Fatal(err)
	}
	for i, fails := range []bool{false, true, false} {
		if r := <-b.got; (r.Err() != nil) != fails {
			t.Errorf("write %d: %v", i, r.Err())
		}
	}
	if _, err := b.st.Undo(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !b.saved("t0").BoolProp("pinned") || b.saved("t2").BoolProp("pinned") {
		t.Error("one undo is not one change")
	}
}

func TestCloseSavesWhatIsOpen(t *testing.T) {
	b := newWriteBench(t, nil)
	for i := range 4 {
		b.write(fmt.Sprint("t", i), map[string]any{"marked": true}, nil)
	}
	if err := b.st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.st.Write(context.Background(), taskNamed("t1"), map[string]any{"marked": false}, nil, nil); !errors.Is(err, ErrClosed) {
		t.Errorf("a closed store takes a write: %v", err)
	}
	b.open()
	for i := range 4 {
		if !b.saved(fmt.Sprint("t", i)).BoolProp("marked") {
			t.Errorf("task %d is not saved", i)
		}
	}
}

func TestCloseNamesWhatItGaveUp(t *testing.T) {
	b := newWriteBench(t, map[string]any{DrainSetting: 50})
	b.write("t1", map[string]any{"marked": true}, func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
	b.write("t2", map[string]any{"marked": true}, nil)
	began := time.Now()
	err := b.st.Close()
	var lost *UnsavedError
	if !errors.As(err, &lost) || !strings.Contains(err.Error(), "Task 1") || !strings.Contains(err.Error(), "Task 2") {
		t.Errorf("got %v", err)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("it took %v", took)
	}
}
