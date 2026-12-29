// Package basekeys builds the pure Base Bindings by Modifier view (zero minor.* modes),
// organizing normal + global bindings and free/unclaimed single-key slots by modifier bucket.
package basekeys

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/o-tui/value"
)

// Row is one key slot in the pure base keymap (normal + global, zero minor.* modes).
type Row struct {
	Key        string
	Bucket     string // Unmod, Shift, ctrl+, alt+, Chord
	Prefix     string // non-empty for multi-token chords (e.g. "g", "F", "y", "t")
	Free       bool
	Custom     bool
	Disabled   bool
	Clashed    bool
	VTAlias    bool
	Matches    []audit.Binding // enabled base bindings for Key
	AllMatches []audit.Binding // enabled + disabled base bindings for Key
	Summary    string
}

// Bucket groups Rows by modifier family.
type Bucket struct {
	ID      string
	Label   string
	Rows    []Row
	Claimed int
	Free    int
	Custom  int
	Clashes int
}

var vtAliases = map[string]bool{"ctrl+c": true, "ctrl+h": true, "ctrl+j": true, "ctrl+m": true}

// IsBaseMode reports whether mode belongs to the pure base keymap (normal or global, zero minor.*).
func IsBaseMode(mode string) bool {
	m := strings.TrimSpace(mode)
	return m == "" || m == "normal" || m == "global"
}

// BaseBindings strips all minor.* and non-base modes, returning normal + global bindings only.
func BaseBindings(all []audit.Binding) []audit.Binding {
	var out []audit.Binding
	for _, b := range all {
		if IsBaseMode(b.Mode) {
			out = append(out, b)
		}
	}
	return out
}

// BuildBuckets constructs the modifier-organized pure base keymap (0 minor.* modes),
// exposing both claimed bindings and free/unclaimed key slots.
func BuildBuckets(all []audit.Binding) []Bucket {
	base := BaseBindings(all)
	activeByKey, allByKey, subCount := map[string][]audit.Binding{}, map[string][]audit.Binding{}, map[string]int{}
	for _, b := range base {
		allByKey[b.Key] = append(allByKey[b.Key], b)
		if !b.Enabled {
			continue
		}
		activeByKey[b.Key] = append(activeByKey[b.Key], b)
		toks := strings.Fields(b.Key)
		for i := 1; i < len(toks); i++ {
			subCount[strings.Join(toks[:i], " ")]++
		}
	}

	makeRow := func(key, bucket string) Row {
		ms, allMs, subs := activeByKey[key], allByKey[key], subCount[key]
		row := Row{Key: key, Bucket: bucket, Matches: ms, AllMatches: allMs, VTAlias: vtAliases[key]}
		if toks := strings.Fields(key); len(toks) > 1 {
			row.Prefix = toks[0]
		}
		for _, b := range allMs {
			if !b.Builtin || strings.HasPrefix(b.ID, "sandbox.") {
				row.Custom = true
			}
			if !b.Enabled {
				row.Disabled = true
			}
		}
		if len(ms) == 0 && subs == 0 {
			row.Free = true
			switch {
			case row.Disabled:
				row.Summary = "DISABLED · enter/b bind · R reset"
			case row.VTAlias:
				row.Summary = "FREE (VT alias) · enter/b bind"
			default:
				row.Summary = "FREE · enter/b to bind"
			}
			return row
		}
		if len(ms) == 0 {
			row.Summary = fmt.Sprintf("prefix -> %d chord(s)", subs)
			return row
		}
		win := ms[0]
		row.Summary = fmt.Sprintf("%s -> %s", win.Mode, win.Action)
		if win.When != "" {
			row.Summary += " [" + win.When + "]"
		}
		if len(ms) > 1 {
			for _, other := range ms[1:] {
				if other.Action != win.Action && other.When == win.When && other.Mode == win.Mode && other.Priority == win.Priority {
					row.Clashed = true
					row.Summary = fmt.Sprintf("CLASH: %s | %s", win.Action, other.Action)
					break
				}
			}
			if !row.Clashed {
				row.Summary += fmt.Sprintf(" (+%d)", len(ms)-1)
			}
		}
		return row
	}

	unmodKeys := make([]string, 0, len(audit.LowerKeys)+len(audit.DigitKeys)+len(audit.SymbolKeys)+len(audit.FnKeys))
	unmodKeys = append(append(append(append(unmodKeys, audit.LowerKeys...), audit.DigitKeys...), audit.SymbolKeys...), audit.FnKeys...)
	ctrlList := append(slices.Clone(audit.CtrlKeys), extraBoundKeys(base, "ctrl+", audit.CtrlKeys)...)
	altList := append(slices.Clone(audit.AltKeys), extraBoundKeys(base, "alt+", audit.AltKeys)...)

	var chordKeys []string
	seenChord := map[string]bool{}
	for _, b := range base {
		if strings.Contains(b.Key, " ") && !seenChord[b.Key] {
			seenChord[b.Key] = true
			chordKeys = append(chordKeys, b.Key)
		}
	}
	slices.SortFunc(chordKeys, compareChordKeys)

	build := func(id, label, bucket string, keys []string) Bucket {
		bk := Bucket{ID: id, Label: label, Rows: make([]Row, 0, len(keys))}
		for _, k := range keys {
			r := makeRow(k, bucket)
			bk.Rows = append(bk.Rows, r)
			if r.Free {
				bk.Free++
			} else {
				bk.Claimed++
			}
			if r.Custom {
				bk.Custom++
			}
			if r.Clashed {
				bk.Clashes++
			}
		}
		return bk
	}

	bUnmod := build("base:unmod", "Unmodified", "Unmod", unmodKeys)
	bShift := build("base:shift", "Shift / UPPER", "Shift", audit.UpperKeys)
	bCtrl := build("base:ctrl", "ctrl+ Modifiers", "ctrl+", ctrlList)
	bAlt := build("base:alt", "alt+ Modifiers", "alt+", altList)
	bChord := build("base:chords", "Chords (g/F/y/t/…)", "Chord", chordKeys)

	allBucket := Bucket{ID: "base:all", Label: "All Base (0 minor)"}
	for _, part := range []Bucket{bUnmod, bShift, bCtrl, bAlt, bChord} {
		allBucket.Rows = append(allBucket.Rows, part.Rows...)
		allBucket.Claimed += part.Claimed
		allBucket.Free += part.Free
		allBucket.Custom += part.Custom
		allBucket.Clashes += part.Clashes
	}
	return []Bucket{allBucket, bUnmod, bShift, bCtrl, bAlt, bChord}
}

