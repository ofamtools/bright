package keymap

import (
	"encoding/json"
	"maps"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	okeymap "ofam.dev/o-tui/keymap"
)

// Binding maps a key sequence in a major or minor mode (optionally guarded by a `when`
// predicate over domain.Facts) to an Action ID and optional static args.
type Binding = catalog.DefaultBinding

// MatchResult describes the result of feeding a key into the Resolver.
type MatchResult struct {
	Matched   bool
	Pending   bool
	Cancelled bool
	Binding   Binding
	Sequence  string
}

// Scope is one ring of the ContextChain, ordered from most specific outward:
// this record -> related -> this page -> global -> other.
type Scope = okeymap.Scope

const (
	ScopeNoun    = okeymap.ScopeNoun
	ScopeRelated = okeymap.ScopeRelated
	ScopePage    = okeymap.ScopePage
	ScopeGlobal  = okeymap.ScopeGlobal
	ScopeOther   = okeymap.ScopeOther
)

func ScopeLabel(s Scope) string                     { return okeymap.ScopeLabel(s) }
func IsPageScopedWhen(expr string) bool             { return okeymap.IsPageScopedWhen(expr) }
func IsPageMinorMode(mode string) bool              { return okeymap.IsPageMinorMode(mode) }
func IsSubPageMinorMode(mode string) bool           { return okeymap.IsSubPageMinorMode(mode) }
func PageMinorModeOwner(mode string) (string, bool) { return okeymap.PageMinorModeOwner(mode) }
func BindingScope(b Binding) Scope                  { return okeymap.BindingScope(toLibBinding(b)) }
func CanMeet(a, b Binding) bool                     { return okeymap.CanMeet(toLibBinding(a), toLibBinding(b)) }
func ShadowsCleanly(a, b Binding) bool {
	return okeymap.ShadowsCleanly(toLibBinding(a), toLibBinding(b))
}
func CompactKey(key string) string              { return okeymap.CompactKey(key) }
func EvalWhen(expr string, f domain.Facts) bool { return domain.EvalWhen(expr, f) }

func toLibBinding(b Binding) okeymap.Binding {
	return okeymap.Binding{
		ID: b.ID, Key: b.Key, Mode: b.Mode, Action: b.Action,
		Label: b.Label, When: b.When, Priority: b.Priority, Args: b.Args,
	}
}

func fromLibBinding(b okeymap.Binding) Binding {
	return Binding{
		ID: b.ID, Key: b.Key, Mode: b.Mode, Action: b.Action,
		Label: b.Label, When: b.When, Priority: b.Priority, Args: b.Args,
	}
}

func toLibBindings(bs []Binding) []okeymap.Binding {
	out := make([]okeymap.Binding, len(bs))
	for i, b := range bs {
		out[i] = toLibBinding(b)
	}
	return out
}

func fromLibBindings(bs []okeymap.Binding) []Binding {
	out := make([]Binding, len(bs))
	for i, b := range bs {
		out[i] = fromLibBinding(b)
	}
	return out
}

// Resolver wraps ofam.dev/o-tui/keymap.Resolver with Bright's Catalog + store Record loader
// and zero-allocation domain.Facts adapter. Strictly encapsulated: zero exported fields.
type Resolver struct {
	core *okeymap.Resolver
}

// NewResolver constructs a Resolver seeded directly from the data-driven Catalog
// plus any custom user binding records from the store.
func NewResolver(cat *catalog.Catalog, customRecords []domain.Record) *Resolver {
	r := &Resolver{core: okeymap.NewResolver(nil, nil)}
	r.Reload(cat, customRecords)
	return r
}

// Reload rebuilds the binding table from Catalog defaults + store `binding` records.
func (r *Resolver) Reload(cat *catalog.Catalog, customRecords []domain.Record) {
	var defaults []okeymap.Binding
	if cat != nil {
		for _, spec := range cat.All() {
			if strings.TrimSpace(spec.DefaultKey) != "" {
				defaults = append(defaults, okeymap.Binding{
					ID: "spec." + spec.ID, Key: spec.DefaultKey, Mode: spec.Mode,
					Action: spec.ID, Label: spec.ShortLabel, When: spec.When,
				})
			}
		}
		for _, b := range cat.DefaultBindings() {
			defaults = append(defaults, toLibBinding(b))
		}
	}
	overrides := make([]okeymap.Override, 0, len(customRecords))
	for _, rec := range customRecords {
		disabled := false
		if enabled, ok := rec.Props["enabled"].(bool); ok && !enabled {
			disabled = true
		}
		var args map[string]any
		switch raw := rec.Props["args"].(type) {
		case map[string]any:
			args = maps.Clone(raw)
		case string:
			if err := json.Unmarshal([]byte(raw), &args); err != nil {
				args = nil
			}
		}
		overrides = append(overrides, okeymap.Override{
			Binding: okeymap.Binding{
				ID:       rec.ID,
				Key:      rec.StringProp("key"),
				Mode:     rec.StringProp("mode"),
				Action:   strings.TrimSpace(rec.StringProp("action")),
				Label:    rec.StringProp("label"),
				When:     rec.StringProp("when"),
				Args:     args,
				Priority: rec.IntProp("priority"),
			},
			Disabled: disabled,
			Builtin:  rec.BoolProp("builtin"),
		})
	}
	r.core.Reload(defaults, overrides)
}

