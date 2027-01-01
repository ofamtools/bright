package keymap

import (
	"encoding/json"
	"iter"
	"maps"
	"slices"
	"strings"
	"sync"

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

// IsTraitMinorMode reports whether mode is a reusable component/trait minor mode
// (`minor.trait.<name>`, e.g. `minor.trait.filter_bar`, `minor.trait.split`,
// `minor.trait.tree`, `minor.trait.grid`).
func IsTraitMinorMode(mode string) bool {
	rest, ok := strings.CutPrefix(mode, "minor.trait.")
	return ok && rest != ""
}

// BindingScope classifies a Binding into its ContextChain ring.
// Reusable component/trait minor modes (`minor.trait.*`) sit in ScopePage
// (below focused noun / page / sub-page modes, above global normal).
func BindingScope(b Binding) Scope {
	if IsTraitMinorMode(b.Mode) {
		return ScopePage
	}
	return okeymap.BindingScope(toLibBinding(b))
}

// CanMeet reports whether some state of the app makes both bindings apply.
// Trait minor modes (`minor.trait.*`) run in normal mode and can co-occur with
// noun modes, page/sub-page modes, other trait modes, and normal/global bindings.
func CanMeet(a, b Binding) bool {
	aTrait, bTrait := IsTraitMinorMode(a.Mode), IsTraitMinorMode(b.Mode)
	if !aTrait && !bTrait {
		return okeymap.CanMeet(toLibBinding(a), toLibBinding(b))
	}
	if a.Mode == "minor.pane.live" || b.Mode == "minor.pane.live" {
		return false
	}
	la, lb := toLibBinding(a), toLibBinding(b)
	if aTrait {
		la.Mode = "normal"
	}
	if bTrait {
		lb.Mode = "normal"
	}
	return okeymap.CanMeet(la, lb)
}

// ShadowsCleanly reports whether a and b sit at strictly different ContextChain
// precedence tiers so one deterministically shadows the other:
//   - 0: custom user bindings
//   - 1: dotFocused / liveAttach / finding / minor.pane.live
//   - 2: minor.<noun>               (ScopeNoun)
//   - 3: minor.page.<page>.<region> (ScopePage — sub-page)
//   - 4: minor.page.<page>          (ScopePage — page)
//   - 4.5: minor.trait.<name>       (ScopePage — reusable component/trait)
//   - 5: overlayOpen / filtering
//   - 6: global normal              (ScopeGlobal)
//   - 7: ui.motion                  (ScopeGlobal)
func ShadowsCleanly(a, b Binding) bool {
	aTrait, bTrait := IsTraitMinorMode(a.Mode), IsTraitMinorMode(b.Mode)
	if !aTrait && !bTrait {
		return okeymap.ShadowsCleanly(toLibBinding(a), toLibBinding(b))
	}
	if aTrait != bTrait {
		return true
	}
	return isRank1Binding(a) != isRank1Binding(b)
}

func CompactKey(key string) string              { return okeymap.CompactKey(key) }
func EvalWhen(expr string, f domain.Facts) bool { return domain.EvalWhen(expr, f) }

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

func isRank1Binding(b Binding) bool {
	return b.Mode == "minor.pane.live" ||
		hasWhenToken(b.When, "dotFocused") ||
		hasWhenToken(b.When, "liveAttach") ||
		hasWhenToken(b.When, "finding")
}

func aboveTraitTier(b okeymap.Binding) bool {
	if b.Mode == "minor.pane.live" || strings.HasPrefix(b.Mode, "minor.") || okeymap.IsPageScopedWhen(b.When) {
		return true
	}
	return hasWhenToken(b.When, "dotFocused") || hasWhenToken(b.When, "liveAttach") || hasWhenToken(b.When, "finding")
}

func traitEligible(f domain.Facts) bool {
	if f.LiveAttach {
		return false
	}
	if f.OverlayOpen {
		if f.MajorMode != "picker" || f.Extra == nil {
			return false
		}
		return f.Extra["filterField"] == "true" || f.Extra["formActive"] == "true" || f.Extra["grid2d"] == "true" || f.Extra["treeActive"] == "true"
	}
	return f.MajorMode == "" || f.MajorMode == "normal"
}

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

type activeEntry struct {
	facts domain.Facts
	list  []Binding
}

// Resolver wraps ofam.dev/o-tui/keymap.Resolver with Mabuchii's Catalog + store Record loader,
// reusable component/trait minor mode tiering, and zero-allocation domain.Facts adapter.
// Strictly encapsulated: zero exported fields.
type Resolver struct {
	mu          sync.RWMutex
	core        *okeymap.Resolver
	traits      *okeymap.Resolver
	hasTraits   bool
	hasCustom   bool
	customIDs   map[string]bool
	pending     []string
	cacheMu     sync.Mutex
	activeCache [8]activeEntry
	activeCount int
	activeNext  int
	all         []Binding // every binding; Reload makes a new list and nothing changes one
}

// NewResolver constructs a Resolver seeded directly from the data-driven Catalog
// plus any custom user binding records from the store.
func NewResolver(cat *catalog.Catalog, customRecords []domain.Record) *Resolver {
	r := &Resolver{
		core:   okeymap.NewResolver(nil, nil),
		traits: okeymap.NewResolver(nil, nil),
	}
	r.Reload(cat, customRecords)
	return r
}

// Reload rebuilds the binding table from Catalog defaults + store `binding` records.
func (r *Resolver) Reload(cat *catalog.Catalog, customRecords []domain.Record) {
	var coreDefaults, traitDefaults []okeymap.Binding
	defaultIsTrait := map[string]bool{}
	addDefault := func(b okeymap.Binding) {
		if IsTraitMinorMode(b.Mode) {
			if b.Priority <= 0 {
				b.Priority = 40
			}
			traitDefaults = append(traitDefaults, b)
			if b.ID != "" {
				defaultIsTrait[b.ID] = true
			}
			return
		}
		coreDefaults = append(coreDefaults, b)
	}
	if cat != nil {
		for _, spec := range cat.All() {
			if strings.TrimSpace(spec.DefaultKey) != "" {
				addDefault(okeymap.Binding{
					ID: "spec." + spec.ID, Key: spec.DefaultKey, Mode: spec.Mode,
					Action: spec.ID, Label: spec.ShortLabel, When: spec.When,
				})
			}
		}
		for _, b := range cat.DefaultBindings() {
			addDefault(toLibBinding(b))
		}
	}

	coreOverrides := make([]okeymap.Override, 0, len(customRecords))
	var traitOverrides []okeymap.Override
	customIDs := map[string]bool{}
	hasCustom := false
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
		ov := okeymap.Override{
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
		}
		if !ov.Disabled && !ov.Builtin && strings.TrimSpace(ov.Key) != "" && ov.Action != "" {
			hasCustom = true
			if ov.ID != "" {
				customIDs[ov.ID] = true
			}
		}
		wasTrait := defaultIsTrait[ov.ID]
		isTrait := IsTraitMinorMode(ov.Mode) || (ov.Mode == "" && wasTrait) || (ov.Disabled && wasTrait)
		if isTrait {
			if ov.Priority <= 0 && ov.Builtin {
				ov.Priority = 40
			}
			traitOverrides = append(traitOverrides, ov)
			if !wasTrait && ov.ID != "" {
				coreOverrides = append(coreOverrides, okeymap.Override{Binding: okeymap.Binding{ID: ov.ID}, Disabled: true})
			}
			continue
		}
		coreOverrides = append(coreOverrides, ov)
		if wasTrait && ov.ID != "" {
			traitOverrides = append(traitOverrides, okeymap.Override{Binding: okeymap.Binding{ID: ov.ID}, Disabled: true})
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.core.Reload(coreDefaults, coreOverrides)
	r.traits.Reload(traitDefaults, traitOverrides)
	r.customIDs, r.hasCustom = customIDs, hasCustom
	r.cacheMu.Lock()
	clear(r.activeCache[:])
	r.activeCount, r.activeNext = 0, 0
	r.cacheMu.Unlock()
	hadTraits := r.hasTraits
	traits := r.traits.AllBindings()
	r.hasTraits = len(traits) > 0
	r.all = append(fromLibBindings(r.core.AllBindings()), fromLibBindings(traits)...)
	if !hadTraits && r.hasTraits {
		if pend := r.core.Pending(); pend != "" {
			r.pending = strings.Fields(pend)
			r.core.ResetPending()
		}
	} else if hadTraits && !r.hasTraits {
		r.pending = nil
	}
}

func (r *Resolver) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.core.Reset()
	r.traits.Reset()
	r.pending = nil
}

func (r *Resolver) Pending() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.hasTraits {
		return r.core.Pending()
	}
	return strings.Join(r.pending, " ")
}

