// Package keyboxes builds, lays out, and renders the responsive multi-column
// Key Boxes ("Prefix Budgets & Open Gaps") interactive card grid for Binding Sandbox (g ;).
package keyboxes

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
)

// Filter selects which subset of keycap pills and cards are shown in Key Boxes Grid.
type Filter int

const (
	FilterAll Filter = iota
	FilterOpen
	FilterMinorOnly
	FilterPrefixes
	FilterUsed
	FilterClashes
	FilterCount
)

// FilterSpec describes one clickable filter chip in the Key Boxes toolbar.
type FilterSpec struct {
	ID, Label string
	Filter    Filter
}

var filterSpecs = []FilterSpec{
	{"all", "All Keys", FilterAll}, {"open", "Open", FilterOpen},
	{"minor", "Minor-Only", FilterMinorOnly}, {"prefixes", "Prefixes", FilterPrefixes},
	{"used", "Used", FilterUsed}, {"clashes", "Clashes", FilterClashes},
}

func Filters() []FilterSpec { return filterSpecs }

func FilterLabel(f Filter) string {
	if f >= 0 && int(f) < len(filterSpecs) {
		return filterSpecs[f].Label
	}
	return filterSpecs[0].Label
}

func FilterByID(id string) (Filter, bool) {
	for _, sp := range filterSpecs {
		if sp.ID == id {
			return sp.Filter, true
		}
	}
	return FilterAll, false
}

// Mods is a combinable bitmask of modifier toggles (C, A, S, CMD) at the top of Key Boxes.
type Mods uint8

const (
	ModCtrl Mods = 1 << iota
	ModAlt
	ModShift
	ModCmd
)

// ModSpec describes one clickable modifier toggle pill at the top of Key Boxes.
type ModSpec struct {
	ID, Label string
	Bit       Mods
}

var modSpecs = []ModSpec{
	{"ctrl", "C", ModCtrl},
	{"alt", "A", ModAlt},
	{"shift", "S", ModShift},
	{"cmd", "CMD", ModCmd},
}

func ModSpecs() []ModSpec { return modSpecs }

func ModByID(id string) (Mods, bool) {
	for _, sp := range modSpecs {
		if sp.ID == id {
			return sp.Bit, true
		}
	}
	return 0, false
}

// Prefix returns the canonical o-tui/key modifier prefix (ctrl+alt+super+shift+).
func (m Mods) Prefix() string {
	var b strings.Builder
	if m&ModCtrl != 0 {
		b.WriteString("ctrl+")
	}
	if m&ModAlt != 0 {
		b.WriteString("alt+")
	}
	if m&ModCmd != 0 {
		b.WriteString("super+")
	}
	if m&ModShift != 0 && m&(ModCtrl|ModAlt|ModCmd) != 0 {
		b.WriteString("shift+")
	}
	return b.String()
}

// Display returns a short badge label for the active modifier combination.
func (m Mods) Display() string {
	var parts []string
	if m&ModCtrl != 0 {
		parts = append(parts, "C")
	}
	if m&ModAlt != 0 {
		parts = append(parts, "A")
	}
	if m&ModShift != 0 {
		parts = append(parts, "S")
	}
	if m&ModCmd != 0 {
		parts = append(parts, "CMD")
	}
	return strings.Join(parts, "+")
}

// Apply returns the canonical key token for base under modifier mask m.
func (m Mods) Apply(base string) string {
	if m == 0 {
		return base
	}
	if m == ModShift {
		if len(base) == 1 && base[0] >= 'a' && base[0] <= 'z' {
			return strings.ToUpper(base)
		}
		return "shift+" + base
	}
	return m.Prefix() + base
}

// PillStatus classifies a single keycap pill inside a Key Box card.
type PillStatus int

const (
	PillOpen PillStatus = iota
	PillMinorOnly
	PillUsed
	PillWarn
	PillClash
)

// Pill is one interactive keycap pill inside a Key Box card.
type Pill struct {
	Key, Label, Summary       string
	Status                    PillStatus
	Upper                     bool
	TermReserved              *keymap.TermReservation
	Matches                   []audit.Binding
	CardIdx, PillIdx, FlatIdx int
}

func pillBadgeLabel(pl Pill) string {
	if pl.TermReserved != nil {
		return pl.Label + "⚠"
	}
	return pl.Label
}

// Card is one bordered group card in the responsive Key Boxes grid.
type Card struct {
	ID, Title, Prefix, ModTag, RightText string
	UsedCount, FreeLowerCount            int
	Pills                                []Pill
}

