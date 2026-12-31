package archtest

import (
	"go/ast"
	"go/token"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"
)

type ssotDebt struct {
	Enter    map[string]int `json:"enter"`
	KindOpen map[string]int `json:"kindOpen"`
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

// Each file has its own ceiling. Dropping a site or deleting a file must
// lower the ceiling in the same change, so it cannot fund a later exception.
func checkSSOT(t *testing.T, debt map[string]int, find func(*ast.File) []token.Pos, advice string, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		err := walkPackages(filepath.Join("..", dir), func(pkg string, fs *token.FileSet, files []*ast.File) {
			for _, f := range files {
				name := path.Join("internal", dir, sourcePath(pkg, fs, f))
				sites := find(f)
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
func pageEnters(file *ast.File) (sites []token.Pos) {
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
func kindOpeners(file *ast.File) (sites []token.Pos) {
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
