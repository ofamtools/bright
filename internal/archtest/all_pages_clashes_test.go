package archtest

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

const behavioralDebtFile = "behavioral_debt.json"

// behavioralDebt lists what was wrong before these gates came. Entries only go out.
type behavioralDebt struct {
	Note           string   `json:"note"`
	BindingClashes []string `json:"bindingClashes"` // key: action | action, in any page and noun
	ModalLeaks     []string `json:"modalLeaks"`
	EditFormGaps   []string `json:"editFormGaps"` // read by internal/app
}

func readBehavioralDebt(t *testing.T) behavioralDebt {
	t.Helper()
	var out behavioralDebt
	readStrict(t, behavioralDebtFile, &out)
	return out
}

// settleDebt fails for what is found and not known, and for what is known and gone.
func settleDebt(t *testing.T, what string, found map[string]string, known []string) {
	t.Helper()
	for _, name := range slices.Sorted(maps.Keys(found)) {
		if !slices.Contains(known, name) {
			t.Errorf("new %s: %s (%s)", what, name, found[name])
		}
	}
	for _, name := range known {
		if _, still := found[name]; !still {
			t.Errorf("%s: %q is solved, take it out of %s", what, name, behavioralDebtFile)
		}
	}
}

func parseSources(t *testing.T, dir string) []*ast.File {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var out []*ast.File
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
	return out
}

// stringConsts are the constants of a package that are written as a string, or that name one of
// other, by name. A typeName keeps only those that are declared with that type.
func stringConsts(files []*ast.File, typeName string, other map[string]string) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, s := range gen.Specs {
				spec := s.(*ast.ValueSpec)
				if typed, _ := spec.Type.(*ast.Ident); typeName != "" && (typed == nil || typed.Name != typeName) {
					continue
				}
				for i, name := range spec.Names {
					if i >= len(spec.Values) {
						continue
					}
					switch v := spec.Values[i].(type) {
					case *ast.BasicLit:
						if text, err := strconv.Unquote(v.Value); err == nil && v.Kind == token.STRING {
							out[name.Name] = text
						}
					case *ast.SelectorExpr:
						if text, ok := other[v.Sel.Name]; ok {
							out[name.Name] = text
						}
					}
				}
			}
		}
	}
	return out
}

// appIDs are the constants of one ID type of the shell, such as pageID, with their values.
func appIDs(t *testing.T, typeName string) map[string]string {
	t.Helper()
	words := stringConsts(parseSources(t, filepath.Join("..", "domain")), "", nil)
	out := stringConsts(parseSources(t, filepath.Join("..", "app")), typeName, words)
	if len(out) == 0 {
		t.Fatalf("internal/app has no constants of type %s any more: this gate has to look elsewhere", typeName)
	}
	return out
}

// hostedPages are the names of the constants under which newPageHost registers its pages.
func hostedPages(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, f := range parseSources(t, filepath.Join("..", "app")) {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "newPageHost" {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				if m, ok := lit.Type.(*ast.MapType); !ok || fmt.Sprint(m.Key) != "pageID" {
					return true
				}
				for _, elt := range lit.Elts {
					if kv, ok := elt.(*ast.KeyValueExpr); ok {
						out = append(out, fmt.Sprint(kv.Key))
					}
				}
				return true
			})
		}
	}
	if len(out) == 0 {
		t.Fatal("newPageHost registers no pages any more: this gate has to look elsewhere")
	}
	return out
}

func seededStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	return st
}

func seededSchemas(t *testing.T, st *store.Store) []domain.NounSchema {
	t.Helper()
	nouns, err := st.List(context.Background(), domain.Query{Kind: "noun"})
	if err != nil || len(nouns) == 0 {
		t.Fatalf("list %d nouns: %v", len(nouns), err)
	}
	out := make([]domain.NounSchema, len(nouns))
	for i, n := range nouns {
		out[i] = n.NounSchema()
	}
	return out
}

