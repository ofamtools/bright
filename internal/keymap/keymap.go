package keymap

import (
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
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

// Resolver evaluates Vim major modes, Emacs stackable minor modes, multi-key chord
// prefixes (`g g`, `\ r`), and leader-key fallback from live terminal mode.
// Strictly encapsulated: zero exported fields.
type Resolver struct {
	mu       sync.RWMutex
	bindings []Binding
	custom   []bool
	pending  []string
	keyCache map[string]string
}

// NewResolver constructs a Resolver seeded directly from the data-driven Catalog
// plus any custom user binding records from the store.
func NewResolver(cat *catalog.Catalog, customRecords []domain.Record) *Resolver {
	r := &Resolver{}
	r.Reload(cat, customRecords)
	return r
}

// Reload rebuilds the binding table from Catalog defaults + store `binding` records.
func (r *Resolver) Reload(cat *catalog.Catalog, customRecords []domain.Record) {
	type entry struct {
		binding Binding
		custom  bool
	}
	var list []entry
	byID := map[string]int{}
	add := func(b Binding, custom bool) {
		b.Key = normalizeSeq(b.Key)
		if b.Mode == "" {
			b.Mode = "normal"
		}
		if b.Priority <= 0 {
			b.Priority = 10
			if IsPageMinorMode(b.Mode) {
				b.Priority = 50
			} else if strings.HasPrefix(b.Mode, "minor.") {
				b.Priority = 60
			}
		}
		if b.ID != "" {
			if i, exists := byID[b.ID]; exists {
				list[i] = entry{binding: b, custom: custom}
				return
			}
			byID[b.ID] = len(list)
		}
		list = append(list, entry{binding: b, custom: custom})
	}
	if cat != nil {
		for _, spec := range cat.All() {
			if strings.TrimSpace(spec.DefaultKey) != "" {
				add(Binding{ID: "spec." + spec.ID, Key: spec.DefaultKey, Mode: spec.Mode, Action: spec.ID, Label: spec.ShortLabel, When: spec.When}, false)
			}
		}
		for _, b := range cat.DefaultBindings() {
			add(b, false)
		}
	}
	for _, rec := range customRecords {
		i, exists := byID[rec.ID]
		if enabled, ok := rec.Props["enabled"].(bool); ok && !enabled {
			if exists {
				list[i].binding.Key = ""
			}
			continue
		}
		key, action := rec.StringProp("key"), strings.TrimSpace(rec.StringProp("action"))
		if strings.TrimSpace(key) == "" || action == "" {
			if exists && strings.TrimSpace(key) == "" {
				list[i].binding.Key = ""
			}
			continue
		}
		label := rec.StringProp("label")
		if label == "" {
			label = action
		}
		isCustom := !rec.BoolProp("builtin")
		prio := rec.IntProp("priority")
		if prio <= 0 {
			if isCustom {
				prio = 100
			} else if exists {
				prio = list[i].binding.Priority
			}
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
		add(Binding{ID: rec.ID, Key: key, Mode: rec.StringProp("mode"), Action: action, Label: label, When: rec.StringProp("when"), Args: args, Priority: prio}, isCustom)
	}
	list = slices.DeleteFunc(list, func(e entry) bool { return e.binding.Key == "" })

	// Sort by ContextChain specificity (user override -> dot/live -> this noun -> this page ->
	// active guard -> global -> fallback motions) so resolution always walks from focused outward.
	sort.SliceStable(list, func(i, j int) bool {
		ri, rj := contextChainRank(list[i].binding, list[i].custom), contextChainRank(list[j].binding, list[j].custom)
		if ri != rj {
			return ri < rj
		}
		if list[i].binding.Priority != list[j].binding.Priority {
			return list[i].binding.Priority > list[j].binding.Priority
		}
		if list[i].binding.Key != list[j].binding.Key {
			return list[i].binding.Key < list[j].binding.Key
		}
		return list[i].binding.ID < list[j].binding.ID
	})

	bindings := make([]Binding, len(list))
	custom := make([]bool, len(list))
	for i, e := range list {
		bindings[i] = e.binding
		custom[i] = e.custom
	}

	r.mu.Lock()
	r.bindings = bindings
	r.custom = custom
	r.keyCache = nil
	// Preserve r.pending across live store refreshes (e.g. background pane/pipeline
	// status updates) so an in-progress chord never silently cancels mid-sequence.
	r.mu.Unlock()
}

// Reset clears any in-progress multi-key chord prefix.
func (r *Resolver) Reset() {
	r.mu.Lock()
	r.pending = nil
	r.mu.Unlock()
}

// Pending returns the currently buffered multi-key prefix (e.g., `\` or `g`).
func (r *Resolver) Pending() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return strings.Join(r.pending, " ")
}

// Feed pushes one key into the resolver against current Facts.
// Returns Matched=true on exact binding hit, Pending=true if more keys can complete a chord.
func (r *Resolver) Feed(keyName string, facts domain.Facts) MatchResult {
	r.mu.Lock()
	defer r.mu.Unlock()

	if keyName == "esc" && len(r.pending) > 0 {
		r.pending = nil
		return MatchResult{}
	}

	seqTokens := append(append([]string(nil), r.pending...), keyName)
	seq := strings.Join(seqTokens, " ")

	active := r.activeLocked(facts)
	var exact *Binding
	hasPrefix := false
	prefix := seq + " "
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

	// No match on extended sequence: cancel the failed chord without firing the trailing key
	// as a standalone command (e.g. `z d` must not fall through to `d` archive).
	if len(r.pending) > 0 {
		r.pending = nil
		return MatchResult{Cancelled: true, Sequence: seq}
	}
	return MatchResult{}
}

// HasCustomMatch reports whether keyName (alone or extending a pending chord) matches
// an active user-defined (non-builtin) binding for facts.
func (r *Resolver) HasCustomMatch(keyName string, facts domain.Facts) bool {
	if keyName == "" {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	seqTokens := append(append([]string(nil), r.pending...), keyName)
	seq := strings.Join(seqTokens, " ")
	prefix := seq + " "
	seenKey := map[string]struct{}{}
	for i, b := range r.bindings {
		if !modeMatchesWithCustom(b.Mode, r.custom[i], facts) || !EvalWhen(b.When, facts) {
			continue
		}
		if _, dup := seenKey[b.Key]; dup {
			continue
		}
		seenKey[b.Key] = struct{}{}
		if !r.custom[i] {
			continue
		}
		if b.Key == seq || strings.HasPrefix(b.Key, prefix) {
			return true
		}
	}
	return false
}

// ActiveBindings returns every currently applicable binding for Inspector Top Actions,
// contextual footer hints, and the Help overlay — ordered highest-priority (minor modes) first.
func (r *Resolver) ActiveBindings(facts domain.Facts) []Binding {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.activeLocked(facts)
}

// AllBindings returns the complete binding table (for architectural hygiene tests and Config view).
func (r *Resolver) AllBindings() []Binding {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Binding, len(r.bindings))
	copy(out, r.bindings)
	return out
}

func (r *Resolver) activeLocked(facts domain.Facts) []Binding {
	type matched struct {
		binding Binding
		custom  bool
		idx     int
	}
	var hits []matched
	for i, b := range r.bindings {
		if !modeMatchesWithCustom(b.Mode, r.custom[i], facts) {
			continue
		}
		if !EvalWhen(b.When, facts) {
			continue
		}
		hits = append(hits, matched{binding: b, custom: r.custom[i], idx: i})
	}
	if len(facts.MinorModes) > 1 {
		minorRank := make(map[string]int, len(facts.MinorModes))
		for i, m := range facts.MinorModes {
			if _, exists := minorRank[m]; !exists {
				minorRank[m] = i
			}
		}
		sort.SliceStable(hits, func(i, j int) bool {
			hi, hj := hits[i], hits[j]
			ri, rj := contextChainRank(hi.binding, hi.custom), contextChainRank(hj.binding, hj.custom)
			if ri != rj {
				return ri < rj
			}
			// Within stacked minor modes (own noun -> composed nouns -> duck-typed modes),
			// earlier MinorModes entries are more specific and win deterministically.
			if ri == 2 && !hi.custom && !hj.custom {
				mi, oki := minorRank[hi.binding.Mode]
				mj, okj := minorRank[hj.binding.Mode]
				if oki && okj && mi != mj {
					return mi < mj
				}
			}
			return hi.idx < hj.idx
		})
	}
	seenKey := map[string]struct{}{}
	var out []Binding
	for _, h := range hits {
		if _, dup := seenKey[h.binding.Key]; dup {
			continue
		}
		seenKey[h.binding.Key] = struct{}{}
		out = append(out, h.binding)
	}
	return out
}

func modeMatches(mode string, facts domain.Facts) bool {
	return modeMatchesWithCustom(mode, false, facts)
}

func modeMatchesWithCustom(mode string, custom bool, facts domain.Facts) bool {
	if mode == "" || mode == "global" {
		return true
	}
	if mode == facts.MajorMode {
		return true
	}
	if pageID, ok := strings.CutPrefix(mode, "minor.page."); ok {
		if facts.MajorMode != "normal" || facts.OverlayOpen {
			return false
		}
		if facts.HasMinorMode(mode) {
			return true
		}
		// Keep built-in migrated page bindings active when ui.page_minor_modes is opted out
		// or when callers evaluate Facts{Page: ...} without populating MinorModes, unless
		// the page's own mode record was explicitly disabled.
		return !custom && facts.Page == pageID && facts.Extra["pageModeOff"] != mode
	}
	// Minor modes stack over normal mode, live-pane minor modes (when liveAttach) stack
	// over terminal mode, and task minor modes stack inside the Tasks modal.
	if strings.HasPrefix(mode, "minor.") {
		return (facts.MajorMode == "normal" || facts.MajorMode == "terminal" || (facts.MajorMode == "picker" && facts.OverlayKind == "tasks")) && facts.HasMinorMode(mode)
	}
	return false
}

// EvalWhen evaluates a guard expression over Facts. See domain.EvalWhen.
func EvalWhen(expr string, facts domain.Facts) bool { return domain.EvalWhen(expr, facts) }

func normalizeSeq(seq string) string {
	fields := strings.Fields(strings.TrimSpace(seq))
	return strings.Join(fields, " ")
}
