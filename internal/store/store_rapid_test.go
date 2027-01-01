package store

import (
	"context"
	"fmt"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"pgregory.net/rapid"
)

type modelRec struct {
	kind     string
	id       string
	title    string
	archived bool
}

type modelEdge struct {
	from domain.Ref
	edge string
	to   domain.Ref
}

type storeSnapshot struct {
	recs  map[domain.Ref]modelRec
	edges map[modelEdge]bool
}

type storeMachine struct {
	st      *Store
	ctx     context.Context
	recs    map[domain.Ref]modelRec
	edges   map[modelEdge]bool
	history []storeSnapshot
	nextID  int
}

func (m *storeMachine) snapshot() storeSnapshot {
	rs := make(map[domain.Ref]modelRec, len(m.recs))
	for k, v := range m.recs {
		rs[k] = v
	}
	es := make(map[modelEdge]bool, len(m.edges))
	for k, v := range m.edges {
		es[k] = v
	}
	return storeSnapshot{recs: rs, edges: es}
}

func (m *storeMachine) init(t *rapid.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m.st = st
	m.ctx = ByUser(context.Background())
	m.recs = make(map[domain.Ref]modelRec)
	m.edges = make(map[modelEdge]bool)
}

func (m *storeMachine) allRefs() []domain.Ref {
	out := make([]domain.Ref, 0, len(m.recs))
	for r := range m.recs {
		out = append(out, r)
	}
	return out
}

func (m *storeMachine) Create(t *rapid.T) {
	kind := rapid.SampledFrom([]string{"task", "note", "link"}).Draw(t, "kind")
	m.nextID++
	id := fmt.Sprintf("rec-%d", m.nextID)
	title := rapid.StringMatching(`[a-zA-Z0-9 _-]{1,20}`).Draw(t, "title")

	m.history = append(m.history, m.snapshot())
	rec, err := m.st.Create(m.ctx, kind, id, map[string]any{"title": title})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	ref := domain.Ref{Kind: kind, ID: rec.ID}
	m.recs[ref] = modelRec{kind: kind, id: rec.ID, title: title}
}

func (m *storeMachine) PatchTitle(t *rapid.T) {
	refs := m.allRefs()
	if len(refs) == 0 {
		t.Skip("no records")
	}
	ref := rapid.SampledFrom(refs).Draw(t, "ref")
	newTitle := rapid.StringMatching(`[a-zA-Z0-9 _-]{1,20}`).Draw(t, "newTitle")

	if newTitle != m.recs[ref].title { // the same title again is no change, so nothing to undo
		m.history = append(m.history, m.snapshot())
	}
	if _, err := m.st.Patch(m.ctx, ref, map[string]any{"title": newTitle}); err != nil {
		t.Fatalf("Patch(%s): %v", ref, err)
	}
	cur := m.recs[ref]
	cur.title = newTitle
	m.recs[ref] = cur
}

func (m *storeMachine) ArchiveToggle(t *rapid.T) {
	refs := m.allRefs()
	if len(refs) == 0 {
		t.Skip("no records")
	}
	ref := rapid.SampledFrom(refs).Draw(t, "ref")
	cur := m.recs[ref]

	m.history = append(m.history, m.snapshot())
	if cur.archived {
		if _, err := m.st.Unarchive(m.ctx, ref); err != nil {
			t.Fatalf("Unarchive(%s): %v", ref, err)
		}
		cur.archived = false
	} else {
		if _, err := m.st.Archive(m.ctx, ref); err != nil {
			t.Fatalf("Archive(%s): %v", ref, err)
		}
		cur.archived = true
	}
	m.recs[ref] = cur
}

