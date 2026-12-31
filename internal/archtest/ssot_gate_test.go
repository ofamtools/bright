package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
)

type ssotDebt struct {
	Enter     map[string]int `json:"enter"`
	KindOpen  map[string]int `json:"kindOpen"`
	PageKeys  map[string]int `json:"pageKeys"`
	KeysFirst map[string]int `json:"keysFirst"`
}

func TestNoNewBespokePageEnterHandlers(t *testing.T) {
	var debt ssotDebt
	readStrict(t, "ssot_debt.json", &debt)
	checkSSOT(t, debt.Enter, pageEnters, "use the global record.open binding", "page")
}

func TestNoNewPerKindOpenSwitch(t *testing.T) {
	var debt ssotDebt
	readStrict(t, "ssot_debt.json", &debt)
	checkSSOT(t, debt.KindOpen, kindOpeners, "route through noun.opensOn", "app", "page")
}

func TestNoNewHiddenGoPageKeys(t *testing.T) {
	var debt ssotDebt
	readStrict(t, "ssot_debt.json", &debt)
	checkSSOT(t, debt.PageKeys, pageKeys, "bind the key in minor.page.<id> in internal/catalog/bindings.go", "page")
}

func TestNoNewKeysFirstShadowing(t *testing.T) {
	var debt ssotDebt
	readStrict(t, "ssot_debt.json", &debt)
	checkSSOT(t, debt.KeysFirst, keysFirst, "give the binding in minor.page.<id> a when guard", "page")
}

// A noun's minor mode is on only for that noun, and a page's only on that page. So the guard of a
// key must not say it again. The page guards of actions (not of bindings) are not judged here.
func TestNoRedundantModeGuards(t *testing.T) {
	check := func(id, mode, when string) {
		kind, minor := strings.CutPrefix(mode, "minor.")
		guard := "focusedKind==" + kind
		if page, ok := strings.CutPrefix(mode, "minor.page."); ok {
			guard = "page==" + page
		}
		for _, clause := range strings.FieldsFunc(when, func(r rune) bool { return r == '|' || r == '&' }) {
			if minor && strings.TrimSpace(clause) == guard {
				t.Errorf("%s: mode %s already says %s, so take it out of when %q", id, mode, guard, when)
			}
		}
	}
	for _, a := range catalog.BuiltinActions() {
		if !strings.HasPrefix(a.Mode, "minor.page.") {
			check(a.ID, a.Mode, a.When)
		}
	}
	for _, b := range catalog.BuiltinBindings() {
		check(b.ID, b.Mode, b.When)
	}
}

// The ways in which the pages write keys each count, so that none of them is a way around the gate.
func TestSSOTFindersSeeEveryWayToWriteAKey(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "sample.go", `package sample
func Spec() page.Spec {
	key := func(name string) page.Key { return page.Key{Name: name} }
	add := func(in page.Intent, names ...string) { keys = append(keys, page.Key{Intent: in}) }
	add(in, "a", "b")
	for _, k := range [][2]string{{"x", "one"}, {"y", "two"}} {
		keys = append(keys, page.Key{Name: k[0]})
	}
	spec := page.Spec{KeysFirst: true, Keys: []page.Key{{Name: "c"}, key("d"), row("e")}}
	spec.KeysFirst = true
	keys = append(keys, rows([][2]string{{"v", "one"}, {"w", "two"}})...)
	return page.Spec{KeysFirst: false}
}
func rows(all [][2]string) []page.Key { return []page.Key{page.Key{Name: all[0][0]}} }
func row(name string) page.Key { return page.Key{Name: name} }
func (p *Page) other() { lookup.key("z") }
`, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	// 5 literals with the type, 1 without, 2 and 2 by helpers, 1 more for the second row of the
	// loop, and 2 for the rows that a helper gets.
	if got := len(pageKeys(file, []*ast.File{file})); got != 13 {
		t.Errorf("%d page keys, want 13", got)
	}
	if got := len(keysFirst(file, nil)); got != 2 {
		t.Errorf("%d KeysFirst, want 2", got)
	}
}