var (
	shellGlobalKeys = []string{
		"esc", "1", "2", "3", "4", "5", "6", "7", "8", "9",
		"w", "b", "ctrl+w", "ctrl+o", "ctrl+i", "alt+o", "alt+i",
		"ctrl+shift+o", "ctrl+shift+i", "ctrl+v",
	}
	corePrefixes   = []string{"F", "ctrl+a", "ctrl+w", "g", "t", "y", "z"}
	shellCtrlWSubs = []string{"h", "j", "k", "l", "w", "ctrl+w", "left", "down", "up", "right"}
	shellCtrlASubs = []string{"d", "z", "[", "esc", "ctrl+a"}
	vtAliases      = map[string]bool{"ctrl+c": true, "ctrl+h": true, "ctrl+j": true, "ctrl+m": true}
	ctrlOpenPool   = slices.DeleteFunc(slices.Clone(audit.CtrlKeys), func(k string) bool { return vtAliases[k] })
	altLowerPool   = func() []string {
		out := make([]string, len(audit.LowerKeys))
		for i, k := range audit.LowerKeys {
			out[i] = "alt+" + k
		}
		return out
	}()
	fnPool = func() []string {
		out := make([]string, 20)
		for i := range 20 {
			out[i] = "f" + strconv.Itoa(i+1)
		}
		return out
	}()
)

type keyIndex struct {
	otherMajor   bool
	globalTaken  map[string]bool
	globalSingle map[string]string
	minorByKey   map[string][]audit.Binding
	byKey        map[string][]audit.Binding
	subChords    map[string][]audit.Binding
	prefixes     map[string]map[string]bool
	prefixChords map[string]map[string]bool
	shellSub     map[string]bool
	reserved     map[string]keymap.TermReservation
}

func indexBindings(all []audit.Binding, ctx audit.SimContext, reserved map[string]keymap.TermReservation) keyIndex {
	ix := keyIndex{
		otherMajor:  !audit.IsNormalMode(ctx.Mode),
		globalTaken: map[string]bool{}, globalSingle: map[string]string{},
		minorByKey: map[string][]audit.Binding{}, byKey: map[string][]audit.Binding{},
		subChords: map[string][]audit.Binding{}, prefixes: map[string]map[string]bool{},
		prefixChords: map[string]map[string]bool{}, shellSub: map[string]bool{},
		reserved: reserved,
	}
	ensurePref := func(p string) {
		if ix.prefixes[p] == nil {
			ix.prefixes[p], ix.prefixChords[p] = map[string]bool{}, map[string]bool{}
		}
	}
	for _, p := range corePrefixes {
		ensurePref(p)
	}
	if !ix.otherMajor {
		for _, k := range shellGlobalKeys {
			ix.globalTaken[k], ix.globalSingle[k] = true, "shell built-in"
		}
		for _, sub := range shellCtrlWSubs {
			ix.prefixes["ctrl+w"][sub], ix.prefixChords["ctrl+w"]["ctrl+w "+sub], ix.shellSub["ctrl+w "+sub] = true, true, true
		}
		for _, sub := range shellCtrlASubs {
			ix.prefixes["ctrl+a"][sub], ix.prefixChords["ctrl+a"]["ctrl+a "+sub], ix.shellSub["ctrl+a "+sub] = true, true, true
		}
		ix.globalTaken["ctrl+a"] = true
	}
	for _, b := range audit.ActiveFor(all, ctx) {
		isMinor := strings.HasPrefix(b.Mode, "minor.")
		if !ix.otherMajor && !isMinor && !audit.IsNormalMode(b.Mode) {
			continue
		}
		ix.byKey[b.Key] = append(ix.byKey[b.Key], b)
		toks := strings.Fields(b.Key)
		if len(toks) == 0 {
			continue
		}
		for i := 1; i < len(toks); i++ {
			pre := strings.Join(toks[:i], " ")
			ix.subChords[pre] = append(ix.subChords[pre], b)
		}
		first := toks[0]
		isBase := ix.otherMajor || (!isMinor && (ctx.Page != "" || !domain.IsPageScopedWhen(b.When)))
		if len(toks) >= 2 {
			ensurePref(first)
			ix.prefixes[first][toks[1]], ix.prefixChords[first][b.Key] = true, true
		}
		if isBase {
			ix.globalTaken[first] = true
			if len(toks) == 1 {
				if _, ok := ix.globalSingle[first]; !ok {
					ix.globalSingle[first] = b.Action
				}
			}
		} else if isMinor {
			ix.minorByKey[first] = append(ix.minorByKey[first], b)
		}
	}
	return ix
}

