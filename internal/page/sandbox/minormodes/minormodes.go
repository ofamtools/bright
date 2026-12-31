// Package minormodes projects all minor.* modes, their composed surfaces, and key overlap
// diagnostics (distinguishing safe ergonomic overlaps across disjoint minor modes from real
// composed-mode clashes) for Binding Sandbox (g ;).
package minormodes

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/o-tui/value"
)

// OverlapKind classifies a key claimed by two or more minor.* modes.
type OverlapKind int

const (
	OverlapNone    OverlapKind = iota
	OverlapSafe                // disjoint minor modes sharing an ergonomic key (r, o, a, x, space, s)
	OverlapGuarded             // shared on a multi-kind surface, kept disjoint by distinct focusedKind/when
	OverlapClash               // simultaneously composed modes claiming same key without disjoint guards
)

// Surface names a group of minor.* modes that appear together on one surface or record.
type Surface struct {
	Name         string
	Modes        []string
	Simultaneous bool   // true when all listed modes can be active on the exact same focused record
	FocusedKind  string // optional owning noun kind when built from NounSchema.Also
}

// Row represents a row in All Minor Modes, Composed Overlaps, or a Per-Mode drill-down.
type Row struct {
	Kind      string // "mode", "overlap", "binding"
	Mode      string
	Key       string
	Scope     string
	Summary   string
	Detail    string
	Composed  string
	Overlap   OverlapKind
	Count     int
	SafeCount int
	Clashes   int
	Bindings  []audit.Binding
}

// Section is one h/l tab inside the Minor Modes & Overlaps view.
type Section struct {
	ID      string
	Label   string
	Mode    string // non-empty for per-mode drill-down sections
	Rows    []Row
	Clashes int
	Safe    int
}

// BuiltinSurfaces lists the multi-mode surfaces where minor modes compose together.
var BuiltinSurfaces = []Surface{
	{Name: "Files", Modes: []string{"minor.dir", "minor.file"}, Simultaneous: false},
	{Name: "Feed / By Pane", Modes: []string{"minor.turn", "minor.pane"}, Simultaneous: false},
	{Name: "Feed Card", Modes: []string{"minor.turn", "minor.card.collapsed"}, Simultaneous: true},
	{Name: "Pipelines", Modes: []string{"minor.pipeline", "minor.step", "minor.lane"}, Simultaneous: false},
	{Name: "Tasks Hub", Modes: []string{"minor.task", "minor.pane", "minor.lane"}, Simultaneous: false},
	{Name: "Today", Modes: []string{"minor.task", "minor.today"}, Simultaneous: true},
}

// Surfaces combines NounSchema.Also simultaneous compositions with BuiltinSurfaces.
func Surfaces(s page.Snapshot) []Surface {
	out := slices.Clone(BuiltinSurfaces)
	if s == nil {
		return out
	}
	schemas := s.Schemas()
	byKind := make(map[string]domain.NounSchema, len(schemas))
	for _, sc := range schemas {
		byKind[sc.Kind] = sc
	}
	for _, sc := range schemas {
		if len(sc.Also) == 0 {
			continue
		}
		seen := map[string]bool{sc.Kind: true}
		kinds := []string{sc.Kind}
		for i := 0; i < len(kinds); i++ {
			for _, also := range byKind[kinds[i]].Also {
				if also = strings.TrimSpace(also); also != "" && !seen[also] {
					seen[also] = true
					kinds = append(kinds, also)
				}
			}
		}
		if len(kinds) < 2 {
			continue
		}
		modes := make([]string, 0, len(kinds))
		for _, k := range kinds {
			modes = append(modes, cmp.Or(strings.TrimSpace(byKind[k].MinorMode), "minor."+k))
		}
		out = append(out, Surface{Name: fmt.Sprintf("Noun %s (also)", sc.Kind), Modes: modes, Simultaneous: true, FocusedKind: sc.Kind})
	}
	return out
}