func (m *storeMachine) Relate(t *rapid.T) {
	refs := m.allRefs()
	if len(refs) < 2 {
		t.Skip("need >=2 records")
	}
	from := rapid.SampledFrom(refs).Draw(t, "from")
	to := rapid.SampledFrom(refs).Draw(t, "to")
	edge := rapid.SampledFrom([]string{"blocks", "references", "child_of"}).Draw(t, "edge")

	if _, err := m.st.Relate(m.ctx, from, edge, to, nil); err != nil {
		t.Fatalf("Relate(%s -%s-> %s): %v", from, edge, to, err)
	}
	m.edges[modelEdge{from: from, edge: edge, to: to}] = true
}

func (m *storeMachine) Delete(t *rapid.T) {
	refs := m.allRefs()
	if len(refs) == 0 {
		t.Skip("no records")
	}
	ref := rapid.SampledFrom(refs).Draw(t, "ref")

	m.history = append(m.history, m.snapshot())
	if err := m.st.Delete(m.ctx, ref); err != nil {
		t.Fatalf("Delete(%s): %v", ref, err)
	}
	delete(m.recs, ref)
	for e := range m.edges {
		if e.from == ref || e.to == ref {
			delete(m.edges, e)
		}
	}
}

func (m *storeMachine) Undo(t *rapid.T) {
	if len(m.history) == 0 {
		t.Skip("nothing to undo")
	}
	if _, err := m.st.Undo(m.ctx); err != nil {
		t.Fatalf("Undo failed with %d history entries: %v", len(m.history), err)
	}
	prev := m.history[len(m.history)-1]
	m.history = m.history[:len(m.history)-1]
	m.recs = prev.recs
	m.edges = prev.edges
}

func (m *storeMachine) Check(t *rapid.T) {
	counts, err := m.st.CountByKindOptions(m.ctx, true)
	if err != nil {
		t.Fatalf("CountByKindOptions: %v", err)
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	if total != len(m.recs) {
		t.Fatalf("store total records = %d, model = %d (counts=%v)", total, len(m.recs), counts)
	}

	for ref, want := range m.recs {
		got, err := m.st.Get(m.ctx, ref)
		if err != nil {
			t.Fatalf("Get(%s) missing: %v", ref, err)
		}
		if got.StringProp("title") != want.title {
			t.Fatalf("Get(%s).StringProp(\"title\") = %q, want %q", ref, got.StringProp("title"), want.title)
		}
		if got.BoolProp("archived") != want.archived {
			t.Fatalf("Get(%s).BoolProp(\"archived\") = %v, want %v", ref, got.BoolProp("archived"), want.archived)
		}
		// Check zero dangling relations on every live record.
		rels, err := m.st.Related(m.ctx, ref, "")
		if err != nil {
			t.Fatalf("Related(%s): %v", ref, err)
		}
		for _, r := range rels {
			if _, ok := m.recs[r.From]; !ok {
				t.Fatalf("dangling relation From=%s on %s", r.From, ref)
			}
			if _, ok := m.recs[r.To]; !ok {
				t.Fatalf("dangling relation To=%s on %s", r.To, ref)
			}
		}
	}
}

func TestStoreStateMachineRapid(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		m := &storeMachine{}
		m.init(t)
		t.Repeat(rapid.StateMachineActions(m))
	})
}

func TestStoreMethodsAfterCloseReturnErrClosed(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	ref := domain.Ref{Kind: "pane", ID: "p1"}
	if _, err := st.Get(ctx, ref); err != ErrClosed {
		t.Fatalf("Get after Close = %v, want ErrClosed", err)
	}
	if _, err := st.Upsert(ctx, "pane", "p1", map[string]any{"title": "x"}); err != ErrClosed {
		t.Fatalf("Upsert after Close = %v, want ErrClosed", err)
	}
	if _, err := st.List(ctx, domain.Query{}); err != ErrClosed {
		t.Fatalf("List after Close = %v, want ErrClosed", err)
	}
	if _, err := st.Related(ctx, ref, ""); err != ErrClosed {
		t.Fatalf("Related after Close = %v, want ErrClosed", err)
	}
	if err := st.Delete(ctx, ref); err != ErrClosed {
		t.Fatalf("Delete after Close = %v, want ErrClosed", err)
	}
}
