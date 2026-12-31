// Package audit provides pure, side-effect-free binding box grids, context simulation
// ("what would have happened on Page X + Noun Y + Mode Z?"), clash/occlusion detection,
// and Action View projections for the TUI Binding Sandbox & Config page (g ;).
package audit

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// SimContext names the simulated Page, Noun, and MajorMode for "what would have happened?".
type SimContext struct{ Page, Noun, Mode string }

// Binding is an immutable projection of one store `binding` record.
type Binding struct {
	ID, Key, Mode, Action, When, Label string
	Enabled, Builtin                   bool
	Priority                           int
}

// SlotStatus classifies one key slot in a Prefix or Base Keyspace box.
type SlotStatus int

const (
	SlotAvailable SlotStatus = iota
	SlotUsed
	SlotWarn  // prefix occlusion or minor encroachment
	SlotClash // two enabled bindings claim the same key in the same mode/tier
)

// Slot is one fixed alphabetical entry inside a Prefix or Base Keyspace box.
type Slot struct {
	Key, Display, Summary, WinnerMode string
	Status                            SlotStatus
	Matches                           []Binding
	SubChords                         int
}

// Group describes one left-nav Prefix or Base Keyspace box with its fixed slot list.
type Group struct {
	ID, Label, Prefix          string
	IsPrefix                   bool
	Slots                      []Slot
	Used, Free, Clashes, Warns int
}

// ActionRow is one entry in the Action View (all catalog actions with their live bindings).
type ActionRow struct {
	ID, Noun, Title, Description, Mode, When string
	Keys, BindingIDs                         []string
	Bound                                    bool
}

// EvalResult summarizes what WOULD happen for a key sequence under SimContext.
type EvalResult struct {
	Winner              *Binding
	Shadowed, SubChords []Binding
	Clashed, Occluded   bool
	StatusText          string
}

// DefaultPrefixes and canonical key palettes shared across Key Boxes and Base Modifier views.
var (
	DefaultPrefixes = []string{"ctrl+w", "g", "g h", "z", "t", "F", "y", "ctrl+a", "ctrl+x", `"`}
	LowerKeys       = charsRange('a', 'z')
	UpperKeys       = charsRange('A', 'Z')
	DigitKeys       = charsRange('0', '9')
	SymbolKeys      = []string{"`", "~", "!", "@", "#", "$", "%", "^", "&", "*", "(", ")", "-", "_", "=", "+", "[", "{", "]", "}", `\`, "|", ";", ":", "'", `"`, ",", "<", ".", ">", "/", "?"}
	CtrlKeys        = prefixAll("ctrl+", LowerKeys)
	AltKeys         = append(append(prefixAll("alt+", LowerKeys), prefixAll("alt+", DigitKeys)...), "alt+/", "alt+enter")
	FnKeys          = []string{"esc", "tab", "backtab", "enter", "shift+enter", "space", "backspace", "delete", "left", "down", "up", "right", "home", "end", "pgup", "pgdn", "f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12", "f13", "f14", "f15", "f16"}
	prefSpecial     = []string{"esc", "space", "enter", "tab", "left", "down", "up", "right", "[", "]", `"`, ":", "@", "!", "/", "$", "#", "?"}
)

func charsRange(from, to byte) []string {
	out := make([]string, 0, int(to-from)+1)
	for c := from; c <= to; c++ {
		out = append(out, string(c))
	}
	return out
}

func prefixAll(pref string, ks []string) []string {
	out := make([]string, len(ks))
	for i, k := range ks {
		out[i] = pref + k
	}
	return out
}

// NormalizeKey collapses whitespace in a key sequence.
func NormalizeKey(seq string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(seq)), " ")
}

// MatchesQuery reports whether query matches parts using the default filter mode.
func MatchesQuery(query string, parts ...string) bool {
	return MatchesFilter(nil, "binding", query, parts...)
}