// BuildSections builds All Minor Modes, Composed Overlaps, and one drill-down section per minor.* mode.
func BuildSections(s page.Snapshot, all []audit.Binding) []Section {
	surfaces := Surfaces(s)
	byMode, byKey := map[string][]audit.Binding{}, map[string][]audit.Binding{}
	modeMeta := map[string]domain.Record{}

	if s != nil {
		for rec := range s.Records("mode") {
			if strings.HasPrefix(rec.ID, "minor.") {
				modeMeta[rec.ID] = rec
				if _, ok := byMode[rec.ID]; !ok {
					byMode[rec.ID] = nil
				}
			}
		}
	}
	for _, b := range all {
		if !strings.HasPrefix(b.Mode, "minor.") {
			continue
		}
		byMode[b.Mode] = append(byMode[b.Mode], b)
		if b.Enabled {
			byKey[b.Key] = append(byKey[b.Key], b)
		}
	}

	overlapByKey := map[string]Row{}
	modeSafe, modeClash := map[string]int{}, map[string]int{}
	for key, bs := range byKey {
		modes := distinctModes(bs)
		if len(modes) < 2 && !sameModeClash(bs) {
			continue
		}
		kind, surfNames := classifyOverlap(bs, surfaces)
		row := Row{
			Kind: "overlap", Key: key, Mode: bs[0].Mode, Overlap: kind, Count: len(modes),
			Bindings: bs, Composed: strings.Join(surfNames, ", "),
			Scope: fmt.Sprintf("%d modes", len(modes)), Summary: formatOverlapSummary(bs),
		}
		switch kind {
		case OverlapClash:
			row.Detail = "REAL CLASH on " + cmp.Or(row.Composed, "same minor mode") + " — rebind or add disjoint when guard"
			for _, m := range modes {
				modeClash[m]++
			}
		case OverlapGuarded:
			row.Detail = "Guarded surface overlap (" + row.Composed + ") · distinct focusedKind keeps keys disjoint"
			for _, m := range modes {
				modeSafe[m]++
			}
		default:
			row.Detail = "Safe ergonomic overlap across disjoint minor modes"
			for _, m := range modes {
				modeSafe[m]++
			}
		}
		overlapByKey[key] = row
	}

	var overlapRows []Row
	totalClashes, totalSafe := 0, 0
	for _, r := range overlapByKey {
		overlapRows = append(overlapRows, r)
		if r.Overlap == OverlapClash {
			totalClashes++
		} else {
			totalSafe++
		}
	}
	slices.SortFunc(overlapRows, func(a, b Row) int {
		if a.Overlap != b.Overlap {
			return cmp.Compare(b.Overlap, a.Overlap)
		}
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Key, b.Key))
	})

	modeNames := make([]string, 0, len(byMode))
	for m := range byMode {
		modeNames = append(modeNames, m)
	}
	slices.Sort(modeNames)

	var modeRows, pageModeRows []Row
	var perModeSecs []Section
	pageClashes, pageSafe := 0, 0
	for _, m := range modeNames {
		bs := byMode[m]
		enabled := enabledBindings(bs)
		keys := distinctKeys(enabled)
		comp := surfacesForMode(m, surfaces)
		ov := OverlapNone
		if modeClash[m] > 0 {
			ov = OverlapClash
		} else if modeSafe[m] > 0 {
			ov = OverlapSafe
		}
		scope := fmt.Sprintf("%d keys", len(enabled))
		if modeClash[m] > 0 {
			scope += fmt.Sprintf(" · %d CLASH", modeClash[m])
		} else if modeSafe[m] > 0 {
			scope += fmt.Sprintf(" · %d safe", modeSafe[m])
		}
		defaultComp := "Standalone (disjoint)"
		if rest, isPage := strings.CutPrefix(m, "minor.page."); isPage {
			if pageID, region, isSub := strings.Cut(rest, "."); isSub {
				defaultComp = "Page " + pageID + " · " + region + " (sub-page)"
			} else {
				defaultComp = "Page " + rest + " (page-scoped)"
			}
		} else if trait, isTrait := strings.CutPrefix(m, "minor.trait."); isTrait {
			defaultComp = "Trait " + trait + " (reusable component)"
		}
		row := Row{
			Kind: "mode", Mode: m, Key: m, Scope: scope,
			Summary:  cmp.Or(strings.Join(keys, ", "), "(no active keys)"),
			Detail:   cmp.Or(strings.TrimSpace(modeMeta[m].StringProp("description")), "Minor mode "+m),
			Composed: cmp.Or(strings.Join(comp, " · "), defaultComp),
			Overlap:  ov, Count: len(enabled), SafeCount: modeSafe[m], Clashes: modeClash[m], Bindings: bs,
		}
		modeRows = append(modeRows, row)
		if strings.HasPrefix(m, "minor.page.") {
			pageModeRows = append(pageModeRows, row)
			pageClashes += modeClash[m]
			pageSafe += modeSafe[m]
		}
		if len(bs) == 0 {
			continue
		}
		sec := Section{ID: "minor:" + m, Label: m, Mode: m, Clashes: modeClash[m], Safe: modeSafe[m]}
		for _, b := range bs {
			ovRow := overlapByKey[b.Key]
			sum := b.Action
			if !b.Enabled {
				sum = "[OFF] " + sum
			}
			if b.When != "" {
				sum += "  when: " + b.When
			}
			sec.Rows = append(sec.Rows, Row{
				Kind: "binding", Mode: b.Mode, Key: b.Key, Scope: cmp.Or(b.When, "minor scope"),
				Summary: sum, Detail: cmp.Or(ovRow.Detail, fmt.Sprintf("%s -> %s", b.Mode, b.Action)),
				Composed: cmp.Or(ovRow.Composed, strings.Join(comp, " · "), defaultComp),
				Overlap:  ovRow.Overlap, Bindings: []audit.Binding{b},
			})
		}
		perModeSecs = append(perModeSecs, sec)
	}

	secs := make([]Section, 0, 3+len(perModeSecs))
	secs = append(secs,
		Section{ID: "minor:all", Label: "All Minor Modes", Rows: modeRows, Clashes: totalClashes, Safe: totalSafe},
		Section{ID: "minor:overlaps", Label: "Composed Overlaps", Rows: overlapRows, Clashes: totalClashes, Safe: totalSafe},
	)
	if len(pageModeRows) > 0 {
		secs = append(secs, Section{ID: "minor:pages", Label: "Page Modes (minor.page.*)", Rows: pageModeRows, Clashes: pageClashes, Safe: pageSafe})
	}
	return append(secs, perModeSecs...)
}

