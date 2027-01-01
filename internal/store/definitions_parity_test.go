package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/defs"
	"ofam.dev/mabuchii/internal/domain"
)

func TestDefinitionsParity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// 1. Every embedded JSON file must decode strictly with zero unknown fields.
	entries, err := builtinRecordFiles.ReadDir("builtin_records")
	if err != nil {
		t.Fatalf("readdir builtin_records: %v", err)
	}
	if len(entries) < 40 {
		t.Fatalf("expected >= 40 builtin_records/*.json files, got %d", len(entries))
	}
	for _, e := range entries {
		raw, err := builtinRecordFiles.ReadFile("builtin_records/" + e.Name())
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		if _, probs := defs.DecodeStrict[builtinRecords](e.Name(), raw); len(probs) > 0 {
			t.Fatalf("%s failed strict decode: %+v", e.Name(), probs)
		}
	}

	// 2. Builtin nouns load cleanly through the 8-method Definitions facade.
	reg, probs := validateBuiltinNounsWithDefs(ctx)
	if len(probs) != 0 {
		t.Fatalf("validateBuiltinNounsWithDefs returned problems: %+v", probs)
	}
	for _, wantKind := range []string{"task", "pane", "decision", "message", "comment", "change", "checklist", "checklist_item", "file", "code_file", "image", "clipboard", "query", "queue", "queue_entry", "answer", "topic", "system_source", "release", "release_part"} {
		if _, ok := reg.Noun(wantKind); !ok {
			t.Errorf("Definitions missing builtin noun %q", wantKind)
		}
	}

	// 3. Seed fresh :memory: store and verify every noun, property, setting, mode, theme, harness, view, and record.
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open :memory:: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults: %v", err)
	}

	all := readBuiltinRecords()
	for _, n := range all.Nouns {
		rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: n.Kind})
		if err != nil {
			t.Errorf("seeded store missing noun %q: %v", n.Kind, err)
			continue
		}
		sc := rec.NounSchema()
		for _, p := range n.Properties {
			if _, ok := sc.PropertySpec(p.Name); !ok {
				t.Errorf("noun %q missing property %q", n.Kind, p.Name)
			}
		}
	}
	for noun, fields := range all.Fields {
		rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: noun})
		if err != nil {
			t.Errorf("seeded store missing noun %q for extra fields: %v", noun, err)
			continue
		}
		sc := rec.NounSchema()
		for _, f := range fields {
			name, _ := f["name"].(string)
			if _, ok := sc.PropertySpec(name); !ok {
				t.Errorf("noun %q missing late field %q", noun, name)
			}
		}
	}
	for id := range all.Settings {
		if _, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id}); err != nil {
			t.Errorf("seeded store missing setting %q: %v", id, err)
		}
	}
	for id := range all.Modes {
		if _, err := st.Get(ctx, domain.Ref{Kind: "mode", ID: id}); err != nil {
			t.Errorf("seeded store missing mode %q: %v", id, err)
		}
	}
	for id := range all.Themes {
		if _, err := st.Get(ctx, domain.Ref{Kind: "theme", ID: id}); err != nil {
			t.Errorf("seeded store missing theme %q: %v", id, err)
		}
	}
	for _, harness := range []string{"claude", "codex", "antigravity", "omp", "pi"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "harness", ID: harness})
		if err != nil {
			t.Errorf("seeded store missing harness %q: %v", harness, err)
			continue
		}
		if rec.Props["transcriptFormat"] == nil {
			t.Errorf("harness %q missing transcriptFormat metadata", harness)
		}
		if harness != "omp" && harness != "pi" {
			if rec.Props["hooks"] == nil {
				t.Errorf("harness %q missing hooks metadata", harness)
			}
			if rec.Props["skillDirs"] == nil {
				t.Errorf("harness %q missing skillDirs metadata", harness)
			}
			if rec.Props["toolCategories"] == nil {
				t.Errorf("harness %q missing toolCategories metadata", harness)
			}
		}
	}
	for _, v := range catalog.BuiltinViews() {
		if _, err := st.Get(ctx, domain.Ref{Kind: "view", ID: v.ID}); err != nil {
			t.Errorf("seeded store missing view %q: %v", v.ID, err)
		}
	}
	if src, ok := BuiltinSystemSource("o-df"); !ok || src.ID != "o-df" {
		t.Fatalf("BuiltinSystemSource(o-df) failed: %+v ok=%v", src, ok)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: domain.SystemSourceKind, ID: "o-df"}); err != nil {
		t.Errorf("seeded store missing system_source:o-df: %v", err)
	}

	// 4. Deleted one-time defaults MUST stay deleted on subsequent SeedDefaults runs.
	ref := domain.Ref{Kind: "tag", ID: "tag-urgent"}
	if _, err := st.Get(ctx, ref); err != nil {
		t.Fatalf("expected starter default %s: %v", ref, err)
	}
	if err := st.Delete(ctx, ref); err != nil {
		t.Fatalf("delete %s: %v", ref, err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("re-seed after delete: %v", err)
	}
	if _, err := st.Get(ctx, ref); err == nil {
		t.Fatalf("deleted default %s was resurrected by SeedDefaults", ref)
	}
}
