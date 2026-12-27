package keymap

import "strings"

// Scope is one ring of the ContextChain, ordered from most specific outward:
// this noun -> related -> this page -> global -> other.
type Scope int

const (
	ScopeNoun    Scope = 0
	ScopeRelated Scope = 1
	ScopePage    Scope = 2
	ScopeGlobal  Scope = 3
	ScopeOther   Scope = 4
)

// ScopeLabel returns the human-readable name for a ContextChain ring.
func ScopeLabel(s Scope) string {
	switch s {
	case ScopeNoun:
		return "this noun"
	case ScopeRelated:
		return "related"
	case ScopePage:
		return "this page"
	case ScopeGlobal:
		return "global"
	case ScopeOther:
		return "other"
	default:
		return ""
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

// hasWhenToken reports whether expr contains a positive clause matching token.
func hasWhenToken(expr, token string) bool {
	for _, branch := range strings.Split(expr, "||") {
		for _, clause := range strings.Split(branch, "&&") {
			if strings.TrimSpace(clause) == token {
				return true
			}
		}
	}
	return false
}

// BindingScope classifies a Binding into its ContextChain ring.
func BindingScope(b Binding) Scope {
	if strings.HasPrefix(b.Mode, "minor.") || hasWhenToken(b.When, "dotFocused") {
		return ScopeNoun
	}
	if b.Mode == "" || b.Mode == "normal" || b.Mode == "global" {
		if IsPageScopedWhen(b.When) {
			return ScopePage
		}
		return ScopeGlobal
	}
	return ScopeOther
}

// contextChainRank returns the deterministic ContextChain resolution rank for a binding
// (lower number wins): user custom override -> focused dot/live/search -> this noun -> this page ->
// transient overlay/filter guard -> global actions -> fallback motions.
func contextChainRank(b Binding, custom bool) int {
	if custom {
		return 0
	}
	if hasWhenToken(b.When, "dotFocused") || hasWhenToken(b.When, "liveAttach") || hasWhenToken(b.When, "finding") || b.Mode == "minor.pane.live" {
		return 1
	}
	if strings.HasPrefix(b.Mode, "minor.") {
		return 2
	}
	if IsPageScopedWhen(b.When) {
		return 3
	}
	if hasWhenToken(b.When, "overlayOpen") || hasWhenToken(b.When, "filtering") {
		return 4
	}
	if b.Action == "ui.motion" {
		return 6
	}
	return 5
}
