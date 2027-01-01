package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/app/turncache"
	"ofam.dev/mabuchii/internal/domain"
)

// An answer that was read from the screen reaches the pages without the rules and status
// bars of the agent tool. An answer that the agent gave itself is not touched.
func TestScreenAnswersLoseTheToolsOwnLines(t *testing.T) {
	texts := turncache.New(nil, 1<<20, func() {})
	screen := "The tax lookup runs twice, says ctx 60% of the log.\n────────────────\n-- INSERT --\n──── ctx 13% ──\n? for shortcuts"
	turns := []domain.Record{
		{Kind: "turn", ID: "seen", Props: map[string]any{"prompt": "Why?", "response": screen}},
		{Kind: "turn", ID: "said", Props: map[string]any{"prompt": "Why?", "response": "Line\n---\nctx 13% is in my answer", "captureSource": domain.FromHook, "promptSource": domain.FromHook, domain.TextStateProp: domain.TextWhole}},
	}
	turns = append(turns, domain.Record{Kind: "turn", ID: "bars", Props: map[string]any{"prompt": "Why?", "response": "────────\n-- INSERT --\nctx 13%"}})
	shown := texts.Shown(turns)
	if got := shown[2].StringProp("response"); got != "" {
		t.Errorf("an answer of bars only = %q, want none, so that the view shows the pane's last lines or 'no answer yet'", got)
	}
	if got := shown[0].StringProp("response"); got != "The tax lookup runs twice, says ctx 60% of the log." {
		t.Errorf("screen answer = %q", got)
	}
	if got := shown[1].StringProp("response"); !strings.Contains(got, "ctx 13% is in my answer") {
		t.Errorf("the agent's own answer was changed: %q", got)
	}
	if turns[0].StringProp("response") != screen {
		t.Error("the stored record was changed")
	}
}
