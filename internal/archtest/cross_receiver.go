package archtest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// Both checks inspect the same production sources, independent of build tags.
func walkPackages(root string, visit func(string, *token.FileSet, []*ast.File)) error {
	fset := token.NewFileSet()
	dirs := map[string][]*ast.File{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		dir := filepath.Dir(rel)
		dirs[dir] = append(dirs[dir], file)
		return nil
	})
	if err != nil {
		return err
	}
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		visit(dir, fset, dirs[dir])
	}
	return nil
}

func sourcePath(dir string, fset *token.FileSet, file *ast.File) string {
	return filepath.ToSlash(filepath.Join(dir, filepath.Base(fset.File(file.Pos()).Name())))
}

func namedObject(t types.Type) types.Object {
	for t != nil {
		switch v := types.Unalias(t).(type) {
		case *types.Pointer:
			t = v.Elem()
		case *types.Named:
			return v.Obj()
		default:
			return nil
		}
	}
	return nil
}

// ownedState returns the package's private structs: every type with a method, every
// registered stateful struct, and every local struct one of those holds in a field.
// Without the last two, a struct could avoid the gate by having no methods.
func ownedState(pkg *types.Package, receivers map[types.Object]bool, registered []string) map[types.Object]bool {
	owned := maps.Clone(receivers)
	var queue []types.Object
	for _, name := range registered {
		if obj := pkg.Scope().Lookup(name); obj != nil {
			owned[obj] = true
			queue = append(queue, obj)
		}
	}
	for len(queue) > 0 {
		st, ok := queue[0].Type().Underlying().(*types.Struct)
		queue = queue[1:]
		if !ok {
			continue
		}
		for field := range st.Fields() {
			held := namedObject(field.Type())
			if held == nil || held.Pkg() != pkg || owned[held] {
				continue
			}
			if _, ok := held.Type().Underlying().(*types.Struct); ok {
				owned[held] = true
				queue = append(queue, held)
			}
		}
	}
	return owned
}

// CheckCrossReceiverAccess checks types with methods only.
func CheckCrossReceiverAccess(rootDir string) ([]EncapsulationViolation, error) {
	return CheckPrivateAccess(rootDir, nil)
}

// CheckPrivateAccess also covers registered state and the structs it holds. It
// resolves local fields without loading dependencies.
func CheckPrivateAccess(rootDir string, registry map[string][]string) ([]EncapsulationViolation, error) {
	var out []EncapsulationViolation
	err := walkPackages(rootDir, func(dir string, fset *token.FileSet, files []*ast.File) {
		cfg := types.Config{Error: func(error) {}}
		info := types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}, Types: map[ast.Expr]types.TypeAndValue{}}
		pkg, _ := cfg.Check(dir, fset, files, &info)
		if pkg == nil {
			return
		}
		receivers := map[types.Object]bool{}
		for _, file := range files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 {
					continue
				}
				if obj := namedObject(info.TypeOf(fn.Recv.List[0].Type)); obj != nil && obj.Pkg() == pkg {
					receivers[obj] = true
				}
			}
		}
		var registered []string
		for _, file := range files {
			registered = append(registered, registry[sourcePath(dir, fset, file)]...)
		}
		owned := ownedState(pkg, receivers, registered)
		for _, file := range files {
			path := sourcePath(dir, fset, file)
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				var owner types.Object
				constructed := map[types.Object]bool{}
				if fn.Recv != nil {
					if len(fn.Recv.List) == 0 {
						continue
					}
					owner = namedObject(info.TypeOf(fn.Recv.List[0].Type))
					if owner == nil {
						continue
					}
				} else if fn.Type.Results != nil {
					for _, res := range fn.Type.Results.List {
						constructed[namedObject(info.TypeOf(res.Type))] = true
					}
				}
				// Closures inherit the enclosing method or constructor's ownership.
				for n := range ast.Preorder(fn.Body) {
					expr, ok := n.(*ast.SelectorExpr)
					if !ok {
						continue
					}
					sel := info.Selections[expr]
					if sel == nil || sel.Kind() != types.FieldVal || sel.Obj() == nil || sel.Obj().Pkg() != pkg || sel.Obj().Exported() {
						continue
					}
					target := namedObject(sel.Recv())
					if !owned[target] || target == owner || constructed[target] {
						continue
					}
					v := EncapsulationViolation{File: path, Line: fset.Position(expr.Pos()).Line, Struct: filepath.ToSlash(dir) + "." + target.Name()}
					name := target.Name()
					if owner != nil {
						v.Rule = "cross_receiver_field"
						v.Message = fmt.Sprintf("CROSS-RECEIVER ENCAPSULATION VIOLATION: %s.%s directly accesses private field %s.%s (use a method on %s)", owner.Name(), fn.Name.Name, name, expr.Sel.Name, name)
					} else {
						v.Rule = "free_func_private_field"
						v.Message = fmt.Sprintf("FREE-FUNC ENCAPSULATION VIOLATION: func %s directly accesses private field %s.%s (move to a method on %s)", fn.Name.Name, name, expr.Sel.Name, name)
					}
					out = append(out, v)
				}
			}
		}
	})
	sortViolations(out)
	return out, err
}