func extraBoundKeys(base []audit.Binding, prefix string, known []string) []string {
	seen := map[string]bool{}
	for _, k := range known {
		seen[k] = true
	}
	var extra []string
	for _, b := range base {
		if !strings.Contains(b.Key, " ") && strings.HasPrefix(b.Key, prefix) && !seen[b.Key] {
			seen[b.Key] = true
			extra = append(extra, b.Key)
		}
	}
	slices.Sort(extra)
	return extra
}

func compareChordKeys(a, b string) int {
	pa, pb := strings.Fields(a)[0], strings.Fields(b)[0]
	order := map[string]int{"g": 0, "F": 1, "y": 2, "t": 3, "z": 4, "ctrl+w": 5, "ctrl+a": 6, "ctrl+x": 7}
	oa, oka := order[pa]
	ob, okb := order[pb]
	if oka != okb {
		if oka {
			return -1
		}
		return 1
	}
	if oka && oa != ob {
		return cmp.Compare(oa, ob)
	}
	return cmp.Or(cmp.Compare(pa, pb), cmp.Compare(a, b))
}

// Filter selects the active Bucket and filters rows by filter (0=All, 1=Free, 2=Claimed, 3=Custom/Issues) and query.
func Filter(s page.Snapshot, all []audit.Binding, bucketIdx, filter int, query string) (Bucket, []Row) {
	buckets := BuildBuckets(all)
	if len(buckets) == 0 {
		return Bucket{}, nil
	}
	bk := buckets[bucketIdx%len(buckets)]
	var out []Row
	for _, r := range bk.Rows {
		if filter == 1 && !r.Free || filter == 2 && r.Free || filter == 3 && !r.Custom && !r.Disabled && !r.Clashed {
			continue
		}
		if !audit.MatchesFilter(s, "binding", query, r.Key, r.Bucket, r.Prefix, r.Summary) {
			continue
		}
		out = append(out, r)
	}
	return bk, out
}

