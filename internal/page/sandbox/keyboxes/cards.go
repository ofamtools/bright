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
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
)

// Filter selects which subset of keycap pills and cards are shown in Key Boxes Grid.
type Filter int

const (
	FilterOpen Filter = iota
	FilterMinorOnly
	FilterPrefixes
	FilterUsed
	FilterClashes
	FilterAll
	FilterCount
)

// FilterSpec describes one clickable filter chip in the Key Boxes toolbar.
type FilterSpec struct {
	ID, Label string
	Filter    Filter
}

var filterSpecs = []FilterSpec{
	{"open", "All Open", FilterOpen}, {"minor", "Minor-Only", FilterMinorOnly},
	{"prefixes", "Prefixes", FilterPrefixes}, {"used", "Used", FilterUsed},
	{"clashes", "Clashes", FilterClashes}, {"all", "All Keys", FilterAll},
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
	return FilterOpen, false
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
	Matches                   []audit.Binding
	CardIdx, PillIdx, FlatIdx int
}

// Card is one bordered group card in the responsive Key Boxes grid.
type Card struct {
	ID, Title, Prefix, RightText string
	UsedCount, FreeLowerCount    int
	Pills                        []Pill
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
	otherMajor   bool // simulating insert, picker, terminal, ...: every active key is that mode's own
	globalTaken  map[string]bool
	globalSingle map[string]string
	minorByKey   map[string][]audit.Binding
	byKey        map[string][]audit.Binding
	subChords    map[string][]audit.Binding
	prefixes     map[string]map[string]bool
	prefixChords map[string]map[string]bool
	shellSub     map[string]bool
}

