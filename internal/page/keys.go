package page

import "strings"

// KeyLookup is an optional Snapshot capability exposing live configured keys
// without expanding the core page.Snapshot interface.
type KeyLookup interface {
	KeyFor(action string) string
	KeyForMode(action, mode string) string
	PageKey(pageID string) string
	MuxLeader() string
}

// KeyHint describes one segment in a formatted key hint strip.
// When Action is non-empty, its live key is resolved via KeyForMode (omitted if unbound).
// When Action is empty, Key is used directly (for page-local or fixed chrome keys).
type KeyHint struct {
	Action  string
	Mode    string
	Label   string
	Compact bool
	Key     string
}

// KeyFor returns the live normal-mode key for action, or "" when unbound/unavailable.
func KeyFor(s Snapshot, action string) string {
	if s == nil {
		return ""
	}
	if kl, ok := s.(KeyLookup); ok {
		return kl.KeyFor(action)
	}
	if rw, ok := s.(RunningWindow); ok {
		return rw.KeyFor(action)
	}
	return ""
}

// KeyForMode returns the live configured key for action in mode, or "" when unbound/unavailable.
func KeyForMode(s Snapshot, action, mode string) string {
	if s == nil {
		return ""
	}
	if kl, ok := s.(KeyLookup); ok {
		return kl.KeyForMode(action, mode)
	}
	if mode == "" || mode == "normal" {
		if rw, ok := s.(RunningWindow); ok {
			return rw.KeyFor(action)
		}
	}
	return ""
}

// PageKey returns the live key sequence that opens pageID, or "" when unavailable.
func PageKey(s Snapshot, pageID string) string {
	if s == nil {
		return ""
	}
	if kl, ok := s.(KeyLookup); ok {
		return kl.PageKey(pageID)
	}
	return ""
}

// MuxLeader returns the live terminal mux leader key (e.g. "ctrl+a"), or "" when unavailable.
func MuxLeader(s Snapshot) string {
	if s == nil {
		return ""
	}
	if kl, ok := s.(KeyLookup); ok {
		return kl.MuxLeader()
	}
	return ""
}

// FilterModeKey is the live key that changes the filter mode in mode, compact for a pill, or "" when unbound.
func FilterModeKey(s Snapshot, mode string) string {
	return CompactKey(KeyForMode(s, "ui.filter_mode.cycle", mode))
}

// CompactKey formats ctrl+<a..z> tokens as ^<a..z> for compact pills (`ctrl+m` -> `^m`).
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

// FormatKeyHint resolves and joins key hints with sep (default " · "),
// cleanly omitting any item whose live action binding is disabled or cleared.
func FormatKeyHint(s Snapshot, sep string, items ...KeyHint) string {
	if sep == "" {
		sep = " · "
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		k := it.Key
		if it.Action != "" {
			k = KeyForMode(s, it.Action, it.Mode)
			if k == "" {
				continue
			}
		}
		if it.Compact && k != "" {
			k = CompactKey(k)
		}
		lbl := strings.TrimSpace(it.Label)
		switch {
		case k != "" && lbl != "":
			parts = append(parts, k+" "+lbl)
		case k != "":
			parts = append(parts, k)
		case lbl != "":
			parts = append(parts, lbl)
		}
	}
	return strings.Join(parts, sep)
}
