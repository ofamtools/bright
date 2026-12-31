// Package keybind changes key bindings for the pages that list them. Each change is the
// effects that make it, and what to tell the user once they are done.
package keybind

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// use is what else uses a key in a mode: blocker has the same guard, so both would fire
// together; sharer has another guard, which Mabuchii does on purpose (m on Feed and on Tasks).
type use struct {
	blocker, sharer       domain.Record
	hasBlocker, hasSharer bool
}

// refusal is the status line that refuses the key, when a binding with the same guard has it.
func (u use) refusal(key, mode string) ([]page.Effect, bool) {
	if !u.hasBlocker {
		return nil, false
	}
	text := fmt.Sprintf("Key %q is already bound to %s in %s", key, name(u.blocker), mode)
	if when := strings.TrimSpace(u.blocker.StringProp("when")); when != "" {
		text += " when " + when
	}
	return []page.Effect{page.Status{Text: text + " — unbind it first or pick another key", IsErr: true}}, true
}

// note names the binding that shares the key under another guard, for the status line.
func (u use) note() string {
	if !u.hasSharer {
		return ""
	}
	note := " · also used by " + name(u.sharer)
	if when := strings.TrimSpace(u.sharer.StringProp("when")); when != "" {
		note += " when " + when
	}
	return note
}

// see notes another binding of the key: the first with the same guard, the first with another.
func (u *use) see(b domain.Record, sameGuard bool) {
	switch {
	case sameGuard && !u.hasBlocker:
		u.blocker, u.hasBlocker = b, true
	case !sameGuard && !u.hasSharer:
		u.sharer, u.hasSharer = b, true
	}
}

func name(b domain.Record) string { return cmp.Or(b.StringProp("action"), b.ID) }

// On is true unless a binding is turned off.
func On(b domain.Record) bool {
	on, isBool := b.Props["enabled"].(bool)
	return on || !isBool
}

// guardOf is the guard of a binding. A minor mode is on only for its noun, so no guard
// there is the same as the guard for that noun.
func guardOf(mode, when string) string {
	when = strings.TrimSpace(when)
	if kind, minor := strings.CutPrefix(mode, "minor."); minor && when == "" {
		return "focusedKind==" + kind
	}
	return when
}

// useOf finds the other enabled bindings of key in mode, apart from the one excluded.
func useOf(all []domain.Record, mode, key, when, excludeID string) use {
	var u use
	wantMode := strings.ToLower(strings.TrimSpace(mode))
	wantWhen := guardOf(wantMode, when)
	for _, b := range all {
		if excludeID != "" && b.ID == excludeID || !On(b) {
			continue
		}
		if strings.ToLower(strings.TrimSpace(b.StringProp("mode"))) != wantMode || strings.TrimSpace(b.StringProp("key")) != key {
			continue
		}
		u.see(b, guardOf(wantMode, b.StringProp("when")) == wantWhen)
	}
	return u
}

// Rebind gives binding another key, or turns it off when the key is empty. A key that another
// binding in all has under the same guard is refused.
func Rebind(all []domain.Record, binding domain.Record, key string) (string, []page.Effect) {
	key = strings.TrimSpace(key)
	action, mode := strings.TrimSpace(binding.StringProp("action")), strings.TrimSpace(binding.StringProp("mode"))
	if key == "" {
		return "Disabled binding for " + action, []page.Effect{
			page.Patch{Ref: binding.Ref(), Props: map[string]any{"enabled": false}, Status: true, Action: "binding.disable"},
		}
	}
	u := useOf(all, mode, key, binding.StringProp("when"), binding.ID)
	if refused, no := u.refusal(key, mode); no {
		return "", refused
	}
	return fmt.Sprintf("Bound %s -> %s (%s)%s", key, action, mode, u.note()), []page.Effect{
		page.Patch{Ref: binding.Ref(), Props: map[string]any{"key": key, "enabled": true}, Status: true, Action: "binding.rebind"},
	}
}

// Bind makes a binding for an action that has none, in its Mode and with its When.
func Bind(all []domain.Record, action page.Action, key string) (string, []page.Effect) {
	key = strings.TrimSpace(key)
	if key == "" || action.ID == "" {
		return "", nil
	}
	mode, priority := cmp.Or(action.Mode, "normal"), 10
	if strings.HasPrefix(mode, "minor.") {
		priority = 60
	}
	u := useOf(all, mode, key, action.When, "")
	if refused, no := u.refusal(key, mode); no {
		return "", refused
	}
	return fmt.Sprintf("Bound %s -> %s (%s)%s", key, action.ID, mode, u.note()), []page.Effect{
		page.Create{
			Kind: "binding",
			Props: map[string]any{
				"key": key, "mode": mode, "action": action.ID, "label": cmp.Or(action.Title, action.ID),
				"when": action.When, "priority": priority, "enabled": true,
			},
		},
	}
}

// Toggle turns a binding on or off. Turning one on again is never refused: shared keys are
// told apart by their guards.
func Toggle(binding domain.Record) (string, []page.Effect) {
	next, state := !On(binding), "off"
	if next {
		state = "on"
	}
	return fmt.Sprintf("Binding %s (%s) -> %s", strings.TrimSpace(binding.StringProp("key")), strings.TrimSpace(binding.StringProp("action")), state),
		[]page.Effect{page.Patch{Ref: binding.Ref(), Props: map[string]any{"enabled": next}, Status: true, Action: "binding.toggle"}}
}