// MatchesFilter evaluates query against parts using the active canonical FilterModeSpec from s.
func MatchesFilter(s page.Snapshot, kind, query string, parts ...string) bool {
	q := strings.TrimSpace(query)
	if q == "" {
		return true
	}
	spec := domain.ResolveFilterMode(nil, "fuzzy")
	if s != nil {
		spec = s.FilterMode(kind)
	}
	matcher := domain.CompileFilterMode(spec, q)
	if matcher.IsEmpty() {
		return true
	}
	primary := ""
	if len(parts) > 0 {
		primary = parts[0]
	}
	hay := strings.Join(parts, " ")
	_, ok := matcher.MatchFields(primary, primary, hay)
	return ok
}

// LoadBindings extracts all non-archived `binding` records from s.
func LoadBindings(s page.Snapshot) []Binding {
	if s == nil {
		return nil
	}
	var out []Binding
	for rec := range s.Records("binding") {
		if rec.BoolProp("archived") {
			continue
		}
		k := NormalizeKey(rec.StringProp("key"))
		if k == "" {
			continue
		}
		enabled := true
		if en, ok := rec.Props["enabled"].(bool); ok {
			enabled = en
		}
		builtin := rec.BoolProp("builtin")
		if _, has := rec.Props["builtin"]; !has && strings.HasPrefix(rec.ID, "bind.") {
			builtin = true
		}
		mode := cmp.Or(strings.TrimSpace(rec.StringProp("mode")), "normal")
		act := strings.TrimSpace(rec.StringProp("action"))
		out = append(out, Binding{
			ID: rec.ID, Key: k, Mode: mode, Action: act,
			When: strings.TrimSpace(rec.StringProp("when")), Label: cmp.Or(strings.TrimSpace(rec.StringProp("label")), act),
			Enabled: enabled, Builtin: builtin, Priority: rec.IntProp("priority"),
		})
	}
	slices.SortFunc(out, compareBindings)
	return out
}

func compareBindings(a, b Binding) int {
	if a.Enabled != b.Enabled {
		if a.Enabled {
			return -1
		}
		return 1
	}
	if a.Priority != b.Priority {
		return cmp.Compare(b.Priority, a.Priority)
	}
	return cmp.Or(cmp.Compare(a.Mode, b.Mode), cmp.Compare(a.Action, b.Action), cmp.Compare(a.ID, b.ID))
}

// Facts builds domain.Facts matching SimContext for domain.EvalWhen simulation.
func (c SimContext) Facts() domain.Facts {
	major := cmp.Or(strings.TrimSpace(c.Mode), "normal")
	f := domain.Facts{
		Page: strings.TrimSpace(c.Page), MajorMode: major,
		FocusedKind: strings.TrimSpace(c.Noun), HasFocus: strings.TrimSpace(c.Noun) != "", LiveAttach: major == "terminal",
	}
	if f.Page != "" {
		f.MinorModes = append(f.MinorModes, "minor.page."+f.Page)
	}
	if f.FocusedKind != "" {
		f.MinorModes = append(f.MinorModes, "minor."+f.FocusedKind)
	}
	if major == "terminal" {
		f.MinorModes = append(f.MinorModes, "minor.pane.live")
	}
	return f
}

// ActiveFor filters all bindings down to enabled ones active in SimContext.
func ActiveFor(all []Binding, ctx SimContext) []Binding {
	f := ctx.Facts()
	anyCtx := ctx.Page == "" && ctx.Noun == "" && ctx.Mode == ""
	var out []Binding
	for _, b := range all {
		if !b.Enabled {
			continue
		}
		if !anyCtx {
			if !modeMatches(b.Mode, f) {
				continue
			}
			if ctx.Page != "" && b.When != "" && !domain.EvalWhen(b.When, f) {
				continue
			}
			if ctx.Page == "" && ctx.Noun != "" && b.When != "" && !domain.IsPageScopedWhen(b.When) && !domain.EvalWhen(b.When, f) {
				continue
			}
		} else if ctx.Mode != "" && !modeMatches(b.Mode, f) {
			continue
		}
		out = append(out, b)
	}
	return out
}