// Each file has its own ceiling. Dropping a site or deleting a file must
// lower the ceiling in the same change, so it cannot fund a later exception.
func checkSSOT(t *testing.T, debt map[string]int, find func(file *ast.File, pkg []*ast.File) []token.Pos, advice string, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		err := walkPackages(filepath.Join("..", dir), func(pkg string, fs *token.FileSet, files []*ast.File) {
			for _, f := range files {
				name := path.Join("internal", dir, sourcePath(pkg, fs, f))
				sites := find(f, files)
				if limit, ok := debt[name]; ok && limit <= 0 {
					t.Errorf("remove nonpositive ceiling for %s in ssot_debt.json", name)
				} else if len(sites) > limit {
					var lines []int
					for _, pos := range sites {
						lines = append(lines, fs.Position(pos).Line)
					}
					t.Errorf("%s lines %v: found %d, ceiling %d: %s", name, lines, len(sites), debt[name], advice)
				} else if len(sites) < debt[name] {
					t.Errorf("lower %s in ssot_debt.json from %d to %d", name, debt[name], len(sites))
				}
				delete(debt, name)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for name := range debt {
		t.Errorf("remove missing %s from ssot_debt.json", name)
	}
}

func ssotName(x ast.Expr) string {
	switch e := x.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	}
	return ""
}

func isEnter(x ast.Expr) bool {
	lit, ok := x.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	value, _ := strconv.Unquote(lit.Value)
	return value == "enter"
}

// Pages spell keys as page.Key literals (often with the type elided),
// helper calls and positional rows expanded into keys in the same declaration.
func pageEnters(file *ast.File, _ []*ast.File) (sites []token.Pos) {
	for _, decl := range file.Decls {
		buildsKeys := false
		for n := range ast.Preorder(decl) {
			if id, ok := n.(*ast.Ident); ok && id.Name == "Key" {
				buildsKeys = true
				break
			}
		}
		for n := range ast.Preorder(decl) {
			switch e := n.(type) {
			case *ast.CaseClause:
				if slices.ContainsFunc(e.List, isEnter) {
					sites = append(sites, e.Pos())
				}
			case *ast.CallExpr:
				helper := ssotName(e.Fun)
				if (helper == "key" || buildsKeys && slices.Contains([]string{"add", "cmd", "typing", "k"}, helper)) && slices.ContainsFunc(e.Args, isEnter) {
					sites = append(sites, e.Pos())
				}
			case *ast.CompositeLit:
				if !buildsKeys || (e.Type != nil && ssotName(e.Type) != "Key") {
					continue
				}
				for i, item := range e.Elts {
					if kv, ok := item.(*ast.KeyValueExpr); ok {
						if ssotName(kv.Key) == "Name" && isEnter(kv.Value) {
							sites = append(sites, kv.Pos())
						}
					} else if i == 0 && isEnter(item) {
						sites = append(sites, item.Pos())
					}
				}
			}
		}
	}
	return sites
}

// isPageKey reports whether a type is page.Key, which package page itself calls Key.
func isPageKey(file *ast.File, x ast.Expr) bool {
	if sel, ok := x.(*ast.SelectorExpr); ok {
		return ssotName(sel.X) == "page" && sel.Sel.Name == "Key"
	}
	return file.Name.Name == "page" && ssotName(x) == "Key"
}

func isPageKeys(file *ast.File, x ast.Expr) bool {
	list, ok := x.(*ast.ArrayType)
	return ok && isPageKey(file, list.Elt)
}

// keyHelper is a function that makes keys: one for each call, one for each argument from spread
// on if that is not negative, or one for each row of the tables that it gets.
type keyHelper struct {
	spread int
	table  bool
}

// keyHelpers are the functions that a file can call to make keys: those of its package, and the
// ones that it keeps in a variable.
func keyHelpers(file *ast.File, pkg []*ast.File) map[string]keyHelper {
	out := map[string]keyHelper{}
	add := func(in *ast.File, name string, typ *ast.FuncType, body *ast.BlockStmt) {
		help, one := keyHelper{spread: -1}, false
		if typ.Results != nil {
			if len(typ.Results.List) != 1 {
				return
			}
			one = isPageKey(in, typ.Results.List[0].Type)
			help.table = isPageKeys(in, typ.Results.List[0].Type)
			if !one && !help.table {
				return
			}
		}
		if body == nil || !one && !makesPageKey(in, body, nil) {
			return
		}
		many := 0
		for _, field := range typ.Params.List {
			if _, ok := field.Type.(*ast.Ellipsis); ok {
				help.spread = many
			}
			many += max(1, len(field.Names))
		}
		out[name] = help
	}
	for _, f := range pkg {
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
				add(f, fn.Name.Name, fn.Type, fn.Body)
			}
		}
	}
	for n := range ast.Preorder(file) {
		if e, ok := n.(*ast.AssignStmt); ok {
			for i, right := range e.Rhs {
				if fn, ok := right.(*ast.FuncLit); ok && i < len(e.Lhs) {
					add(file, ssotName(e.Lhs[i]), fn.Type, fn.Body)
				}
			}
		}
	}
	return out
}

func makesPageKey(file *ast.File, body ast.Node, helpers map[string]keyHelper) bool {
	for n := range ast.Preorder(body) {
		switch e := n.(type) {
		case *ast.CompositeLit:
			if isPageKey(file, e.Type) {
				return true
			}
		case *ast.CallExpr:
			if id, ok := e.Fun.(*ast.Ident); ok {
				if _, helper := helpers[id.Name]; helper {
					return true
				}
			}
		}
	}
	return false
}