// Filter selects the active Section and filters rows by filter (0=All, 1=Safe, 2=Bound, 3=Clashes) and query.
func Filter(s page.Snapshot, all []audit.Binding, secIdx, filter int, query string) (Section, []Row) {
	secs := BuildSections(s, all)
	if len(secs) == 0 {
		return Section{}, nil
	}
	sec := secs[secIdx%len(secs)]
	var out []Row
	for _, r := range sec.Rows {
		if filter == 1 && r.Overlap != OverlapSafe && r.Overlap != OverlapGuarded ||
			filter == 2 && r.Kind == "mode" && r.Count == 0 ||
			filter == 3 && r.Overlap != OverlapClash {
			continue
		}
		if !audit.MatchesFilter(s, "binding", query, r.Key, r.Mode, r.Scope, r.Summary, r.Composed, r.Detail) {
			continue
		}
		out = append(out, r)
	}
	return sec, out
}

func classifyOverlap(bs []audit.Binding, surfaces []Surface) (OverlapKind, []string) {
	if sameModeClash(bs) {
		return OverlapClash, []string{"same mode"}
	}
	var clashSurfs, guardSurfs []string
	for _, sf := range surfaces {
		var inSurf []audit.Binding
		for _, b := range bs {
			if !slices.Contains(sf.Modes, b.Mode) {
				continue
			}
			if sf.FocusedKind != "" && excludesFocusedKind(b.When, sf.FocusedKind) {
				continue
			}
			inSurf = append(inSurf, b)
		}
		if len(distinctModes(inSurf)) < 2 {
			continue
		}
		if sf.Simultaneous && hasSimultaneousConflict(inSurf) {
			clashSurfs = append(clashSurfs, sf.Name)
		} else {
			guardSurfs = append(guardSurfs, sf.Name)
		}
	}
	if len(clashSurfs) > 0 {
		return OverlapClash, clashSurfs
	}
	if len(guardSurfs) > 0 {
		return OverlapGuarded, guardSurfs
	}
	return OverlapSafe, nil
}

