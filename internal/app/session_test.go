package app

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/o-tui/value"
)

// The session knows what is open over the page, also under a command list, and what has the focus.
func TestTheSessionFollowsTheWindow(t *testing.T) {
	a := newTasksModalTestApp(t, 120, 30, "One")
	open := func() (views []string) {
		for _, o := range a.ui.session.Snapshot().Overlays {
			views = append(views, o.View)
		}
		return views
	}
	step := func(name string, do func(), want ...string) {
		t.Helper()
		if do(); !slices.Equal(open(), want) {
			t.Errorf("%s: open is %v, want %v", name, open(), want)
		}
	}
	step("at first", func() {})
	step("the tasks modal", a.openTasksModal, "tasks")
	step("the palette over it", func() { a.ui.openCommandList(overlayPalette) }, "tasks", "palette")
	step("the actions instead", func() { a.ui.openCommandList(overlayActions) }, "tasks", "actions")
	step("back", a.ui.closeToOverlayUnder, "tasks")
	step("closed", a.ui.clearOverlay)

	a.ui.standOn(pageTasks)
	a.handleKey(keymap.Key{Name: "j"})
	a.syncFocusedDots()
	rec, ok := a.focusedRecord()
	if !ok {
		t.Fatal("no task has the focus")
	}
	now := a.ui.session.Snapshot().View
	if now.Page != "tasks" || now.Viewport != (value.Size{W: 120, H: 30}) || now.Scope.Ref != value.Ref(rec.Ref()) ||
		!slices.Equal(now.Focus, []value.NodeID{"tasks", value.NodeID(rec.Ref().String())}) {
		t.Errorf("the session has %+v, the focus is on %s", now, rec.Ref())
	}
}

func TestPlaceBeside(t *testing.T) {
	for _, tc := range []struct {
		anchor string
		above  bool
		want   string
	}{{"a", true, "nab"}, {"a", false, "anb"}, {"b", false, "abn"}, {"", true, "abn"}, {"gone", false, "abn"}} {
		got := ""
		for _, r := range placeBeside([]domain.Record{{ID: "a"}, {ID: "b"}}, domain.Record{ID: "n"}, tc.anchor, tc.above) {
			got += r.ID
		}
		if got != tc.want {
			t.Errorf("beside %q, above %v: %s, want %s", tc.anchor, tc.above, got, tc.want)
		}
	}
}
