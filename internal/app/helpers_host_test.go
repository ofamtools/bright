package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

func TestHelpersPage(t *testing.T) {
	u := newHub(t, 132, 40)
	for _, on := range []bool{false, true} {
		u.set("setting", domain.HelpersPageSetting, "value", on)
		u.a.refreshCacheIfNeeded()
		pins := slices.ContainsFunc(u.a.lib.pagePinItems(), func(it picker.Item) bool { return it.ID == "helpers" })
		if picks := len(u.a.ui.helpersPickerItems()) == 1; pins != on || picks != on {
			t.Errorf("setting %v: in the pins %v, in the picker %v", on, pins, picks)
		}
	}
	now := time.Now()
	id, err := u.st.BeginAICall(t.Context(), domain.AICall{Kind: domain.AITurnSummary, About: "a turn in “Alpha”", StartedBy: "Mabuchii", Harness: "claude",
		StartedAt: now, Deadline: now.Add(time.Hour), TextState: domain.AITextKept, Question: "Sum this up"})
	if err != nil {
		t.Fatal(err)
	}
	if err := u.a.runAction("ui.page.helpers", nil); err != nil {
		t.Fatal(err)
	}
	see := func(want string) {
		t.Helper()
		for range 300 {
			if strings.Contains(u.screen(), want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%q does not come:\n%s", want, u.screen())
	}
	see("1 at work")
	if got := u.a.helpersTab(); got != "Helpers ● 1" {
		t.Error(got)
	}
	for _, want := range []string{"INSPECTOR  helpers › ai_call", "startedBy", "Mabuchii", "x stop"} {
		see(want)
	}
	u.press("enter")
	see("Sum this up")

	u.press("x")
	see("The turn stays without a summary")
	if u.st.AICallShouldStop(t.Context(), id) {
		t.Fatal("it stops before the answer to the question")
	}
	u.press("y")
	if !u.st.AICallShouldStop(t.Context(), id) {
		t.Fatalf("yes stops it:\n%s", u.screen())
	}
	see("Stopping…")
}
