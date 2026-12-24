package domain

import (
	"slices"
	"testing"
)

func TestMarkSetOperationsAndSummary(t *testing.T) {
	t1 := Ref{Kind: "task", ID: "task-1"}
	t2 := Ref{Kind: "task", ID: "task-2"}
	p1 := Ref{Kind: "pane", ID: "pane-1"}
	d1 := Ref{Kind: "document", ID: "doc-1"}

	ms := NewMarkSet()
	if ms.Count() != 0 {
		t.Fatalf("empty Count = %d, want 0", ms.Count())
	}
	if got := ms.Summary(); got != "0 marked" {
		t.Fatalf("empty Summary = %q, want %q", got, "0 marked")
	}

	// Add ignores zero refs and deduplicates.
	added := ms.Add(Ref{}, t1, p1, t1, t2)
	if added != 3 {
		t.Fatalf("Add returned %d, want 3", added)
	}
	if ms.Count() != 3 {
		t.Fatalf("Count = %d, want 3", ms.Count())
	}
	if !ms.Has(t1) || !ms.Has(p1) || !ms.Has(t2) || ms.Has(d1) {
		t.Fatalf("Has mismatch: t1=%v p1=%v t2=%v d1=%v", ms.Has(t1), ms.Has(p1), ms.Has(t2), ms.Has(d1))
	}
	wantRefs := []Ref{t1, p1, t2}
	if got := ms.Refs(); !slices.Equal(got, wantRefs) {
		t.Fatalf("Refs = %v, want %v", got, wantRefs)
	}

	// KindCounts and deterministic alphabetical Summary.
	kc := ms.KindCounts()
	if kc["task"] != 2 || kc["pane"] != 1 || len(kc) != 2 {
		t.Fatalf("KindCounts = %v, want task:2 pane:1", kc)
	}
	if got := ms.Summary(); got != "3 marked (1 pane, 2 task)" {
		t.Fatalf("Summary = %q, want %q", got, "3 marked (1 pane, 2 task)")
	}

	// Toggle off and toggle on.
	if ms.Toggle(p1) {
		t.Fatal("Toggle(p1) should return false when removing")
	}
	if ms.Has(p1) || ms.Count() != 2 {
		t.Fatalf("after Toggle off p1: Has=%v Count=%d", ms.Has(p1), ms.Count())
	}
	if !ms.Toggle(d1) {
		t.Fatal("Toggle(d1) should return true when adding")
	}
	if !ms.Has(d1) || ms.Count() != 3 {
		t.Fatalf("after Toggle on d1: Has=%v Count=%d", ms.Has(d1), ms.Count())
	}

	// Remove preserves order of remaining refs.
	if removed := ms.Remove(t1, Ref{Kind: "link", ID: "missing"}); removed != 1 {
		t.Fatalf("Remove returned %d, want 1", removed)
	}
	if got := ms.Refs(); !slices.Equal(got, []Ref{t2, d1}) {
		t.Fatalf("Refs after Remove = %v, want %v", got, []Ref{t2, d1})
	}

	// Refs returns defensive copy.
	snap := ms.Refs()
	snap[0] = Ref{Kind: "mutated", ID: "x"}
	if ms.Refs()[0] != t2 {
		t.Fatal("mutating Refs() slice affected MarkSet internal state")
	}

	// RefsByKind and Clear.
	if got := ms.RefsByKind("task"); !slices.Equal(got, []Ref{t2}) {
		t.Fatalf("RefsByKind(task) = %v, want [%v]", got, t2)
	}
	ms.Clear()
	if ms.Count() != 0 || ms.Has(t2) || ms.Summary() != "0 marked" {
		t.Fatalf("Clear failed: count=%d summary=%q", ms.Count(), ms.Summary())
	}
}

func TestMarkSetFromRecordsAndZeroValue(t *testing.T) {
	recs := []Record{
		{Kind: "task", ID: "t1", Props: map[string]any{"marked": true}},
		{Kind: "task", ID: "t2", Props: map[string]any{"marked": false}},
		{Kind: "question", ID: "q1", Props: map[string]any{"marked": "true"}},
		{Kind: "lane", ID: "l1", Props: map[string]any{}},
	}
	ms := MarkSetFromRecords(recs)
	if ms.Count() != 2 {
		t.Fatalf("MarkSetFromRecords Count = %d, want 2", ms.Count())
	}
	if !ms.Has(Ref{Kind: "task", ID: "t1"}) || !ms.Has(Ref{Kind: "question", ID: "q1"}) {
		t.Fatalf("unexpected refs: %v", ms.Refs())
	}

	// Zero-value MarkSet works safely without constructor.
	var zero MarkSet
	if !zero.Toggle(Ref{Kind: "pr", ID: "pr-1"}) {
		t.Fatal("zero-value MarkSet.Toggle failed")
	}
	if zero.Count() != 1 || !zero.Has(Ref{Kind: "pr", ID: "pr-1"}) {
		t.Fatalf("zero-value MarkSet state unexpected: count=%d", zero.Count())
	}

	// Nil receiver read helpers never panic.
	var nilSet *MarkSet
	if nilSet.Count() != 0 || nilSet.Has(Ref{Kind: "task", ID: "t1"}) || nilSet.Summary() != "0 marked" {
		t.Fatal("nil MarkSet read helpers behaved unexpectedly")
	}
}
