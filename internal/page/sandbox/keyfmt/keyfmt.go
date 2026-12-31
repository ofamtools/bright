// Package keyfmt provides pure formatting, binding-match rendering, and 1-key binding
// mutation effect builders (unbind/disable, reset to builtin default, toggle) for the
// Binding Sandbox & Interactive Config page (g ;).
package keyfmt

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/o-tui/value"
)

// Match pairs a store binding with whether it matched a key exactly or as a chord prefix.
type Match struct {
	Binding audit.Binding
	Exact   bool
}

// MatchBindings returns exact and chord-prefix bindings matching keyName, sorted by specificity.
func MatchBindings(s page.Snapshot, keyName string) []Match {
	norm := audit.NormalizeKey(keyName)
	if s == nil || norm == "" {
		return nil
	}
	prefix := norm + " "
	var out []Match
	for _, b := range audit.LoadBindings(s) {
		exact := b.Key == norm
		if !exact && !strings.HasPrefix(b.Key, prefix) {
			continue
		}
		out = append(out, Match{Binding: b, Exact: exact})
	}
	slices.SortFunc(out, func(a, b Match) int {
		if a.Exact != b.Exact {
			if a.Exact {
				return -1
			}
			return 1
		}
		if a.Binding.Enabled != b.Binding.Enabled {
			if a.Binding.Enabled {
				return -1
			}
			return 1
		}
		if a.Binding.Priority != b.Binding.Priority {
			return cmp.Compare(b.Binding.Priority, a.Binding.Priority)
		}
		return cmp.Or(cmp.Compare(a.Binding.Mode, b.Binding.Mode), cmp.Compare(a.Binding.Action, b.Binding.Action), cmp.Compare(a.Binding.ID, b.Binding.ID))
	})
	return out
}

// UnbindEffects builds effects to cleanly disable a builtin binding or delete a custom binding.
func UnbindEffects(b audit.Binding, ok bool) []page.Effect {
	if !ok {
		return []page.Effect{page.Status{Text: "Slot is already unbound"}}
	}
	if !b.Builtin || strings.HasPrefix(b.ID, "sandbox.") {
		return []page.Effect{
			page.Delete{Ref: domain.Ref{Kind: "binding", ID: b.ID}},
			page.Status{Text: fmt.Sprintf("Removed custom binding %s (%s)", b.Key, b.Action)},
		}
	}
	if !b.Enabled {
		return []page.Effect{page.Status{Text: fmt.Sprintf("%s (%s) is already disabled · press R to reset", b.Key, b.Action)}}
	}
	return []page.Effect{
		page.Patch{Ref: domain.Ref{Kind: "binding", ID: b.ID}, Props: map[string]any{"enabled": false}, Status: true, Action: "binding.disable"},
		page.Status{Text: fmt.Sprintf("Disabled %s (%s) · press R to reset", b.Key, b.Action)},
	}
}

// ResetEffects restores a customized binding back to its builtin default (or deletes a custom override).
func ResetEffects(s page.Snapshot, b audit.Binding, ok bool) []page.Effect {
	if !ok {
		return []page.Effect{page.Status{Text: "No binding on this slot to reset"}}
	}
	if h, isHist := s.(page.ReleaseHistory); isHist {
		if def, has := h.Default(domain.Ref{Kind: "binding", ID: b.ID}); has {
			defMode := cmp.Or(def.Mode, "normal")
			if b.Key == def.Key && b.Mode == defMode && b.Action == def.Action && b.When == def.When && b.Enabled {
				return []page.Effect{page.Status{Text: fmt.Sprintf("%s (%s) is already at builtin default", b.Key, b.Action)}}
			}
			return []page.Effect{
				page.Patch{
					Ref: domain.Ref{Kind: "binding", ID: b.ID},
					Props: map[string]any{
						"key": def.Key, "mode": defMode, "action": def.Action, "when": def.When, "enabled": true,
					},
					Status: true, Action: "binding.reset",
				},
				page.Status{Text: fmt.Sprintf("Reset %s -> %s (%s)", def.Key, def.Action, defMode)},
			}
		}
	}
	if !b.Builtin || strings.HasPrefix(b.ID, "sandbox.") {
		eff := []page.Effect{page.Delete{Ref: domain.Ref{Kind: "binding", ID: b.ID}}}
		for _, other := range audit.LoadBindings(s) {
			if other.ID != b.ID && other.Builtin && !other.Enabled && other.Mode == b.Mode && other.Key == b.Key {
				eff = append(eff, page.Patch{Ref: domain.Ref{Kind: "binding", ID: other.ID}, Props: map[string]any{"enabled": true}, Status: true, Action: "binding.reset"})
				break
			}
		}
		return append(eff, page.Status{Text: fmt.Sprintf("Reset %s (%s) · removed custom override", b.Key, b.Action)})
	}
	if !b.Enabled {
		return []page.Effect{
			page.Patch{Ref: domain.Ref{Kind: "binding", ID: b.ID}, Props: map[string]any{"enabled": true}, Status: true, Action: "binding.reset"},
			page.Status{Text: fmt.Sprintf("Re-enabled builtin %s (%s)", b.Key, b.Action)},
		}
	}
	return []page.Effect{page.Status{Text: fmt.Sprintf("%s (%s) is already at builtin default", b.Key, b.Action)}}
}

