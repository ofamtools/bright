package app

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/list"
)

func setScrolloffSetting(t *testing.T, a *App, val int) {
	t.Helper()
	ctx := context.Background()
	ref := domain.Ref{Kind: "setting", ID: "ui.scrolloff"}
	if _, err := a.store.Get(ctx, ref); err != nil {
		if _, err := a.store.Create(ctx, "setting", "ui.scrolloff", map[string]any{
			"title":     "Scrolloff Margin",
			"value":     val,
			"valueType": "int",
			"category":  "ui",
		}); err != nil {
			t.Fatal(err)
		}
	} else {
		if _, err := a.store.SetProperty(ctx, ref, "value", val); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshCacheIfNeeded()
}

func TestScrolloffSettingAndOptOut(t *testing.T) {
	a := newTasksModalTestApp(t, 120, 24, "One")

	// Default fallback when ui.scrolloff is not yet seeded.
	if got := a.ui.scrolloff(); got != list.DefaultScrolloff {
		t.Fatalf("default scrolloff() = %d, want %d", got, list.DefaultScrolloff)
	}

	for _, tc := range []struct{ setting, want int }{{2, 2}, {0, 0}} {
		setScrolloffSetting(t, a, tc.setting)
		if got := a.ui.scrolloff(); got != tc.want {
			t.Errorf("with the setting %d scrolloff() = %d, want %d", tc.setting, got, tc.want)
		}
	}
}
