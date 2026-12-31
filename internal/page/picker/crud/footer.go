package crud

import "strings"

// Hint is what the footer of a picker depends on.
type Hint struct {
	Insert, CanDrill, HasParent bool
	EnterLabel                  string
	RowKeys                     []string // "key label" of the list's own keys
	FilterModeKey               string   // live resolved key for ui.filter_mode.cycle (empty omits hint)
}

func joinHint(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

func (h Hint) modePart(suffix string) string {
	if h.FilterModeKey == "" {
		return ""
	}
	return h.FilterModeKey + " " + suffix
}

const defaultNextKey = "ctrl+n"

// Text names the keys of the picker. A list with keys of its own names them first, so a narrow
// list still shows them.
func (h Hint) Text() string {
	moveNav := "↑↓/" + defaultNextKey + "/p"
	if len(h.RowKeys) > 0 {
		foot := h.EnterLabel
		if foot == "" {
			foot = "select"
		}
		foot = "enter " + foot
		if h.Insert {
			return joinHint("type filter", moveNav, "enter/esc normal, then "+foot)
		}
		parts := []string{foot}
		parts = append(parts, h.RowKeys...)
		parts = append(parts, "/ filter")
		if h.HasParent {
			parts = append(parts, "h back")
		}
		parts = append(parts, "j/k move", h.modePart("mode"), "esc close")
		return joinHint(parts...)
	}
	if h.Insert {
		if h.CanDrill || h.HasParent {
			return joinHint("type filter", h.modePart("mode"), moveNav, "enter/esc normal, then enter open (h/l nav)")
		}
		return joinHint("type filter", h.modePart("mode (fuzzy/substr/regex/exact/facet)"), moveNav, "enter/esc normal, then enter select")
	}
	switch {
	case h.CanDrill && h.HasParent:
		return joinHint("j/k move", "l/enter open", "h back", "i or / filter", h.modePart("mode"), "esc close")
	case h.CanDrill:
		return joinHint("j/k move", "l/enter open", "i or / filter", h.modePart("mode"), "esc close")
	case h.HasParent:
		return joinHint("j/k move", "enter select", "h back", "i or / filter", h.modePart("mode"), "esc close")
	}
	return joinHint("j/k/gg/G move", "i or / filter", h.modePart("mode"), "enter select", "esc close")
}