// ToggleEffects toggles a binding's enabled state.
func ToggleEffects(b audit.Binding, ok bool) []page.Effect {
	if !ok {
		return []page.Effect{page.Status{Text: "Slot is already unbound"}}
	}
	next, verb := !b.Enabled, "Unset"
	if next {
		verb = "Re-enabled"
	}
	return []page.Effect{
		page.Patch{Ref: domain.Ref{Kind: "binding", ID: b.ID}, Props: map[string]any{"enabled": next}, Status: true, Action: "binding.toggle"},
		page.Status{Text: fmt.Sprintf("%s %s (%s)", verb, b.Key, b.Action)},
	}
}

// HasMutation reports whether effects include a binding Patch or Delete.
func HasMutation(effects []page.Effect) bool {
	for _, eff := range effects {
		switch eff.(type) {
		case page.Patch, page.Delete:
			return true
		}
	}
	return false
}

// FindBindingByID locates one non-archived binding by ID in s.
func FindBindingByID(s page.Snapshot, id string) (audit.Binding, bool) {
	if s == nil || id == "" {
		return audit.Binding{}, false
	}
	for _, b := range audit.LoadBindings(s) {
		if b.ID == id {
			return b, true
		}
	}
	return audit.Binding{}, false
}

// ConfirmBindingEffect builds a specific confirmation dialog for unbinding or resetting one binding.
func ConfirmBindingEffect(s page.Snapshot, b audit.Binding, reset bool) page.Confirm {
	isCustom := !b.Builtin || strings.HasPrefix(b.ID, "sandbox.")
	hasDefault := false
	if reset {
		if h, ok := s.(page.ReleaseHistory); ok {
			_, hasDefault = h.Default(domain.Ref{Kind: "binding", ID: b.ID})
		}
	}
	exactCount := 0
	for _, other := range audit.LoadBindings(s) {
		if other.Key == b.Key {
			exactCount++
		}
	}

	var title, lead, confirmLabel, cmdName string
	if reset {
		cmdName = "confirm_reset"
		confirmLabel = "Reset"
		if isCustom && !hasDefault {
			title = "Reset custom binding override?"
			lead = "Remove this custom override and restore any shadowed builtin?"
		} else {
			title = "Reset binding to builtin default?"
			lead = "Restore this binding to its builtin default?"
		}
	} else {
		cmdName = "confirm_unbind"
		if isCustom {
			title = "Remove custom binding?"
			lead = "Delete this custom binding?"
			confirmLabel = "Remove"
		} else {
			title = "Disable builtin binding?"
			lead = "Disable this builtin binding?"
			confirmLabel = "Disable"
		}
	}

	detail := b.Mode
	scope := "Affects only this single binding."
	if exactCount > 1 {
		detail = fmt.Sprintf("%s · 1 of %d bindings on %q", b.Mode, exactCount, b.Key)
		scope = fmt.Sprintf("Affects only this binding (1 of %d bindings on %q).", exactCount, b.Key)
	}
	body := fmt.Sprintf("%s\nKey: %s\nMode: %s\nAction: %s\n%s", lead, b.Key, b.Mode, b.Action, scope)

	return page.Confirm{
		Title:        title,
		Target:       fmt.Sprintf("%s · %s", b.Key, b.Action),
		Detail:       detail,
		Body:         body,
		ConfirmLabel: confirmLabel,
		CancelLabel:  "Cancel",
		Then: page.Bound{
			Action: "ui.page.command",
			Args:   map[string]any{"page": "sandbox", "command": cmdName, "arg": b.ID},
		},
	}
}

// BindingLineWords renders a Match as styled inline inspector words.
func BindingLineWords(prop string, m Match) value.Field {
	enText, enTone := "[ON] ", "emerald"
	if !m.Binding.Enabled {
		enText, enTone = "[OFF] ", "rose"
	}
	modeTone := "accent"
	if strings.HasPrefix(m.Binding.Mode, "minor.") {
		modeTone = "amber"
	}
	words := []declarative.Word{
		{Text: enText, Tone: enTone, Bold: true, Cut: true},
		{Text: m.Binding.Mode, Tone: modeTone, Bold: true},
		{Text: " -> ", Tone: "muted", Cut: true},
		{Text: m.Binding.Action, Tone: "text", Bold: true},
	}
	if !m.Exact {
		words = append(words, declarative.Word{Text: "  (chord: " + m.Binding.Key + ")", Tone: "blue"})
	}
	if m.Binding.When != "" {
		words = append(words, declarative.Word{Text: "  when: ", Tone: "muted", Cut: true}, declarative.Word{Text: m.Binding.When, Tone: "dim"})
	}
	return declarative.Words(prop, words...)
}

