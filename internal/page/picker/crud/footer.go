package crud

// Hint is what the footer of a picker depends on.
type Hint struct {
	Insert, CanDrill, HasParent bool
	EnterLabel                  string
	RowKeys                     []string // "key label" of the list's own keys
}

// Text names the keys of the picker. A list with keys of its own names them first, so a narrow
// list still shows them.
func (h Hint) Text() string {
	if len(h.RowKeys) > 0 {
		foot := h.EnterLabel
		if foot == "" {
			foot = "select"
		}
		foot = "enter " + foot
		if h.Insert {
			return "type filter · ↑↓/ctrl+n/p · enter/esc normal, then " + foot
		}
		for _, k := range h.RowKeys {
			foot += " · " + k
		}
		foot += " · / filter"
		if h.HasParent {
			foot += " · h back"
		}
		return foot + " · j/k move · m mode · esc close"
	}
	if h.Insert {
		if h.CanDrill || h.HasParent {
			return "type filter · ctrl+r mode · ↑↓/ctrl+n/p · enter/esc normal, then enter open (h/l nav)"
		}
		return "type filter · ctrl+r mode (fuzzy/substr/regex) · ↑↓/ctrl+n/p · enter/esc normal, then enter select"
	}
	switch {
	case h.CanDrill && h.HasParent:
		return "j/k move · l/enter open · h back · i or / filter · m mode · esc close"
	case h.CanDrill:
		return "j/k move · l/enter open · i or / filter · m mode · esc close"
	case h.HasParent:
		return "j/k move · enter select · h back · i or / filter · m mode · esc close"
	}
	return "j/k/gg/G move · i or / filter · m/ctrl+r mode · enter select · esc close"
}
