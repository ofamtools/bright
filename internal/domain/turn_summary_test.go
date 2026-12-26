package domain

import (
	"strings"
	"testing"
)

// The reports of every scope tell only about answers that the agent itself gave.
func TestReportsLeaveOutTheScreen(t *testing.T) {
	turn := func(id string, more map[string]any) Record {
		props := map[string]any{"prompt": "Fix the build", "response": "The build is green.", "harness": "claude", "status": "done",
			"textState": TextWhole, "promptSource": FromHook, "captureSource": FromTranscript}
		for k, v := range more {
			props[k] = v
		}
		return Record{Kind: "turn", ID: id, Props: props}
	}
	turns := []Record{
		turn("real", nil),
		turn("screen", map[string]any{"textState": TextScreen, "captureSource": FromScreen, "response": "-- INSERT -- 60%", "summary": "-- INSERT -- old"}),
		turn("shell", map[string]any{"harness": "shell", "response": "-- INSERT --"}),
		turn("key", map[string]any{"prompt": "3", "response": "-- INSERT --"}),
		turn("shared", map[string]any{"answeredWith": "real", "response": "-- INSERT --"}),
		turn("empty", map[string]any{"response": "", "prompt": "-- INSERT --"}),
	}
	pane := PaneSummaryInput{Pane: Record{Kind: "pane", ID: "p"}, Turns: turns}
	for scope, text := range map[string]string{
		"pane": RenderPaneSummaryContext(pane) + BuildPaneSummaryReport(pane).Outline,
		"task": RenderTaskSummaryContext(TaskSummaryInput{Task: Record{Kind: "task", ID: "t"}, Turns: turns}),
		"lane": RenderLaneSummaryContext(LaneSummaryInput{Lane: Record{Kind: "lane", ID: "l"}, Turns: turns}),
	} {
		if strings.Contains(text, "INSERT") || !strings.Contains(text, "Fix the build") {
			t.Errorf("%s:\n%s", scope, text)
		}
	}
	for _, turn := range turns[1:] {
		if got := BuildTurnSummary(turn); got != "" {
			t.Errorf("%s: %q", turn.ID, got)
		}
	}
}
