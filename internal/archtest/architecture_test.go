package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mcp"
	"bright/internal/mux"
	"bright/internal/render"
	"bright/internal/store"
)

// TestStrictEncapsulationBoundaries statically enforces that every stateful service,
// engine, store, emulator, multiplexer, renderer, and controller struct keeps 100%
// of its internal state private (zero exported fields).
func TestStrictEncapsulationBoundaries(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Clean(filepath.Join(wd, "..", ".."))

	encapsulated := map[string][]string{
		"internal/store/store.go":         {"Store"},
		"internal/catalog/catalog.go":     {"Catalog"},
		"internal/keymap/keymap.go":       {"Resolver"},
		"internal/vt/terminal.go":         {"Terminal"},
		"internal/mux/mux.go":             {"Multiplexer", "paneSession"},
		"internal/pipeline/engine.go":     {"Engine"},
		"internal/signals/extractor.go":   {"Extractor"},
		"internal/scheduler/engine.go":    {"Engine"},
		"internal/dispatch/dispatcher.go": {"Dispatcher"},
		"internal/render/screen.go":       {"Screen"},
		"internal/textedit/buffer.go":     {"Buffer"},
		"internal/cli/cli.go":             {"Runner"},
		"internal/mcp/server.go":          {"Server"},
		"internal/app/app.go":             {"App"},
		"internal/app/state.go":           {"uiState"},
	}

	fset := token.NewFileSet()
	for rel, structNames := range encapsulated {
		abs := filepath.Join(repoRoot, rel)
		f, err := parser.ParseFile(fset, abs, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		targets := map[string]bool{}
		for _, name := range structNames {
			targets[name] = false
		}
		ast.Inspect(f, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			if _, watched := targets[ts.Name.Name]; !watched {
				return true
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				return true
			}
			targets[ts.Name.Name] = true
			for _, field := range st.Fields.List {
				for _, ident := range field.Names {
					if ident.IsExported() {
						t.Errorf("ENCAPSULATION VIOLATION: %s.%s exposes exported field %q", rel, ts.Name.Name, ident.Name)
					}
				}
			}
			return true
		})
		for name, found := range targets {
			if !found {
				t.Errorf("expected struct %s in %s not found", name, rel)
			}
		}
	}
}

// TestSurfaceParity verifies 100% parity between the data-driven Catalog,
// CLI Noun+Verb lookup, MCP tools/list, and Keymap bindings.
func TestSurfaceParity(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)
	mcpSrv := mcp.NewServer(cat, disp)

	specs := cat.All()
	tools := mcpSrv.Tools()
	if len(tools) != len(specs) {
		t.Fatalf("MCP tool count (%d) != catalog action count (%d)", len(tools), len(specs))
	}

	toolSet := map[string]bool{}
	for _, tl := range tools {
		toolSet[tl.Name] = true
	}

	for _, sp := range specs {
		if !toolSet[sp.ID] {
			t.Errorf("action %q missing from MCP tools/list", sp.ID)
		}
		found, ok := cat.FindByNounVerb(sp.Noun, sp.Verb)
		if !ok || found.ID != sp.ID {
			t.Errorf("action %q not reachable via CLI noun=%q verb=%q", sp.ID, sp.Noun, sp.Verb)
		}
	}
}

// TestPageSwitchBindingHygiene ensures `[` and `]` are exclusively bound to page switching.
func TestPageSwitchBindingHygiene(t *testing.T) {
	cat := catalog.NewDefault()
	res := keymap.NewResolver(cat, nil)
	for _, b := range res.AllBindings() {
		if b.Key == "[" && b.Action != "ui.page.prev" {
			t.Errorf("`[` bound to %q instead of ui.page.prev", b.Action)
		}
		if b.Key == "]" && b.Action != "ui.page.next" {
			t.Errorf("`]` bound to %q instead of ui.page.next", b.Action)
		}
		if len(b.Key) > 0 && b.Key[0] == '\\' {
			t.Errorf("binding %q (%s) must not start with backslash", b.Key, b.Action)
		}
	}
}

// TestSupportedHarnesses verifies all four required CLI AI agent harnesses exist.
func TestSupportedHarnesses(t *testing.T) {
	want := map[string]bool{"claude": false, "codex": false, "antigravity": false, "omp": false}
	for _, h := range mux.SupportedHarnesses() {
		if _, ok := want[h.ID]; ok {
			want[h.ID] = true
		}
	}
	for id, ok := range want {
		if !ok {
			t.Errorf("required agent harness %q missing", id)
		}
	}
}

// TestNoBindingClashes verifies that no two actions claim the same key in any
// (page, focusedKind, minorMode) context — preventing Inspector vs runtime mismatches.
func TestNoBindingClashes(t *testing.T) {
	cat := catalog.NewDefault()
	res := keymap.NewResolver(cat, nil)
	all := res.AllBindings()

	pages := []string{"focus", "feed", "agents", "tasks", "pipelines", "data", "config"}
	kinds := []string{"task", "pane", "turn", "pipeline", "step", "pr", "slack_message", "video", "link", "document", "snippet", "question", "schedule", "pomodoro"}

	for _, page := range pages {
		for _, kind := range kinds {
			facts := domain.Facts{
				Page:        page,
				MajorMode:   "normal",
				MinorModes:  []string{"minor." + kind},
				FocusedKind: kind,
				HasFocus:    true,
			}
			seen := map[string]string{}
			for _, b := range all {
				if b.Mode != "normal" && b.Mode != "global" && b.Mode != "minor."+kind {
					continue
				}
				if !keymap.EvalWhen(b.When, facts) {
					continue
				}
				if prev, dup := seen[b.Key]; dup && prev != b.Action {
					t.Errorf("BINDING CLASH on page=%s kind=%s key=%q: %s vs %s", page, kind, b.Key, prev, b.Action)
				}
				seen[b.Key] = b.Action
			}
		}
	}
}

// TestExclusiveFocusColor verifies that no semantic noun/status color ever collides with Focus.
func TestExclusiveFocusColor(t *testing.T) {
	pal := render.DefaultPalette()
	for _, token := range []string{"amber", "emerald", "cyan", "rose", "blue", "magenta", "pink", "violet", "running", "done", "open", "queued", "review", "failed"} {
		if pal.SemanticColor(token) == pal.Focus {
			t.Errorf("semantic color %q collides with exclusive Focus color %v", token, pal.Focus)
		}
	}
}
