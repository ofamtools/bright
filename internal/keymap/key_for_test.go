package keymap

import (
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

func TestKeyForDefaultsOverridesDisableAndReload(t *testing.T) {
	cat := catalog.NewDefault()
	res := NewResolver(cat, nil)

	if got := res.KeyFor("ui.filter_mode.cycle", "insert", domain.Facts{}); got != "ctrl+m" {
		t.Fatalf("default insert filter mode key = %q, want ctrl+m", got)
	}
	if got := res.KeyFor("ui.filter_mode.cycle", "normal", domain.Facts{}); got != "ctrl+m" {
		t.Fatalf("default normal filter mode key = %q, want ctrl+m", got)
	}
	if got := res.KeyFor("ui.filter_mode.cycle", "picker", domain.Facts{}); got != "ctrl+m" {
		t.Fatalf("default picker filter mode key = %q, want ctrl+m", got)
	}
	if got := res.KeyFor("app.upgrade", "", domain.Facts{}); got != "g U" {
		t.Fatalf("default normal app.upgrade key = %q, want g U", got)
	}
	// Cached repeat lookup returns same value.
	if got := res.KeyFor("ui.filter_mode.cycle", "insert", domain.Facts{}); got != "ctrl+m" {
		t.Fatalf("cached insert filter mode key = %q, want ctrl+m", got)
	}

	// Rebinding builtin in store invalidates cache on Reload.
	res.Reload(cat, []domain.Record{
		{
			ID:   "bind.modal.filter_mode.insert",
			Kind: "binding",
			Props: map[string]any{
				"key":     "ctrl+k",
				"mode":    "insert",
				"action":  "ui.filter_mode.cycle",
				"when":    "filterByMode",
				"builtin": true,
				"enabled": true,
			},
		},
	})
	if got := res.KeyFor("ui.filter_mode.cycle", "insert", domain.Facts{}); got != "ctrl+k" {
		t.Fatalf("rebound insert filter mode key = %q, want ctrl+k", got)
	}

	// Custom user override wins over builtin even with a later-sorting key.
	res.Reload(cat, []domain.Record{
		{
			ID:   "bind.custom.filter_mode.picker",
			Kind: "binding",
			Props: map[string]any{
				"key":     "z",
				"mode":    "picker",
				"action":  "ui.filter_mode.cycle",
				"when":    "filterByMode",
				"builtin": false,
				"enabled": true,
			},
		},
	})
	if got := res.KeyFor("ui.filter_mode.cycle", "picker", domain.Facts{}); got != "z" {
		t.Fatalf("custom override picker filter mode key = %q, want z", got)
	}

	// Disabling or clearing the binding returns "" (never falls back to stale default).
	res.Reload(cat, []domain.Record{
		{
			ID:   "bind.modal.filter_mode.insert",
			Kind: "binding",
			Props: map[string]any{
				"key":     "ctrl+m",
				"mode":    "insert",
				"action":  "ui.filter_mode.cycle",
				"builtin": true,
				"enabled": false,
			},
		},
		{
			ID:   "bind.filter.mode.normal",
			Kind: "binding",
			Props: map[string]any{
				"key":     "",
				"mode":    "normal",
				"action":  "ui.filter_mode.cycle",
				"builtin": true,
				"enabled": true,
			},
		},
	})
	if got := res.KeyFor("ui.filter_mode.cycle", "insert", domain.Facts{}); got != "" {
		t.Fatalf("disabled insert filter mode key = %q, want empty", got)
	}
	if got := res.KeyFor("ui.filter_mode.cycle", "normal", domain.Facts{}); got != "" {
		t.Fatalf("cleared normal filter mode key = %q, want empty", got)
	}

	// Non-zero facts resolve minor-mode bindings cleanly.
	taskFacts := domain.Facts{
		Page:        "tasks",
		MajorMode:   "normal",
		MinorModes:  []string{"minor.task"},
		FocusedKind: "task",
		HasFocus:    true,
	}
	if got := res.KeyFor("task.toggle_done", "", taskFacts); got == "" {
		t.Fatalf("expected non-empty minor.task key for task.toggle_done")
	}
}

func TestCompactKey(t *testing.T) {
	for in, want := range map[string]string{
		"ctrl+m":     "^m",
		"ctrl+r":     "^r",
		"ctrl+a d":   "^a d",
		"ctrl+right": "ctrl+right",
		"alt+f":      "alt+f",
		"g U":        "g U",
		"":           "",
	} {
		if got := CompactKey(in); got != want {
			t.Errorf("CompactKey(%q) = %q, want %q", in, got, want)
		}
	}
}