// pageKeys finds the keys that a file writes in Go: literals, with their type or in a list of
// keys, what it asks of a helper that makes them, and the rows of a table that a loop turns into keys.
func pageKeys(file *ast.File, pkg []*ast.File) (sites []token.Pos) {
	helpers := keyHelpers(file, pkg)
	each := func(items []ast.Expr) {
		for _, item := range items {
			sites = append(sites, item.Pos())
		}
	}
	for n := range ast.Preorder(file) {
		switch e := n.(type) {
		case *ast.CompositeLit:
			if isPageKey(file, e.Type) {
				sites = append(sites, e.Pos())
			}
			if isPageKeys(file, e.Type) {
				for _, item := range e.Elts {
					if lit, ok := item.(*ast.CompositeLit); ok && lit.Type == nil {
						sites = append(sites, lit.Pos())
					}
				}
			}
		case *ast.CallExpr:
			id, ok := e.Fun.(*ast.Ident)
			if !ok {
				continue
			}
			help, ok := helpers[id.Name]
			switch {
			case !ok:
			case help.table:
				for _, arg := range e.Args {
					if table, ok := arg.(*ast.CompositeLit); ok {
						each(table.Elts)
					}
				}
			case help.spread < 0 || e.Ellipsis.IsValid():
				sites = append(sites, e.Pos())
			default:
				each(e.Args[min(help.spread, len(e.Args)):])
			}
		case *ast.RangeStmt:
			// What makes the key in the body counts as the first row.
			if table, ok := e.X.(*ast.CompositeLit); ok && makesPageKey(file, e.Body, helpers) {
				each(table.Elts[min(1, len(table.Elts)):])
			}
		}
	}
	return sites
}

// keysFirst finds where a page asks to get its keys before the shell.
func keysFirst(file *ast.File, _ []*ast.File) (sites []token.Pos) {
	set := func(name, value ast.Expr) {
		if ssotName(name) == "KeysFirst" && ssotName(value) != "false" {
			sites = append(sites, name.Pos())
		}
	}
	for n := range ast.Preorder(file) {
		switch e := n.(type) {
		case *ast.KeyValueExpr:
			set(e.Key, e.Value)
		case *ast.AssignStmt:
			for i, left := range e.Lhs {
				if i < len(e.Rhs) {
					set(left, e.Rhs[i])
				}
			}
		}
	}
	return sites
}

func testsKind(expr ast.Expr) bool {
	for n := range ast.Preorder(expr) {
		if cmp, ok := n.(*ast.BinaryExpr); ok && (cmp.Op == token.EQL || cmp.Op == token.NEQ) {
			// Validation against an empty or matching kind selects no destination.
			if ssotName(cmp.X) == "Kind" && isKindValue(cmp.Y) || ssotName(cmp.Y) == "Kind" && isKindValue(cmp.X) {
				return true
			}
		}
	}
	return false
}

func isKindValue(expr ast.Expr) bool {
	if lit, ok := expr.(*ast.BasicLit); ok {
		value, _ := strconv.Unquote(lit.Value)
		return value != ""
	}
	return ssotName(expr) != "Kind"
}

var openVerb = regexp.MustCompile(`^[Oo]pen([A-Z]|$)`)

func routesRecord(branch ast.Node) bool {
	for n := range ast.Preorder(branch) {
		switch e := n.(type) {
		case *ast.CallExpr:
			name := ssotName(e.Fun)
			if openVerb.MatchString(name) || name == "deepLinkRecord" || name == "switchPage" {
				return true
			}
		case *ast.CompositeLit:
			switch ssotName(e.Type) {
			case "Open", "OpenDot", "GoTo", "Follow", "OpenModal":
				return true
			}
		case *ast.BasicLit:
			if e.Value == `"record.open"` {
				return true
			}
		}
	}
	return false
}

// Kind also selects presentation, filtering and mouse hits. Count a branch
// only in an opener or when it performs navigation itself.
func kindOpeners(file *ast.File, _ []*ast.File) (sites []token.Pos) {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		// These methods implement the noun's home policy itself.
		if file.Name.Name == "app" && (fn.Name.Name == "openHome" || fn.Name.Name == "openAt") {
			continue
		}
		opener := openVerb.MatchString(fn.Name.Name) && (fn.Name.Name == "openDotTarget" || slices.ContainsFunc(fn.Type.Params.List, func(p *ast.Field) bool {
			return ssotName(p.Type) == "Record" || ssotName(p.Type) == "Ref"
		}))
		for n := range ast.Preorder(fn.Body) {
			switch e := n.(type) {
			case *ast.IfStmt:
				if !testsKind(e.Cond) {
					continue
				}
			case *ast.SwitchStmt:
				if ssotName(e.Tag) != "Kind" {
					continue
				}
			case *ast.CaseClause:
				if !slices.ContainsFunc(e.List, testsKind) {
					continue
				}
			default:
				continue
			}
			if opener || routesRecord(n) {
				sites = append(sites, n.Pos())
			}
		}
	}
	return sites
}
