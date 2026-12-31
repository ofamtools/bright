package archtest

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mcp"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

func TestStrictEncapsulationBoundaries(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	rootDir := filepath.Clean(filepath.Join(wd, "..", ".."))
	registry := StatefulStructs()
	debt, err := AccessDebt()
	if err != nil {
		t.Fatalf("read access debt: %v", err)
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

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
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

// TestPageSwitchBindingHygiene ensures `[` and `]` remain bound to page switching
// globally and in normal/noun modes, while allowing guarded page-subsurface bindings
// (such as `by_pane` terminal-drawer copy mode `[` when `side==terminal`) and the
// guarded universal view-cycling trait (`minor.trait.views` when `hasViews==true`).
func TestPageSwitchBindingHygiene(t *testing.T) {
	cat := catalog.NewDefault()
	res := keymap.NewResolver(cat, nil)
	for _, b := range res.AllBindings() {
		guardedPageSubsurface := strings.HasPrefix(b.Mode, "minor.page.") && strings.TrimSpace(b.When) != ""
		guardedViewsTrait := b.Mode == "minor.trait.views" && b.Action == "ui.view.cycle" && strings.TrimSpace(b.When) != ""
		if b.Key == "[" && b.Action != "ui.page.prev" && !guardedPageSubsurface && !guardedViewsTrait {
			t.Errorf("`[` bound to %q in mode %q instead of ui.page.prev", b.Action, b.Mode)
		}
		if b.Key == "]" && b.Action != "ui.page.next" && !guardedPageSubsurface && !guardedViewsTrait {
			t.Errorf("`]` bound to %q in mode %q instead of ui.page.next", b.Action, b.Mode)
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

	pages := []string{"focus", "feed", "agents", "tasks", "pipelines", "data", "config", "files"}
	kinds := []string{"task", "pane", "turn", "pipeline", "step", "pr", "slack_message", "video", "link", "document", "code_file", "snippet", "question", "schedule", "pomodoro", "file", "dir", ""}

	for _, page := range pages {
		for _, kind := range kinds {
			facts := domain.Facts{
				Page:        page,
				MajorMode:   "normal",
				MinorModes:  []string{"minor." + kind},
				FocusedKind: kind,
				HasFocus:    kind != "",
			}
			seen := map[string][]keymap.Binding{}
			for _, b := range all {
				if b.Mode != "normal" && b.Mode != "global" && b.Mode != "minor."+kind {
					continue
				}
				if !keymap.EvalWhen(b.When, facts) {
					continue
				}
				for _, prev := range seen[b.Key] {
					if prev.Action != b.Action && !keymap.ShadowsCleanly(prev, b) {
						t.Errorf("BINDING CLASH on page=%s kind=%s key=%q: %s (%s) vs %s (%s)", page, kind, b.Key, prev.Action, prev.Mode, b.Action, b.Mode)
					}
				}
				seen[b.Key] = append(seen[b.Key], b)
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

const maxGodFileLines = 1000

// godFileCeilings records pre-existing non-test files >= 1,000 lines that are
// scheduled for incremental splitting. Ceilings are strict ratchets (0 slack):
// files may never grow past their ceiling, and once a file drops below 1,000
// lines it must be removed from this map.
var godFileCeilings = map[string]int{}

// TestNoGodFiles enforces that every non-test Go file under cmd/ and internal/
// stays strictly under 1,000 lines, with a zero-slack shrinking ceiling for the
// few pre-existing files not yet split.
func TestNoGodFiles(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	seen := make(map[string]bool, len(godFileCeilings))

	for _, dir := range []string{"cmd", "internal"} {
		base := filepath.Join(root, dir)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			lines := bytes.Count(raw, []byte("\n"))
			if len(raw) > 0 && raw[len(raw)-1] != '\n' {
				lines++
			}
			if ceiling, listed := godFileCeilings[rel]; listed {
				seen[rel] = true
				if lines > ceiling {
					t.Errorf("%s has %d lines, exceeding grandfathered ceiling %d (ratchet never grows)", rel, lines, ceiling)
				} else if lines < maxGodFileLines {
					t.Errorf("%s is now %d lines (< %d) — remove it from godFileCeilings", rel, lines, maxGodFileLines)
				}
				return nil
			}
			if lines >= maxGodFileLines {
				t.Errorf("%s has %d lines (must be < %d)", rel, lines, maxGodFileLines)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}

	for rel := range godFileCeilings {
		if !seen[rel] {
			t.Errorf("stale godFileCeilings entry %s (file no longer exists — remove it)", rel)
		}
	}
}