func modeMatches(mode string, f domain.Facts) bool {
	if mode == "" || mode == "global" || mode == f.MajorMode {
		return true
	}
	if rest, ok := strings.CutPrefix(mode, "minor.page."); ok {
		if f.MajorMode != "normal" {
			return false
		}
		pageID, _, _ := strings.Cut(rest, ".")
		return f.Page == "" || f.Page == pageID || f.HasMinorMode(mode)
	}
	if strings.HasPrefix(mode, "minor.") {
		if f.MajorMode == "terminal" && mode == "minor.pane.live" {
			return true
		}
		if f.MajorMode == "normal" {
			return f.FocusedKind == "" || f.HasMinorMode(mode)
		}
	}
	return false
}

// IsNormalMode reports whether a binding of mode belongs to the normal-mode keyspace.
func IsNormalMode(mode string) bool { return mode == "" || mode == "normal" || mode == "global" }

// majorOf names the major mode in which a binding of mode can fire; "" fires in all of them.
func majorOf(mode string) string {
	switch {
	case mode == "global":
		return ""
	case mode == "minor.pane.live":
		return "terminal"
	case mode == "" || strings.HasPrefix(mode, "minor."):
		return "normal"
	}
	return mode
}

// Occlusion returns the binding among exact (all on one key) that fires before the longer
// chords can be typed, and how many chords it takes away: only those of a mode that can be
// active together with its own.
func Occlusion(exact, chords []Binding) (Binding, int) {
	for _, m := range exact {
		if m.Action == "input.submode" {
			break
		}
		major, n := majorOf(m.Mode), 0
		for _, sub := range chords {
			if other := majorOf(sub.Mode); major == "" || other == "" || major == other {
				n++
			}
		}
		if n > 0 {
			return m, n
		}
	}
	return Binding{}, 0
}

// Simulate evaluates what WOULD happen if keySeq were pressed under ctx.
func Simulate(all []Binding, keySeq string, ctx SimContext) EvalResult {
	norm := NormalizeKey(keySeq)
	if norm == "" {
		return EvalResult{StatusText: "unbound"}
	}
	active := ActiveFor(all, ctx)
	prefix := norm + " "
	var exact, subs []Binding
	for _, b := range active {
		if b.Key == norm {
			exact = append(exact, b)
		} else if strings.HasPrefix(b.Key, prefix) {
			subs = append(subs, b)
		}
	}
	res := EvalResult{SubChords: subs}
	if len(exact) == 0 {
		if len(subs) > 0 {
			res.StatusText = "prefix (" + strconv.Itoa(len(subs)) + " chords)"
		} else {
			res.StatusText = "AVAILABLE (unbound)"
		}
		return res
	}
	win := exact[0]
	res.Winner = &win
	if len(exact) > 1 {
		res.Shadowed = exact[1:]
		for _, other := range exact[1:] {
			if other.Action != win.Action && other.Mode == win.Mode && other.Priority == win.Priority {
				res.Clashed = true
				break
			}
		}
	}
	if len(subs) > 0 && win.Action != "input.submode" {
		res.Occluded = true
	}
	switch {
	case res.Clashed:
		res.StatusText = "CLASH: " + win.Action + " vs " + exact[1].Action
	case res.Occluded:
		res.StatusText = "OCCLUDED: " + win.Action + " vs " + strconv.Itoa(len(subs)) + " chords"
	default:
		res.StatusText = win.Mode + " -> " + win.Action
	}
	return res
}