// indexBindings indexes what is active in ctx. Without a simulated mode it covers normal mode
// and the minor modes: keys of insert, picker, ... are another keyspace, seen by simulating it.
func indexBindings(all []audit.Binding, ctx audit.SimContext) keyIndex {
	ix := keyIndex{
		otherMajor:  !audit.IsNormalMode(ctx.Mode),
		globalTaken: map[string]bool{}, globalSingle: map[string]string{},
		minorByKey: map[string][]audit.Binding{}, byKey: map[string][]audit.Binding{},
		subChords: map[string][]audit.Binding{}, prefixes: map[string]map[string]bool{},
		prefixChords: map[string]map[string]bool{}, shellSub: map[string]bool{},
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
		// A page-scoped key is only taken globally once its page (or another major mode) is simulated.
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

func (ix keyIndex) classifyBase(key string, upper bool) Pill {
	ms, subs := ix.byKey[key], len(ix.subChords[key])
	occluder, lost := audit.Occlusion(ix.byKey[key], ix.subChords[key])
	p := Pill{Key: key, Label: key, Upper: upper, Matches: ms}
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
	case len(ix.minorByKey[key]) > 0:
		mbs := ix.minorByKey[key]
		p.Status, p.Matches, p.Summary = PillMinorOnly, mbs, mbs[0].Mode+" -> "+mbs[0].Action
		if len(mbs) > 1 {
			p.Summary += fmt.Sprintf(" (+%d minor)", len(mbs)-1)
		}
	default:
		p.Status, p.Summary = PillOpen, "AVAILABLE (global)"
	}
	return p
}

func (ix keyIndex) classifyChord(prefix, sub string, upper bool) Pill {
	seq := prefix + " " + sub
	ms, subs := ix.byKey[seq], len(ix.subChords[seq])
	occluder, lost := audit.Occlusion(ix.byKey[seq], ix.subChords[seq])
	p := Pill{Key: seq, Label: sub, Upper: upper, Matches: ms}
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
	case subs > 0:
		p.Status, p.Summary = PillUsed, fmt.Sprintf("sub-prefix (%d chords)", subs)
	case ix.shellSub[seq] || ix.prefixes[prefix][sub]:
		p.Status, p.Summary = PillUsed, "shell built-in"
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
	ix, n := indexBindings(all, ctx), 0
	for _, ks := range [][]string{audit.LowerKeys, audit.UpperKeys, audit.SymbolKeys, ctrlOpenPool, altLowerPool, fnPool} {
		for _, k := range ks {
			if ix.classifyBase(k, false).Status == PillOpen {
				n++
			}
		}
	}
	return n
}

func keepByFilter(f Filter, st PillStatus) bool {
	switch f {
	case FilterOpen, FilterPrefixes:
		return st == PillOpen
	case FilterMinorOnly:
		return st == PillMinorOnly
	case FilterUsed:
		return st == PillUsed || st == PillWarn || st == PillClash
	case FilterClashes:
		return st == PillClash || st == PillWarn
	default:
		return true
	}
}

// prefixCards builds one budget card per chord prefix, in alphabetical order.
func (ix keyIndex) prefixCards(filter Filter) []Card {
	var cards []Card
	prefs := make([]string, 0, len(ix.prefixes))
	for p := range ix.prefixes {
		prefs = append(prefs, p)
	}
	sort.Strings(prefs)
	for _, pref := range prefs {
		usedMap, freeLower := ix.prefixes[pref], 0
		for _, k := range audit.LowerKeys {
			if !usedMap[k] {
				freeLower++
			}
		}
		var pills []Pill
		addSub := func(sub string, upper bool) {
			if pl := ix.classifyChord(pref, sub, upper); keepByFilter(filter, pl.Status) {
				pills = append(pills, pl)
			}
		}
		for _, k := range audit.LowerKeys {
			addSub(k, false)
		}
		for _, k := range audit.UpperKeys {
			addSub(k, true)
		}
		if filter != FilterOpen && filter != FilterPrefixes {
			var extras []string
			for sub := range usedMap {
				if !slices.Contains(audit.LowerKeys, sub) && !slices.Contains(audit.UpperKeys, sub) {
					extras = append(extras, sub)
				}
			}
			sort.Strings(extras)
			for _, sub := range extras {
				addSub(sub, false)
			}
		}
		if (filter == FilterClashes || filter == FilterMinorOnly) && len(pills) == 0 {
			continue
		}
		usedN := max(len(usedMap), len(ix.prefixChords[pref]))
		cards = append(cards, Card{
			ID: "prefix:" + pref, Title: "Prefix", Prefix: pref,
			RightText: fmt.Sprintf("%d used · %d a-z free", usedN, freeLower),
			UsedCount: usedN, FreeLowerCount: freeLower, Pills: pills,
		})
	}
	return cards
}

// BuildCards constructs the ordered Key Box cards filtered by filter and live search query.
func BuildCards(all []audit.Binding, ctx audit.SimContext, filter Filter, query string) []Card {
	ix := indexBindings(all, ctx)
	var cards []Card
	addBase := func(id, title string, keys []string, upper bool, keep func(PillStatus) bool) {
		var pills []Pill
		for _, k := range keys {
			if pl := ix.classifyBase(k, upper); keep(pl.Status) {
				pills = append(pills, pl)
			}
		}
		if filter == FilterClashes && len(pills) == 0 {
			return
		}
		cards = append(cards, Card{ID: id, Title: title, RightText: strconv.Itoa(len(pills)), Pills: pills})
	}
	if filter == FilterOpen {
		isOpen, isMinor := func(s PillStatus) bool { return s == PillOpen }, func(s PillStatus) bool { return s == PillMinorOnly }
		addBase("open:lower", "Open Lowercase (Global)", audit.LowerKeys, false, isOpen)
		addBase("minor:lower", "Minor-Only Lowercase", audit.LowerKeys, false, isMinor)
		addBase("open:upper", "Open Uppercase (Global)", audit.UpperKeys, true, isOpen)
		addBase("minor:upper", "Minor-Only Uppercase", audit.UpperKeys, true, isMinor)
		addBase("open:symbols", "Open Symbols", audit.SymbolKeys, false, isOpen)
		addBase("open:ctrl", "Open Ctrl+Keys", ctrlOpenPool, false, isOpen)
		addBase("open:alt", "Open Alt+Keys", altLowerPool, false, isOpen)
		addBase("open:fn", "Open Function Keys", fnPool, false, isOpen)
	} else if filter != FilterPrefixes {
		keep := func(s PillStatus) bool { return keepByFilter(filter, s) }
		pref := map[Filter]string{FilterMinorOnly: "Minor-Only ", FilterUsed: "Used ", FilterClashes: "Issues: "}[filter]
		ctrlPool := ctrlOpenPool
		if filter == FilterUsed || filter == FilterClashes {
			ctrlPool = audit.CtrlKeys
		}
		for _, s := range []struct {
			id, lbl string
			keys    []string
			upper   bool
		}{
			{"lower", "Lowercase", audit.LowerKeys, false}, {"upper", "Uppercase", audit.UpperKeys, true},
			{"symbols", "Symbols", audit.SymbolKeys, false}, {"ctrl", "Ctrl+Keys", ctrlPool, false},
			{"alt", "Alt+Keys", altLowerPool, false}, {"fn", "Function Keys", fnPool, false},
		} {
			addBase(s.id, pref+s.lbl, s.keys, s.upper, keep)
		}
	}

	cards = append(cards, ix.prefixCards(filter)...)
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
		if audit.MatchesQuery(q, c.Title, c.Prefix, c.RightText) {
			out = append(out, c)
			continue
		}
		var kept []Pill
		for _, pl := range c.Pills {
			parts := make([]string, 0, 3+len(pl.Matches)*4)
			parts = append(parts, pl.Key, pl.Label, pl.Summary)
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
