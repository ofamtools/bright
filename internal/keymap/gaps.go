package keymap

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	okeymap "ofam.dev/o-tui/keymap"
)

// The report types are shared with ofam.dev/o-tui/keymap. The analysis below stays
// here: o-tui v0.3.1 does not know Bright's live-pane and terminal modes, VT control
// aliases, f13..f20, or page-scoped normal bindings.
type (
	GapReport         = okeymap.GapReport
	PrefixBudget      = okeymap.PrefixBudget
	MinorEncroachment = okeymap.MinorEncroachment
	PrefixOcclusion   = okeymap.PrefixOcclusion
)

// shellGlobalKeys are normal-mode keys handled directly by the app shell outside
// the resolver (Vim counts, window prefix, history jumps, clipboard paste, esc).
var shellGlobalKeys = []string{
	"esc", "1", "2", "3", "4", "5", "6", "7", "8", "9",
	"w", "b", "ctrl+w", "ctrl+o", "ctrl+i", "alt+o", "alt+i",
	"ctrl+shift+o", "ctrl+shift+i", "ctrl+v",
}

// shellGlobalPrefixes are chord prefixes handled directly by the app shell.
var shellGlobalPrefixes = []string{"ctrl+w", "ctrl+a"}

// AnalyzeGaps inspects bindings (typically Resolver.AllBindings()) and computes
// the reserved global set, open available key budget, minor-mode encroachments,
// and chord prefix occlusions.
func AnalyzeGaps(bindings []Binding) GapReport {
	globalSingle := map[string]string{}
	globalPrefixes := map[string]bool{}
	allPrefixes := map[string]map[string]bool{}
	minorKeys := map[string][]Binding{}
	usedFn := map[string]bool{}

	for _, k := range shellGlobalKeys {
		globalSingle[k] = "shell"
	}
	for _, p := range shellGlobalPrefixes {
		globalPrefixes[p] = true
		if allPrefixes[p] == nil {
			allPrefixes[p] = map[string]bool{}
		}
	}
	// Seed known hardcoded ctrl+w / ctrl+a subkeys so prefix budgets stay accurate.
	for _, sub := range []string{"h", "j", "k", "l", "w", "ctrl+w", "left", "down", "up", "right"} {
		allPrefixes["ctrl+w"][sub] = true
	}
	for _, sub := range []string{"d", "z", "[", "esc", "ctrl+a"} {
		allPrefixes["ctrl+a"][sub] = true
	}

	isGlobalNormal := func(b Binding) bool {
		return (b.Mode == "" || b.Mode == "normal" || b.Mode == "global") && !IsPageScopedWhen(b.When)
	}

	for _, b := range bindings {
		tokens := strings.Fields(b.Key)
		if len(tokens) == 0 {
			continue
		}
		first := tokens[0]
		if strings.HasPrefix(first, "f") && len(first) >= 2 && first[1] >= '1' && first[1] <= '9' {
			usedFn[first] = true
		}

		if len(tokens) >= 2 && (b.Mode == "" || b.Mode == "normal" || b.Mode == "global" || strings.HasPrefix(b.Mode, "minor.")) {
			if allPrefixes[first] == nil {
				allPrefixes[first] = map[string]bool{}
			}
			allPrefixes[first][tokens[1]] = true
		}

		if isGlobalNormal(b) {
			if len(tokens) == 1 {
				if _, exists := globalSingle[first]; !exists {
					globalSingle[first] = b.Action
				}
			} else {
				globalPrefixes[first] = true
			}
		} else if strings.HasPrefix(b.Mode, "minor.") {
			minorKeys[first] = append(minorKeys[first], b)
		}
	}

	isGlobalTaken := func(k string) bool {
		if _, ok := globalSingle[k]; ok {
			return true
		}
		return globalPrefixes[k]
	}

	var report GapReport
	report.GlobalReserved = sortedKeys(globalSingle)
	report.GlobalPrefixes = sortedBoolKeys(globalPrefixes)

	for ch := 'a'; ch <= 'z'; ch++ {
		k := string(ch)
		if isGlobalTaken(k) {
			continue
		}
		if len(minorKeys[k]) > 0 {
			report.MinorOnlyLower = append(report.MinorOnlyLower, k)
		} else {
			report.OpenLower = append(report.OpenLower, k)
		}
	}
	for ch := 'A'; ch <= 'Z'; ch++ {
		k := string(ch)
		if isGlobalTaken(k) {
			continue
		}
		if len(minorKeys[k]) > 0 {
			report.MinorOnlyUpper = append(report.MinorOnlyUpper, k)
		} else {
			report.OpenUpper = append(report.OpenUpper, k)
		}
	}

	symbols := []string{
		"`", "~", "!", "@", "#", "$", "%", "^", "&", "*", "(", ")", "-", "_", "=", "+",
		"[", "{", "]", "}", `\`, "|", ";", ":", "'", `"`, ",", "<", ".", ">", "/", "?",
	}
	for _, s := range symbols {
		if !isGlobalTaken(s) && len(minorKeys[s]) == 0 {
			report.OpenSymbols = append(report.OpenSymbols, s)
		}
	}

	// Exclude legacy VT control aliases (ctrl+c interrupt, ctrl+h bs, ctrl+j lf, ctrl+m cr).
	vtAlias := map[rune]bool{'c': true, 'h': true, 'j': true, 'm': true}
	for ch := 'a'; ch <= 'z'; ch++ {
		if vtAlias[ch] {
			continue
		}
		k := "ctrl+" + string(ch)
		if !isGlobalTaken(k) && len(minorKeys[k]) == 0 {
			report.OpenCtrl = append(report.OpenCtrl, k)
		}
	}

	for ch := 'a'; ch <= 'z'; ch++ {
		k := "alt+" + string(ch)
		if !isGlobalTaken(k) && len(minorKeys[k]) == 0 {
			report.OpenAlt = append(report.OpenAlt, k)
		}
	}

	for n := 1; n <= 20; n++ {
		k := fmt.Sprintf("f%d", n)
		if !usedFn[k] && !isGlobalTaken(k) {
			report.OpenFunction = append(report.OpenFunction, k)
		}
	}

	prefixList := make([]string, 0, len(allPrefixes))
	for p := range allPrefixes {
		prefixList = append(prefixList, p)
	}
	sort.Strings(prefixList)
	for _, p := range prefixList {
		used := allPrefixes[p]
		pb := PrefixBudget{Prefix: p, UsedCount: len(used)}
		for ch := 'a'; ch <= 'z'; ch++ {
			s := string(ch)
			if !used[s] {
				pb.FreeLower = append(pb.FreeLower, s)
			}
		}
		for ch := 'A'; ch <= 'Z'; ch++ {
			s := string(ch)
			if !used[s] {
				pb.FreeUpper = append(pb.FreeUpper, s)
			}
		}
		for ch := '0'; ch <= '9'; ch++ {
			s := string(ch)
			if !used[s] {
				pb.FreeDigits = append(pb.FreeDigits, s)
			}
		}
		report.PrefixBudgets = append(report.PrefixBudgets, pb)
	}

	// Detect minor-mode bindings encroaching on global reserved single keys or prefixes.
	seenEnc := map[string]bool{}
	for _, b := range bindings {
		if !strings.HasPrefix(b.Mode, "minor.") || b.Mode == "minor.pane.live" {
			continue
		}
		tokens := strings.Fields(b.Key)
		if len(tokens) == 0 {
			continue
		}
		first := tokens[0]
		conflict := ""
		if len(tokens) == 1 && globalPrefixes[first] {
			conflict = "global prefix " + first + " <x>"
		} else if act, ok := globalSingle[first]; ok && len(tokens) == 1 {
			conflict = "global " + act
		}
		if conflict == "" {
			continue
		}
		sig := b.Mode + "|" + b.Key + "|" + b.Action
		if seenEnc[sig] {
			continue
		}
		seenEnc[sig] = true
		report.MinorEncroachments = append(report.MinorEncroachments, MinorEncroachment{
			Mode:      b.Mode,
			Key:       b.Key,
			Action:    b.Action,
			Conflicts: conflict,
		})
	}
	sort.Slice(report.MinorEncroachments, func(i, j int) bool {
		if report.MinorEncroachments[i].Mode != report.MinorEncroachments[j].Mode {
			return report.MinorEncroachments[i].Mode < report.MinorEncroachments[j].Mode
		}
		return report.MinorEncroachments[i].Key < report.MinorEncroachments[j].Key
	})

	// Detect prefix occlusions where a shorter key is a strict token prefix of a longer chord
	// in modes that can be active at the same time.
	seenOcc := map[string]bool{}
	for _, shortB := range bindings {
		if shortB.Key == "" {
			continue
		}
		prefix := shortB.Key + " "
		for _, longB := range bindings {
			if !strings.HasPrefix(longB.Key, prefix) {
				continue
			}
			if !modesCanCooccur(shortB.Mode, longB.Mode) {
				continue
			}
			sig := shortB.Mode + "|" + shortB.Key + "->" + longB.Mode + "|" + longB.Key
			if seenOcc[sig] {
				continue
			}
			seenOcc[sig] = true
			report.PrefixOcclusions = append(report.PrefixOcclusions, PrefixOcclusion{
				ShortKey:    shortB.Key,
				ShortAction: shortB.Action,
				ShortMode:   shortB.Mode,
				LongKey:     longB.Key,
				LongAction:  longB.Action,
				LongMode:    longB.Mode,
			})
		}
	}
	sort.Slice(report.PrefixOcclusions, func(i, j int) bool {
		if report.PrefixOcclusions[i].ShortKey != report.PrefixOcclusions[j].ShortKey {
			return report.PrefixOcclusions[i].ShortKey < report.PrefixOcclusions[j].ShortKey
		}
		return report.PrefixOcclusions[i].LongKey < report.PrefixOcclusions[j].LongKey
	})

	return report
}

