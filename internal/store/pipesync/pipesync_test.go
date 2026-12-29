package pipesync

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"bright/internal/domain"
)

type memStore struct {
	recs map[domain.Ref]domain.Record
	rels []domain.Relation
}

var errMissing = errors.New("not found")

func newMemStore() *memStore {
	return &memStore{recs: map[domain.Ref]domain.Record{}}
}

func (m *memStore) ops() StoreOps {
	return StoreOps{
		Get: func(_ context.Context, ref domain.Ref) (domain.Record, error) {
			r, ok := m.recs[ref]
			if !ok {
				return domain.Record{}, errMissing
			}
			return r.Clone(), nil
		},
		IsNotFound: func(err error) bool { return errors.Is(err, errMissing) },
		Create: func(_ context.Context, kind, id string, props map[string]any) (domain.Record, error) {
			ref := domain.Ref{Kind: kind, ID: id}
			p := maps.Clone(props)
			if auto := domain.AutoTagsForKind(kind); len(auto) > 0 {
				if _, ok := p["tags"]; !ok {
					p["tags"] = auto
				}
			}
			if _, ok := p["title"]; !ok {
				p["title"] = domain.Record{Kind: kind, ID: id, Props: p}.DerivedLabel()
			}
			r := domain.Record{Kind: kind, ID: id, Props: p}
			m.recs[ref] = r
			return r.Clone(), nil
		},
		Patch: func(_ context.Context, ref domain.Ref, patch map[string]any) (domain.Record, error) {
			r, ok := m.recs[ref]
			if !ok {
				return domain.Record{}, errMissing
			}
			p := maps.Clone(r.Props)
			for k, v := range patch {
				if v == nil {
					delete(p, k)
				} else {
					p[k] = v
				}
			}
			r.Props = p
			m.recs[ref] = r
			return r.Clone(), nil
		},
		Related: func(_ context.Context, ref domain.Ref, edge string) ([]domain.Relation, error) {
			var out []domain.Relation
			for _, rel := range m.rels {
				if rel.From == ref && rel.Edge == edge {
					out = append(out, rel)
				}
			}
			return out, nil
		},
		Relate: func(_ context.Context, from domain.Ref, edge string, to domain.Ref, meta map[string]any) (domain.Relation, error) {
			rel := domain.Relation{From: from, Edge: edge, To: to, Meta: maps.Clone(meta)}
			m.rels = append(m.rels, rel)
			return rel, nil
		},
		Unrelate: func(_ context.Context, from domain.Ref, edge string, to domain.Ref) error {
			m.rels = slices.DeleteFunc(m.rels, func(rel domain.Relation) bool {
				return rel.From == from && rel.Edge == edge && rel.To == to
			})
			return nil
		},
	}
}

