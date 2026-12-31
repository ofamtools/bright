package minormodes

import (
	"iter"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
)

type stubSnap struct {
	page.Snapshot
	schemas []domain.NounSchema
}

func (s stubSnap) Records(string) iter.Seq[domain.Record] { return slices.Values([]domain.Record(nil)) }
func (s stubSnap) Schemas() []domain.NounSchema           { return s.schemas }

func TestClassifySafeGuardedAndClashedOverlaps(t *testing.T) {
	s := stubSnap{
		schemas: []domain.NounSchema{
			{Kind: "file", MinorMode: "minor.file"},
			{Kind: "image", MinorMode: "minor.image", Also: []string{"file"}},
		},
	}
	all := []audit.Binding{
		// Disjoint safe overlap on 'r'
		{ID: "b1", Key: "r", Mode: "minor.task", Action: "task.run", Enabled: true},
		{ID: "b2", Key: "r", Mode: "minor.pr", Action: "pr.review", Enabled: true},
		// Guarded multi-kind surface overlap on 'B' (Files: minor.dir + minor.file)
		{ID: "b3", Key: "B", Mode: "minor.dir", Action: "dir.copy_basename", When: "focusedKind==dir", Enabled: true},
		{ID: "b4", Key: "B", Mode: "minor.file", Action: "file.copy_basename", Enabled: true},
		// Real simultaneous composed clash on 'o' (Noun image composes file via Also!)
		{ID: "b5", Key: "o", Mode: "minor.file", Action: "file.open", Enabled: true},
		{ID: "b6", Key: "o", Mode: "minor.image", Action: "image.open", Enabled: true},
	}

	_, rows := Filter(s, all, 1, 0, "")
	byKey := map[string]Row{}
	for _, r := range rows {
		byKey[r.Key] = r
	}
	if byKey["o"].Overlap != OverlapClash {
		t.Errorf("expected key 'o' (minor.image + minor.file via Also) to be OverlapClash, got %+v", byKey["o"])
	}
	if byKey["B"].Overlap != OverlapGuarded {
		t.Errorf("expected key 'B' (Files minor.dir + minor.file) to be OverlapGuarded, got %+v", byKey["B"])
	}
	if byKey["r"].Overlap != OverlapSafe {
		t.Errorf("expected key 'r' (disjoint minor.task + minor.pr) to be OverlapSafe, got %+v", byKey["r"])
	}
	// Clashes sort first.
	if len(rows) < 1 || rows[0].Key != "o" {
		t.Errorf("expected clash 'o' sorted first, got %+v", rows)
	}

	// Guarded composed exclusion (focusedKind!=document) keeps document + file disjoint on 'o'.
	guarded := stubSnap{
		schemas: []domain.NounSchema{
			{Kind: "file", MinorMode: "minor.file"},
			{Kind: "document", MinorMode: "minor.document", Also: []string{"file"}},
		},
	}
	guardedBindings := []audit.Binding{
		{ID: "f.open", Key: "o", Mode: "minor.file", Action: "file.open_mabuchii", When: "focusedKind!=document && focusedKind!=video", Enabled: true},
		{ID: "d.open", Key: "o", Mode: "minor.document", Action: "document.open", Enabled: true},
	}
	_, gRows := Filter(guarded, guardedBindings, 1, 0, "")
	if len(gRows) != 1 || gRows[0].Overlap == OverlapClash {
		t.Errorf("expected focusedKind!=document guard to prevent OverlapClash on 'o', got %+v", gRows)
	}
}
