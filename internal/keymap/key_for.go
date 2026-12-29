package keymap

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// CompactKey formats a key sequence for tight pills (`ctrl+m` -> `^m`, `ctrl+a d` -> `^a d`).
// Non-letter ctrl keys (such as `ctrl+right`) and other modifiers are preserved verbatim.
func CompactKey(key string) string {
	tokens := strings.Fields(strings.TrimSpace(key))
	if len(tokens) == 0 {
		return ""
	}
	for i, tok := range tokens {
		if rest, ok := strings.CutPrefix(tok, "ctrl+"); ok && len(rest) == 1 && rest[0] >= 'a' && rest[0] <= 'z' {
			tokens[i] = "^" + rest
		}
	}
	return strings.Join(tokens, " ")
}

// CompactKey formats a key sequence for compact UI pills (`ctrl+m` -> `^m`).
func (r *Resolver) CompactKey(key string) string { return CompactKey(key) }

// KeyFor returns the live configured key for action in mode (`""` = facts.MajorMode or "normal"),
// preferring enabled user overrides and primary (arg-less) bindings.
// Returns "" when the binding is disabled or cleared.
// Zero-value facts lookups are cached per (mode, action) and invalidated by Reload.
func (r *Resolver) KeyFor(action, mode string, facts domain.Facts) string {
	action = strings.TrimSpace(action)
	if action == "" {
		return ""
	}
	mode = strings.TrimSpace(mode)
	if isZeroFacts(facts) {
		m := mode
		if m == "" {
			m = "normal"
		}
		cacheKey := m + "\x00" + action
		r.mu.RLock()
		if r.keyCache != nil {
			if v, ok := r.keyCache[cacheKey]; ok {
				r.mu.RUnlock()
				return v
			}
		}
		r.mu.RUnlock()

		r.mu.Lock()
		if r.keyCache != nil {
			if v, ok := r.keyCache[cacheKey]; ok {
				r.mu.Unlock()
				return v
			}
		}
		v := r.lookupModeLocked(action, m)
		if r.keyCache == nil {
			r.keyCache = map[string]string{}
		}
		r.keyCache[cacheKey] = v
		r.mu.Unlock()
		return v
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	f := facts
	if mode != "" {
		f.MajorMode = mode
	} else if f.MajorMode == "" {
		f.MajorMode = "normal"
	}
	if key := firstActionKey(r.activeLocked(f), action); key != "" {
		return key
	}
	if mode != "" {
		return r.lookupModeLocked(action, mode)
	}
	return ""
}

func (r *Resolver) lookupModeLocked(action, mode string) string {
	bestKey := ""
	bestTier := 99
	for i, b := range r.bindings {
		if b.Action != action || b.Key == "" {
			continue
		}
		exactMode := b.Mode == mode || (b.Mode == "" && mode == "normal")
		globalMode := b.Mode == "global"
		if !exactMode && !globalMode {
			continue
		}
		tier := 0
		if !r.custom[i] {
			tier += 4
		}
		if !exactMode {
			tier += 2
		}
		if len(b.Args) > 0 {
			tier++
		}
		if tier < bestTier {
			bestTier = tier
			bestKey = b.Key
			if tier == 0 {
				break
			}
		}
	}
	return bestKey
}

func firstActionKey(bindings []Binding, action string) string {
	fallback := ""
	for _, b := range bindings {
		if b.Action != action || b.Key == "" {
			continue
		}
		if len(b.Args) == 0 {
			return b.Key
		}
		if fallback == "" {
			fallback = b.Key
		}
	}
	return fallback
}

func isZeroFacts(f domain.Facts) bool {
	return f.Page == "" &&
		f.MajorMode == "" &&
		len(f.MinorModes) == 0 &&
		f.FocusedKind == "" &&
		f.FocusedID == "" &&
		len(f.FocusedProps) == 0 &&
		!f.DotFocused &&
		f.DotCount == 0 &&
		f.DotKind == "" &&
		f.DotID == "" &&
		!f.HasFocus &&
		!f.AtTop &&
		!f.AtBottom &&
		!f.Empty &&
		!f.Filtering &&
		!f.OverlayOpen &&
		f.OverlayKind == "" &&
		!f.LiveAttach &&
		len(f.Extra) == 0
}