// BuildGroups builds the complete ordered list of Prefix & Base Keyspace boxes with fixed alphabetical slots.
func BuildGroups(all []Binding, ctx SimContext) []Group {
	active := ActiveFor(all, ctx)
	byKey, subCount := map[string][]Binding{}, map[string]int{}
	for _, b := range active {
		byKey[b.Key] = append(byKey[b.Key], b)
		toks := strings.Fields(b.Key)
		for i := 1; i < len(toks); i++ {
			subCount[strings.Join(toks[:i], " ")]++
		}
	}
	makeSlot := func(seq, disp string) Slot {
		ms, subs := byKey[seq], subCount[seq]
		sl := Slot{Key: seq, Display: disp, Matches: ms, SubChords: subs}
		if len(ms) == 0 && subs == 0 {
			sl.Status, sl.Summary = SlotAvailable, "AVAILABLE"
			return sl
		}
		sl.Status = SlotUsed
		if len(ms) > 0 {
			win := ms[0]
			sl.WinnerMode, sl.Summary = win.Mode, win.Action
			if len(ms) > 1 && ms[1].Action != win.Action && ms[1].Mode == win.Mode && ms[1].Priority == win.Priority {
				sl.Status, sl.Summary = SlotClash, "CLASH: "+win.Action+" | "+ms[1].Action
			} else if subs > 0 && win.Action != "input.submode" {
				sl.Status, sl.Summary = SlotWarn, "OCCLUDED: "+win.Action+" ("+strconv.Itoa(subs)+" chords)"
			}
		} else {
			sl.Summary = "prefix (" + strconv.Itoa(subs) + " chords)"
		}
		return sl
	}
	finish := func(g Group) Group {
		for _, sl := range g.Slots {
			if sl.Status == SlotAvailable {
				g.Free++
				continue
			}
			g.Used++
			if sl.Status == SlotClash {
				g.Clashes++
			} else if sl.Status == SlotWarn {
				g.Warns++
			}
		}
		return g
	}

	var groups []Group
	prefKeys := make([]string, 0, len(LowerKeys)+len(UpperKeys)+len(DigitKeys)+len(prefSpecial))
	prefKeys = append(append(append(append(prefKeys, LowerKeys...), UpperKeys...), DigitKeys...), prefSpecial...)
	for _, p := range DefaultPrefixes {
		g := Group{ID: "prefix:" + p, Label: "Prefix " + p, Prefix: p, IsPrefix: true}
		for _, k := range prefKeys {
			g.Slots = append(g.Slots, makeSlot(p+" "+k, k))
		}
		groups = append(groups, finish(g))
	}
	for _, bs := range []struct {
		id, label string
		keys      []string
	}{
		{"base:lower", "Base a–z", LowerKeys},
		{"base:upper", "Base A–Z", UpperKeys},
		{"base:digits_sym", "Base 0–9 & Sym", append(slices.Clone(DigitKeys), SymbolKeys...)},
		{"base:ctrl", "Base Ctrl+*", CtrlKeys},
		{"base:alt", "Base Alt+*", AltKeys},
		{"base:fn", "Base Fn & Nav", FnKeys},
	} {
		g := Group{ID: bs.id, Label: bs.label}
		for _, k := range bs.keys {
			g.Slots = append(g.Slots, makeSlot(k, k))
		}
		groups = append(groups, finish(g))
	}
	return groups
}

// BuildActionRows projects all catalog actions with their currently enabled keys.
func BuildActionRows(s page.Snapshot, all []Binding) []ActionRow {
	cat, ok := s.(page.ActionCatalog)
	if !ok {
		return nil
	}
	keysByAction, idsByAction := map[string][]string{}, map[string][]string{}
	for _, b := range all {
		if !b.Enabled {
			continue
		}
		if !slices.Contains(keysByAction[b.Action], b.Key) {
			keysByAction[b.Action] = append(keysByAction[b.Action], b.Key)
		}
		idsByAction[b.Action] = append(idsByAction[b.Action], b.ID)
	}
	specs := cat.Actions()
	out := make([]ActionRow, 0, len(specs))
	for _, sp := range specs {
		ks := keysByAction[sp.ID]
		out = append(out, ActionRow{
			ID: sp.ID, Noun: sp.Noun, Title: cmp.Or(sp.Title, sp.ShortLabel, sp.ID),
			Description: sp.Description, Mode: cmp.Or(sp.Mode, "normal"), When: sp.When,
			Keys: ks, BindingIDs: idsByAction[sp.ID], Bound: len(ks) > 0,
		})
	}
	slices.SortFunc(out, func(a, b ActionRow) int {
		if a.Bound != b.Bound {
			if !a.Bound {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}
