package catalog

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/defs"
)

func TestDefinitionsParity(t *testing.T) {
	// 1. Every embedded JSON file in builtin_actions/*.json must decode strictly with DisallowUnknownFields.
	entries, err := builtinActionFiles.ReadDir("builtin_actions")
	if err != nil {
		t.Fatalf("readdir builtin_actions: %v", err)
	}
	if len(entries) != 76 {
		t.Fatalf("expected 76 builtin_actions/*.json files, got %d", len(entries))
	}
	seenFiles := map[string]bool{}
	for _, e := range entries {
		raw, err := builtinActionFiles.ReadFile("builtin_actions/" + e.Name())
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		group, probs := defs.DecodeStrict[builtinActionGroup](e.Name(), raw)
		if len(probs) > 0 {
			t.Fatalf("%s failed strict decode: %+v", e.Name(), probs)
		}
		if len(group.Actions) == 0 {
			t.Errorf("%s has zero actions", e.Name())
		}
		for _, a := range group.Actions {
			if seenFiles[a.ID] {
				t.Errorf("duplicate action ID %q in %s", a.ID, e.Name())
			}
			seenFiles[a.ID] = true
		}
	}

	// Verify DisallowUnknownFields rejects unknown keys on builtinActionGroup,
	// and ActionEffect.UnmarshalText rejects invalid effect tags.
	if _, probs := defs.DecodeStrict[builtinActionGroup]("bad.json", []byte(`{"actions":[{"id":"x.y","bogus":true}]}`)); len(probs) == 0 || !probs[0].Refused {
		t.Fatalf("expected strict decode rejection for unknown field, got %+v", probs)
	}
	if _, probs := defs.DecodeStrict[builtinActionGroup]("bad_effect.json", []byte(`{"actions":[{"id":"x.y","effect":"bogus"}]}`)); len(probs) == 0 || !probs[0].Refused {
		t.Fatalf("expected strict decode rejection for unknown effect, got %+v", probs)
	}

	// 2. Verify exact catalog action count, binding count, and Surface distribution.
	cat := NewDefault()
	all := cat.All()
	if len(all) != 782 {
		t.Fatalf("catalog action count = %d, want 782", len(all))
	}
	bindings := cat.DefaultBindings()
	if len(bindings) != 961 {
		t.Fatalf("catalog default binding count = %d, want 961", len(bindings))
	}

	surfaceCounts := map[Surface]int{}
	execCount := 0
	for _, sp := range all {
		if !sp.Surface.valid() {
			t.Errorf("action %q has invalid surface %v", sp.ID, sp.Surface)
		}
		if !sp.Effect.Valid() {
			t.Errorf("action %q has invalid effect %q", sp.ID, sp.Effect)
		}
		if sp.IsExec() {
			execCount++
		}
		surfaceCounts[sp.Surface]++
	}
	if execCount == 0 {
		t.Error("expected exec-tagged actions in default catalog, got 0")
	}
	for _, id := range []string{"shell.run", "pane.spawn", "command.run", "cli_action.run", "cmd.run_in_pane", "cwd.open_pane", "place.open", "place.reveal"} {
		sp, ok := cat.Get(id)
		if !ok || sp.Effect != EffectExec || !sp.IsExec() {
			t.Errorf("expected %q to be explicitly tagged effect=%q, got ok=%v effect=%q", id, EffectExec, ok, sp.Effect)
		}
	}
	if surfaceCounts[BackendOnly] == 0 || surfaceCounts[WindowOnly] == 0 || surfaceCounts[WindowWithBackendFallback] == 0 {
		t.Errorf("expected all 3 closed Surface kinds to be populated, got %+v", surfaceCounts)
	}

	// Spot-check representative actions across all 3 surfaces and NotBuilt / Params / Default types.
	checks := []struct {
		id      string
		surface Surface
		key     string
	}{
		{"ui.page.by_pane", WindowOnly, ""},
		{"ui.page.releases", WindowOnly, "g Z"},
		{"task.open_list", WindowOnly, ""},
		{"pane.toggle_active_scope", BackendOnly, "F a"},
		{"record.show_in_finder", BackendOnly, "g F"},
		{"lane.archive_finished", BackendOnly, "A"},
		{"audio.devices", BackendOnly, ""},
		{"query.run", BackendOnly, "r"},
		{"history.list", BackendOnly, ""},
		{"history.replay", WindowWithBackendFallback, ""},
		{"history.save_verb", BackendOnly, ""},
		{"history.pick", WindowOnly, "t H"},
		{"history.mark", WindowWithBackendFallback, "g m"},
		{"prompt.new", WindowOnly, ""},
		{"ui.paste_mode.toggle", WindowOnly, ""},
		{"ui.input.submit", WindowOnly, ""},
	}
	for _, tc := range checks {
		sp, ok := cat.Get(tc.id)
		if !ok {
			t.Errorf("missing expected action %q", tc.id)
			continue
		}
		if sp.Surface != tc.surface {
			t.Errorf("action %q surface = %s, want %s", tc.id, sp.Surface, tc.surface)
		}
		if sp.DefaultKey != tc.key {
			t.Errorf("action %q defaultKey = %q, want %q", tc.id, sp.DefaultKey, tc.key)
		}
	}

	// Verify JSON-decoded int defaults were normalized back to int.
	if sp, ok := cat.Get("audio.dictation_list"); ok {
		for _, p := range sp.Params {
			if p.Name == "limit" {
				if n, isInt := p.Default.(int); !isInt || n != 30 {
					t.Errorf("audio.dictation_list limit default = %#v (%T), want int(30)", p.Default, p.Default)
				}
			}
		}
	}

	// 3. Validate all catalog actions & bindings through the 8-method Definitions link checker.
	reg := defs.New()
	layer := defs.Layer{Origin: defs.OriginBuiltin, File: "catalog"}
	seenNouns := map[string]bool{}
	for _, sp := range all {
		if sp.Noun != "" && !seenNouns[sp.Noun] {
			seenNouns[sp.Noun] = true
			layer.Nouns = append(layer.Nouns, defs.NounDef{Kind: sp.Noun})
		}
		layer.Actions = append(layer.Actions, defs.ActionSpec{
			ID:          defs.ActionID(sp.ID),
			Noun:        sp.Noun,
			Verb:        sp.Verb,
			Title:       sp.Title,
			Description: sp.Description,
			Mode:        sp.Mode,
			DefaultKey:  sp.DefaultKey,
			When:        sp.When,
			Surface:     defs.Surface(sp.Surface),
			Effect:      string(sp.Effect),
		})
	}
	for _, b := range bindings {
		layer.Bindings = append(layer.Bindings, defs.Binding{
			ID:       b.ID,
			Mode:     b.Mode,
			When:     b.When,
			Keys:     strings.Fields(b.Key),
			Action:   defs.ActionID(b.Action),
			Priority: b.Priority,
			Origin:   defs.OriginBuiltin,
		})
	}
	if _, probs := reg.Load(context.Background(), layer); len(probs) != 0 {
		t.Fatalf("Definitions cross-ref check failed on catalog actions/bindings: %+v", probs)
	}
}
