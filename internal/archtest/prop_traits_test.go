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
)

type propContractUse struct {
	kind       string
	propType   domain.PropertyType
	targetKind string
}

// propContractViolations checks that every property name bound by a `hasProp:<name>`
// guard on any mode has one uniform PropertyType (and TargetKind when type == "ref")
// across every NounSchema that declares it.
func propContractViolations(modes []domain.Record, schemas []domain.NounSchema) []string {
	propModes := map[string][]string{}
	for _, m := range modes {
		when := m.StringProp("when")
		for _, tok := range strings.FieldsFunc(when, func(r rune) bool {
			return r == ' ' || r == '\t' || r == '&' || r == '|' || r == '!' || r == '(' || r == ')'
		}) {
			if prop, ok := strings.CutPrefix(tok, "hasProp:"); ok && prop != "" {
				if !slices.Contains(propModes[prop], m.ID) {
					propModes[prop] = append(propModes[prop], m.ID)
				}
			}
		}
	}
	if len(propModes) == 0 {
		return []string{"no seeded modes use hasProp:<name> — gate would be vacuous"}
	}

	props := make([]string, 0, len(propModes))
	for p := range propModes {
		props = append(props, p)
	}
	slices.Sort(props)

	var violations []string
	for _, prop := range props {
		var uses []propContractUse
		for _, sc := range schemas {
			if ps, ok := sc.PropertySpec(prop); ok {
				tk := ""
				if ps.Type == domain.PropRef {
					tk = strings.TrimSpace(ps.TargetKind)
				}
				uses = append(uses, propContractUse{
					kind:       sc.Kind,
					propType:   ps.Type,
					targetKind: tk,
				})
			}
		}
		if len(uses) == 0 {
			violations = append(violations, fmt.Sprintf("hasProp:%s (used by %v) is not declared on any seeded noun schema", prop, propModes[prop]))
			continue
		}
		first := uses[0]
		for _, u := range uses[1:] {
			if u.propType != first.propType || (first.propType == domain.PropRef && u.targetKind != first.targetKind) {
				var summary []string
				for _, x := range uses {
					sig := string(x.propType)
					if x.propType == domain.PropRef {
						sig += "(" + x.targetKind + ")"
					}
					summary = append(summary, x.kind+"="+sig)
				}
				violations = append(violations, fmt.Sprintf("prop %q (trait modes %v) drifted across nouns: %s",
					prop, propModes[prop], strings.Join(summary, ", ")))
				break
			}
		}
	}
	return violations
}

// TestPropTraitContractsSetInStone permanently encodes the owner's law:
// once a property name is bound to a prop-contract trait (`hasProp:<name>`), its
// purpose is set in stone — every noun declaring that property must agree on its
// exact PropertyType (and TargetKind when type == "ref").
func TestPropTraitContractsSetInStone(t *testing.T) {
	st := seededStore(t)
	modes, err := st.List(context.Background(), domain.Query{Kind: "mode"})
	if err != nil {
		t.Fatalf("list modes: %v", err)
	}
	schemas := seededSchemas(t, st)
	for _, v := range propContractViolations(modes, schemas) {
		t.Errorf("PROP-TRAIT CONTRACT DRIFT: %s", v)
	}

	// Self-check: verify the gate catches both PropertyType drift and ref TargetKind drift.
	synthModes := []domain.Record{
		{Kind: "mode", ID: "minor.cwd", Props: map[string]any{"when": "hasProp:cwd"}},
		{Kind: "mode", ID: "minor.pane_ref", Props: map[string]any{"when": "hasProp:paneId"}},
	}
	badSchemas := []domain.NounSchema{
		{Kind: "task", Properties: []domain.PropertySpec{
			{Name: "cwd", Type: domain.PropDir},
			{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
		}},
		{Kind: "rogue", Properties: []domain.PropertySpec{
			{Name: "cwd", Type: domain.PropString},
			{Name: "paneId", Type: domain.PropRef, TargetKind: "task"},
		}},
	}
	got := propContractViolations(synthModes, badSchemas)
	if len(got) != 2 {
		t.Fatalf("expected 2 synthetic prop-contract drift violations, got %v", got)
	}
}

// TestPropTraitModesNeverClashSimultaneously verifies that for every seeded noun,
// all prop-contract modes that can activate simultaneously on a record of that noun
// (together with the noun's own minor mode) never collide on the same key.
func TestPropTraitModesNeverClashSimultaneously(t *testing.T) {
	st := seededStore(t)
	modes, err := st.List(context.Background(), domain.Query{Kind: "mode"})
	if err != nil {
		t.Fatalf("list modes: %v", err)
	}
	schemas := seededSchemas(t, st)
	bindings := keymap.NewResolver(catalog.NewDefault(), nil).AllBindings()

	for _, sc := range schemas {
		props := make([]string, 0, len(sc.Properties))
		typeSet := map[string]bool{}
		var propTypes []string
		for _, ps := range sc.Properties {
			props = append(props, ps.Name)
			if pt := string(ps.Type); pt != "" && !typeSet[pt] {
				typeSet[pt] = true
				propTypes = append(propTypes, pt)
			}
			if ps.ListOf == domain.ListOfFolders && !typeSet[string(domain.PropDir)] {
				typeSet[string(domain.PropDir)] = true
				propTypes = append(propTypes, string(domain.PropDir))
			}
		}
		facts := domain.Facts{
			Page:             "data",
			MajorMode:        "normal",
			FocusedKind:      sc.Kind,
			FocusedProps:     props,
			FocusedPropTypes: propTypes,
			HasFocus:         true,
		}
		activeModes := []string{}
		if mm := strings.TrimSpace(sc.MinorMode); mm != "" {
			activeModes = append(activeModes, mm)
		}
		for _, m := range modes {
			if !m.BoolProp("enabled") || strings.TrimSpace(m.StringProp("targetKind")) != "" {
				continue
			}
			when := strings.TrimSpace(m.StringProp("when"))
			if when == "" || (!strings.Contains(when, "hasProp:") && !strings.Contains(when, "hasPropType:")) {
				continue
			}
			if keymap.EvalWhen(when, facts) && !slices.Contains(activeModes, m.ID) {
				activeModes = append(activeModes, m.ID)
			}
		}
		if len(activeModes) < 2 {
			continue
		}
		facts.MinorModes = activeModes
		for _, clash := range composedMinorModeClashes(bindings, []composedModeGroup{{
			name:  "noun " + sc.Kind + " with prop traits",
			modes: activeModes,
			facts: facts,
		}}) {
			t.Errorf("PROP-TRAIT SIMULTANEOUS CLASH: %s", clash)
		}
	}
}
