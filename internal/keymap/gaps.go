package keymap

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// GapReport summarizes Bright's live normal-mode keyspace: what global bindings
// reserve, what minor modes claim (including encroachments on global keys),
// prefix occlusions, and the exact open available binding budget ("the gap").
type GapReport struct {
	GlobalReserved     []string            `json:"globalReserved"`
	GlobalPrefixes     []string            `json:"globalPrefixes"`
	OpenLower          []string            `json:"openLower"`
	MinorOnlyLower     []string            `json:"minorOnlyLower"`
	OpenUpper          []string            `json:"openUpper"`
	MinorOnlyUpper     []string            `json:"minorOnlyUpper"`
	OpenSymbols        []string            `json:"openSymbols"`
	OpenCtrl           []string            `json:"openCtrl"`
	OpenAlt            []string            `json:"openAlt"`
	OpenFunction       []string            `json:"openFunction"`
	PrefixBudgets      []PrefixBudget      `json:"prefixBudgets"`
	MinorEncroachments []MinorEncroachment `json:"minorEncroachments"`
	PrefixOcclusions   []PrefixOcclusion   `json:"prefixOcclusions"`
}

// PrefixBudget reports saturation and free 2nd-key slots under one chord prefix.
type PrefixBudget struct {
	Prefix     string   `json:"prefix"`
	UsedCount  int      `json:"usedCount"`
	FreeLower  []string `json:"freeLower"`
	FreeUpper  []string `json:"freeUpper"`
	FreeDigits []string `json:"freeDigits"`
}

// MinorEncroachment records a minor-mode binding that shadows a global key or prefix.
type MinorEncroachment struct {
	Mode      string `json:"mode"`
	Key       string `json:"key"`
	Action    string `json:"action"`
	Conflicts string `json:"conflicts"`
}

// PrefixOcclusion records a shorter binding occluded by a longer chord in a co-occurring mode.
type PrefixOcclusion struct {
	ShortKey    string `json:"shortKey"`
	ShortAction string `json:"shortAction"`
	ShortMode   string `json:"shortMode"`
	LongKey     string `json:"longKey"`
	LongAction  string `json:"longAction"`
	LongMode    string `json:"longMode"`
}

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
