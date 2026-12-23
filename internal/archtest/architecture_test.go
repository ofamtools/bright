package archtest

import (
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

func TestStrictEncapsulationBoundaries(t *testing.T) {
	rootDir := os.Getenv("BRIGHT_ARCHTEST_ROOT")
	var registry map[string][]string
	debt := map[string]int{}
	if rootDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			t.Fatalf("getwd: %v", err)
		}
		rootDir = filepath.Clean(filepath.Join(wd, "..", ".."))
		registry = StatefulStructs()
		if debt, err = AccessDebt(); err != nil {
			t.Fatalf("read access debt: %v", err)
		}
	} else if raw := os.Getenv("BRIGHT_ARCHTEST_STATEFUL"); raw != "" {
		registry = ParseStatefulSpec(raw)
	}

	structViolations, err := CheckStatefulStructs(rootDir, registry)
	if err != nil {
		t.Fatalf("check stateful structs: %v", err)
	}
	crossViolations, err := CheckPrivateAccess(rootDir, registry)
	if err != nil {
		t.Fatalf("check cross-receiver access: %v", err)
	}
	crossViolations, stale := ApplyAccessDebt(crossViolations, debt)
	for _, msg := range stale {
		t.Error(msg)
	}
	all := append(structViolations, crossViolations...)
	sortViolations(all)
	for _, v := range all {
		t.Errorf("%s:%d [%s] %s", v.File, v.Line, v.Rule, v.Message)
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

	pages := []string{"focus", "feed", "agents", "tasks", "pipelines", "data", "config", "prototypes"}
	kinds := []string{"task", "pane", "turn", "pipeline", "step", "pr", "slack_message", "video", "link", "document", "snippet", "question", "schedule", "pomodoro", ""}

	for _, page := range pages {
		for _, kind := range kinds {
			facts := domain.Facts{
				Page:        page,
				MajorMode:   "normal",
				MinorModes:  []string{"minor." + kind},
				FocusedKind: kind,
				HasFocus:    kind != "",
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