// PendingBindings returns the deduplicated, precedence-sorted active multi-key
// bindings continuing prefix (or r.Pending() when prefix is empty), merging core
// and trait minor-mode bindings in the same precedence order as ActiveBindings.
func (r *Resolver) PendingBindings(prefix string, facts domain.Facts) []Binding {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.hasTraits {
		return fromLibBindings(r.core.PendingBindingsSource(prefix, domainFacts{f: facts}))
	}
	tokens := strings.Fields(prefix)
	if len(tokens) == 0 {
		tokens = r.pending
	}
	if len(tokens) == 0 {
		return nil
	}
	norm := make([]string, len(tokens))
	for i, tok := range tokens {
		norm[i] = normalizeToken(tok)
	}
	wantPrefix := strings.Join(norm, " ") + " "
	active := r.cachedActiveLocked(facts)
	var out []Binding
	for _, b := range active {
		if strings.HasPrefix(b.Key, wantPrefix) {
			out = append(out, b)
		}
	}
	return out
}

func (r *Resolver) Feed(keyName string, facts domain.Facts) MatchResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.hasTraits {
		m := r.core.FeedSource(keyName, domainFacts{f: facts})
		return MatchResult{
			Matched: m.Matched, Pending: m.Pending, Cancelled: m.Cancelled,
			Binding: fromLibBinding(m.Binding), Sequence: m.Sequence,
		}
	}
	tok := normalizeToken(keyName)
	if tok == "" {
		return MatchResult{}
	}
	if len(r.pending) > 0 && tok == "esc" {
		r.pending = nil
		return MatchResult{}
	}
	seqTokens := append(slices.Clone(r.pending), tok)
	seq := strings.Join(seqTokens, " ")
	prefix := seq + " "

	active := r.cachedActiveLocked(facts)
	var exact *Binding
	hasPrefix := false
	for i := range active {
		b := active[i]
		if b.Key == seq {
			if exact == nil {
				cp := b
				exact = &cp
			}
		} else if strings.HasPrefix(b.Key, prefix) {
			hasPrefix = true
		}
	}
	if exact != nil && !hasPrefix {
		r.pending = nil
		return MatchResult{Matched: true, Binding: *exact, Sequence: seq}
	}
	if hasPrefix {
		r.pending = seqTokens
		return MatchResult{Pending: true, Sequence: seq}
	}
	if exact != nil {
		r.pending = nil
		return MatchResult{Matched: true, Binding: *exact, Sequence: seq}
	}
	if len(r.pending) > 0 {
		r.pending = nil
		return MatchResult{Cancelled: true, Sequence: seq}
	}
	return MatchResult{}
}