func modesCanCooccur(a, b string) bool {
	if a == "" {
		a = "normal"
	}
	if b == "" {
		b = "normal"
	}
	if a == b || a == "global" || b == "global" {
		return true
	}
	isNormalMinor := func(m string) bool {
		return strings.HasPrefix(m, "minor.") && m != "minor.pane.live"
	}
	if (a == "normal" && isNormalMinor(b)) || (b == "normal" && isNormalMinor(a)) {
		return true
	}
	if (a == "terminal" && b == "minor.pane.live") || (b == "terminal" && a == "minor.pane.live") {
		return true
	}
	return false
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func sortedBoolKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k, ok := range m {
		if ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// ToolClash describes one non-blocking keybinding conflict for a tool minor mode.
type ToolClash struct {
	Mode, Key, Action, Conflicts, Suggested string
}

// ToolRemaps are the keys that stored bindings of toolMode give to actions of a tool, where the
// tool itself has other ones.
func ToolRemaps(toolMode string, stored, toolBindings []Binding) map[string]string {
	out := map[string]string{}
	for _, b := range stored {
		if b.Mode == toolMode && b.Action != "" && b.Key != "" &&
			!slices.ContainsFunc(toolBindings, func(own Binding) bool { return own.Action == b.Action && own.Key == b.Key }) {
			out[b.Action] = b.Key
		}
	}
	return out
}

// AnalyzeToolClashes runs AnalyzeGaps against existing bindings plus toolBindings
// normalized into toolMode (applying remapped overrides) and returns conflicts with suggested open keys.
// Stored bindings of toolMode itself do not count as existing: they are the same keys, or older ones.
func AnalyzeToolClashes(toolMode string, existing, toolBindings []Binding, remapped map[string]string) []ToolClash {
	all := slices.DeleteFunc(slices.Clone(existing), func(b Binding) bool { return b.Mode == toolMode })
	for _, tb := range toolBindings {
		mode := tb.Mode
		if mode == "" || mode == "normal" {
			mode = toolMode
		}
		key := tb.Key
		if ov := remapped[tb.Action]; ov != "" {
			key = ov
		}
		all = append(all, Binding{ID: tb.ID, Key: key, Mode: mode, Action: tb.Action, When: tb.When, Label: tb.Label})
	}
	rep := AnalyzeGaps(all)
	open := slices.Concat(rep.OpenLower, rep.OpenUpper, rep.OpenAlt, rep.OpenFunction)
	pick := func(i int) string {
		if i < len(open) {
			return open[i]
		}
		return ""
	}
	var out []ToolClash
	for _, e := range rep.MinorEncroachments {
		if e.Mode == toolMode {
			out = append(out, ToolClash{Mode: e.Mode, Key: e.Key, Action: e.Action, Conflicts: e.Conflicts, Suggested: pick(len(out))})
		}
	}
	for _, o := range rep.PrefixOcclusions {
		if o.ShortMode == toolMode {
			out = append(out, ToolClash{Mode: o.ShortMode, Key: o.ShortKey, Action: o.ShortAction, Conflicts: "occludes " + o.LongKey + " (" + o.LongAction + ")", Suggested: pick(len(out))})
		}
	}
	return out
}
