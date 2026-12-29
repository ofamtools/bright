package signals

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// A line on the screen that looks like a question is saved only when the setting is on. What
// an agent asks through a hook is saved either way.
func TestScreenQuestionsAreCollectedOnlyWhenTheSettingIsOn(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ext := NewExtractor(st)
	collect := func(on bool) {
		if _, err := st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.ScreenQuestionsSetting}, map[string]any{"value": on}); err != nil {
			t.Fatal(err)
		}
	}
	asked := func() (n int) {
		for _, kind := range []string{"question", "decision"} {
			recs, _ := st.List(ctx, domain.Query{Kind: kind})
			n += len(recs)
		}
		return n
	}
	before := asked()
	collect(false)

	ext.Scan(ctx, "pane-1", "", "Should I run the full migration now? [y/n]\n")
	if got := asked() - before; got != 0 {
		t.Fatalf("off: %d records from a line on the screen", got)
	}
	ev, err := ParseHookPayload([]byte(`{"paneId": "pane-1", "event": "turn_complete", "state": "done",
		"questions": [{"title": "Merge now or wait?", "choices": ["Wait", "Merge"], "recommended": "Wait"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	ext.IngestHook(ctx, ev)
	if got := asked() - before; got != 1 {
		t.Fatalf("off: %d records from a hook's question, want 1", got)
	}

	collect(true)
	ext.Scan(ctx, "pane-2", "", "Should I run the full migration now? [y/n]\n")
	if got := asked() - before; got != 2 {
		t.Fatalf("on: %d records, want the hook's and the screen's", got)
	}
}
