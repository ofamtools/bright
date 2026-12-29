package keymap

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestPageMinorModeScopeRankAndIsolation(t *testing.T) {
	if !IsPageMinorMode("minor.page.tasks") || IsPageMinorMode("minor.page") || IsPageMinorMode("minor.task") {
		t.Fatalf("IsPageMinorMode misclassified mode names")
	}
	if sc := BindingScope(Binding{Mode: "minor.page.tasks", Action: "task.hub_compose"}); sc != ScopePage {
		t.Fatalf("BindingScope(minor.page.tasks) = %v, want ScopePage", sc)
	}
	if sc := BindingScope(Binding{Mode: "minor.page", Action: "page.open"}); sc != ScopeNoun {
		t.Fatalf("BindingScope(minor.page) = %v, want ScopeNoun", sc)
	}

	// Noun minor mode (rank 2) beats page minor mode (rank 3) beats global (rank 5) beats motion (rank 6).
	res := NewResolver(nil, []domain.Record{
		{ID: "b.motion", Kind: "binding", Props: map[string]any{"key": "r", "mode": "normal", "action": "ui.motion", "builtin": true, "enabled": true}},
		{ID: "b.global", Kind: "binding", Props: map[string]any{"key": "r", "mode": "normal", "action": "global.act", "builtin": true, "enabled": true}},
		{ID: "b.page", Kind: "binding", Props: map[string]any{"key": "r", "mode": "minor.page.tasks", "action": "page.act", "builtin": true, "enabled": true}},
		{ID: "b.noun", Kind: "binding", Props: map[string]any{"key": "r", "mode": "minor.task", "action": "noun.act", "builtin": true, "enabled": true}},
	})
	both := domain.Facts{Page: "tasks", MajorMode: "normal", MinorModes: []string{"minor.task", "minor.page.tasks"}, FocusedKind: "task", HasFocus: true}
	if m := res.Feed("r", both); !m.Matched || m.Binding.Action != "noun.act" {
		t.Fatalf("expected minor.task to beat minor.page.tasks, got %+v", m)
	}
	pageOnly := domain.Facts{Page: "tasks", MajorMode: "normal", MinorModes: []string{"minor.page.tasks"}}
	if m := res.Feed("r", pageOnly); !m.Matched || m.Binding.Action != "page.act" {
		t.Fatalf("expected minor.page.tasks to beat global normal, got %+v", m)
	}
	// Modal isolation: minor.page.tasks must NOT fire while overlay is open or in picker/terminal mode.
	modal := domain.Facts{Page: "tasks", MajorMode: "picker", OverlayOpen: true, OverlayKind: "tasks", MinorModes: []string{"minor.page.tasks"}}
	if m := res.Feed("r", modal); m.Matched && m.Binding.Action == "page.act" {
		t.Fatalf("minor.page.tasks leaked into modal: %+v", m)
	}
	// CanMeet: page minor mode meets noun minor mode on same page, never another page minor mode.
	if !CanMeet(Binding{Mode: "minor.page.tasks"}, Binding{Mode: "minor.task"}) {
		t.Errorf("expected minor.page.tasks and minor.task to be able to meet")
	}
	if CanMeet(Binding{Mode: "minor.page.tasks"}, Binding{Mode: "minor.page.feed"}) {
		t.Errorf("two distinct minor.page.* modes must not meet")
	}
}
