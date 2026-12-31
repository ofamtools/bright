// Package here says which version of Mabuchii this window runs, for the pages that draw a line below
// what it gets only with its next update. The daemon updates first, so a list can hold newer releases.
package here

import (
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// UpdateAction is the action that brings a window up to the newest release.
const UpdateAction = "app.upgrade"

// Window is the version that this window runs and the key that updates it. Without a version (a
// development build, or the setting is off) nothing counts as newer and no line is drawn.
type Window struct{ version, key string }

// Of reads the window from what a page sees.
func Of(s page.Snapshot) Window {
	w, ok := s.(page.RunningWindow)
	if !ok || !s.Flag(domain.WhatsNewHereSetting, true) {
		return Window{}
	}
	return Window{version: w.RunningVersion(), key: w.KeyFor(UpdateAction)}
}

// UpdatedBy is the same window with another key for the update.
func (w Window) UpdatedBy(key string) Window {
	w.key = key
	return w
}

func (w Window) Version() string { return w.version }
func (w Window) Key() string     { return w.key }
func (w Window) Known() bool     { return w.version != "" }
func (w Window) Runs(version string) bool {
	return w.Known() && (w.version == version || (version != "" && Parts(w.version) == Parts(version)))
}

// Newer is true for a release that this window gets only with its next update.
func (w Window) Newer(version string) bool {
	a, b := Parts(version), Parts(w.version)
	return w.Known() && slices.Compare(a[:], b[:]) > 0
}

// Line is the line across a list, below what is newer: "You are on vX", after it what has to be
// said at once, and more when there is room. With update it also names the key that updates.
func (w Window) Line(width int, after, more string, update bool) string {
	text := " You are on " + w.version + after + " "
	long := text
	if more != "" {
		long += "· " + more + " "
	}
	if update && w.key != "" {
		long += "· " + w.key + " to update "
	}
	if len([]rune(long)) <= width-8 {
		text = long
	}
	tail := max(0, width-4-len([]rune(text)))
	return "━━━━" + text + strings.Repeat("━", tail)
}

// Parts are the numbers of a version such as v0.3.86 or v0.3.86-local, for sorting.
func Parts(v string) [3]int {
	var out [3]int
	core := strings.TrimPrefix(v, "v")
	if cut, _, ok := strings.Cut(core, "+"); ok {
		core = cut
	}
	if cut, _, ok := strings.Cut(core, "-"); ok {
		core = cut
	}
	for i, part := range strings.SplitN(core, ".", 3) {
		out[i], _ = strconv.Atoi(part)
	}
	return out
}