func sameModeClash(bs []audit.Binding) bool {
	for i := 0; i < len(bs); i++ {
		for j := i + 1; j < len(bs); j++ {
			if bs[i].Mode == bs[j].Mode && bs[i].Action != bs[j].Action && bs[i].Priority == bs[j].Priority && !disjointWhen(bs[i].When, bs[j].When) {
				return true
			}
		}
	}
	return false
}

func hasSimultaneousConflict(bs []audit.Binding) bool {
	for i := 0; i < len(bs); i++ {
		for j := i + 1; j < len(bs); j++ {
			if bs[i].Mode != bs[j].Mode && bs[i].Action != bs[j].Action && !disjointWhen(bs[i].When, bs[j].When) {
				return true
			}
		}
	}
	return false
}

func excludesFocusedKind(when, kind string) bool {
	if when == "" || kind == "" || strings.Contains(when, "||") {
		return false
	}
	wantNot := "focusedKind!=" + kind
	for _, clause := range splitClauses(when) {
		if clause == wantNot {
			return true
		}
	}
	return false
}

func disjointWhen(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if strings.Contains(a, "||") || strings.Contains(b, "||") {
		return false
	}
	clausesA := splitClauses(a)
	clausesB := splitClauses(b)
	for _, ca := range clausesA {
		for _, cb := range clausesB {
			if clausesContradict(ca, cb) {
				return true
			}
		}
	}
	return false
}