// FreeKeyPills formats a compact pill preview of unclaimed keys in bk.
func FreeKeyPills(bk Bucket, limit int) string {
	var pills []string
	for _, r := range bk.Rows {
		if !r.Free || r.VTAlias {
			continue
		}
		if len(pills) < limit {
			pills = append(pills, "["+r.Key+"]")
		}
	}
	if len(pills) == 0 {
		return "none free in this bucket"
	}
	out := strings.Join(pills, " ")
	if bk.Free > len(pills) {
		out += fmt.Sprintf(" +%d more", bk.Free-len(pills))
	}
	return out
}

// LineValues renders one Row into declarative row fields.
func LineValues(r Row) []value.Field {
	st, tone, bTone := "USED", "muted", "dim"
	switch {
	case r.Clashed:
		st, tone, bTone = "CLASH", "rose", "rose"
	case r.Free && r.Disabled:
		st, tone, bTone = "OFF", "amber", "amber"
	case r.Free:
		st, tone, bTone = "✦ FREE", "emerald", "emerald"
	case r.Custom:
		st, tone, bTone = "CUSTOM", "cyan", "cyan"
	}
	bucket := r.Bucket
	if r.Prefix != "" {
		bucket = r.Prefix + " …"
	}
	return []value.Field{
		declarative.Flag("latest", false),
		declarative.Toned("time", st, tone),
		declarative.Toned("key", r.Key, tone),
		declarative.Toned("hex", bucket, "dim"),
		declarative.Toned("binding", r.Summary, bTone),
	}
}

// HeaderValues renders the top bar and inspector fields for Base Bindings by Modifier view.
func HeaderValues(bk Bucket, row Row, ok bool, query string) []value.Field {
	count := fmt.Sprintf("%d used · %d free · 0 minor", bk.Claimed, bk.Free)
	if q := strings.TrimSpace(query); q != "" {
		count += " · /" + q
	}
	out := []value.Field{
		declarative.Flag("capturing", false), declarative.Flag("escPending", false),
		declarative.Text("modeBadge", fmt.Sprintf(" ⌘ BASE · %s ", bk.Label)),
		declarative.Text("countLabel", count),
		declarative.Text("hint", "h/l modifier · f filter · / search · enter/b bind · x unbind · R reset · tab view"),
		declarative.Text("inspTitle", fmt.Sprintf(" Base Keymap (Zero Minor Modes) · %s ", bk.Label)),
		declarative.Text("col0", "STATUS"), declarative.Text("col1", "KEY"),
		declarative.Text("col2", "MODIFIER"), declarative.Text("col3", "BASE BINDING"),
		declarative.Text("inspLbl0", "Key"), declarative.Text("inspLbl1", "Modifier"),
		declarative.Text("inspLbl2", "Free Pool"), declarative.Text("inspLbl3", "Bindings"),
		declarative.Flag("showBindCol", true),
	}
	if !ok {
		return out
	}
	stateText, stateTone := "Claimed in base keymap", "cyan"
	switch {
	case row.Clashed:
		stateText, stateTone = "CLASH in base keymap", "rose"
	case row.Free:
		stateText, stateTone = "UNCLAIMED (free single-key budget)", "emerald"
	case row.Custom:
		stateText, stateTone = "CUSTOM override · press R to reset", "amber"
	}
	out = append(out,
		declarative.Text("inspKey", row.Key), declarative.Flag("hasTs", false),
		declarative.Toned("inspRaw", fmt.Sprintf("%s · %s", row.Bucket, stateText), stateTone),
		declarative.Toned("inspDetails", "Free pills: "+FreeKeyPills(bk, 12), "emerald"),
	)
	if len(row.AllMatches) == 0 {
		return append(out,
			declarative.Flag("hasB0", true),
			declarative.Toned("bind0", "✦ FREE base slot (0 minor modes) — press Enter or b to bind", "emerald"),
		)
	}
	for i := 0; i < len(row.AllMatches) && i < 5; i++ {
		b := row.AllMatches[i]
		tag, tone := "[ON] ", "emerald"
		if !b.Enabled {
			tag, tone = "[OFF] ", "rose"
		}
		origin := "builtin"
		if !b.Builtin || strings.HasPrefix(b.ID, "sandbox.") {
			origin = "custom"
		}
		line := fmt.Sprintf("%s%s -> %s (%s)", tag, b.Mode, b.Action, origin)
		if b.When != "" {
			line += "  when: " + b.When
		}
		out = append(out, declarative.Flag(fmt.Sprintf("hasB%d", i), true), declarative.Toned(fmt.Sprintf("bind%d", i), line, tone))
	}
	return out
}
