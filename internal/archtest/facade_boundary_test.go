package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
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
	aroundClient   = "client"   // talks to the daemon without daemon.Client
)

const (
	storePackage = "ofam.dev/mabuchii/internal/store"
	storeFolder  = "internal/store" // without the folders below it, which ask the Store as all others do
	daemonFolder = "internal/daemon"
	daemonPipe   = "ofam.dev/o-hostkit/rpcpipe"
)

// Everybody outside of internal/store asks the Store (see internal/store/facade.go). For a frame
// that is a store.Window, and for anything else the Store itself. There is no list of exceptions:
// a way around it is a mistake, and stops a release (scripts/release/failure-rules.json).
func TestStoreFacadeBoundary(t *testing.T) {
	found, err := storeBypasses(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range slices.Sorted(maps.Keys(found)) {
		for _, kind := range slices.Sorted(maps.Keys(found[file])) {
			t.Errorf("%s goes around the Store (%s) in %d places. Ask the Store, or a store.Window in a frame", file, kind, found[file][kind])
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
	"ofam.dev/o-hostkit/rpcpipe"
	saved "ofam.dev/mabuchii/internal/store"
)

var _ *db.DB
var _ *saved.Mirror

func f(a *saved.Store) { a.NewMirror(); a.BumpEpoch(); saved.OpenReadOnly("x") }
func ok(a *saved.Store) { a.NewWindow(); a.Get(nil, ref) }
`,
		"internal/store/below/below.go": `package below

import "database/sql"

func Count(db *sql.DB) {}
`,
		"internal/store/tables.go": `package store

import "database/sql"

type tables struct { from querier }
type querier interface { Query(string) *sql.Rows }
type cached struct { from *tables }
type plain struct { n int }
`,
		"internal/store/store.go": `package store

import "database/sql"

type Store struct { db *sql.DB; DB *sql.DB }
type memory struct { Rows *sql.Rows }

func (s *Store) Raw() (*sql.DB, error) { return s.db, nil }
func (s *Store) Look(mirror int) *mirror { return nil }
func (s *Store) inside() *sql.DB { return s.db }
func (m *memory) Inside() *sql.DB { return nil }
func (s *Store) Each(scan func(rows *sql.Rows) error) error { return nil }
func (s *Store) Helper() *cached { return nil }
func (s *Store) Number() plain { return plain{} }
func Within(run func(t tables)) {}
`,
	})
	got, err := storeBypasses(root)
	want := map[string]map[string]int{
		"internal/app/raw.go":           {aroundDatabase: 2, aroundMirror: 2, aroundEpoch: 1, aroundOpen: 1, aroundClient: 1},
		"internal/store/below/below.go": {aroundDatabase: 1},
		"internal/store/store.go":       {aroundLeak: 6},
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
	noteIn := func(rel string) func(kind string) {
		return func(kind string) {
			if found[rel] == nil {
				found[rel] = map[string]int{}
			}
			found[rel][kind]++
		}
	}
	own := map[string]*ast.File{}
	err := eachSource(root, func(rel string, src []byte) error {
		file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		if path.Dir(rel) == storeFolder {
			own[rel] = file
		} else {
			storeDetours(rel, file, noteIn(rel))
		}
		return nil
	})
	private := storePrivate(own)
	for rel, file := range own {
		storeLeaks(file, private, noteIn(rel))
	}
	return found, err
}

// storePrivate are the unexported types of internal/store through which one gets to the database
// or to what it has in memory: those that name either, and those that name one of them.
func storePrivate(files map[string]*ast.File) map[string]bool {
	private := map[string]bool{"mirror": true, "memory": true, "linkIndex": true}
	for grown := true; grown; {
		grown = false
		for _, file := range files {
			packages := importNames(file)
			for _, decl := range file.Decls {
				decl, ok := decl.(*ast.GenDecl)
				if !ok {
					continue
				}
				for _, spec := range decl.Specs {
					spec, ok := spec.(*ast.TypeSpec)
					if !ok || spec.Name.IsExported() || private[spec.Name.Name] {
						continue
					}
					eachType(spec.Type, func(t ast.Expr) {
						if givesAway(t, packages, private) && !private[spec.Name.Name] {
							private[spec.Name.Name], grown = true, true
						}
					})
				}
			}
		}
	}
	return private
}

func givesAway(t ast.Expr, packages map[string]string, private map[string]bool) bool {
	switch t := t.(type) {
	case *ast.SelectorExpr:
		pkg, ok := t.X.(*ast.Ident)
		return ok && isDatabase(packages[pkg.Name])
	case *ast.Ident:
		return private[t.Name]
	}
	return false
}

// eachType calls do for every type that is named in one, but not for the names of fields.
func eachType(what ast.Node, do func(ast.Expr)) {
	ast.Inspect(what, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Field:
			eachType(n.Type, do)
			return false
		case *ast.SelectorExpr:
			do(n)
			return false
		case *ast.Ident:
			do(n)
		}
		return true
	})
}

func isDatabase(path string) bool {
	return path == "database/sql" || strings.HasPrefix(path, "database/sql/") || path == "modernc.org/sqlite" || strings.HasPrefix(path, "modernc.org/sqlite/")
}

func storeDetours(rel string, file *ast.File, note func(kind string)) {
	packages, folder := importNames(file), path.Dir(rel)
	for _, imp := range file.Imports { // not packages: two of them can have the name _
		if from, _ := strconv.Unquote(imp.Path.Value); isDatabase(from) {
			note(aroundDatabase)
		} else if from == daemonPipe && folder != daemonFolder {
			note(aroundClient)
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
func storeLeaks(file *ast.File, private map[string]bool, note func(kind string)) {
	packages := importNames(file)
	count := func(t ast.Expr) {
		if givesAway(t, packages, private) {
			note(aroundLeak)
		}
	}
	// look leaves out the fields that only internal/store can name. What a function takes and gives
	// can be had by everybody, whatever its parameters are called.
	look := func(what ast.Node) {
		ast.Inspect(what, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncType:
				eachType(n, count)
				return false
			case *ast.Field:
				return len(n.Names) == 0 || slices.ContainsFunc(n.Names, (*ast.Ident).IsExported)
			case *ast.SelectorExpr:
				count(n)
				return false
			case *ast.Ident:
				count(n)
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