func traitFactSource(facts domain.Facts) domainFacts {
	f := facts
	if f.OverlayOpen && f.MajorMode == "picker" {
		f.MajorMode = "normal"
	}
	return domainFacts{f: f}
}

// HasCustomBindings reports whether any enabled user-defined binding is loaded.
func (r *Resolver) HasCustomBindings() bool { r.mu.RLock(); defer r.mu.RUnlock(); return r.hasCustom }

func (r *Resolver) HasCustomMatch(keyName string, facts domain.Facts) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.hasCustom {
		return false
	}
	df := domainFacts{f: facts}
	return r.core.HasCustomMatchSource(keyName, df) || (r.hasTraits && traitEligible(facts) && r.traits.HasCustomMatchSource(keyName, traitFactSource(facts)))
}

func (r *Resolver) ActiveBindings(facts domain.Facts) []Binding {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.cachedActiveLocked(facts))
}

func (r *Resolver) cachedActiveLocked(facts domain.Facts) []Binding {
	r.cacheMu.Lock()
	for i := range r.activeCount {
		if r.activeCache[i].facts.Equal(facts) {
			list := r.activeCache[i].list
			r.cacheMu.Unlock()
			return list
		}
	}
	r.cacheMu.Unlock()
	var list []Binding
	if r.hasTraits {
		list = r.activeMergedLocked(facts)
	} else {
		list = fromLibBindings(r.core.ActiveBindingsSource(domainFacts{f: facts}))
	}
	r.cacheMu.Lock()
	r.activeCache[r.activeNext] = activeEntry{facts: facts.Clone(), list: list}
	r.activeNext = (r.activeNext + 1) % len(r.activeCache)
	r.activeCount = min(r.activeCount+1, len(r.activeCache))
	r.cacheMu.Unlock()
	return list
}

