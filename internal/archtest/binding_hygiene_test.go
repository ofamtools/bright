package archtest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

// TestCanonicalBindingKeyNames ensures every key token registered in the catalog
// and default bindings is parseable by keymap.ParseKey and matches its canonical
// decoded token (catching dead keys like "shift+tab" or unsupported function keys).
func TestCanonicalBindingKeyNames(t *testing.T) {
	cat := catalog.NewDefault()
	res := keymap.NewResolver(cat, nil)
	for _, b := range res.AllBindings() {
		for _, tok := range strings.Fields(b.Key) {
			k, err := keymap.ParseKey(tok)
			if err != nil {
				t.Errorf("binding %s (%s) has unparseable key token %q: %v", b.ID, b.Action, tok, err)
				continue
			}
			if k.Name != tok {
				t.Errorf("binding %s (%s) uses non-canonical key token %q (canonical: %q)", b.ID, b.Action, tok, k.Name)
			}
		}
	}
}

// TestNoNewPrefixOcclusions prevents introducing new chord prefix collisions where
// a shorter binding is a strict token prefix of a longer binding in a co-occurring mode.
// The gap report compares modes only, so each pair is checked against the `when` guards too:
// two keys that no state of the app offers together (keymap.CanMeet) do not occlude.
func TestNoNewPrefixOcclusions(t *testing.T) {
	cat := catalog.NewDefault()
	res := keymap.NewResolver(cat, nil)
	all := res.AllBindings()
	report := keymap.AnalyzeGaps(all)
	canMeet := func(occ keymap.PrefixOcclusion) bool {
		for _, short := range all {
			if short.Key != occ.ShortKey || short.Mode != occ.ShortMode {
				continue
			}
			for _, long := range all {
				if long.Key == occ.LongKey && long.Mode == occ.LongMode && keymap.CanMeet(short, long) {
					return true
				}
			}
		}
		return false
	}

	// Pre-existing documented prefix occlusions awaiting explicit owner approval to move.
	known := map[string]bool{
		"g h -> g h a": true,
		"g h -> g h d": true,
		"g h -> g h l": true,
		"g h -> g h o": true,
		"g h -> g h p": true,
		"g h -> g h t": true,
	}
	for _, occ := range report.PrefixOcclusions {
		sig := occ.ShortKey + " -> " + occ.LongKey
		if !known[sig] && canMeet(occ) {
			t.Errorf("NEW PREFIX OCCLUSION: %q (%s in %s) is occluded by %q (%s in %s)",
				occ.ShortKey, occ.ShortAction, occ.ShortMode, occ.LongKey, occ.LongAction, occ.LongMode)
		}
	}
}

// TestSeededNounMinorModesExist verifies that every MinorMode declared by a seeded
// NounSchema has a corresponding seeded `mode` record so it can activate at runtime.
func TestSeededNounMinorModesExist(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	nouns, err := st.List(ctx, domain.Query{Kind: "noun"})
	if err != nil {
		t.Fatalf("list nouns: %v", err)
	}
	modes, err := st.List(ctx, domain.Query{Kind: "mode"})
	if err != nil {
		t.Fatalf("list modes: %v", err)
	}
	modeSet := map[string]bool{}
	for _, m := range modes {
		modeSet[m.ID] = true
	}
	for _, n := range nouns {
		mm := strings.TrimSpace(n.StringProp("minorMode"))
		if mm != "" && !modeSet[mm] {
			t.Errorf("noun %q declares minorMode %q, which is not seeded as a mode record", n.ID, mm)
		}
	}
}

type composedModeGroup struct {
	name  string
	modes []string
	facts domain.Facts
}

