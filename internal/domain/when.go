package domain

import "strings"

// EvalWhen evaluates a simple, pure-data guard expression over Facts.
// Supports AND clauses separated by `&&`, `!flag`, `field==value`, `field!=value`, and `minor:<name>`.
func EvalWhen(expr string, facts Facts) bool {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return true
	}
	if strings.Contains(expr, "||") {
		for _, branch := range strings.Split(expr, "||") {
			if EvalWhen(branch, facts) {
				return true
			}
		}
		return false
	}
	clauses := strings.Split(expr, "&&")
	for _, raw := range clauses {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		if strings.Contains(c, "!=") {
			parts := strings.SplitN(c, "!=", 2)
			if factField(strings.TrimSpace(parts[0]), facts) == strings.TrimSpace(parts[1]) {
				return false
			}
			continue
		}
		if strings.Contains(c, "==") {
			parts := strings.SplitN(c, "==", 2)
			if factField(strings.TrimSpace(parts[0]), facts) != strings.TrimSpace(parts[1]) {
				return false
			}
			continue
		}
		neg := false
		if strings.HasPrefix(c, "!") {
			neg = true
			c = strings.TrimSpace(c[1:])
		}
		val := factBool(c, facts)
		if neg {
			val = !val
		}
		if !val {
			return false
		}
	}
	return true
}

func factField(name string, f Facts) string {
	switch name {
	case "page":
		return f.Page
	case "majorMode":
		return f.MajorMode
	case "dotKind":
		return f.DotKind
	case "dotId":
		return f.DotID
	case "focusedKind":
		return f.FocusedKind
	case "focusedId":
		return f.FocusedID
	case "overlayKind":
		return f.OverlayKind
	default:
		if f.Extra != nil {
			return f.Extra[name]
		}
		return ""
	}
}

func factBool(name string, f Facts) bool {
	if strings.HasPrefix(name, "minor:") {
		return f.HasMinorMode(strings.TrimPrefix(name, "minor:"))
	}
	if strings.HasPrefix(name, "hasProp:") {
		return f.HasProp(strings.TrimPrefix(name, "hasProp:"))
	}
	switch name {
	case "dotFocused":
		return f.DotFocused || factField(name, f) == "true"
	case "hasDots":
		return f.DotCount > 0 || factField(name, f) == "true"
	case "hasFocus":
		return f.HasFocus || factField(name, f) == "true"
	case "atTop":
		return f.AtTop || factField(name, f) == "true"
	case "atBottom":
		return f.AtBottom || factField(name, f) == "true"
	case "empty":
		return f.Empty || factField(name, f) == "true"
	case "filtering":
		return f.Filtering || factField(name, f) == "true"
	case "overlayOpen":
		return f.OverlayOpen || factField(name, f) == "true"
	case "liveAttach":
		return f.LiveAttach || factField(name, f) == "true"
	case "termVisible":
		return f.TermVisible || factField(name, f) == "true"
	default:
		return factField(name, f) != ""
	}
}

// IsPageScopedWhen reports whether a When expression constrains the active page or work tab.
func IsPageScopedWhen(expr string) bool {
	for _, branch := range strings.Split(expr, "||") {
		for _, clause := range strings.Split(branch, "&&") {
			c := strings.TrimSpace(clause)
			if strings.HasPrefix(c, "page==") || strings.HasPrefix(c, "workTab==") {
				return true
			}
		}
	}
	return false
}
