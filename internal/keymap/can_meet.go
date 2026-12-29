package keymap

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// CanMeet reports whether some state of the app makes both bindings apply. For each pair of
// `||` branches it builds the state that both ask for, and lets EvalWhen judge it.
func CanMeet(a, b Binding) bool {
	if strings.HasPrefix(a.Mode, "minor.") && strings.HasPrefix(b.Mode, "minor.") && a.Mode != b.Mode {
		// Two distinct noun minor modes or two distinct page minor modes cannot meet;
		// a page minor mode and a noun minor mode CAN meet on that page.
		if IsPageMinorMode(a.Mode) == IsPageMinorMode(b.Mode) {
			return false
		}
	}
	for _, x := range strings.Split(a.When, "||") {
		for _, y := range strings.Split(b.When, "||") {
			f := factsFor(x+"&&"+y, a.Mode, b.Mode)
			if modeMatches(a.Mode, f) && modeMatches(b.Mode, f) && EvalWhen(x, f) && EvalWhen(y, f) {
				return true
			}
		}
	}
	return false
}

// factsFor gives the facts that the clauses and the modes ask for. When they contradict each
// other, only one of them gets its way, and the other does not match these facts.
func factsFor(clauses string, modes ...string) domain.Facts {
	f := domain.Facts{MajorMode: "normal", Extra: map[string]string{}}
	for _, mode := range modes {
		if pageID, ok := strings.CutPrefix(mode, "minor.page."); ok {
			f.MinorModes = append(f.MinorModes, mode)
			f.Page = pageID
		} else if kind, minor := strings.CutPrefix(mode, "minor."); minor {
			f.MinorModes = append(f.MinorModes, mode)
			f.FocusedKind, _, _ = strings.Cut(kind, ".")
		} else if mode != "" && mode != "global" && mode != "normal" {
			f.MajorMode = mode
		}
	}
	fields := map[string]*string{
		"page": &f.Page, "majorMode": &f.MajorMode, "dotKind": &f.DotKind, "dotId": &f.DotID,
		"focusedKind": &f.FocusedKind, "focusedId": &f.FocusedID, "overlayKind": &f.OverlayKind,
	}
	for _, clause := range strings.Split(clauses, "&&") {
		clause = strings.TrimSpace(clause)
		if clause == "" || strings.HasPrefix(clause, "!") || strings.Contains(clause, "!=") {
			continue // holds as long as nothing else asks for the opposite
		}
		name, want, equals := strings.Cut(clause, "==")
		name, want = strings.TrimSpace(name), strings.TrimSpace(want)
		field, known := fields[name]
		minor, isMinor := strings.CutPrefix(name, "minor:")
		prop, isProp := strings.CutPrefix(name, "hasProp:")
		switch {
		case isMinor:
			f.MinorModes = append(f.MinorModes, minor)
		case isProp:
			f.FocusedProps = append(f.FocusedProps, prop)
		case known && equals:
			if (name != "focusedKind" || f.FocusedKind == "") && (name != "page" || f.Page == "") {
				*field = want
			}
		case known:
			if *field == "" {
				*field = "any"
			}
		case equals:
			f.Extra[name] = want
		case f.Extra[name] == "":
			f.Extra[name] = "true"
		}
	}
	f.HasFocus, f.OverlayOpen = f.FocusedKind != "", f.OverlayKind != ""
	return f
}
