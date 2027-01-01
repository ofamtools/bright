package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestRenamedActionMovesSavedRecordsOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, r := range []struct {
		kind, id string
		props    map[string]any
	}{
		{"binding", "spec.pane.archive_idle", map[string]any{"action": "pane.archive_idle", "key": "alt+z", "label": "archive idle", "enabled": false, "builtin": true}},
		{"binding", "mine", map[string]any{"action": "pane.archive_idle", "key": "I"}},
		{"pipeline", "tidy", map[string]any{"steps": []any{map[string]any{"action": "pane.archive_idle"}}}},
		{"turn", "was", map[string]any{"action": "pane.archive_idle"}},
	} {
		if _, err := s.Create(ctx, r.kind, r.id, r.props); err != nil {
			t.Fatal(err)
		}
	}
	get := func(kind, id string) domain.Record {
		t.Helper()
		rec, err := s.Get(ctx, domain.Ref{Kind: kind, ID: id})
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	if err := SeedDefaults(ctx, s); err != nil {
		t.Fatal(err)
	}
	moved := get("binding", "spec.pane.stop_idle")
	if moved.StringProp("action") != "pane.stop_idle" || moved.StringProp("key") != "alt+z" || moved.BoolProp("enabled") || moved.StringProp("label") != "stop idle" {
		t.Fatalf("default binding = %v", moved.Props)
	}
	if _, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: "spec.pane.archive_idle"}); err == nil {
		t.Fatal("the old default binding is still there")
	}
	mine := get("binding", "mine")
	if mine.StringProp("action") != "pane.stop_idle" || mine.StringProp("key") != "I" {
		t.Fatalf("own binding = %v", mine.Props)
	}
	step, _ := get("pipeline", "tidy").Props["steps"].([]any)[0].(map[string]any)
	if step["action"] != "pane.stop_idle" {
		t.Fatalf("step = %v", step)
	}
	if got := get("turn", "was").StringProp("action"); got != "pane.archive_idle" {
		t.Fatalf("history was rewritten to %q", got)
	}
	epochs := []int64{moved.Epoch, mine.Epoch, get("pipeline", "tidy").Epoch}
	if err := renameActions(ctx, s); err != nil {
		t.Fatal(err)
	}
	for i, now := range []domain.Record{get("binding", "spec.pane.stop_idle"), get("binding", "mine"), get("pipeline", "tidy")} {
		if now.Epoch != epochs[i] {
			t.Fatalf("the second run changed %s", now.Ref())
		}
	}
}

func TestRenamedActionLeavesOneDefaultBindingWhenBothExist(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, key := range map[string]string{"pane.archive_idle": "alt+a", "pane.stop_idle": "alt+z"} {
		if _, err := s.Create(ctx, "binding", "spec."+id, map[string]any{"action": id, "key": key, "builtin": true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := renameActions(ctx, s); err != nil {
		t.Fatal(err)
	}
	left, err := s.List(ctx, domain.Query{Kind: "binding"})
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].ID != "spec.pane.stop_idle" || left[0].StringProp("key") != "alt+z" {
		t.Fatalf("bindings = %v", left)
	}
}