// composedMinorModeClashes finds keys claimed by two different actions on the same
// ContextChain ring across minor modes active simultaneously under group.facts.
func composedMinorModeClashes(bindings []keymap.Binding, groups []composedModeGroup) []string {
	var clashes []string
	for _, g := range groups {
		seen := map[string][]keymap.Binding{}
		for _, b := range bindings {
			if !slices.Contains(g.modes, b.Mode) || !keymap.EvalWhen(b.When, g.facts) {
				continue
			}
			for _, prev := range seen[b.Key] {
				if prev.Mode != b.Mode && prev.Action != b.Action && !keymap.ShadowsCleanly(prev, b) {
					clashes = append(clashes, fmt.Sprintf("%s: key %q collides between %s (%s) and %s (%s)",
						g.name, b.Key, prev.Mode, prev.Action, b.Mode, b.Action))
				}
			}
			seen[b.Key] = append(seen[b.Key], b)
		}
	}
	return clashes
}

// TestComposedMinorModeOverlapHygiene ensures minor modes that compose simultaneously on the
// same surface or record (via NounSchema.Also or page/overlay minor modes) do not collide on
// the same key without disjoint when/kind guards, while explicitly permitting ergonomic
// overlaps across disjoint minor modes (such as r, o, a, x, space, s).
func TestComposedMinorModeOverlapHygiene(t *testing.T) {
	st := seededStore(t)
	schemas := seededSchemas(t, st)
	byKind := make(map[string]domain.NounSchema, len(schemas))
	for _, sc := range schemas {
		byKind[sc.Kind] = sc
	}

	var groups []composedModeGroup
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
			mm := strings.TrimSpace(byKind[k].MinorMode)
			if mm == "" {
				mm = "minor." + k
			}
			modes = append(modes, mm)
		}
		groups = append(groups, composedModeGroup{
			name:  "composed noun " + sc.Kind,
			modes: modes,
			facts: domain.Facts{Page: "data", MajorMode: "normal", MinorModes: modes, FocusedKind: sc.Kind, HasFocus: true},
		})
	}
	groups = append(groups,
		composedModeGroup{
			name:  "feed collapsed card",
			modes: []string{"minor.turn", "minor.card.collapsed"},
			facts: domain.Facts{Page: "feed", MajorMode: "normal", MinorModes: []string{"minor.turn", "minor.card.collapsed"}, FocusedKind: "turn", HasFocus: true},
		},
		composedModeGroup{
			name:  "today page with task",
			modes: []string{"minor.task", "minor.today"},
			facts: domain.Facts{Page: "today", MajorMode: "normal", MinorModes: []string{"minor.task", "minor.today"}, FocusedKind: "task", HasFocus: true},
		},
	)

	all := keymap.NewResolver(catalog.NewDefault(), nil).AllBindings()
	for _, clash := range composedMinorModeClashes(all, groups) {
		t.Errorf("COMPOSED MINOR MODE CLASH: %s", clash)
	}

	// Prove ergonomic overlaps across disjoint minor modes stay permitted while an unguarded
	// simultaneous composed-mode collision is rejected.
	synthetic := []keymap.Binding{
		{Key: "r", Mode: "minor.task", Action: "task.run"},
		{Key: "r", Mode: "minor.pr", Action: "pr.review"},
		{Key: "o", Mode: "minor.file", Action: "file.open"},
		{Key: "o", Mode: "minor.image", Action: "image.open"},
	}
	got := composedMinorModeClashes(synthetic, []composedModeGroup{{
		name:  "composed noun image",
		modes: []string{"minor.image", "minor.file"},
		facts: domain.Facts{Page: "files", MajorMode: "normal", MinorModes: []string{"minor.image", "minor.file"}, FocusedKind: "image", HasFocus: true},
	}})
	if len(got) != 1 || !strings.Contains(got[0], `key "o"`) {
		t.Fatalf("expected exactly 1 clash on key 'o' (and 0 on disjoint 'r'), got %v", got)
	}
}

