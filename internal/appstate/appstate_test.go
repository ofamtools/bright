package appstate

import (
	"context"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"bright/internal/tui/value"
)

type fakeRecords struct {
	changed func(value.Ref, int64)
	commits []CommitCommand
}

func (f *fakeRecords) Read(ref value.Ref) value.Loaded[value.Record] {
	return value.Loaded[value.Record]{Value: value.Record{Ref: ref}, State: value.Ready}
}

func (f *fakeRecords) Query(q Query) value.Loaded[RecordList] {
	return value.Loaded[RecordList]{Value: RecordList{Epoch: Epoch{Scope(q.Kind), 7}}, State: value.Ready}
}

func (f *fakeRecords) Commit(_ context.Context, cmd CommitCommand) (Receipt, error) {
	f.commits = append(f.commits, cmd)
	return Receipt{Change: 3, Undo: true}, nil
}

func (f *fakeRecords) Subscribe(changed func(value.Ref, int64)) { f.changed = changed }

var started = time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)

func newState() (*State, *fakeRecords) {
	records := &fakeRecords{}
	return New(records, func() Frame {
		return Frame{Now: started, Viewport: value.Size{W: 80, H: 24}, Page: "tasks"}
	}), records
}

func mutate(t *testing.T, s AppState, cmd Command) Receipt {
	t.Helper()
	got, err := s.Mutate(t.Context(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func received(t *testing.T, from <-chan StateChange) StateChange {
	t.Helper()
	select {
	case c, open := <-from:
		if !open {
			t.Fatal("the channel is closed")
		}
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no change came")
	}
	return StateChange{}
}

func silent(t *testing.T, from <-chan StateChange) {
	t.Helper()
	select {
	case c := <-from:
		t.Fatalf("got %+v, want no change", c)
	default:
	}
}

func TestTheContractHasTenMethodsAndNoOpenState(t *testing.T) {
	contract, state := reflect.TypeFor[AppState](), reflect.TypeFor[*State]()
	if contract.NumMethod() != 10 || state.NumMethod() != 10 {
		t.Errorf("AppState has %d methods and *State %d, want 10", contract.NumMethod(), state.NumMethod())
	}
	for _, typ := range []reflect.Type{state.Elem(), reflect.TypeFor[watcher]()} {
		for field := range typ.Fields() {
			if field.IsExported() || field.Anonymous {
				t.Errorf("%s.%s can be reached from outside", typ, field.Name)
			}
		}
	}
}

func TestRecordsGoThroughThePort(t *testing.T) {
	s, records := newState()
	ref := value.Ref{Kind: "task", ID: "1"}
	if got := s.Read(ref); got.Value.Ref != ref || got.State != value.Ready {
		t.Errorf("Read gives %+v", got)
	}
	if got := s.Query(Query{Kind: "task"}); got.Value.Epoch != (Epoch{"task", 7}) {
		t.Errorf("Query gives %+v", got)
	}
	op := value.OpPatch{Ref: ref, Set: []value.Field{{Name: "title", Value: value.TextOf("new")}}}
	if got := mutate(t, s, CommitCommand{Actor: "owner", Ops: []value.Op{op}}); got != (Receipt{Change: 3, Undo: true}) || len(records.commits) != 1 {
		t.Errorf("the receipt is %+v after %d commits", got, len(records.commits))
	}
	if _, err := s.Mutate(t.Context(), CommitCommand{}); err == nil {
		t.Error("a commit without a change was taken")
	}
}

func TestRegionsKeepTheirOwnState(t *testing.T) {
	s, _ := newState()
	next := value.RegionState{Cursor: "b", Top: 4, Folded: []value.NodeID{"x"}, Draft: []value.Field{{Name: "title", Value: value.EmptyValue()}}}
	if got := mutate(t, s, RegionCommand{Region: "list", Next: next}); got != (Receipt{}) {
		t.Errorf("a change of the session gives %+v", got)
	}
	want := next.Clone()
	next.Folded[0] = "changed by the caller"
	s.RegionState("list").Folded[0] = "changed by a reader"
	if got := s.RegionState("list"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := s.RegionState("other"); !reflect.DeepEqual(got, value.RegionState{}) {
		t.Errorf("another region has %+v", got)
	}
	if _, err := s.Mutate(t.Context(), RegionCommand{}); err == nil {
		t.Error("a region without a name was taken")
	}
}

func TestOverlaysAreAStack(t *testing.T) {
	s, _ := newState()
	tasks, palette := OverlayEntry{View: "tasks"}, OverlayEntry{View: "palette", Scope: value.ScopeRef{Ref: value.Ref{Kind: "task", ID: "1"}}}
	mutate(t, s, OverlayCommand{Push: &tasks})
	mutate(t, s, OverlayCommand{Push: &palette})
	before := s.Snapshot().Overlays
	mutate(t, s, OverlayCommand{})
	if got := s.Snapshot().Overlays; !reflect.DeepEqual(got, []OverlayEntry{tasks}) {
		t.Errorf("after closing the top one: %+v", got)
	}
	mutate(t, s, OverlayCommand{Push: &OverlayEntry{View: "help"}})
	if !reflect.DeepEqual(before, []OverlayEntry{tasks, palette}) {
		t.Errorf("an older snapshot changed to %+v", before)
	}
	mutate(t, s, OverlayCommand{})
	mutate(t, s, OverlayCommand{})
	mutate(t, s, OverlayCommand{}) // nothing is open any more
	if got := s.Snapshot().Overlays; len(got) != 0 {
		t.Errorf("still open: %+v", got)
	}
}

func TestSnapshotIsFrozen(t *testing.T) {
	s, records := newState()
	scope := value.ScopeRef{Ref: value.Ref{Kind: "task", ID: "1"}, Property: "title"}
	path := FocusPath{"tasks", "task:1"}
	if err := s.SetFocus(path); err != nil {
		t.Fatal(err)
	}
	if err := s.SetScope(scope); err != nil {
		t.Fatal(err)
	}
	records.changed(value.Ref{Kind: "task", ID: "1"}, 5)
	records.changed(value.Ref{Kind: "note", ID: "9"}, 6)
	records.changed(value.Ref{Kind: "task", ID: "2"}, 4) // it was told late
	want := Snapshot{
		View:     value.StateSnapshot{Now: started, Viewport: value.Size{W: 80, H: 24}, Page: "tasks", Focus: []value.NodeID{"tasks", "task:1"}, Scope: scope},
		Versions: []Epoch{{"note", 6}, {"task", 5}},
	}
	path[0] = "changed by the caller"
	got := s.Snapshot()
	s.Focus()[0] = "changed by a reader"
	if err := s.SetFocus(FocusPath{"feed"}); err != nil {
		t.Fatal(err)
	}
	records.changed(value.Ref{Kind: "note", ID: "9"}, 8)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if err := s.SetFocus(FocusPath{"feed", ""}); err == nil {
		t.Error("a focus on a node without a name was taken")
	}
	if err := s.SetScope(value.ScopeRef{Ref: value.Ref{Kind: "task"}}); err == nil {
		t.Error("a scope with half a record was taken")
	}
	if s.Scope() != scope || !reflect.DeepEqual(s.Focus(), FocusPath{"feed"}) {
		t.Errorf("a refused change left %+v and %v", s.Scope(), s.Focus())
	}
}

func TestWatchTellsWhatWasAskedFor(t *testing.T) {
	s, records := newState()
	ctx, stop := context.WithCancel(t.Context())
	list := s.Watch(ctx, Selector{Regions: []value.RegionID{"list"}})
	task := s.Watch(ctx, Selector{Scopes: []Scope{"task:1"}})
	all := s.Watch(ctx, Selector{})

	mutate(t, s, RegionCommand{Region: "other", Next: value.RegionState{Top: 1}})
	records.changed(value.Ref{Kind: "task", ID: "2"}, 1)
	silent(t, list)
	silent(t, task)

	mutate(t, s, RegionCommand{Region: "list", Next: value.RegionState{Top: 1}})
	records.changed(value.Ref{Kind: "task", ID: "1"}, 2)
	records.changed(value.Ref{Kind: "task", ID: "1"}, 3)
	mutate(t, s, OverlayCommand{Push: &OverlayEntry{View: "help"}})
	for name, tc := range map[string]struct {
		from <-chan StateChange
		want StateChange
	}{
		"region":     {list, StateChange{Regions: []value.RegionID{"list"}}},
		"record":     {task, StateChange{Epochs: []Epoch{{"task:1", 3}}}},
		"everything": {all, StateChange{Regions: []value.RegionID{"other", "list", OverlaysRegion}, Epochs: []Epoch{{"task", 3}}}},
	} {
		if got := received(t, tc.from); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}

	mutate(t, s, RegionCommand{Region: "list", Next: value.RegionState{Top: 1}})
	silent(t, list) // it was like that already

	stop()
	for _, from := range []<-chan StateChange{list, task, all} {
		select {
		case _, open := <-from:
			if open {
				t.Error("a change came after the end")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the channel stays open")
		}
	}
	mutate(t, s, RegionCommand{Region: "list"}) // nobody listens
}

func TestTheSessionIsSafeForManyGoroutines(t *testing.T) {
	s, records := newState()
	seen := s.Watch(t.Context(), Selector{Regions: []value.RegionID{"last"}})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for n := range 50 {
				id := value.RegionID(strconv.Itoa(i))
				_, _ = s.Mutate(t.Context(), RegionCommand{Region: id, Next: value.RegionState{Top: n}})
				records.changed(value.Ref{Kind: "task", ID: string(id)}, int64(n))
				_ = s.SetFocus(FocusPath{value.NodeID(id)})
				ctx, stop := context.WithCancel(t.Context())
				s.Watch(ctx, Selector{})
				s.Snapshot()
				stop()
			}
		})
	}
	wg.Wait()
	mutate(t, s, RegionCommand{Region: "last", Next: value.RegionState{Top: 1}})
	received(t, seen)
}
