package archtest

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

// Contract for task-9134db53 (AC-2, AC-5). Locked in step 2: do not edit.
//
// New facts are set through JSON and the new palette method is called by name, so this
// file compiles before either exists.

func dotFacts(t *testing.T, page, kind string, focused bool) domain.Facts {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{
		"page": page, "majorMode": "normal", "minorModes": []string{"minor." + kind},
		"focusedKind": kind, "focusedId": "x", "hasFocus": true,
		"dotFocused": focused, "termVisible": true, "dotCount": 2, "dotKind": "pr", "dotId": "y",
	})
	var f domain.Facts
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func seededNouns(t *testing.T) []domain.NounSchema {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	nouns, err := st.NounSchemas(context.Background())
	if err != nil || len(nouns) == 0 {
		t.Fatalf("no seeded nouns: %v", err)
	}
	return nouns
}

// --- AC-2: bindings ---

func TestDotGuardsReadTheFacts(t *testing.T) {
	on, off := dotFacts(t, "tasks", "task", true), dotFacts(t, "tasks", "task", false)
	for expr, want := range map[string][2]bool{ // focused, unfocused
		"dotFocused":  {true, false},
		"!dotFocused": {false, true},
		"hasDots":     {true, true},
		"dotKind==pr": {true, true},
		"dotId==y":    {true, true},
	} {
		if got := [2]bool{keymap.EvalWhen(expr, on), keymap.EvalWhen(expr, off)}; got != want {
			t.Errorf("%q = %v, want %v", expr, got, want)
		}
	}
	if keymap.EvalWhen("hasDots", domain.Facts{}) {
		t.Error("hasDots must be false without Dots")
	}
}

func TestDotKeysNeverClash(t *testing.T) {
	res := keymap.NewResolver(catalog.NewDefault(), nil)
	pages := []string{"focus", "feed", "agents", "tasks", "pipelines", "data", "config", "questions", "show"}
	press := func(facts domain.Facts, keys ...string) string {
		res.Reset()
		var m keymap.MatchResult
		for _, k := range keys {
			m = res.Feed(k, facts)
		}
		return m.Binding.Action
	}
	for _, noun := range seededNouns(t) {
		for _, page := range pages {
			for _, focused := range []bool{false, true} {
				facts := dotFacts(t, page, noun.Kind, focused)
				where := page + "/" + noun.Kind + "/focused=" + strconv.FormatBool(focused)
				seen := map[string]string{}
				for _, b := range res.AllBindings() {
					if b.Mode != "normal" && b.Mode != "global" && b.Mode != "minor."+noun.Kind || !keymap.EvalWhen(b.When, facts) {
						continue
					}
					if prev, dup := seen[b.Key]; dup && prev != b.Action {
						t.Errorf("%s: %q runs both %s and %s", where, b.Key, prev, b.Action)
					}
					seen[b.Key] = b.Action
				}
				want := map[string][]string{"dot.next": {"."}, "dot.prev": {","}, "dot.cycle_style": {"g", "D"}}
				for action, keys := range want {
					if got := press(facts, keys...); got != action {
						t.Fatalf("%s: %v runs %q, want %s", where, keys, got, action)
					}
				}
				enter, chord := press(facts, "enter"), press(facts, "g", "d")
				if focused && (enter != "dot.open" || chord != "dot.open") {
					t.Fatalf("%s: enter runs %q and g d runs %q, want dot.open", where, enter, chord)
				}
				if !focused && (enter == "dot.open" || noun.Kind == "pane" && enter != "pane.attach") {
					t.Fatalf("%s: enter runs %q", where, enter)
				}
				facts.TermVisible = false
				if enter := press(facts, "enter"); enter == "pane.attach" {
					t.Fatalf("%s: enter attaches to a terminal that is not on the screen", where)
				}
			}
		}
	}
}

// --- AC-5: encapsulation and colour ---

func TestDotStripIsARegisteredStatefulStruct(t *testing.T) {
	const file = "internal/app/dots.go"
	if !slices.Contains(StatefulStructs()[file], "DotStrip") {
		t.Errorf("StatefulStructs()[%q] must register DotStrip", file)
	}
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", file), nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
	if f.Scope.Lookup("DotStrip") == nil {
		t.Errorf("%s must declare DotStrip", file)
	}
	root := filepath.Join("..", "..")
	structs, err := CheckStatefulStructs(root, map[string][]string{file: {"DotStrip"}})
	if err != nil {
		t.Fatal(err)
	}
	cross, err := CheckCrossReceiverAccess(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range append(structs, cross...) {
		t.Errorf("%s:%d [%s] %s", v.File, v.Line, v.Rule, v.Message)
	}
}

func dotBlockBg(t *testing.T, pal render.Palette, status, color string) vt.Color {
	t.Helper()
	m := reflect.ValueOf(pal).MethodByName("DotBlockBg")
	if !m.IsValid() {
		t.Fatal("render.Palette has no DotBlockBg method")
	}
	fn, ok := m.Interface().(func(string, string) vt.Color)
	if !ok {
		t.Fatalf("DotBlockBg is %s, want func(status, nounColor string) vt.Color", m.Type())
	}
	return fn(status, color)
}

func TestUnfocusedDotsNeverUseTheFocusColour(t *testing.T) {
	pal := render.DefaultPalette()
	for _, tc := range []struct {
		status, color string
		want          vt.Color
	}{
		{"done", "amber", pal.Emerald}, // status wins
		{"", "amber", pal.Amber},
		{"  ", "amber", pal.Amber},
		{"never-heard-of-it", "violet", pal.Violet}, // unknown status: noun colour
		{"", "", pal.SurfaceHi},
		{"never-heard-of-it", "nor-this", pal.SurfaceHi},
	} {
		if got := dotBlockBg(t, pal, tc.status, tc.color); got != tc.want {
			t.Errorf("DotBlockBg(%q, %q) = %x, want %x", tc.status, tc.color, got, tc.want)
		}
	}

	// A theme may pick any focus colour, even one a status already uses.
	clash := pal
	clash.Focus, clash.FocusBg = pal.Blue, pal.Amber
	statuses := []string{"", "open", "queued", "review", "running", "working", "needs_input", "done", "approved", "failed", "exited", "in_progress", "focus", "never-heard-of-it"}
	for _, p := range []render.Palette{pal, clash} {
		for _, noun := range seededNouns(t) {
			for _, status := range statuses {
				if got := dotBlockBg(t, p, status, noun.Color); got == p.Focus || got == p.FocusBg {
					t.Errorf("DotBlockBg(%q, %q) for %s returns a focus colour", status, noun.Color, noun.Kind)
				}
			}
		}
	}
}

func TestDotRendererKnowsNoNouns(t *testing.T) {
	kinds := map[string]bool{}
	for _, n := range seededNouns(t) {
		kinds[n.Kind] = true
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join("..", "render", "dots.go"), nil, 0)
	if err != nil {
		t.Fatalf("parse the Dot renderer: %v", err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Value); err == nil && kinds[s] {
				t.Errorf("%s: the renderer special-cases noun %q", fset.Position(lit.Pos()), s)
			}
		}
		return true
	})
}