// TestSeededPageMinorModesExist verifies every canonical pageID in internal/app has a
// corresponding seeded `mode` record `minor.page.<pageId>` with `when: "page==<pageId>"`.
func TestSeededPageMinorModesExist(t *testing.T) {
	st := seededStore(t)
	modes, err := st.List(context.Background(), domain.Query{Kind: "mode"})
	if err != nil {
		t.Fatalf("list modes: %v", err)
	}
	byID := make(map[string]domain.Record, len(modes))
	for _, m := range modes {
		byID[m.ID] = m
	}
	seen := map[string]bool{}
	for name, pageID := range appIDs(t, "pageID") {
		if pageID == "" || seen[pageID] {
			continue
		}
		seen[pageID] = true
		modeID := "minor.page." + pageID
		m, ok := byID[modeID]
		if !ok {
			t.Errorf("pageID %s (%q) is missing seeded mode record %q", name, pageID, modeID)
			continue
		}
		if got := strings.TrimSpace(m.StringProp("when")); got != "page=="+pageID {
			t.Errorf("mode %q has when=%q, want %q", modeID, got, "page=="+pageID)
		}
		if !m.BoolProp("enabled") {
			t.Errorf("mode %q must default to enabled=true", modeID)
		}
	}
}

var motionKeyTokens = map[string]bool{
	"h": true, "j": true, "k": true, "l": true,
	"left": true, "right": true, "up": true, "down": true,
	"g g": true, "gg": true, "G": true,
	"ctrl+d": true, "ctrl+u": true, "pgup": true, "pgdn": true,
	"{": true, "}": true,
}

// isMajorModeSwitchAction reports whether action switches the user out of normal mode
// (e.g. normal -> terminal, normal -> insert, normal -> live, or copy mode).
func isMajorModeSwitchAction(action string) bool {
	a := strings.ToLower(strings.TrimSpace(action))
	if a == "" {
		return false
	}
	switch a {
	case "pane.attach", "pane.copy_mode", "task.hub_compose", "dictation.open":
		return true
	}
	_, verb, hasDot := strings.Cut(a, ".")
	if !hasDot {
		verb = a
	}
	for _, tok := range strings.FieldsFunc(verb, func(r rune) bool { return r == '_' || r == '.' }) {
		switch tok {
		case "attach", "terminal", "insert", "edit", "compose", "reply", "dictate":
			return true
		}
	}
	return false
}

func motionMajorModeViolations(bindings []keymap.Binding) []string {
	var out []string
	for _, b := range bindings {
		mode := strings.TrimSpace(b.Mode)
		if mode != "" && mode != "normal" && mode != "global" && !strings.HasPrefix(mode, "minor.") {
			continue
		}
		if !motionKeyTokens[b.Key] {
			continue
		}
		if isMajorModeSwitchAction(b.Action) {
			out = append(out, fmt.Sprintf("%s (%s) binds motion key %q to major-mode-switching action %q", b.ID, mode, b.Key, b.Action))
		}
	}
	return out
}

// TestMotionKeysNeverSwitchMajorMode enforces the owner rule: no motion key
// (h/j/k/l, arrows, gg/G, ctrl+d/ctrl+u, pgup/pgdn, {/}) in normal or any minor.*
// mode may ever bind to an action that switches major mode (e.g. attach/terminal/insert/edit).
func TestMotionKeysNeverSwitchMajorMode(t *testing.T) {
	all := keymap.NewResolver(catalog.NewDefault(), nil).AllBindings()
	for _, v := range motionMajorModeViolations(all) {
		t.Errorf("MOTION KEY MAJOR-MODE VIOLATION: %s", v)
	}

	// Self-check: ensure synthetic violations in normal and minor.page.* are caught.
	bad := []keymap.Binding{
		{ID: "bad.attach", Key: "l", Mode: "minor.page.by_pane", Action: "pane.attach"},
		{ID: "bad.edit", Key: "h", Mode: "normal", Action: "record.edit"},
		{ID: "good.fold", Key: "l", Mode: "minor.page.tasks", Action: "task.fold"},
	}
	if got := motionMajorModeViolations(bad); len(got) != 2 {
		t.Fatalf("expected 2 synthetic motion-key violations, got %v", got)
	}
}