// SummarizeBadge formats the history row binding badge text and semantic tone.
func SummarizeBadge(matches []Match) (string, string) {
	if len(matches) == 0 {
		return "unbound", "muted"
	}
	first := matches[0]
	if !first.Exact {
		return fmt.Sprintf("chord prefix (%d)", len(matches)), "blue"
	}
	tone, prefix := "emerald", ""
	if !first.Binding.Enabled {
		tone, prefix = "rose", "[OFF] "
	} else if strings.HasPrefix(first.Binding.Mode, "minor.") {
		tone = "amber"
	}
	text := fmt.Sprintf("%s%s -> %s", prefix, first.Binding.Mode, first.Binding.Action)
	if len(matches) > 1 {
		text += fmt.Sprintf(" (+%d)", len(matches)-1)
	}
	return text, tone
}

// RawWords formats raw terminal bytes as hex + escaped words for the inspector.
func RawWords(raw []byte) value.Field {
	hexStr := Hex(raw)
	if hexStr == "" {
		return declarative.Toned("inspRaw", "— (synthetic key without raw bytes)", "muted")
	}
	words := []declarative.Word{{Text: hexStr, Tone: "text", Bold: true}}
	if escStr := Escaped(raw); escStr != "" {
		words = append(words, declarative.Word{Text: "  ·  ", Tone: "muted", Cut: true}, declarative.Word{Text: escStr, Tone: "amber"})
	}
	return declarative.Words("inspRaw", words...)
}

// DetailWords formats rune and mouse detail text for the inspector.
func DetailWords(r rune, mouseStr string) value.Field {
	runeStr := Rune(r)
	switch {
	case runeStr != "" && mouseStr != "":
		return declarative.Words("inspDetails",
			declarative.Word{Text: "Rune " + runeStr, Tone: "emerald"},
			declarative.Word{Text: "  ·  ", Tone: "muted", Cut: true},
			declarative.Word{Text: "Mouse " + mouseStr, Tone: "violet"},
		)
	case runeStr != "":
		return declarative.Toned("inspDetails", "Rune "+runeStr, "emerald")
	case mouseStr != "":
		return declarative.Toned("inspDetails", "Mouse "+mouseStr, "violet")
	default:
		return declarative.Toned("inspDetails", "Special / non-printable key sequence", "dim")
	}
}

// Hex formats raw terminal bytes as lowercase space-separated hex.
func Hex(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw)*3 - 1)
	for i, by := range raw {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%02x", by)
	}
	return b.String()
}

// Escaped formats raw terminal bytes as a readable escaped sequence.
func Escaped(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var b strings.Builder
	for _, by := range raw {
		switch {
		case by == 0x1b:
			b.WriteString(`\x1b`)
		case by == '\r':
			b.WriteString(`\r`)
		case by == '\n':
			b.WriteString(`\n`)
		case by == '\t':
			b.WriteString(`\t`)
		case by == '\\':
			b.WriteString(`\\`)
		case by >= 0x20 && by <= 0x7e:
			b.WriteByte(by)
		default:
			fmt.Fprintf(&b, `\x%02x`, by)
		}
	}
	return b.String()
}

// Rune describes a printable rune. Returns "" when non-printable or zero.
func Rune(r rune) string {
	if r == 0 || !unicode.IsPrint(r) {
		return ""
	}
	return fmt.Sprintf("%q (%U)", r, r)
}

// Mouse describes mouse event metadata.
func Mouse(kind string, btn, x, y int, ctrl, alt, shift bool) string {
	k := cmp.Or(kind, "event")
	parts := []string{k}
	if k == "press" || k == "release" {
		lbl := "other"
		switch btn {
		case 0:
			lbl = "left"
		case 1:
			lbl = "middle"
		case 2:
			lbl = "right"
		}
		parts = append(parts, fmt.Sprintf("btn=%s(%d)", lbl, btn))
	}
	parts = append(parts, fmt.Sprintf("pos=(%d,%d)", x, y))
	var mods []string
	if ctrl {
		mods = append(mods, "ctrl")
	}
	if alt {
		mods = append(mods, "alt")
	}
	if shift {
		mods = append(mods, "shift")
	}
	if len(mods) > 0 {
		parts = append(parts, "mods="+strings.Join(mods, "+"))
	}
	return strings.Join(parts, " · ")
}