// TestAllPagesBindingClashes asks for every page that the shell knows and every noun whether two
// actions claim one key there. TestNoBindingClashes does it for nine pages. A clash that was
// there before is in the debt file: no key changes without the owner.
func TestAllPagesBindingClashes(t *testing.T) {
	ids := appIDs(t, "pageID")
	for _, name := range hostedPages(t) {
		if ids[name] == "" {
			t.Errorf("the ID of the page %s cannot be read, so its keys are not checked", name)
		}
	}
	kinds := []string{""}
	for _, sc := range seededSchemas(t, seededStore(t)) {
		kinds = append(kinds, sc.Kind)
	}
	pages := slices.Compact(slices.Sorted(maps.Values(ids)))
	bindings := keymap.NewResolver(catalog.NewDefault(), nil).AllBindings()
	settleDebt(t, "binding clash", bindingClashes(bindings, pages, kinds), readBehavioralDebt(t).BindingClashes)
	t.Logf("%d pages, %d nouns, %d bindings", len(pages), len(kinds)-1, len(bindings))
}

// bindingClashes maps each pair of actions that claim one key on the same ContextChain ring
// to the first place where they do. Cross-ring shadowing (ShadowsCleanly) is intentional
// ContextChain fallback, not a clash.
func bindingClashes(bindings []keymap.Binding, pages, kinds []string) map[string]string {
	subModesByPage := map[string][]string{}
	for _, b := range bindings {
		if owner, ok := keymap.PageMinorModeOwner(b.Mode); ok && keymap.IsSubPageMinorMode(b.Mode) {
			if !slices.Contains(subModesByPage[owner], b.Mode) {
				subModesByPage[owner] = append(subModesByPage[owner], b.Mode)
			}
		}
	}
	found := map[string]string{}
	for _, pg := range pages {
		pageMode := "minor.page." + pg
		subCases := append([]string{""}, subModesByPage[pg]...)
		for _, subMode := range subCases {
			for _, kind := range kinds {
				for _, tab := range []string{"", "true"} { // a page can be a tab of Work
					minors := []string{"minor." + kind, pageMode}
					if subMode != "" {
						minors = append(minors, subMode)
					}
					facts := domain.Facts{
						Page: pg, MajorMode: "normal", MinorModes: minors,
						FocusedKind: kind, HasFocus: kind != "", Extra: map[string]string{"workTab": tab},
					}
					seen := map[string][]keymap.Binding{}
					for _, b := range bindings {
						if b.Mode != "normal" && b.Mode != "global" && b.Mode != "minor."+kind && b.Mode != pageMode && (subMode == "" || b.Mode != subMode) || !keymap.EvalWhen(b.When, facts) {
							continue
						}
						for _, prev := range seen[b.Key] {
							if prev.Action != b.Action && !keymap.ShadowsCleanly(prev, b) {
								name := b.Key + ": " + min(prev.Action, b.Action) + " | " + max(prev.Action, b.Action)
								if _, known := found[name]; !known {
									found[name] = fmt.Sprintf("first on the page %s with the noun %q", pg, kind)
								}
							}
						}
						seen[b.Key] = append(seen[b.Key], b)
					}
				}
			}
		}
	}
	return found
}

func TestANewClashIsFoundOnAnyPage(t *testing.T) {
	// Same-ring clash (two bindings in minor.page.queues, or page-scoped normal vs minor.page.queues) must fail,
	// while cross-ring shadowing (minor.task rank 2 over minor.page.queues rank 4, or sub-page rank 3 over page rank 4) is clean.
	got := bindingClashes([]keymap.Binding{
		{Key: "x", Mode: "normal", Action: "b.do", When: "page==queues"},
		{Key: "x", Mode: "minor.page.queues", Action: "a.do"},
		{Key: "x", Mode: "normal", Action: "c.do", When: "page==tasks"},
		{Key: "r", Mode: "minor.task", Action: "task.run"},
		{Key: "r", Mode: "minor.page.queues", Action: "queue.refresh"},
		{Key: "tab", Mode: "minor.page.queues.detail", Action: "queue.detail_tab"},
		{Key: "tab", Mode: "minor.page.queues", Action: "queue.next"},
	}, []string{"queues", "releases"}, []string{"", "task"})
	if len(got) != 1 || got["x: a.do | b.do"] != `first on the page queues with the noun ""` {
		t.Errorf("got %v", got)
	}
}

// seedSources are the JSON files with records that Mabuchii brings along.
func seedSources(t *testing.T) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(filepath.Join("..", "store", "builtin_records"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".json") {
			out = append(out, path)
		}
		return err
	})
	if err != nil || len(out) == 0 {
		t.Fatalf("%d files with records: %v", len(out), err)
	}
	return out
}
