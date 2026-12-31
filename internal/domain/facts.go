package domain

// Facts represents truthful, read-only UI and focus state evaluated by keymap
// guards (`when` expressions) and minor-mode activation rules.
type Facts struct {
	Page             string            `json:"page"`
	MajorMode        string            `json:"majorMode"`
	MinorModes       []string          `json:"minorModes"`
	FocusedKind      string            `json:"focusedKind"`
	FocusedID        string            `json:"focusedId"`
	FocusedProps     []string          `json:"focusedProps,omitempty"`
	FocusedPropTypes []string          `json:"focusedPropTypes,omitempty"`
	DotFocused       bool              `json:"dotFocused"`
	DotCount         int               `json:"dotCount,omitempty"`
	DotKind          string            `json:"dotKind,omitempty"`
	DotID            string            `json:"dotId,omitempty"`
	HasFocus         bool              `json:"hasFocus"`
	AtTop            bool              `json:"atTop"`
	AtBottom         bool              `json:"atBottom"`
	Empty            bool              `json:"empty"`
	Filtering        bool              `json:"filtering"`
	OverlayOpen      bool              `json:"overlayOpen"`
	OverlayKind      string            `json:"overlayKind"`
	LiveAttach       bool              `json:"liveAttach"`
	TermVisible      bool              `json:"termVisible"` // the live terminal of the focused pane is on the screen
	Extra            map[string]string `json:"extra,omitempty"`
}

// HasMinorMode reports whether the named minor mode is currently active.
func (f Facts) HasMinorMode(name string) bool {
	for _, m := range f.MinorModes {
		if m == name {
			return true
		}
	}
	return false
}

// AddMinorModes appends any non-empty minor modes not already present on f.
func (f *Facts) AddMinorModes(modes ...string) {
	for _, m := range modes {
		if m != "" && !f.HasMinorMode(m) {
			f.MinorModes = append(f.MinorModes, m)
		}
	}
}

// HasProp reports whether the focused record carries a non-empty value for prop.
func (f Facts) HasProp(name string) bool {
	for _, p := range f.FocusedProps {
		if p == name {
			return true
		}
	}
	return false
}

// HasPropType reports whether the focused record carries at least one non-empty
// schema property of the given PropertyType (e.g. "file", "dir", "path", "url", "command").
func (f Facts) HasPropType(propType string) bool {
	for _, pt := range f.FocusedPropTypes {
		if pt == propType {
			return true
		}
	}
	return false
}

// FactHasPropType implements ofam.dev/o-tui/keymap.PropTypeFactSource.
func (f Facts) FactHasPropType(propType string) bool { return f.HasPropType(propType) }
