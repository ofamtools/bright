package dispatch_test

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// Called from the CLI or MCP, the action reports the effect the TUI would apply.
func TestCycleTodayViewIsAHeadlessEffect(t *testing.T) {
	const id = "task.hub_cycle_today_view"
	f := newPromptFixture(t, true)
	before := f.st.Epoch()
	res, err := f.disp.Execute(context.Background(), id, map[string]any{"view": domain.TodayViewCreatedModified})
	if err != nil {
		t.Fatal(err)
	}
	if res.ActionID != id || res.UIEffect != id || res.Message == "" || res.Meta["view"] != domain.TodayViewCreatedModified {
		t.Errorf("result = %+v", res)
	}
	if f.st.Epoch() != before {
		t.Error("the action changed the store")
	}
}
