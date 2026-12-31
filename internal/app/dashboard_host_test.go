package app

import (
	"fmt"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

func TestDashboardSettingTakesThePageOutOfTheLists(t *testing.T) {
	u := newHub(t, 160, 50)
	for _, on := range []bool{false, true} {
		u.set("setting", domain.DashboardPageSetting, "value", on)
		u.a.refreshCacheIfNeeded()
		pins := slices.ContainsFunc(u.a.lib.pagePinItems(), func(it picker.Item) bool { return it.ID == "dashboard" })
		if picks := len(u.a.ui.dashboardPickerItems()) == 1; pins != on || picks != on {
			t.Errorf("setting %v: in the pins %v, in the picker %v", on, pins, picks)
		}
	}
}

// A step down stays in its column, all the way to the end of the sheet. Only h and l leave it.
func TestDashboardStepsDownInsideItsColumn(t *testing.T) {
	u := newHub(t, 200, 50)
	u.set("setting", domain.DashboardTasksModeSetting, "value", domain.DashboardTasks)
	for i := range 8 {
		if _, err := u.st.Create(t.Context(), "task", "", map[string]any{"title": fmt.Sprintf("Job %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := u.a.runAction("ui.page.dashboard", nil); err != nil {
		t.Fatal(err)
	}
	u.waitFor("Page 1/2 · 8 items")
	section := func() string {
		f, _ := u.a.factsOf(pageDashboard)
		return f.Extra["section"]
	}
	var seen []string
	for range 20 {
		u.press("j")
		u.screen()
		if at := section(); !slices.Contains(seen, at) {
			seen = append(seen, at)
		}
	}
	if want := []string{"tasks", "panes", "helpers"}; !slices.Equal(seen, want) {
		t.Errorf("down goes through %v, want %v", seen, want)
	}
	u.press("l")
	if at := section(); at != "links" && at != "flows" && at != "prompts" {
		t.Errorf("l goes to %q", at)
	}
}

// Answers without a pane belong to nobody else: marking one leaves the others unread.
func TestDashboardMarksOneAnswerRead(t *testing.T) {
	u := newHub(t, 200, 50)
	for i := range 2 {
		if _, err := u.st.Create(t.Context(), "turn", "", map[string]any{"prompt": fmt.Sprintf("Job %d", i), "status": "done", "harness": "claude", "unread": true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := u.a.runAction("ui.page.dashboard", nil); err != nil {
		t.Fatal(err)
	}
	u.waitFor("2 shown · 2 unread")
	u.press("j")
	u.press("k")
	u.press("j")
	u.press("m")
	u.waitFor("2 shown · 1 unread")
}