func TestSyncUpdatesUnmodifiedAndPreservesHandEdited(t *testing.T) {
	ctx := context.Background()
	ms := newMemStore()

	v1 := `{
		"pipelines": [{
			"id": "laundry", "title": "Laundry", "runs": "one",
			"steps": [
				{"id": "soak", "name": "Soak", "stepKind": "shell", "command": "echo v1"},
				{"id": "spin", "name": "Spin", "stepKind": "shell", "command": "echo spin-v1"}
			]
		}],
		"queues": [{"id": "basket", "title": "Basket", "pauseSec": 60}]
	}`
	f1, err := Parse([]byte(v1))
	if err != nil {
		t.Fatal(err)
	}
	rep1, err := Sync(ctx, ms.ops(), f1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep1.Added) != 4 || len(rep1.Updated) != 0 {
		t.Fatalf("v1 sync: %+v", rep1)
	}

	// Simulate runtime/local fields (cwd, status, repoId) and a hand-edit on step:spin.
	ms.recs[domain.Ref{Kind: "pipeline", ID: "laundry"}].Props["cwd"] = "/tmp/repo"
	ms.recs[domain.Ref{Kind: "pipeline", ID: "laundry"}].Props["status"] = "passed"
	ms.recs[domain.Ref{Kind: "queue", ID: "basket"}].Props["repoId"] = "repo-1"
	ms.recs[domain.Ref{Kind: "step", ID: "spin"}].Props["command"] = "echo custom"

	v2 := `{
		"pipelines": [{
			"id": "laundry", "title": "Laundry", "runs": "one",
			"steps": [
				{"id": "soak", "name": "Soak", "stepKind": "shell", "command": "echo v2"},
				{"id": "spin", "name": "Spin", "stepKind": "shell", "command": "echo spin-v2"}
			]
		}],
		"queues": [{"id": "basket", "title": "Basket", "pauseSec": 120}]
	}`
	f2, err := Parse([]byte(v2))
	if err != nil {
		t.Fatal(err)
	}
	rep2, err := Sync(ctx, ms.ops(), f2, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rep2.Updated, []domain.Ref{{Kind: "step", ID: "soak"}, {Kind: "queue", ID: "basket"}}) {
		t.Fatalf("updated = %v, want soak and basket", rep2.Updated)
	}
	if !slices.Equal(rep2.KeptEdited, []domain.Ref{{Kind: "step", ID: "spin"}}) {
		t.Fatalf("keptEdited = %v, want spin", rep2.KeptEdited)
	}
	if !slices.Equal(rep2.Unchanged, []domain.Ref{{Kind: "pipeline", ID: "laundry"}}) {
		t.Fatalf("unchanged = %v, want laundry", rep2.Unchanged)
	}
	if got := ms.recs[domain.Ref{Kind: "step", ID: "soak"}].StringProp("command"); got != "echo v2" {
		t.Errorf("soak command = %q, want echo v2", got)
	}
	if got := ms.recs[domain.Ref{Kind: "step", ID: "spin"}].StringProp("command"); got != "echo custom" {
		t.Errorf("spin command overwritten to %q", got)
	}
	if got := ms.recs[domain.Ref{Kind: "queue", ID: "basket"}].StringProp("repoId"); got != "repo-1" {
		t.Errorf("basket repoId lost: %q", got)
	}
	summary := FormatSummary(rep2, func(refs []domain.Ref) string { return strings.Repeat("x", len(refs)) })
	if !strings.Contains(summary, "Updated:") || !strings.Contains(summary, "Kept (edited):") {
		t.Errorf("unexpected summary: %q", summary)
	}
}

func TestSyncUpdatesLegacyUnhashedRecordWhenSyncEnabled(t *testing.T) {
	ctx := context.Background()
	ms := newMemStore()
	// Pre-existing record with NO sourceHash.
	ms.recs[domain.Ref{Kind: "step", ID: "soak"}] = domain.Record{
		Kind:  "step",
		ID:    "soak",
		Props: map[string]any{"name": "Soak", "title": "Soak", "stepKind": "shell", "command": "echo old", "tags": []string{"step"}},
	}
	f, err := Parse([]byte(`{"steps": [{"id": "soak", "name": "Soak", "stepKind": "shell", "command": "echo new"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	// Without sync, legacy unhashed record stays untouched.
	repNoSync, err := Sync(ctx, ms.ops(), f, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(repNoSync.Updated) != 0 || ms.recs[domain.Ref{Kind: "step", ID: "soak"}].StringProp("command") != "echo old" {
		t.Fatalf("without sync should keep legacy record: %+v", repNoSync)
	}
	// With sync, legacy unhashed record updates and gains sourceHash.
	repSync, err := Sync(ctx, ms.ops(), f, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(repSync.Updated, []domain.Ref{{Kind: "step", ID: "soak"}}) {
		t.Fatalf("with sync expected soak updated, got %+v", repSync)
	}
	soak := ms.recs[domain.Ref{Kind: "step", ID: "soak"}]
	if soak.StringProp("command") != "echo new" || soak.StringProp(SourceHashKey) == "" {
		t.Fatalf("unexpected soak props: %+v", soak.Props)
	}
}
