package defs

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

func TestDefinitionsInterfaceHasExactEightMethods(t *testing.T) {
	n := reflect.TypeFor[Definitions]().NumMethod()
	if n != 8 {
		t.Fatalf("Definitions interface has %d methods, want exactly 8", n)
	}
}

func TestDecodeStrictRejectsUnknownFieldsAndTrailingData(t *testing.T) {
	raw := []byte(`{"origin":"builtin","nouns":[{"kind":"task","bogusField":123}]}`)
	_, probs := DecodeLayer("bad.json", OriginBuiltin, raw)
	if len(probs) == 0 || !probs[0].Refused {
		t.Fatalf("expected refused problem for unknown field, got %+v", probs)
	}
	if !strings.Contains(probs[0].Message, "unknown field") {
		t.Fatalf("expected unknown field message, got %q", probs[0].Message)
	}

	trailing := []byte(`{"origin":"builtin"}{"extra":true}`)
	_, probs = DecodeLayer("trailing.json", OriginBuiltin, trailing)
	if len(probs) == 0 || !probs[0].Refused {
		t.Fatalf("expected refused problem for trailing JSON, got %+v", probs)
	}
}

func TestCrossReferenceLinkCheckerAndAtomicLastValidReload(t *testing.T) {
	ctx := context.Background()
	reg := New()

	watchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	updates := reg.Watch(watchCtx)

	validLayer := Layer{
		Origin: OriginBuiltin,
		File:   "valid.json",
		Nouns: []NounDef{{
			Kind:  "task",
			Title: "Tasks",
			Properties: []Property{
				{Name: "title", Type: "string"},
				{Name: "status", Type: "enum", Default: TextValue("todo")},
			},
			Edges: []EdgeDef{{Relation: "tracks", Kinds: []string{"task"}, SyncedBy: ""}},
		}},
		Actions: []ActionSpec{{
			ID: "task.done", Noun: "task", Verb: "done", Title: "Mark Done", Surface: BackendOnly,
		}},
		Views: []ViewRecord{{
			ID: "task.card", Noun: "task", Shape: "card", Properties: []string{"title", "status"},
		}},
		Bindings: []Binding{{
			ID: "bind.task.done", Mode: "minor.task", Keys: []string{"x"}, Action: "task.done",
			Scope: ScopeRef{Ref: Ref{Kind: "task"}}, Priority: 60,
		}},
	}

	v1, probs := reg.Load(ctx, validLayer)
	if len(probs) != 0 || v1 != 1 {
		t.Fatalf("initial valid load failed: v=%d probs=%+v", v1, probs)
	}
	select {
	case got := <-updates:
		if got != v1 {
			t.Fatalf("watch got version %d, want %d", got, v1)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for watch version 1")
	}

	// Attempt reload with 3 broken cross-references: action->noun, binding->action, view->property.
	badLayer := Layer{
		Origin: OriginOwner,
		File:   "broken.json",
		Nouns:  validLayer.Nouns,
		Actions: []ActionSpec{{
			ID: "ghost.open", Noun: "ghost", Verb: "open", Title: "Open Ghost", Surface: WindowOnly,
		}},
		Views: []ViewRecord{{
			ID: "task.broken", Noun: "task", Properties: []string{"title", "nonexistentProp"},
		}},
		Bindings: []Binding{{
			ID: "bind.broken", Mode: "normal", Keys: []string{"X"}, Action: "missing.action",
		}},
	}
	v2, probs := reg.Load(ctx, badLayer)
	if v2 != v1 {
		t.Fatalf("broken reload advanced version from %d to %d", v1, v2)
	}
	if len(probs) != 3 {
		t.Fatalf("expected 3 cross-ref problems, got %d: %+v", len(probs), probs)
	}
	for _, p := range probs {
		if !p.Refused {
			t.Errorf("expected problem to be Refused=true: %+v", p)
		}
	}
	if len(reg.Problems()) != 3 {
		t.Fatalf("Problems() returned %d, want 3", len(reg.Problems()))
	}

	// Last-valid snapshot MUST remain live and untouched!
	if _, ok := reg.Noun("task"); !ok {
		t.Fatal("last-valid noun task disappeared after refused reload")
	}
	if p, ok := reg.Property("task", "status"); !ok || p.Type != "enum" {
		t.Fatalf("last-valid property task.status lost: %+v ok=%v", p, ok)
	}
	if _, ok := reg.Action("task.done"); !ok {
		t.Fatal("last-valid action task.done disappeared after refused reload")
	}
	if _, ok := reg.Action("ghost.open"); ok {
		t.Fatal("refused action ghost.open leaked into live snapshot")
	}
	if _, ok := reg.View("task.card"); !ok {
		t.Fatal("last-valid view task.card disappeared after refused reload")
	}
	bs := reg.Bindings(ContextChain{{Ref: Ref{Kind: "task", ID: "task-1"}}})
	if len(bs) != 1 || bs[0].ID != "bind.task.done" {
		t.Fatalf("last-valid bindings lost: %+v", bs)
	}
	select {
	case unexpected := <-updates:
		t.Fatalf("watch unexpectedly notified on refused reload: %d", unexpected)
	default:
	}
}

func TestDeletedDefaultTombstonesPersistAcrossReloads(t *testing.T) {
	ctx := context.Background()
	reg := New()

	builtin := Layer{
		Origin: OriginBuiltin,
		File:   "builtin.json",
		Nouns:  []NounDef{{Kind: "task", Properties: []Property{{Name: "title", Type: "string"}}}},
		Actions: []ActionSpec{
			{ID: "task.keep", Noun: "task", Verb: "keep", Title: "Keep"},
			{ID: "task.drop", Noun: "task", Verb: "drop", Title: "Drop"},
		},
		Bindings: []Binding{
			{ID: "bind.keep", Keys: []string{"k"}, Action: "task.keep"},
			{ID: "bind.drop", Keys: []string{"d"}, Action: "task.drop"},
		},
	}

	if v, probs := reg.Load(ctx, builtin); len(probs) != 0 || v != 1 {
		t.Fatalf("builtin load: v=%d probs=%+v", v, probs)
	}

	// Owner removes built-in default action task.drop.
	ownerRemove := Layer{
		Origin:  OriginOwner,
		File:    "owner.json",
		Removed: []Ref{{Kind: "action", ID: "task.drop"}},
	}
	if v, probs := reg.Load(ctx, builtin, ownerRemove); len(probs) != 0 || v != 2 {
		t.Fatalf("owner removal load: v=%d probs=%+v", v, probs)
	}
	if _, ok := reg.Action("task.drop"); ok {
		t.Fatal("tombstoned action task.drop still present")
	}

	// Reloading only builtin layer MUST keep owner-deleted default deleted!
	if v, probs := reg.Load(ctx, builtin); len(probs) != 0 || v != 3 {
		t.Fatalf("reload builtin after tombstone: v=%d probs=%+v", v, probs)
	}
	if _, ok := reg.Action("task.drop"); ok {
		t.Fatal("deleted default task.drop resurrected on reload")
	}
	if _, ok := reg.Action("task.keep"); !ok {
		t.Fatal("non-deleted builtin task.keep missing")
	}

	// Owner explicitly re-defining task.drop clears the tombstone.
	ownerRestore := Layer{
		Origin:  OriginOwner,
		File:    "owner-restore.json",
		Actions: []ActionSpec{{ID: "task.drop", Noun: "task", Verb: "drop", Title: "Restored"}},
	}
	if v, probs := reg.Load(ctx, builtin, ownerRestore); len(probs) != 0 || v != 4 {
		t.Fatalf("owner restore load: v=%d probs=%+v", v, probs)
	}
	if got, ok := reg.Action("task.drop"); !ok || got.Title != "Restored" {
		t.Fatalf("owner restore failed: %+v ok=%v", got, ok)
	}
}

func TestDecodeFSAndFieldValueRoundTrip(t *testing.T) {
	fsys := fstest.MapFS{
		"a.json": {Data: []byte(`{"nouns":[{"kind":"note","properties":[{"name":"title","type":"string","default":"hello"}]}]}`)},
		"b.json": {Data: []byte(`{"actions":[{"id":"note.open","noun":"note","verb":"open","surface":"window_or_backend"}]}`)},
	}
	layers, probs := DecodeFS(fsys, "*.json", OriginBuiltin)
	if len(probs) != 0 || len(layers) != 2 {
		t.Fatalf("DecodeFS: layers=%d probs=%+v", len(layers), probs)
	}
	reg := New()
	if _, probs := reg.Load(context.Background(), layers...); len(probs) != 0 {
		t.Fatalf("Load decoded layers: %+v", probs)
	}
	act, ok := reg.Action("note.open")
	if !ok || act.Surface != WindowWithBackendFallback {
		t.Fatalf("action surface mismatch: %+v ok=%v", act, ok)
	}
	prop, ok := reg.Property("note", "title")
	if !ok {
		t.Fatal("missing note.title property")
	}
	if txt, ok := prop.Default.Text(); !ok || txt != "hello" {
		t.Fatalf("default value mismatch: %+v", prop.Default)
	}

	// Verify closed FieldValue distinguishes Absent, Null, Empty, and JSON round-trip.
	if AbsentValue().Kind() != Absent || NullValue().Kind() != Null || EmptyValue().Kind() != Empty {
		t.Fatal("FieldValue kinds collapsed")
	}
	obj := ObjectValue([]Field{
		{Name: "b", Value: BoolValue(true)},
		{Name: "n", Value: IntValue(42)},
		{Name: "s", Value: TextValue("ok")},
		{Name: "e", Value: EmptyValue()},
		{Name: "z", Value: NullValue()},
	})
	raw, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("marshal FieldValue: %v", err)
	}
	var back FieldValue
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal FieldValue: %v", err)
	}
	fields, ok := back.Fields()
	if !ok || len(fields) != 5 {
		t.Fatalf("round-trip object mismatch: %+v", back)
	}
	if fields[3].Value.Kind() != Empty || fields[4].Value.Kind() != Null {
		t.Fatalf("Empty vs Null not preserved on round-trip: %+v", fields)
	}
}

