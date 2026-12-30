package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The ways around the Store. It answers from memory or from the tables, and knows which of the two
// is right; whoever goes around it works with old data or takes a frame's time for a query.
const (
	aroundDatabase = "database" // imports the database, outside of internal/store
	aroundMirror   = "mirror"   // names what the Store has in memory
	aroundEpoch    = "epoch"    // moves the epoch without saying what was written
	aroundOpen     = "open"     // the window, a page or an action opens a store of its own
	aroundLeak     = "leak"     // internal/store itself gives the database or the memory away
)

const (
	storePackage = "ofam.dev/mabuchii/internal/store"
	storeFolder  = "internal/store/"
)

// facadeDebt is facade_boundary_debt.json: the ways around the Store that were there before the
// gate, by file and kind. A number has to be exactly what is found, so it can only fall.
type facadeDebt struct {
	Note string                    `json:"note"`
	Uses map[string]map[string]int `json:"uses"`
}

// Everybody outside of internal/store asks the Store (see internal/store/facade.go). For a frame
// that is a store.Window, and for anything else the Store itself. No new way around it gets in.
func TestStoreFacadeBoundary(t *testing.T) {
	var debt facadeDebt
	readStrict(t, "facade_boundary_debt.json", &debt)
	found, err := storeBypasses(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	files := maps.Clone(found)
	maps.Copy(files, debt.Uses)
	for _, file := range slices.Sorted(maps.Keys(files)) {
		for _, kind := range []string{aroundDatabase, aroundMirror, aroundEpoch, aroundOpen, aroundLeak} {
			switch has, known := found[file][kind], debt.Uses[file][kind]; {
			case has > known:
				t.Errorf("%s goes around the Store (%s): %d places, %d known. Ask the Store, or a store.Window in a frame; never raise the number", file, kind, has, known)
			case has < known:
				t.Errorf("%s goes around the Store (%s) in %d places and facade_boundary_debt.json says %d: lower the number", file, kind, has, known)
			}
		}
	}
}

func TestANewWayAroundTheStoreIsFound(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cmd/mab/main.go": `package main

import "ofam.dev/mabuchii/internal/store"

func main() { st, _ := store.Open("x"); _ = st.Close() }
`,
		"internal/app/raw.go": `package app

import (
	db "database/sql"
	_ "modernc.org/sqlite"
	saved "ofam.dev/mabuchii/internal/store"
)

var _ *db.DB
var _ *saved.Mirror

func f(a *saved.Store) { a.NewMirror(); a.BumpEpoch(); saved.OpenReadOnly("x") }
func ok(a *saved.Store) { a.NewWindow(); a.Get(nil, ref) }
`,
		"internal/store/store.go": `package store

import "database/sql"

type Store struct { db *sql.DB; DB *sql.DB }
type memory struct { Rows *sql.Rows }

func (s *Store) Raw() (*sql.DB, error) { return s.db, nil }
func (s *Store) Look(mirror int) *mirror { return nil }
func (s *Store) inside() *sql.DB { return s.db }
func (m *memory) Inside() *sql.DB { return nil }
`,
	})
	got, err := storeBypasses(root)
	want := map[string]map[string]int{
		"internal/app/raw.go":     {aroundDatabase: 2, aroundMirror: 2, aroundEpoch: 1, aroundOpen: 1},
		"internal/store/store.go": {aroundLeak: 3},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v (%v), want %v", got, err, want)
	}
}

// getsAStore are the folders whose code is handed the Store of the program.
var getsAStore = []string{"internal/app/", "internal/dispatch/", "internal/page/", "internal/view/"}

// storeBypasses counts the ways around the Store in each file that has one, tests left out.
func storeBypasses(root string) (map[string]map[string]int, error) {
	found := map[string]map[string]int{}
	err := eachSource(root, func(rel string, src []byte) error {
		file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		note := func(kind string) {
			if found[rel] == nil {
				found[rel] = map[string]int{}
			}
			found[rel][kind]++
		}
		if strings.HasPrefix(rel, storeFolder) {
			storeLeaks(file, note)
		} else {
			storeDetours(rel, file, note)
		}
		return nil
	})
	return found, err
}

func isDatabase(path string) bool {
	return path == "database/sql" || strings.HasPrefix(path, "database/sql/") || path == "modernc.org/sqlite" || strings.HasPrefix(path, "modernc.org/sqlite/")
}

func storeDetours(rel string, file *ast.File, note func(kind string)) {
	packages := importNames(file)
	for _, imp := range file.Imports { // not packages: two of them can have the name _
		if path, _ := strconv.Unquote(imp.Path.Value); isDatabase(path) {
			note(aroundDatabase)
		}
	}
	handed := slices.ContainsFunc(getsAStore, func(folder string) bool { return strings.HasPrefix(rel, folder) })
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch sel.Sel.Name {
		case "NewMirror":
			note(aroundMirror)
		case "BumpEpoch":
			note(aroundEpoch)
		}
		switch selected(sel, packages) {
		case storePackage + ".Mirror":
			note(aroundMirror)
		case storePackage + ".Open", storePackage + ".OpenReadOnly":
			if handed {
				note(aroundOpen)
			}
		}
		return true
	})
}

// storeLeaks looks at everything that other packages can name.
func storeLeaks(file *ast.File, note func(kind string)) {
	packages := importNames(file)
	look := func(what ast.Node) {
		ast.Inspect(what, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Field:
				if len(n.Names) > 0 && !slices.ContainsFunc(n.Names, (*ast.Ident).IsExported) {
					return false
				}
			case *ast.SelectorExpr:
				if pkg, ok := n.X.(*ast.Ident); ok && isDatabase(packages[pkg.Name]) {
					note(aroundLeak)
				}
				return false
			case *ast.Ident:
				if n.Name == "mirror" || n.Name == "memory" || n.Name == "linkIndex" {
					note(aroundLeak)
				}
			}
			return true
		})
	}
	// The names of parameters say nothing, so only their types are looked at.
	types := func(list *ast.FieldList) {
		if list != nil {
			for _, field := range list.List {
				look(field.Type)
			}
		}
	}
	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if decl.Name.IsExported() && (decl.Recv == nil || exportedReceiver(decl.Recv)) {
				types(decl.Type.Params)
				types(decl.Type.Results)
			}
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					if spec.Name.IsExported() {
						look(spec.Type)
					}
				case *ast.ValueSpec:
					if spec.Type != nil && slices.ContainsFunc(spec.Names, (*ast.Ident).IsExported) {
						look(spec.Type)
					}
				}
			}
		}
	}
}

func exportedReceiver(recv *ast.FieldList) bool {
	exported := false
	ast.Inspect(recv.List[0].Type, func(n ast.Node) bool {
		if name, ok := n.(*ast.Ident); ok && !exported {
			exported = name.IsExported()
		}
		return !exported
	})
	return exported
}