func (r *Resolver) activeMergedLocked(facts domain.Facts) []Binding {
	df := domainFacts{f: facts}
	coreActive := r.core.ActiveBindingsSource(df)
	if !traitEligible(facts) {
		return fromLibBindings(coreActive)
	}
	traitActive := r.traits.ActiveBindingsSource(traitFactSource(facts))
	if len(traitActive) == 0 {
		return fromLibBindings(coreActive)
	}

	var customRows, aboveRows, traitRows, belowRows []okeymap.Binding
	for _, b := range coreActive {
		switch {
		case r.customIDs[b.ID]:
			customRows = append(customRows, b)
		case aboveTraitTier(b):
			aboveRows = append(aboveRows, b)
		default:
			belowRows = append(belowRows, b)
		}
	}
	for _, b := range traitActive {
		if r.customIDs[b.ID] {
			customRows = append(customRows, b)
		} else {
			traitRows = append(traitRows, b)
		}
	}

	seen := make(map[string]struct{}, len(coreActive)+len(traitActive))
	out := make([]Binding, 0, len(coreActive)+len(traitActive))
	appendUnique := func(rows []okeymap.Binding) {
		for _, b := range rows {
			if _, dup := seen[b.Key]; dup {
				continue
			}
			seen[b.Key] = struct{}{}
			out = append(out, fromLibBinding(b))
		}
	}
	appendUnique(customRows)
	appendUnique(aboveRows)
	appendUnique(traitRows)
	appendUnique(belowRows)
	return out
}

func (r *Resolver) AllBindings() []Binding {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.all)
}

// EachBinding goes through every binding without a copy of the list, for what a frame asks.
func (r *Resolver) EachBinding() iter.Seq[Binding] {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Values(r.all)
}

func (r *Resolver) CompactKey(key string) string { return okeymap.CompactKey(key) }

func (r *Resolver) KeyFor(action, mode string, facts domain.Facts) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	df := domainFacts{f: facts}
	if !r.hasTraits {
		return r.core.KeyForSource(action, mode, df)
	}
	if IsTraitMinorMode(mode) {
		return r.traits.KeyForSource(action, mode, df)
	}
	if mode == "" && !df.FactIsZero() {
		for _, b := range r.cachedActiveLocked(facts) {
			if b.Action == action {
				return b.Key
			}
		}
	}
	if key := r.core.KeyForSource(action, mode, df); key != "" {
		return key
	}
	if mode == "" {
		return r.traits.KeyForSource(action, mode, df)
	}
	return ""
}

func normalizeToken(tok string) string {
	tok = strings.TrimSpace(tok)
	if len(tok) == 1 {
		return tok
	}
	return strings.ToLower(tok)
}

// domainFacts adapts domain.Facts to okeymap.FactSource with zero allocations.
type domainFacts struct {
	f domain.Facts
}

func (d domainFacts) FactMajorMode() string                { return d.f.MajorMode }
func (d domainFacts) FactMinorModes() []string             { return d.f.MinorModes }
func (d domainFacts) FactPage() string                     { return d.f.Page }
func (d domainFacts) FactHasProp(name string) bool         { return d.f.HasProp(name) }
func (d domainFacts) FactHasPropType(propType string) bool { return d.f.HasPropType(propType) }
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
		f.FocusedKind == "" && f.FocusedID == "" && len(f.FocusedProps) == 0 && len(f.FocusedPropTypes) == 0 &&
		!f.DotFocused && f.DotCount == 0 && f.DotKind == "" && f.DotID == "" &&
		!f.HasFocus && !f.AtTop && !f.AtBottom && !f.Empty && !f.Filtering &&
		!f.OverlayOpen && f.OverlayKind == "" && !f.LiveAttach && !f.TermVisible && len(f.Extra) == 0
}
