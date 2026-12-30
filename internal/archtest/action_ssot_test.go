package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
)

// TestLaunchActionsDeclareStandardLaunchParams enforces that every catalog action
// declaring Launch != "" exposes the complete standard launch parameter set so the
// unified Launch Picker, CLI, and MCP stay single-source-of-truth.
func TestLaunchActionsDeclareStandardLaunchParams(t *testing.T) {
	cat := catalog.NewDefault()
	wantParams := catalog.StandardLaunchParams()
	checked := 0
	for _, sp := range cat.All() {
		if sp.Launch == "" {
			continue
		}
		if sp.Launch != "agent" && sp.Launch != "pane" {
			t.Errorf("%s: invalid Launch mode %q (want \"agent\" or \"pane\")", sp.ID, sp.Launch)
		}
		checked++
		for _, want := range wantParams {
			if !slices.ContainsFunc(sp.Params, func(p catalog.ParamSpec) bool { return p.Name == want.Name }) {
				t.Errorf("%s (launch=%q): missing standard launch param %q", sp.ID, sp.Launch, want.Name)
			}
		}
	}
	if checked < 15 {
		t.Fatalf("expected at least 15 catalog launch actions, found %d", checked)
	}
}

// TestPagesEmitOnlyKnownCatalogActions scans every non-test file in internal/page/
// for static page.Run / page.Bound / page.Ask / page.Each effects and rejects unknown
// or dead action IDs (such as the formerly broken record.archive and record.edit).
func TestPagesEmitOnlyKnownCatalogActions(t *testing.T) {
	cat := catalog.NewDefault()
	effectTypes := map[string]bool{"Run": true, "Bound": true, "Ask": true, "Each": true}
	fset := token.NewFileSet()
	checked := 0

	err := filepath.WalkDir(filepath.Join("..", "page"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			sel, ok := lit.Type.(*ast.SelectorExpr)
			if !ok || !effectTypes[sel.Sel.Name] {
				return true
			}
			pkgIdent, ok := sel.X.(*ast.Ident)
			if !ok || pkgIdent.Name != "page" {
				return true
			}
			for _, elt := range lit.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				k, ok := kv.Key.(*ast.Ident)
				if !ok || k.Name != "Action" {
					continue
				}
				val, ok := kv.Value.(*ast.BasicLit)
				if !ok || val.Kind != token.STRING {
					continue
				}
				actionID, uerr := strconv.Unquote(val.Value)
				if uerr != nil || strings.TrimSpace(actionID) == "" {
					continue
				}
				checked++
				if _, exists := cat.Get(actionID); !exists {
					t.Errorf("%s: page.%s emits unknown catalog action %q", fset.Position(val.Pos()), sel.Sel.Name, actionID)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal/page: %v", err)
	}
	if checked == 0 {
		t.Fatal("no page action effects scanned — audit did not check anything")
	}
}
