package app

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
)

const (
	motionAction     = "ui.motion"
	previewKeysPage  = "focus.preview"
	motionKeysPrefix = "motion:"

	defaultCycleLayoutKey     = "g L"
	defaultDotStyleKey        = "g D"
	defaultBulkKey            = "g B"
	defaultClearMarksKey      = "g X"
	defaultToggleMarkKey      = "g M"
	defaultNavBackKey         = "ctrl+o"
	defaultReadFileKey        = "g ."
	defaultLiveEscapeKey      = "ctrl+g"
	defaultInputSubmodeKey    = "ctrl+x"
	defaultPickerCreateKey    = "ctrl+s"
	defaultPickerCreateAltKey = "alt+n"
	defaultAttachPasteKey     = "ctrl+v"
	defaultNextItemKey        = "ctrl+n"
	defaultHalfUpKey          = "ctrl+u"
	defaultExampleCtrlKey     = "ctrl+k"
	defaultAltExampleKey      = "alt+j"
)

// boundKeys indexes the keymap by what a binding sends, so that a frame can name many keys
// without copying every binding each time.
type boundKeys struct{ by map[string][]string }

func (b *boundKeys) forget() { b.by = nil }

func (b *boundKeys) of(keys *keymap.Resolver, owner, command string, step int) []string {
	if b.by == nil {
		b.by = map[string][]string{}
		for _, bind := range keys.AllBindings() {
			b.add(bind)
		}
		// The keymap lists keys by name, so "down" comes before "j". A hint names the key
		// that is typed: a letter, then a named key, then a chord with a modifier.
		for _, keys := range b.by {
			slices.SortStableFunc(keys, func(x, y string) int { return plainness(x) - plainness(y) })
		}
	}
	return b.by[boundAs(owner, command, step)]
}

func (b *boundKeys) add(bind keymap.Binding) {
	var at string
	switch bind.Action {
	case pageCommandAction:
		in, named := pageCommandIntent(bind.Args)
		if !named {
			return
		}
		if owner, ok := keymap.PageMinorModeOwner(bind.Mode); ok {
			at = boundAs(owner, in.Name, in.N)
		} else if bind.Mode == "picker" && strings.Contains(bind.When, "summaryModal==true") {
			at = boundAs(previewKeysPage, in.Name, in.N)
		} else if dlg, ok := dialogGuardOwner(bind.When); ok {
			owner := "dialog:" + dlg
			if bind.Mode == "insert" {
				owner += ":insert"
			}
			at = boundAs(owner, in.Name, in.N)
		} else {
			return
		}
	case motionAction:
		if bind.Mode != "normal" {
			return
		}
		delta, _ := strconv.Atoi(fmt.Sprint(bind.Args["delta"]))
		at = boundAs("", motionKeysPrefix+fmt.Sprint(bind.Args["unit"]), delta)
	default:
		return
	}
	if bind.Key != "" && !slices.Contains(b.by[at], bind.Key) {
		b.by[at] = append(b.by[at], bind.Key)
	}
}

func dialogGuardOwner(when string) (string, bool) {
	for _, clause := range strings.Split(when, "&&") {
		if dlg, ok := strings.CutPrefix(strings.TrimSpace(clause), "dialog=="); ok && dlg != "" {
			return dlg, true
		}
	}
	return "", false
}

func plainness(key string) int {
	switch {
	case strings.Contains(key, "+"):
		return 2
	case len([]rune(strings.Fields(key + " ")[0])) == 1:
		return 0
	}
	return 1
}

func boundAs(owner, command string, step int) string {
	return owner + "\x00" + command + "\x00" + strconv.Itoa(step)
}

// commandKeys are the keys of the page's own table that send it the command.
func (h *pageHost) commandKeys(id pageID, command string, step int) []page.Key {
	all := h.keys[id]
	if id == previewKeysPage {
		all = h.modalKeys[overlaySummary]
	}
	var out []page.Key
	for _, k := range all {
		if in, ok := k.Intent.(page.Command); ok && k.Mode == "normal" && in.Name == command && in.N == step {
			out = append(out, k)
		}
	}
	return out
}

func (a *App) commandKeys(id pageID, command string, step int) []string {
	if a == nil || a.keymap == nil {
		return nil
	}
	out := slices.Clone(a.bound.of(a.keymap, string(id), command, step))
	for _, k := range a.hosted.commandKeys(id, command, step) {
		if !slices.Contains(out, k.Name) && a.pageMinorOverride(id, k.Name, a.baseFacts) != pageMinorDisabled {
			out = append(out, k.Name)
		}
	}
	return out
}

func (a *App) motionKey(unit string, delta int) string {
	if a == nil || a.keymap == nil {
		return ""
	}
	if keys := a.bound.of(a.keymap, "", motionKeysPrefix+unit, delta); len(keys) > 0 {
		return keys[0]
	}
	return ""
}

func (a *App) commandKey(id pageID, command string, step int, fallback string) string {
	if a == nil || a.keymap == nil {
		return fallback
	}
	if keys := a.commandKeys(id, command, step); len(keys) > 0 {
		return keys[0]
	}
	return ""
}

func (a *App) actionKey(action, fallback string) string {
	if a == nil || a.keymap == nil {
		return fallback
	}
	return a.normalKeyOf(action)
}

func (a *App) actionKeyIn(action, mode, fallback string) string {
	if a == nil || a.keymap == nil {
		return fallback
	}
	return a.keyForMode(action, mode)
}

// pageKeyBadge returns the live direct normal-mode key for id, or "page" when unbound.
func (a *App) pageKeyBadge(id pageID) string {
	if a == nil || a.keymap == nil {
		return "page"
	}
	for _, b := range a.keymap.AllBindings() {
		if b.Mode == "normal" && b.When == "" && (b.Action == "ui.page."+string(id) || id == pageSandbox && b.Action == "ui.sandbox.open" || b.Action == "ui.page.goto" && domain.FormatValue(b.Args["page"]) == string(id)) {
			return cmp.Or(b.Key, "page")
		}
	}
	return "page"
}

func (d pageSnapshot) CommandKeys(id, command string, step int) []string {
	return d.app.commandKeys(pageID(id), command, step)
}
func (d pageSnapshot) MotionKey(unit string, delta int) string { return d.app.motionKey(unit, delta) }
