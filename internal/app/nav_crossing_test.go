package app

import (
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/store"
)

type focusNavStubPage struct{}

func (focusNavStubPage) Facts(page.Snapshot) page.Facts  { return page.Facts{} }
func (focusNavStubPage) Draw(page.Canvas, page.Snapshot) {}
func (focusNavStubPage) Do(in page.Intent, _ page.Snapshot) []page.Effect {
	if c, ok := in.(page.Column); ok && c.Step < 0 {
		return []page.Effect{page.FocusNav{}}
	}
	return nil
}

func TestMotionCrossingLeftEdgeEntersSideTabsAndRespectsOptOut(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.add("task", "t-1", map[string]any{"title": "Ship nav", "status": "todo"})
	u.press("g", "5") // Tasks page
	u.screen()

	if u.a.sideTabsFocused() {
		t.Fatal("sideTabs should not start focused")
	}

	// Default (ui.motion_cross_borders=true): h at left edge enters sideTabs.
	u.press("h")
	if !u.a.sideTabsFocused() {
		t.Fatal("h at left edge should focus sideTabs when ui.motion_cross_borders is enabled")
	}

	// h at Level 0 leftmost edge stays in sideTabs.
	u.press("h")
	if !u.a.sideTabsFocused() {
		t.Fatal("h inside sideTabs should keep focus in sideTabs")
	}

	// l inside sideTabs leaves sideTabs back into the open page.
	u.press("l")
	if u.a.sideTabsFocused() {
		t.Fatal("l inside sideTabs should leave sideTabs back into the open page")
	}

	// Opt-out (ui.motion_cross_borders=false): h stays in the page, l stays in sideTabs.
	u.set("setting", domain.MotionCrossBordersSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.press("h")
	if u.a.sideTabsFocused() {
		t.Fatal("h should not cross into sideTabs when ui.motion_cross_borders is false")
	}

	u.press("g", "\\")
	if !u.a.sideTabsFocused() {
		t.Fatal("g \\ should still focus sideTabs when ui.motion_cross_borders is false")
	}
	u.press("l")
	if !u.a.sideTabsFocused() {
		t.Fatal("l should not leave sideTabs when ui.motion_cross_borders is false")
	}
	u.press("esc")
	if u.a.sideTabsFocused() {
		t.Fatal("esc should still leave sideTabs")
	}
}

func TestFocusNavEffectFocusesSideTabs(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	if u.a.sideTabsFocused() {
		t.Fatal("sideTabs should not start focused")
	}

	u.a.do(focusNavStubPage{}, page.Column{Step: -1})
	if !u.a.sideTabsFocused() {
		t.Fatal("page.FocusNav effect did not focus sideTabs")
	}
}

func TestNestedPaneNavGeometryAndOverlay(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)

	// Non-nested page reserves normal sideTabs width.
	u.press("g", "1") // Focus
	u.screen()
	if u.a.nestedPaneNavActive() {
		t.Fatal("nestedPaneNavActive should be false on Focus page")
	}
	if w := u.a.sideTabsWidth(180); w <= 0 {
		t.Fatalf("sideTabsWidth on Focus = %d, want > 0", w)
	}
	if over := u.a.sideTabsOverWidth(180); over != 0 {
		t.Fatalf("sideTabsOverWidth on Focus = %d, want 0", over)
	}

	// Default (ui.nested_pane_nav_collapse_main=false): By pane and Agents keep nested pane nav
	// active while keeping the main left nav open side-by-side (no overlay).
	for _, tc := range []struct {
		name string
		key  string
		want pageID
	}{
		{"By pane", "2", pageByPane},
		{"Agents", "4", pageAgents},
	} {
		t.Run(tc.name+"/side_by_side_default", func(t *testing.T) {
			u.press("g", tc.key)
			u.screen()
			if u.a.ui.currentPage() != tc.want {
				t.Fatalf("g %s opened %q, want %q", tc.key, u.a.ui.currentPage(), tc.want)
			}
			if !u.a.nestedPaneNavActive() {
				t.Fatalf("nestedPaneNavActive should be true on %s", tc.name)
			}
			if w := u.a.sideTabsWidth(180); w <= 0 {
				t.Fatalf("default sideTabsWidth on %s = %d, want > 0", tc.name, w)
			}
			if over := u.a.sideTabsOverWidth(180); over != 0 {
				t.Fatalf("unfocused sideTabsOverWidth on %s = %d, want 0", tc.name, over)
			}
			u.a.focusSideTabs()
			if over := u.a.sideTabsOverWidth(180); over != 0 {
				t.Fatalf("focused sideTabsOverWidth when open on %s = %d, want 0", tc.name, over)
			}
			u.press("l")
			if u.a.sideTabsFocused() {
				t.Fatalf("l should move focus from main nav into nested rail on %s", tc.name)
			}
		})
	}

	// Opt-in (ui.nested_pane_nav_collapse_main=true): hand column 0 to nested pane nav and
	// overlay Level 0 on focus without resizing panes.
	u.set("setting", domain.NestedPaneNavCollapseMainSetting, "value", true)
	u.a.refreshCacheIfNeeded()
	for _, tc := range []struct {
		name string
		key  string
		want pageID
	}{
		{"By pane", "2", pageByPane},
		{"Agents", "4", pageAgents},
	} {
		t.Run(tc.name+"/collapse_main_opt_in", func(t *testing.T) {
			u.press("g", tc.key)
			u.screen()
			if !u.a.nestedPaneNavActive() {
				t.Fatalf("nestedPaneNavActive should be true on %s", tc.name)
			}
			if w := u.a.sideTabsWidth(180); w != 0 {
				t.Fatalf("collapsed sideTabsWidth on %s = %d, want 0", tc.name, w)
			}
			if over := u.a.sideTabsOverWidth(180); over != 0 {
				t.Fatalf("unfocused sideTabsOverWidth on %s = %d, want 0", tc.name, over)
			}

			u.a.focusSideTabs()
			if w := u.a.sideTabsWidth(180); w != 0 {
				t.Fatalf("focused sideTabsWidth on %s = %d, want 0 (zero PTY resize)", tc.name, w)
			}
			if over := u.a.sideTabsOverWidth(180); over < 28 {
				t.Fatalf("focused sideTabsOverWidth on %s = %d, want >= 28", tc.name, over)
			}
			u.press("l")
			if u.a.sideTabsFocused() {
				t.Fatalf("l should dismiss Level 0 overlay on %s", tc.name)
			}
		})
	}

	// Opt-out restores normal sideTabs width.
	u.set("setting", domain.NestedPaneNavSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.press("g", "2")
	u.screen()
	if u.a.nestedPaneNavActive() {
		t.Fatal("nestedPaneNavActive should be false when ui.nested_pane_nav is false")
	}
	if w := u.a.sideTabsWidth(180); w <= 0 {
		t.Fatalf("opt-out sideTabsWidth = %d, want > 0", w)
	}
}

func TestOpenSpawnDialogDoesNotPresetParentID(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.set("setting", store.SettingPromptLaunchPicker, "value", false)
	u.add("project", "proj-1", map[string]any{"title": "Bright"})
	u.add("task", "t-1", map[string]any{"title": "Build nav", "status": "in_progress", "projectId": "proj-1"})
	u.mux.add("pane-a", "Alpha", "t-1", "idle")
	u.add("turn", "turn-1", map[string]any{"paneId": "pane-a", "taskId": "t-1", "prompt": "Hi", "response": "Done"})
	u.a.refreshCacheIfNeeded()

	fieldValue := func(name string) string {
		t.Helper()
		fp, ok := u.a.hosted.topForm(overlayForm)
		if !ok {
			t.Fatal("expected pane.spawn form to be open")
		}
		for _, f := range fp.Fields() {
			if f.Name == name {
				return domain.FormatValue(f.Value)
			}
		}
		return ""
	}

	// Focused on pane-a on By pane: inherits taskId & projectId, NOT parentId.
	u.press("g", "2")
	u.screen()
	u.wantFocused("pane", "pane-a")
	u.a.openSpawnDialog()
	if got := fieldValue("parentId"); got != "" {
		t.Fatalf("pane focus: openSpawnDialog preset parentId=%q, want empty", got)
	}
	if got := fieldValue("taskId"); got != "t-1" {
		t.Fatalf("pane focus: openSpawnDialog taskId=%q, want t-1", got)
	}
	if got := fieldValue("projectId"); got != "proj-1" {
		t.Fatalf("pane focus: openSpawnDialog projectId=%q, want proj-1", got)
	}
	u.press("esc")

	// Focused on turn-1: inherits taskId, NOT parentId.
	u.press("enter")
	u.screen()
	u.wantFocused("turn", "turn-1")
	u.a.openSpawnDialog()
	if got := fieldValue("parentId"); got != "" {
		t.Fatalf("turn focus: openSpawnDialog preset parentId=%q, want empty", got)
	}
	if got := fieldValue("taskId"); got != "t-1" {
		t.Fatalf("turn focus: openSpawnDialog taskId=%q, want t-1", got)
	}
}

// h and l that still move something in the page must not cross into the next region.
func TestMotionInsideThePageDoesNotCross(t *testing.T) {
	t.Run("caret of the Feed composer", func(t *testing.T) {
		u := newSideTabsUI(t, 180, 40)
		u.a.ui.page = pageFeed
		u.screen()
		u.press("i")
		u.text("abc")
		u.press("esc")
		caret := func() int { f, _ := u.a.hostedFacts(); return f.Caret }
		if caret() == 0 {
			t.Fatal("the caret should stand behind the text")
		}
		for caret() > 0 {
			before := caret()
			u.press("h")
			if u.a.sideTabsFocused() || caret() >= before {
				t.Fatalf("h at caret %d went to %d, sideTabs focused: %t", before, caret(), u.a.sideTabsFocused())
			}
		}
		u.press("h")
		if !u.a.sideTabsFocused() {
			t.Fatal("h at the start of the text should cross into sideTabs")
		}
	})
	t.Run("linked records of a record page", func(t *testing.T) {
		u := newSideTabsUI(t, 180, 40)
		u.add("task", "t-1", map[string]any{"title": "Ship nav", "status": "todo"})
		for _, id := range []string{"d-1", "d-2", "d-3"} {
			u.add("document", id, map[string]any{"title": id, "taskId": "t-1"})
		}
		u.a.refreshCacheIfNeeded()
		u.a.openRecordShow(domain.Ref{Kind: "task", ID: "t-1"})
		u.screen()
		u.press("k", "enter") // to the strip, and into it
		u.screen()
		at := u.a.dots.FocusIndex()
		if at != 0 {
			t.Fatalf("enter should be on the first linked record, got %d:\n%s", at, u.screen())
		}
		for _, step := range []struct {
			key  string
			want int
		}{{"l", 1}, {"h", 0}} {
			u.press(step.key)
			if got := u.a.dots.FocusIndex(); got != step.want || u.a.sideTabsFocused() {
				t.Fatalf("%s went to linked record %d, want %d; sideTabs focused: %t", step.key, got, step.want, u.a.sideTabsFocused())
			}
		}
	})
}
