package storeport

import (
	"testing"

	"ofam.dev/mabuchii/internal/appstate"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-tui/value"
)

func TestTheSessionReadsAndChangesTheStore(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for id, order := range map[string]int{"a": 20, "b": 10, "c": 30} {
		if _, err := st.Create(t.Context(), "note", id, map[string]any{"title": id, "order": order, "old": "x"}); err != nil {
			t.Fatal(err)
		}
	}
	s := appstate.New(New(st), func() appstate.Frame { return appstate.Frame{} })
	seen := s.Watch(t.Context(), appstate.Selector{Scopes: []appstate.Scope{"note:b"}})

	got := s.Query(appstate.Query{
		Kind:  "note",
		Where: []appstate.Condition{{Property: "title", Op: domain.QueryOpIn, Value: value.ListOf(value.TextOf("a"), value.TextOf("b"))}},
		Sort:  []value.Order{{Property: "order"}},
	})
	if got.State != value.Ready || len(got.Value.Records) != 2 || got.Value.Records[0].Ref.ID != "b" || got.Value.Epoch.Number != st.Epoch() {
		t.Fatalf("Query gives %+v", got)
	}

	b, gone := value.Ref{Kind: "note", ID: "b"}, value.Ref{Kind: "note", ID: "gone"}
	order := []value.Field{{Name: "order", Value: value.IntOf(40)}, {Name: "old", Value: value.NullValue()}}
	receipt, err := s.Mutate(t.Context(), appstate.CommitCommand{Summary: "Order", Ops: []value.Op{
		value.OpPatch{Ref: gone, Set: order}, value.OpPatch{Ref: b, Set: order},
	}})
	if err == nil {
		t.Error("a record that is not there was changed")
	}
	if changes, err := st.ChangesOf(t.Context(), domain.Ref(b), 1); err != nil || len(changes) != 1 || receipt != (appstate.Receipt{Change: appstate.ChangeSetID(changes[0].Seq), Undo: true}) {
		t.Errorf("the receipt is %+v, the history has %+v, %v", receipt, changes, err)
	}
	one := s.Read(b)
	if n, _ := value.Find(one.Value.Fields, "order").Int(); n != 40 || value.Find(one.Value.Fields, "old").Kind() != value.Absent {
		t.Errorf("after the change: %+v", one.Value.Fields)
	}
	if c := <-seen; len(c.Epochs) != 1 || c.Epochs[0] != (appstate.Epoch{Scope: "note:b", Number: st.Epoch()}) {
		t.Errorf("Watch tells %+v", c)
	}
	if again, err := s.Mutate(t.Context(), appstate.CommitCommand{Ops: []value.Op{value.OpPatch{Ref: b, Set: order}}}); err != nil || again != (appstate.Receipt{}) {
		t.Errorf("a change of nothing gives %+v, %v", again, err)
	}
	if lost := s.Read(gone); lost.State != value.Failed || lost.Err == nil {
		t.Errorf("Read of a missing record gives %+v", lost)
	}
}