func TestConcurrentLoadsKeepEveryTombstone(t *testing.T) {
	const loads = 64
	ctx := context.Background()
	reg := New()
	builtin := Layer{Origin: OriginBuiltin, File: "builtin.json"}
	for i := range loads {
		builtin.Actions = append(builtin.Actions, ActionSpec{ID: ActionID(fmt.Sprintf("a%d", i))})
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, a := range builtin.Actions {
		wg.Go(func() {
			<-start
			reg.Load(ctx, builtin, Layer{Origin: OriginOwner, Removed: []Ref{{Kind: "action", ID: string(a.ID)}}})
		})
	}
	close(start)
	wg.Wait()

	if v, probs := reg.Load(ctx, builtin); v != loads+1 || len(probs) != 0 {
		t.Fatalf("final load: v=%d probs=%+v", v, probs)
	}
	for _, a := range builtin.Actions {
		if _, ok := reg.Action(a.ID); ok {
			t.Errorf("a concurrent load dropped the tombstone of %s", a.ID)
		}
	}
}

func TestPropertyDefaultKeepsItsKindOnRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		def  FieldValue
		want string
	}{
		{AbsentValue(), `{"name":"p","type":"string"}`},
		{NullValue(), `{"name":"p","type":"string","default":null}`},
		{EmptyValue(), `{"name":"p","type":"string","default":""}`},
		{ListValue(nil), `{"name":"p","type":"string","default":[]}`},
	} {
		raw, err := json.Marshal(Property{Name: "p", Type: "string", Default: tc.def})
		if err != nil || string(raw) != tc.want {
			t.Errorf("marshal = %s, %v; want %s", raw, err, tc.want)
			continue
		}
		var back Property
		if err := json.Unmarshal(raw, &back); err != nil || back.Default.Kind() != tc.def.Kind() {
			t.Errorf("%s came back as kind %d, %v; want kind %d", raw, back.Default.Kind(), err, tc.def.Kind())
		}
	}
}