func splitClauses(expr string) []string {
	parts := strings.Split(expr, "&&")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func clausesContradict(a, b string) bool {
	if a == "!"+b || b == "!"+a {
		return true
	}
	if ka, va, oka := strings.Cut(a, "=="); oka {
		if kb, vb, okb := strings.Cut(b, "=="); okb && ka == kb && va != vb {
			return true
		}
		if kb, vb, okb := strings.Cut(b, "!="); okb && ka == kb && va == vb {
			return true
		}
	}
	if ka, va, oka := strings.Cut(a, "!="); oka {
		if kb, vb, okb := strings.Cut(b, "=="); okb && ka == kb && va == vb {
			return true
		}
	}
	return false
}

func distinctModes(bs []audit.Binding) []string {
	var out []string
	for _, b := range bs {
		if !slices.Contains(out, b.Mode) {
			out = append(out, b.Mode)
		}
	}
	slices.Sort(out)
	return out
}

func distinctKeys(bs []audit.Binding) []string {
	var out []string
	for _, b := range bs {
		if !slices.Contains(out, b.Key) {
			out = append(out, b.Key)
		}
	}
	return out
}

func enabledBindings(bs []audit.Binding) []audit.Binding {
	var out []audit.Binding
	for _, b := range bs {
		if b.Enabled {
			out = append(out, b)
		}
	}
	return out
}

func surfacesForMode(mode string, surfaces []Surface) []string {
	var out []string
	for _, sf := range surfaces {
		if slices.Contains(sf.Modes, mode) {
			out = append(out, fmt.Sprintf("%s (%s)", sf.Name, strings.Join(sf.Modes, "+")))
		}
	}
	return out
}

func formatOverlapSummary(bs []audit.Binding) string {
	parts := make([]string, 0, len(bs))
	for _, b := range bs {
		parts = append(parts, strings.TrimPrefix(b.Mode, "minor.")+":"+b.Action)
	}
	return strings.Join(parts, " | ")
}

// LineValues renders one Row into declarative row fields.
func LineValues(r Row) []value.Field {
	st, tone, bTone := "MODE", "amber", "dim"
	isPage := strings.HasPrefix(r.Mode, "minor.page.")
	isTrait := strings.HasPrefix(r.Mode, "minor.trait.")
	if r.Kind == "mode" && isPage {
		st, tone = "PAGE", "cyan"
	} else if r.Kind == "mode" && isTrait {
		st, tone = "TRAIT", "violet"
	}
	switch r.Overlap {
	case OverlapClash:
		st, tone, bTone = "⚠ CLASH", "rose", "rose"
	case OverlapGuarded:
		st, tone, bTone = "✓ GUARD", "cyan", "cyan"
	case OverlapSafe:
		st, tone, bTone = "✓ SAFE", "emerald", "emerald"
		if r.Kind == "mode" && isPage {
			st, tone = "PAGE ✓", "cyan"
		}
	default:
		if r.Kind == "binding" {
			st, tone = "BOUND", "muted"
			if len(r.Bindings) > 0 && !r.Bindings[0].Enabled {
				st, tone, bTone = "OFF", "rose", "rose"
			}
		}
	}
	return []value.Field{
		declarative.Flag("latest", false),
		declarative.Toned("time", st, tone),
		declarative.Toned("key", r.Key, tone),
		declarative.Toned("hex", r.Scope, "dim"),
		declarative.Toned("binding", r.Summary, bTone),
	}
}

// HeaderValues renders the top bar and inspector fields for Minor Modes & Overlaps view.
func HeaderValues(s page.Snapshot, sec Section, row Row, ok bool, query string) []value.Field {
	count := fmt.Sprintf("%d rows · %d safe · %d clash", len(sec.Rows), sec.Safe, sec.Clashes)
	if q := strings.TrimSpace(query); q != "" {
		count += " · /" + q
	}
	sk := func(cmd, fb string) string { return page.CommandKey(s, "sandbox", cmd, 0, fb) }
	hint := page.JoinHints(
		page.Hint("section", sk("group_prev", "h"), sk("group_next", "l")),
		page.Hint("filter", sk("filter_cycle", "f")),
		page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
		page.Hint("bind", sk("bind", "enter"), sk("rebind", "b")),
		page.Hint("unbind", sk("clear", "x")),
		page.Hint("reset", sk("reset", "R")),
		page.Hint("view", page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab")),
	)
	out := []value.Field{
		declarative.Flag("capturing", false), declarative.Flag("escPending", false),
		declarative.Text("modeBadge", fmt.Sprintf(" λ MINOR · %s ", sec.Label)),
		declarative.Text("countLabel", count),
		declarative.Text("hint", hint),
		declarative.Text("inspTitle", fmt.Sprintf(" Minor Modes & Composed Overlaps · %s ", sec.Label)),
		declarative.Text("col0", "STATUS"), declarative.Text("col1", "MODE / KEY"),
		declarative.Text("col2", "SCOPE"), declarative.Text("col3", "BINDINGS / OVERLAPS"),
		declarative.Text("inspLbl0", "Target"), declarative.Text("inspLbl1", "Overlap"),
		declarative.Text("inspLbl2", "Composed"), declarative.Text("inspLbl3", "Bindings"),
		declarative.Flag("showBindCol", true),
	}
	if !ok {
		return out
	}
	tone := "emerald"
	if row.Overlap == OverlapClash {
		tone = "rose"
	} else if row.Overlap == OverlapGuarded {
		tone = "cyan"
	}
	out = append(out,
		declarative.Text("inspKey", row.Key), declarative.Flag("hasTs", false),
		declarative.Toned("inspRaw", row.Detail, tone),
		declarative.Toned("inspDetails", cmp.Or(row.Composed, "Disjoint minor mode"), "dim"),
	)
	for i := 0; i < len(row.Bindings) && i < 5; i++ {
		b := row.Bindings[i]
		st, bTone := "[ON] ", "emerald"
		if !b.Enabled {
			st, bTone = "[OFF] ", "rose"
		}
		line := fmt.Sprintf("%s%s  %s -> %s", st, b.Mode, b.Key, b.Action)
		if b.When != "" {
			line += "  when: " + b.When
		}
		out = append(out, declarative.Flag(fmt.Sprintf("hasB%d", i), true), declarative.Toned(fmt.Sprintf("bind%d", i), line, bTone))
	}
	if len(row.Bindings) == 0 {
		out = append(out,
			declarative.Flag("hasB0", true),
			declarative.Toned("bind0", "No active bindings in this minor mode · press i to capture or b to bind", "muted"),
		)
	}
	return out
}