func (r *Resolver) Reset()          { r.core.Reset() }
func (r *Resolver) Pending() string { return r.core.Pending() }
func (r *Resolver) Feed(keyName string, facts domain.Facts) MatchResult {
	m := r.core.FeedSource(keyName, domainFacts{f: facts})
	return MatchResult{
		Matched: m.Matched, Pending: m.Pending, Cancelled: m.Cancelled,
		Binding: fromLibBinding(m.Binding), Sequence: m.Sequence,
	}
}
func (r *Resolver) HasCustomMatch(keyName string, facts domain.Facts) bool {
	return r.core.HasCustomMatchSource(keyName, domainFacts{f: facts})
}
func (r *Resolver) ActiveBindings(facts domain.Facts) []Binding {
	return fromLibBindings(r.core.ActiveBindingsSource(domainFacts{f: facts}))
}
func (r *Resolver) AllBindings() []Binding       { return fromLibBindings(r.core.AllBindings()) }
func (r *Resolver) CompactKey(key string) string { return okeymap.CompactKey(key) }
func (r *Resolver) KeyFor(action, mode string, facts domain.Facts) string {
	return r.core.KeyForSource(action, mode, domainFacts{f: facts})
}

// domainFacts adapts domain.Facts to okeymap.FactSource with zero allocations.
type domainFacts struct {
	f domain.Facts
}

func (d domainFacts) FactMajorMode() string        { return d.f.MajorMode }
func (d domainFacts) FactMinorModes() []string     { return d.f.MinorModes }
func (d domainFacts) FactPage() string             { return d.f.Page }
func (d domainFacts) FactHasProp(name string) bool { return d.f.HasProp(name) }
func (d domainFacts) FactString(name string) string {
	switch name {
	case "page":
		return d.f.Page
	case "majorMode":
		return d.f.MajorMode
	case "dotKind":
		return d.f.DotKind
	case "dotId":
		return d.f.DotID
	case "focusedKind":
		return d.f.FocusedKind
	case "focusedId":
		return d.f.FocusedID
	case "overlayKind":
		return d.f.OverlayKind
	default:
		if d.f.Extra != nil {
			return d.f.Extra[name]
		}
		return ""
	}
}
func (d domainFacts) FactFlag(name string) bool {
	switch name {
	case "dotFocused":
		return d.f.DotFocused || d.FactString(name) == "true"
	case "hasDots":
		return d.f.DotCount > 0 || d.FactString(name) == "true"
	case "hasFocus":
		return d.f.HasFocus || d.FactString(name) == "true"
	case "atTop":
		return d.f.AtTop || d.FactString(name) == "true"
	case "atBottom":
		return d.f.AtBottom || d.FactString(name) == "true"
	case "empty":
		return d.f.Empty || d.FactString(name) == "true"
	case "filtering":
		return d.f.Filtering || d.FactString(name) == "true"
	case "overlayOpen":
		return d.f.OverlayOpen || d.FactString(name) == "true"
	case "liveAttach":
		return d.f.LiveAttach || d.FactString(name) == "true"
	case "termVisible":
		return d.f.TermVisible || d.FactString(name) == "true"
	default:
		return d.FactString(name) != ""
	}
}
func (d domainFacts) FactIsZero() bool {
	f := d.f
	return f.Page == "" && f.MajorMode == "" && len(f.MinorModes) == 0 &&
		f.FocusedKind == "" && f.FocusedID == "" && len(f.FocusedProps) == 0 &&
		!f.DotFocused && f.DotCount == 0 && f.DotKind == "" && f.DotID == "" &&
		!f.HasFocus && !f.AtTop && !f.AtBottom && !f.Empty && !f.Filtering &&
		!f.OverlayOpen && f.OverlayKind == "" && !f.LiveAttach && !f.TermVisible && len(f.Extra) == 0
}
