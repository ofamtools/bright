package domain

import (
	"testing"
	"time"
)

func TestPaneActive(t *testing.T) {
	now := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	stamp := func(d time.Duration) string { return ago(d).Format(time.RFC3339Nano) }
	for _, c := range []struct {
		name   string
		props  map[string]any
		prompt time.Time
		window string
		want   bool
	}{
		{"works", map[string]any{"runStatus": "running"}, time.Time{}, "10m", true},
		{"waits for an answer", map[string]any{"runStatus": "needs_input"}, ago(9 * time.Hour), "10m", true},
		{"prompt just now", map[string]any{"runStatus": "idle"}, ago(9 * time.Minute), "10m", true},
		{"prompt too long ago", map[string]any{"runStatus": "idle"}, ago(11 * time.Minute), "10m", false},
		{"longer window", map[string]any{"runStatus": "idle"}, ago(11 * time.Minute), "30m", true},
		{"today", map[string]any{"runStatus": "idle"}, ago(14 * time.Hour), "today", true},
		{"yesterday", map[string]any{"runStatus": "idle"}, ago(16 * time.Hour), "today", false},
		{"long work ended just now", map[string]any{"runStatus": "idle", LastWorkProp: stamp(time.Minute)}, ago(5 * time.Hour), "10m", true},
		{"never used", map[string]any{"runStatus": "idle"}, time.Time{}, "10m", false},
		{"only looked at", map[string]any{"runStatus": "idle", "termStatus": "active"}, ago(time.Hour), "10m", false},
		{"closed", map[string]any{"runStatus": "exited", LastWorkProp: stamp(0)}, now, "10m", false},
		{"window that cannot be read", map[string]any{"runStatus": "idle"}, ago(9 * time.Minute), "soon", true},
	} {
		if got := PaneActive(Record{Kind: "pane", Props: c.props}, c.prompt, ActiveSince(c.window, now)); got != c.want {
			t.Errorf("%s: active = %v, want %v", c.name, got, c.want)
		}
	}
}
