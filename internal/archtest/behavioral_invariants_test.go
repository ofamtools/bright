package archtest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/store"
)

// hidingProp is a name that says that a property is left out of some surface.
var hidingProp = regexp.MustCompile(`^([Ff]ormHidden|[Ii]nternalOnly|([Oo]mitFrom|[Hh]ideIn|[Hh]ideFrom|[Ss]kipIn)[A-Z]\w*)$`)

// restrictingField is a field of a property that would hide it or refuse to change it.
var restrictingField = regexp.MustCompile(`(?i)hid(e|den)|omit|skip|internal|read_?only|immutable`)

// TestUniversalPropertyParity: every property of every noun, the core ones too, is read and
// written the same way, and nothing can leave one out. The edit form has its own test in
// internal/app.
func TestUniversalPropertyParity(t *testing.T) {
	t.Run("no prop hides another", noHidingProps)
	st := seededStore(t)
	for _, sc := range seededSchemas(t, st) {
		t.Run(sc.Kind, func(t *testing.T) { propertiesReadAndWrite(t, sc) })
	}
	t.Run("core properties are written like others", func(t *testing.T) { corePropertiesPatch(t, st) })
}

func noHidingProps(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeFor[domain.PropertySpec](), reflect.TypeFor[domain.NounSchema](), reflect.TypeFor[domain.PropertyEntry](), reflect.TypeFor[form.Field]()} {
		for f := range typ.Fields() {
			if restrictingField.MatchString(f.Name) {
				t.Errorf("%s.%s hides or locks a property", typ, f.Name)
			}
		}
	}
	err := eachSource(filepath.Join("..", ".."), func(rel string, src []byte) error {
		for _, name := range hidingNames(src) {
			t.Errorf("%s has %s: no property is left out of a surface", rel, name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range seedSources(t) {
		raw, err := os.ReadFile(file)
		var records any
		if err == nil {
			err = json.Unmarshal(raw, &records)
		}
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		eachKey(records, func(key string, _ any) {
			if hidingProp.MatchString(key) {
				t.Errorf("%s has %s: no property is left out of a surface", file, key)
			}
		})
	}
}

// word finds names in code and in the strings of tags and seeds.
var word = regexp.MustCompile(`[A-Za-z_]\w*`)

func hidingNames(src []byte) []string {
	var out []string
	for _, name := range word.FindAllString(string(src), -1) {
		if hidingProp.MatchString(name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func eachKey(v any, do func(key string, v any)) {
	switch v := v.(type) {
	case map[string]any:
		for key, inner := range v {
			do(key, inner)
			eachKey(inner, do)
		}
	case []any:
		for _, inner := range v {
			eachKey(inner, do)
		}
	}
}

// propertiesReadAndWrite checks one noun with a record that has all its declared properties, and
// one that no schema knows.
func propertiesReadAndWrite(t *testing.T, sc domain.NounSchema) {
	at := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	rec := domain.Record{ID: "one", Kind: sc.Kind, CreatedAt: at, UpdatedAt: at, Props: map[string]any{"nobodyDeclaredThis": "x"}}
	for _, ps := range sc.Properties {
		if !domain.IsCoreProperty(ps.Name) {
			rec.Props[ps.Name] = "x"
		}
	}
	shown := map[string]int{}
	for _, p := range rec.AllProperties() {
		shown[p.Name]++
		if got, ok := rec.Prop(p.Name); !ok || !reflect.DeepEqual(got, p.Value) {
			t.Errorf("%s reads as %v alone and as %v in the list", p.Name, got, p.Value)
		}
	}
	want := []string{"id", "kind", "createdAt", "updatedAt", "nobodyDeclaredThis"}
	for _, ps := range sc.Properties {
		want = append(want, ps.Name)
		if spec, ok := sc.PropertySpec(ps.Name); !ok || spec.Name != ps.Name {
			t.Errorf("the noun does not find its own property %s", ps.Name)
		}
	}
	slices.Sort(want)
	for _, name := range slices.Compact(want) {
		if shown[name] != 1 {
			t.Errorf("%s is listed %d times, want once", name, shown[name])
		}
	}
}

func corePropertiesPatch(t *testing.T, st *store.Store) {
	ctx := context.Background()
	if _, err := st.Create(ctx, "task", "parity", map[string]any{"title": "Parity"}); err != nil {
		t.Fatal(err)
	}
	patch := map[string]any{
		"id": "parity-moved", "createdAt": "2026-01-31T09:00:00Z", "updatedAt": "2026-02-01T10:00:00Z",
		"starStatus": "starred", "pinStatus": "pinned", "markStatus": "marked", "archiveStatus": "archived",
		"snoozedUntil": "2026-03-01T09:00:00Z", "status": "doing", "nobodyDeclaredThis": "x",
	}
	rec, err := st.Patch(ctx, domain.Ref{Kind: "task", ID: "parity"}, patch)
	if err != nil {
		t.Fatal(err)
	}
	if rec, err = st.Get(ctx, domain.Ref{Kind: "task", ID: "parity-moved"}); err != nil {
		t.Fatal(err)
	}
	for name, want := range patch {
		if got := rec.StringProp(name); got != want {
			t.Errorf("%s was written as %v and reads as %q", name, want, got)
		}
	}
}

// TestModalIsolationInvariant: while something lies over the page, no key of the page and of the
// shell's normal mode reaches it. What the open modal does with esc and [ is tested in
// internal/app.
func TestModalIsolationInvariant(t *testing.T) {
	st := seededStore(t)
	found := map[string]string{}
	modes, err := st.List(context.Background(), domain.Query{Kind: "mode"})
	if err != nil || len(modes) == 0 {
		t.Fatalf("list %d modes: %v", len(modes), err)
	}
	var minor []string
	for _, m := range modes {
		minor = append(minor, m.ID)
		if m.StringProp("base") == "normal" {
			found["mode "+m.ID+" has the base normal"] = "seeded"
		}
	}
	for _, file := range seedSources(t) {
		raw, err := os.ReadFile(file)
		var records any
		if err == nil {
			err = json.Unmarshal(raw, &records)
		}
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		eachKey(records, func(key string, v any) {
			if key == "base" && v == "normal" {
				found[filepath.Base(file)+" has the base normal"] = "seeded"
			}
		})
	}
	resolver := keymap.NewResolver(catalog.NewDefault(), nil)
	overlays := 0
	for _, overlay := range appIDs(t, "overlayKind") {
		if overlay == "" {
			continue
		}
		overlays++
		for _, major := range []string{"picker", "insert"} {
			for name, where := range modalLeaks(resolver, overlay, major, minor) {
				found[name] = where
			}
		}
	}
	settleDebt(t, "leak into a modal", found, readBehavioralDebt(t).ModalLeaks)
	t.Logf("%d modes, %d overlays", len(modes), overlays)
}

// modalLeaks are the active bindings that belong below the modal: those of normal mode, and the
// keys that turn the page or that the modal needs for itself.
func modalLeaks(resolver *keymap.Resolver, overlay, major string, minor []string) map[string]string {
	found := map[string]string{}
	facts := domain.Facts{Page: "tasks", MajorMode: major, MinorModes: minor, HasFocus: true, FocusedKind: "task", OverlayOpen: true, OverlayKind: overlay}
	for _, b := range resolver.ActiveBindings(facts) {
		if b.Mode == "normal" || b.Key == "[" || b.Key == "]" || b.Key == "esc" || strings.HasPrefix(b.Action, "ui.page.") {
			found[fmt.Sprintf("%s: %s (%s)", b.Key, b.Action, b.Mode)] = overlay + ", " + major
		}
	}
	return found
}

func TestTheInvariantsFindWhatIsWrong(t *testing.T) {
	src := "package x\n\ntype spec struct {\n\tHideInTable bool `json:\"omitFromForm\"`\n\tHidden, skipIndexDirs bool\n}\n"
	if got := hidingNames([]byte(src)); !slices.Equal(got, []string{"HideInTable", "omitFromForm"}) {
		t.Errorf("hiding names: %q", got)
	}
	resolver := keymap.NewResolver(nil, []domain.Record{
		{Kind: "binding", ID: "leak", Props: map[string]any{"key": "[", "mode": "global", "action": "ui.page.prev"}},
		{Kind: "binding", ID: "fine", Props: map[string]any{"key": "]", "mode": "normal", "action": "ui.page.next"}},
	})
	if got := modalLeaks(resolver, "form", "picker", nil); len(got) != 1 || got["[: ui.page.prev (global)"] == "" {
		t.Errorf("leaks: %v", got)
	}
}
