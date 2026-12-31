// Package actionbar tracks keyboard and pointer focus on a Show view's head containers
// (declarative action badges and the linked-records dot strip).
package actionbar

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/view"
)

// SettingActionBadges controls whether record Show pages render visible focusable and
// clickable action badges (default true) or fall back to plain muted hint text.
const SettingActionBadges = "ui.action_badges"

func dotsStatus(s page.Snapshot) string {
	return page.JoinHints(
		"Linked records",
		page.Hint("browse", "enter"),
		page.Hint("leave", page.MotionKey(s, "line", 1, "j"), "esc"),
	)
}

func dotStepStatus(s page.Snapshot) string {
	return page.JoinHints(
		page.Hint("step", page.MotionKey(s, "col", -1, "h"), page.MotionKey(s, "col", 1, "l")),
		page.Hint("open", "enter"),
		page.Hint("back", "esc"),
	)
}

func actionsStatus(s page.Snapshot) string {
	return page.JoinHints(
		"Actions",
		page.Hint("step", page.MotionKey(s, "col", -1, "h"), page.MotionKey(s, "col", 1, "l")),
		page.Hint("run", "enter", "space"),
		page.Hint("leave", page.MotionKey(s, "line", 1, "j"), "esc"),
	)
}

// Bar holds focus state for the head containers (dot strip and action badges) of a Show page.
type Bar struct {
	dotBar  bool
	actions bool
	index   int
}

// Reset clears focus on both head containers and resets the selected action badge.
func (b *Bar) Reset() { b.dotBar, b.actions, b.index = false, false, 0 }

// Leave clears focus on both head containers, returning a dot-clear effect if dots were active.
func (b *Bar) Leave() []page.Effect {
	b.actions = false
	return b.leaveDots()
}

func (b *Bar) leaveDots() []page.Effect {
	if !b.dotBar {
		return nil
	}
	b.dotBar = false
	return []page.Effect{page.DotMotion(0)}
}

// HasDots reports whether the head currently renders a focusable dot strip.
func HasDots(s page.Snapshot, root domain.Record, v view.Bound) bool {
	if root.ID == "" || !v.HeadHasDots() || !s.Flag("ui.dot_container_focus", true) {
		return false
	}
	dots, opts := s.Dots(root)
	return len(dots) > 0 && opts.Style != domain.DotStyleOff
}

// DrawState returns whether the dot strip or action bar holds focus for the current frame.
func (b Bar) DrawState(s page.Snapshot, root domain.Record, v view.Bound) (onDots, onActions bool, actionIdx int) {
	if b.dotBar && HasDots(s, root, v) {
		return true, false, 0
	}
	n := v.HeadActions()
	if b.actions && n > 0 {
		return false, true, min(max(0, b.index), n-1)
	}
	return false, false, 0
}

// OnDots refreshes whether the dot strip is still present when focused.
func (b *Bar) OnDots(s page.Snapshot, root domain.Record, v view.Bound) bool {
	if b.dotBar {
		b.dotBar = HasDots(s, root, v)
	}
	return b.dotBar
}

func (b *Bar) onActions(v view.Bound) bool {
	n := v.HeadActions()
	if n == 0 {
		b.actions, b.index = false, 0
		return false
	}
	if b.index >= n {
		b.index = n - 1
	}
	return b.actions
}

// ApplyFacts writes head-container focus facts and returns true if a head container owns focus.
func (b Bar) ApplyFacts(f *page.Facts, root domain.Record, v view.Bound, s page.Snapshot) bool {
	onDots, onActions, at := b.DrawState(s, root, v)
	switch {
	case onDots:
		f.Extra["inDotBar"], f.Extra["hubFocus"] = "true", "true"
		f.Focused, f.HasFocused = root, true
		delete(f.Extra, "property")
		return true
	case onActions:
		f.Extra["inActionBar"], f.Extra["hubFocus"] = "true", "true"
		f.SetAcross(at)
		f.Focused, f.HasFocused = root, true
		delete(f.Extra, "property")
		return true
	}
	return false
}

// ApplyEdge marks which head container (dots or actions) is directly above spot 0.
func ApplyEdge(f *page.Facts, root domain.Record, v view.Bound, s page.Snapshot) {
	if f.Cursor.At != 0 {
		return
	}
	if HasDots(s, root, v) {
		f.Extra["atDotEdge"] = "true"
	} else if v.HeadActions() > 0 {
		f.Extra["atActionEdge"] = "true"
	}
}

func (b *Bar) enterActions(s page.Snapshot, v view.Bound) ([]page.Effect, bool) {
	n := v.HeadActions()
	if n == 0 {
		return nil, false
	}
	b.actions = true
	if b.index >= n {
		b.index = 0
	}
	return append(b.leaveDots(), page.Status{Text: actionsStatus(s)}), true
}

// Command handles keyboard commands for both head containers.
func (b *Bar) Command(name string, s page.Snapshot, root domain.Record, v view.Bound) ([]page.Effect, bool) {
	switch name {
	case "reach_dots":
		b.actions, b.dotBar = false, true
		return []page.Effect{page.DotMotion(0), page.Status{Text: dotsStatus(s)}}, true
	case "stay_in_dots":
		if eff, ok := b.enterActions(s, v); ok {
			return eff, true
		}
		return nil, true
	case "leave_dots":
		return b.leaveDots(), true
	case "reach_actions":
		return b.enterActions(s, v)
	case "stay_in_actions":
		return nil, b.onActions(v)
	case "leave_actions":
		if !b.onActions(v) {
			return nil, false
		}
		b.actions = false
		if HasDots(s, root, v) {
			b.dotBar = true
			return []page.Effect{page.DotMotion(0), page.Status{Text: dotsStatus(s)}}, true
		}
		return nil, true
	case "esc":
		if b.onActions(v) {
			b.actions = false
			return nil, true
		}
		if b.OnDots(s, root, v) {
			return b.leaveDots(), true
		}
	case "activate":
		if b.onActions(v) {
			id, args, _, ok := v.Action(b.index)
			if !ok || id == "" {
				return nil, true
			}
			return []page.Effect{page.Bound{Action: id, Args: args}}, true
		}
		if b.OnDots(s, root, v) {
			if _, inside := s.FocusedDot(); inside {
				return nil, true
			}
			return []page.Effect{page.DotMotion(1), page.Status{Text: dotStepStatus(s)}}, true
		}
	}
	return nil, false
}

// Column handles h/l horizontal stepping in the focused head container.
func (b *Bar) Column(step int, s page.Snapshot, root domain.Record, v view.Bound) ([]page.Effect, bool) {
	if b.onActions(v) {
		n := v.HeadActions()
		b.index = ((b.index+step)%n + n) % n
		return nil, true
	}
	if b.OnDots(s, root, v) {
		if _, inside := s.FocusedDot(); inside {
			return []page.Effect{page.DotMotion(step)}, true
		}
		return nil, true
	}
	return nil, false
}

// Click handles a pointer click on interactive badge idx (in head or body), focusing it
// and immediately invoking its declarative action. Returns (effects, rowToSelect, handled).
func (b *Bar) Click(idx int, v view.Bound) ([]page.Effect, int, bool) {
	id, args, row, ok := v.Action(idx)
	if !ok || id == "" {
		return nil, -1, false
	}
	eff := b.leaveDots()
	if row < 0 {
		b.actions, b.index = true, idx
	} else {
		b.actions = false
	}
	return append(eff, page.Bound{Action: id, Args: args}), row, true
}
