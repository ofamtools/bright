package keymap

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"

	okeymap "ofam.dev/o-tui/keymap"
)

// Scope is one ring of the ContextChain, ordered from most specific outward:
// this noun -> related -> this page -> global -> other.
type Scope = okeymap.Scope

const (
	ScopeNoun    = okeymap.ScopeNoun
	ScopeRelated = okeymap.ScopeRelated
	ScopePage    = okeymap.ScopePage
	ScopeGlobal  = okeymap.ScopeGlobal
	ScopeOther   = okeymap.ScopeOther
)

// ScopeLabel returns the human-readable name for a ContextChain ring.
func ScopeLabel(s Scope) string {
	if s == ScopeNoun {
		return "this record"
	}
	return okeymap.ScopeLabel(s)
}

// IsPageScopedWhen reports whether a When expression constrains the active page or work tab.
func IsPageScopedWhen(expr string) bool { return domain.IsPageScopedWhen(expr) }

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

// IsPageMinorMode reports whether mode is a per-page minor mode (`minor.page.<pageId>`),
// distinct from the `minor.page` noun minor mode for custom `page` records.
func IsPageMinorMode(mode string) bool {
	return strings.HasPrefix(mode, "minor.page.")
}

// BindingScope classifies a Binding into its ContextChain ring.
func BindingScope(b Binding) Scope {
	if IsPageMinorMode(b.Mode) {
		return ScopePage
	}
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
	if IsPageMinorMode(b.Mode) {
		return 3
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
