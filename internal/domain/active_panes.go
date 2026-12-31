package domain

import (
	"strings"
	"time"
)

const (
	// ActivePanesOnlySetting limits every list of panes to the active ones.
	ActivePanesOnlySetting = "ui.panes_active_only"
	// ActivePanesWindowSetting is how long a pane stays active after its last prompt or work.
	ActivePanesWindowSetting = "ui.panes_active_window"
	// DefaultActivePanesWindow holds when the setting is missing or cannot be read.
	DefaultActivePanesWindow = "10m"
	// LastWorkProp is when the program in a pane last stopped working.
	LastWorkProp = "lastWorkAt"
	// RunStatusSinceProp records when the current pane status began.
	RunStatusSinceProp = "runStatusSince"

	activeToday = "today"
)

// ActivePanesWindows are the choices of the setting.
func ActivePanesWindows() []string { return []string{"5m", "10m", "30m", "1h", activeToday} }

// ActiveSince is the moment from which a prompt or work still makes a pane active. The window
// is a duration such as 10m, or today: since midnight where now is.
func ActiveSince(window string, now time.Time) time.Time {
	window = strings.ToLower(strings.TrimSpace(window))
	if window == activeToday {
		y, m, d := now.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	}
	span, err := time.ParseDuration(window)
	if err != nil || span <= 0 {
		span, _ = time.ParseDuration(DefaultActivePanesWindow)
	}
	return now.Add(-span)
}

// PaneActive reports whether a pane is in use: its program works or waits for an answer, or
// somebody sent it a prompt or it worked since then. Looking at a pane, attaching to it and
// output that is only a redraw do not count.
func PaneActive(pane Record, lastPrompt, since time.Time) bool {
	switch strings.ToLower(strings.TrimSpace(pane.StringProp("runStatus"))) {
	case "running", "needs_input":
		return true
	case "exited":
		return false
	}
	if !lastPrompt.IsZero() && !lastPrompt.Before(since) {
		return true
	}
	for _, prop := range []string{"lastHookAt", LastWorkProp} {
		// A hook writes whole seconds.
		if at, err := time.Parse(time.RFC3339Nano, pane.StringProp(prop)); err == nil && !at.Before(since) {
			return true
		}
	}
	return false
}