func (ix keyIndex) classifyBase(key, label string, upper bool, _ Mods) Pill {
	ms, subs := ix.byKey[key], len(ix.subChords[key])
	occluder, lost := audit.Occlusion(ix.byKey[key], ix.subChords[key])
	p := Pill{Key: key, Label: label, Upper: upper, Matches: ms}
	res, isTermRes := keymap.CheckTermKey(key, ix.reserved)
	if isTermRes {
		rCopy := res
		p.TermReserved = &rCopy
	}
	switch {
	case hasClash(ms):
		p.Status, p.Summary = PillClash, "CLASH: "+ms[0].Action+" | "+ms[1].Action
	case lost > 0:
		p.Status, p.Summary = PillWarn, fmt.Sprintf("OCCLUDED: %s (%d chords)", occluder.Action, lost)
	case ix.globalTaken[key]:
		for _, mb := range ix.minorByKey[key] {
			if mb.Mode != "minor.pane.live" && len(strings.Fields(mb.Key)) == 1 {
				p.Status, p.Summary = PillWarn, fmt.Sprintf("ENCROACH: %s vs %s", mb.Mode, ix.globalSingle[key])
				return p
			}
		}
		p.Status, p.Summary = PillUsed, "shell built-in"
		if len(ms) > 0 {
			p.Summary = ms[0].Mode + " -> " + ms[0].Action
		} else if subs > 0 {
			p.Summary = fmt.Sprintf("prefix (%d chords)", subs)
		}
		if isTermRes {
			p.Summary += " · ⚠ " + keymap.TermKeyReason(res)
		}
	case len(ix.minorByKey[key]) > 0:
		mbs := ix.minorByKey[key]
		p.Status, p.Matches, p.Summary = PillMinorOnly, mbs, mbs[0].Mode+" -> "+mbs[0].Action
		if len(mbs) > 1 {
			p.Summary += fmt.Sprintf(" (+%d minor)", len(mbs)-1)
		}
		if isTermRes {
			p.Summary += " · ⚠ " + keymap.TermKeyReason(res)
		}
	case vtAliases[key]:
		p.Status, p.Summary = PillWarn, "AVAILABLE (VT alias; Kitty CSI-u separates it)"
	case isTermRes:
		p.Status, p.Summary = PillWarn, fmt.Sprintf("AVAILABLE (⚠ %s)", keymap.TermKeyReason(res))
	default:
		p.Status, p.Summary = PillOpen, "AVAILABLE (global)"
	}
	return p
}

func (ix keyIndex) classifyChord(prefix, sub, label string, upper bool, _ Mods) Pill {
	seq := prefix + " " + sub
	ms, subs := ix.byKey[seq], len(ix.subChords[seq])
	occluder, lost := audit.Occlusion(ix.byKey[seq], ix.subChords[seq])
	p := Pill{Key: seq, Label: label, Upper: upper, Matches: ms}
	res, isTermRes := keymap.CheckTermKey(seq, ix.reserved)
	if isTermRes {
		rCopy := res
		p.TermReserved = &rCopy
	}
	switch {
	case hasClash(ms):
		p.Status, p.Summary = PillClash, "CLASH: "+ms[0].Action+" | "+ms[1].Action
	case lost > 0:
		p.Status, p.Summary = PillWarn, fmt.Sprintf("OCCLUDED: %s (%d chords)", occluder.Action, lost)
	case len(ms) > 0:
		p.Status, p.Summary = PillUsed, ms[0].Mode+" -> "+ms[0].Action
		if !ix.otherMajor && !slices.ContainsFunc(ms, func(b audit.Binding) bool { return !strings.HasPrefix(b.Mode, "minor.") }) {
			p.Status = PillMinorOnly
		}
		if isTermRes {
			p.Summary += " · ⚠ " + keymap.TermKeyReason(res)
		}
	case subs > 0:
		p.Status, p.Summary = PillUsed, fmt.Sprintf("sub-prefix (%d chords)", subs)
		if isTermRes {
			p.Summary += " · ⚠ " + keymap.TermKeyReason(res)
		}
	case ix.shellSub[seq] || ix.prefixes[prefix][sub]:
		p.Status, p.Summary = PillUsed, "shell built-in"
	case isTermRes:
		p.Status, p.Summary = PillWarn, fmt.Sprintf("AVAILABLE (%s chord; ⚠ %s)", prefix, keymap.TermKeyReason(res))
	default:
		p.Status, p.Summary = PillOpen, fmt.Sprintf("AVAILABLE (%s chord)", prefix)
	}
	return p
}

