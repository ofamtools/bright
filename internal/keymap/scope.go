package keymap

import (
	"strings"

	"bright/internal/domain"
	okeymap "ofam.dev/o-tui/keymap"
)

type Scope = okeymap.Scope

const (
	ScopeNoun    = okeymap.ScopeNoun
	ScopeRelated = okeymap.ScopeRelated
	ScopePage    = okeymap.ScopePage
	ScopeGlobal  = okeymap.ScopeGlobal
	ScopeOther   = okeymap.ScopeOther
)

func ScopeLabel(s Scope) string         { return okeymap.ScopeLabel(s) }
func IsPageScopedWhen(expr string) bool { return domain.IsPageScopedWhen(expr) }

func BindingScope(b Binding) Scope {
	return okeymap.BindingScope(okeymap.Binding{
		ID:     b.ID,
		Key:    b.Key,
		Mode:   b.Mode,
		When:   b.When,
		Action: b.Action,
		Label:  b.Label,
		Args:   b.Args,
	})
}

func hasWhenToken(expr, token string) bool {
	for _, branch := range strings.Split(expr, "||") {
		for _, clause := range strings.Split(branch, "&&") {
			c := strings.TrimSpace(clause)
			if c == token || c == token+"==true" {
				return true
			}
		}
	}
	return false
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
