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

func TestTraitMinorModeScopePrecedenceAndIsolation(t *testing.T) {
	if !IsTraitMinorMode("minor.trait.tree") || !IsTraitMinorMode("minor.trait.filter_bar") ||
		IsTraitMinorMode("minor.trait.") || IsTraitMinorMode("minor.page.tasks") || IsTraitMinorMode("minor.task") {
		t.Fatalf("IsTraitMinorMode misclassified mode names")
	}
	if sc := BindingScope(Binding{Mode: "minor.trait.tree", Action: "tree.fold"}); sc != ScopePage {
		t.Fatalf("BindingScope(minor.trait.tree) = %v, want ScopePage", sc)
	}

	// CanMeet: trait modes co-occur with noun, page, sub-page, other traits, and normal/global;
	// never with non-normal major modes or live PTY.
	if !CanMeet(Binding{Mode: "minor.trait.tree"}, Binding{Mode: "minor.task"}) {
		t.Errorf("expected minor.trait.tree and minor.task to meet")
	}
	if !CanMeet(Binding{Mode: "minor.trait.tree"}, Binding{Mode: "minor.page.tasks"}) {
		t.Errorf("expected minor.trait.tree and minor.page.tasks to meet")
	}
	if !CanMeet(Binding{Mode: "minor.trait.tree"}, Binding{Mode: "minor.trait.split"}) {
		t.Errorf("expected two trait minor modes to meet")
	}
	if CanMeet(Binding{Mode: "minor.trait.tree"}, Binding{Mode: "insert"}) {
		t.Errorf("minor.trait.tree must not meet insert mode")
	}
	if CanMeet(Binding{Mode: "minor.trait.tree"}, Binding{Mode: "minor.pane.live"}) {
		t.Errorf("minor.trait.tree must not meet minor.pane.live")
	}

	// ShadowsCleanly: trait cleanly yields to noun, sub-page, and page; cleanly shadows global normal;
	// two distinct traits claiming the same key on the same tier do NOT shadow cleanly (caught as clash).
	if !ShadowsCleanly(Binding{Mode: "minor.task"}, Binding{Mode: "minor.trait.tree"}) {
		t.Errorf("minor.task must shadow minor.trait.tree cleanly")
	}
	if !ShadowsCleanly(Binding{Mode: "minor.page.tasks.detail"}, Binding{Mode: "minor.trait.tree"}) {
		t.Errorf("sub-page mode must shadow minor.trait.tree cleanly")
	}
	if !ShadowsCleanly(Binding{Mode: "minor.page.tasks"}, Binding{Mode: "minor.trait.tree"}) {
		t.Errorf("page mode must shadow minor.trait.tree cleanly")
	}
	if !ShadowsCleanly(Binding{Mode: "minor.trait.tree"}, Binding{Mode: "normal"}) {
		t.Errorf("minor.trait.tree must shadow global normal cleanly")
	}
	if ShadowsCleanly(Binding{Mode: "minor.trait.tree"}, Binding{Mode: "minor.trait.split"}) {
		t.Errorf("two trait minor modes on the same tier must not shadow cleanly")
	}

	// Runtime precedence: minor.<noun> > minor.page.<page>.<region> > minor.page.<page> > minor.trait.* > normal > ui.motion.
	res := NewResolver(nil, []domain.Record{
		{ID: "b.motion", Kind: "binding", Props: map[string]any{"key": "r", "mode": "normal", "action": "ui.motion", "builtin": true, "enabled": true}},
		{ID: "b.global", Kind: "binding", Props: map[string]any{"key": "r", "mode": "normal", "action": "global.act", "builtin": true, "enabled": true}},
		{ID: "b.trait", Kind: "binding", Props: map[string]any{"key": "r", "mode": "minor.trait.tree", "action": "trait.act", "builtin": true, "enabled": true}},
		{ID: "b.page", Kind: "binding", Props: map[string]any{"key": "r", "mode": "minor.page.tasks", "action": "page.act", "builtin": true, "enabled": true}},
		{ID: "b.subpage", Kind: "binding", Props: map[string]any{"key": "r", "mode": "minor.page.tasks.detail", "action": "subpage.act", "builtin": true, "enabled": true}},
		{ID: "b.noun", Kind: "binding", Props: map[string]any{"key": "r", "mode": "minor.task", "action": "noun.act", "builtin": true, "enabled": true}},
	})

	// 1. Noun beats sub-page, page, trait, global.
	fNoun := domain.Facts{Page: "tasks", MajorMode: "normal", MinorModes: []string{"minor.task", "minor.page.tasks", "minor.page.tasks.detail", "minor.trait.tree"}, FocusedKind: "task", HasFocus: true}
	if m := res.Feed("r", fNoun); !m.Matched || m.Binding.Action != "noun.act" {
		t.Fatalf("noun+subpage+page+trait: got %+v, want noun.act", m)
	}
	// 2. Sub-page beats page and trait.
	fSub := domain.Facts{Page: "tasks", MajorMode: "normal", MinorModes: []string{"minor.page.tasks", "minor.page.tasks.detail", "minor.trait.tree"}}
	if m := res.Feed("r", fSub); !m.Matched || m.Binding.Action != "subpage.act" {
		t.Fatalf("subpage+page+trait: got %+v, want subpage.act", m)
	}
	// 3. Page beats trait.
	fPage := domain.Facts{Page: "tasks", MajorMode: "normal", MinorModes: []string{"minor.page.tasks", "minor.trait.tree"}}
	if m := res.Feed("r", fPage); !m.Matched || m.Binding.Action != "page.act" {
		t.Fatalf("page+trait: got %+v, want page.act", m)
	}
	// 4. Trait beats global normal and ui.motion when no noun/page claims the key.
	fTrait := domain.Facts{Page: "lanes", MajorMode: "normal", MinorModes: []string{"minor.trait.tree"}}
	if m := res.Feed("r", fTrait); !m.Matched || m.Binding.Action != "trait.act" {
		t.Fatalf("trait+global: got %+v, want trait.act", m)
	}
	// 5. Modal and live terminal isolation: trait must NOT fire under overlay or terminal.
	fModal := domain.Facts{Page: "lanes", MajorMode: "picker", OverlayOpen: true, OverlayKind: "tasks", MinorModes: []string{"minor.trait.tree"}}
	if m := res.Feed("r", fModal); m.Matched && m.Binding.Action == "trait.act" {
		t.Fatalf("minor.trait.tree leaked into modal: %+v", m)
	}
	fTerm := domain.Facts{Page: "lanes", MajorMode: "terminal", LiveAttach: true, MinorModes: []string{"minor.trait.tree"}}
	if m := res.Feed("r", fTerm); m.Matched && m.Binding.Action == "trait.act" {
		t.Fatalf("minor.trait.tree leaked into terminal: %+v", m)
	}
}