func hasClash(ms []audit.Binding) bool {
	for i := range ms {
		for j := i + 1; j < len(ms); j++ {
			if ms[i].Mode == ms[j].Mode && ms[i].Action != ms[j].Action && ms[i].Priority == ms[j].Priority && ms[i].When == ms[j].When {
				return true
			}
		}
	}
	return false
}

// OpenCount returns the number of globally open single keys for the Key Boxes tab badge.
func OpenCount(all []audit.Binding, ctx audit.SimContext) int {
	ix, n := indexBindings(all, ctx, nil), 0
	for _, ks := range [][]string{audit.LowerKeys, audit.UpperKeys, audit.SymbolKeys, ctrlOpenPool, altLowerPool, fnPool} {
		for _, k := range ks {
			if ix.classifyBase(k, k, false, 0).Status == PillOpen {
				n++
			}
		}
	}
	return n
}

func keepByFilter(f Filter, pl Pill) bool {
	switch f {
	case FilterOpen:
		return pl.Status == PillOpen || pl.Status == PillWarn
	case FilterMinorOnly:
		return pl.Status == PillMinorOnly
	case FilterUsed:
		return pl.Status == PillUsed || pl.Status == PillWarn || pl.Status == PillClash
	case FilterClashes:
		return pl.Status == PillClash || pl.Status == PillWarn || pl.TermReserved != nil
	default:
		return true
	}
}

func alphabetKeys(mods Mods) (keys, labels []string, uppers []bool) {
	if mods == 0 {
		for _, k := range audit.LowerKeys {
			keys, labels, uppers = append(keys, k), append(labels, k), append(uppers, false)
		}
		for _, k := range audit.UpperKeys {
			keys, labels, uppers = append(keys, k), append(labels, k), append(uppers, true)
		}
		return keys, labels, uppers
	}
	if mods == ModShift {
		for _, k := range audit.UpperKeys {
			keys, labels, uppers = append(keys, k), append(labels, k), append(uppers, true)
		}
		return keys, labels, uppers
	}
	upper := mods&ModShift != 0
	for _, k := range audit.LowerKeys {
		lbl := k
		if upper {
			lbl = strings.ToUpper(k)
		}
		keys, labels, uppers = append(keys, mods.Apply(k)), append(labels, lbl), append(uppers, upper)
	}
	return keys, labels, uppers
}

// prefixCards builds one complete a–z / A–Z card per chord prefix, in alphabetical order.
func (ix keyIndex) prefixCards(filter Filter, mods Mods) []Card {
	var cards []Card
	prefs := make([]string, 0, len(ix.prefixes))
	for p := range ix.prefixes {
		prefs = append(prefs, p)
	}
	sort.Strings(prefs)
	keys, labels, uppers := alphabetKeys(mods)
	modTag := mods.Display()
	for _, pref := range prefs {
		var pills []Pill
		usedN, freeN := 0, 0
		for i, sub := range keys {
			pl := ix.classifyChord(pref, sub, labels[i], uppers[i], mods)
			if pl.Status == PillOpen || pl.Status == PillMinorOnly {
				freeN++
			} else if pl.Status == PillUsed || pl.Status == PillClash {
				usedN++
			}
			if keepByFilter(filter, pl) {
				pills = append(pills, pl)
			}
		}
		if (filter == FilterClashes || filter == FilterMinorOnly) && len(pills) == 0 {
			continue
		}
		cards = append(cards, Card{
			ID: "prefix:" + pref, Title: "Prefix", Prefix: pref, ModTag: modTag,
			RightText: fmt.Sprintf("%d/%d free", freeN, len(keys)),
			UsedCount: usedN, FreeLowerCount: freeN, Pills: pills,
		})
	}
	return cards
}

// BuildCards constructs the ordered Key Box cards with no modifier toggles active.
func BuildCards(all []audit.Binding, ctx audit.SimContext, filter Filter, query string) []Card {
	return BuildCardsWithMods(all, ctx, filter, 0, query)
}

// BuildCardsWithMods constructs the complete Key Box cards with every key listed (a–z / A–Z,
// symbols, F1–F20, and all prefixes) transformed by active modifier toggles (C, A, S, CMD),
// annotating OS- and terminal-reserved keys from keymap.ReservedTermKeys().
func BuildCardsWithMods(all []audit.Binding, ctx audit.SimContext, filter Filter, mods Mods, query string) []Card {
	return BuildCardsWithReserved(all, ctx, filter, mods, query, keymap.ReservedTermKeys())
}

// BuildCardsWithReserved constructs Key Box cards using an explicit reservation map.
// Passing nil disables OS/terminal reservation annotations (used when ui.bindings_termkey_warnings=false).
func BuildCardsWithReserved(all []audit.Binding, ctx audit.SimContext, filter Filter, mods Mods, query string, reserved map[string]keymap.TermReservation) []Card {
	ix := indexBindings(all, ctx, reserved)
	modTag := mods.Display()
	var cards []Card
	addCard := func(id, title string, keys, labels []string, uppers []bool) {
		var pills []Pill
		freeN, usedN := 0, 0
		for i, k := range keys {
			pl := ix.classifyBase(k, labels[i], uppers[i], mods)
			if pl.Status == PillOpen || pl.Status == PillMinorOnly {
				freeN++
			} else if pl.Status == PillUsed || pl.Status == PillClash {
				usedN++
			}
			if keepByFilter(filter, pl) {
				pills = append(pills, pl)
			}
		}
		if filter == FilterClashes && len(pills) == 0 {
			return
		}
		cards = append(cards, Card{
			ID: id, Title: title, ModTag: modTag,
			RightText: fmt.Sprintf("%d/%d free", freeN, len(keys)),
			UsedCount: usedN, FreeLowerCount: freeN, Pills: pills,
		})
	}
	if filter != FilterPrefixes {
		ak, al, au := alphabetKeys(mods)
		title := "Global a–z A–Z"
		if mods != 0 {
			title = "Global"
		}
		addCard("global:alpha", title, ak, al, au)

		symK, symL, symU := make([]string, len(audit.SymbolKeys)), make([]string, len(audit.SymbolKeys)), make([]bool, len(audit.SymbolKeys))
		for i, k := range audit.SymbolKeys {
			symK[i], symL[i] = mods.Apply(k), k
		}
		addCard("global:symbols", "Symbols", symK, symL, symU)

		fnK, fnL, fnU := make([]string, len(fnPool)), make([]string, len(fnPool)), make([]bool, len(fnPool))
		for i, k := range fnPool {
			fnK[i], fnL[i] = mods.Apply(k), k
		}
		addCard("global:fn", "Fn Keys", fnK, fnL, fnU)

		if filter == FilterClashes && mods == 0 {
			for _, m := range []struct {
				id, title string
				bit       Mods
			}{
				{"clashes:ctrl", "Ctrl+Keys", ModCtrl},
				{"clashes:alt", "Alt+Keys", ModAlt},
				{"clashes:cmd", "CMD+Keys", ModCmd},
			} {
				mk, ml, mu := alphabetKeys(m.bit)
				var pills []Pill
				for i, k := range mk {
					if pl := ix.classifyBase(k, ml[i], mu[i], m.bit); keepByFilter(filter, pl) {
						pills = append(pills, pl)
					}
				}
				if len(pills) > 0 {
					cards = append(cards, Card{ID: m.id, Title: m.title, ModTag: m.bit.Display(), RightText: strconv.Itoa(len(pills)), Pills: pills})
				}
			}
		}
	}

	cards = append(cards, ix.prefixCards(filter, mods)...)
	if q := strings.TrimSpace(query); q != "" {
		cards = filterByQuery(cards, q)
	}
	flat := 0
	for ci := range cards {
		for pi := range cards[ci].Pills {
			cards[ci].Pills[pi].CardIdx, cards[ci].Pills[pi].PillIdx, cards[ci].Pills[pi].FlatIdx = ci, pi, flat
			flat++
		}
	}
	return cards
}

func filterByQuery(cards []Card, q string) []Card {
	var out []Card
	for _, c := range cards {
		if audit.MatchesQuery(q, c.Title, c.Prefix, c.ModTag, c.RightText) {
			out = append(out, c)
			continue
		}
		var kept []Pill
		for _, pl := range c.Pills {
			parts := make([]string, 0, 5+len(pl.Matches)*4)
			parts = append(parts, pl.Key, pl.Label, pl.Summary)
			if pl.TermReserved != nil {
				parts = append(parts, pl.TermReserved.Terminal, pl.TermReserved.Action)
			}
			for _, b := range pl.Matches {
				parts = append(parts, b.Action, b.Label, b.Mode, b.When)
			}
			if audit.MatchesQuery(q, parts...) {
				kept = append(kept, pl)
			}
		}
		if len(kept) > 0 {
			c.Pills = kept
			if c.Prefix == "" {
				c.RightText = strconv.Itoa(len(kept))
			}
			out = append(out, c)
		}
	}
	return out
}
