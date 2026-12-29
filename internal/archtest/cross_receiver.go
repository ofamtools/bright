package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	oarch "ofam.dev/o-archtest"
)

// CheckCrossReceiverAccess checks types with methods only.
func CheckCrossReceiverAccess(rootDir string) ([]EncapsulationViolation, error) {
	return oarch.CheckCrossReceiverAccess(rootDir)
}

// CheckPrivateAccess covers registered state and the structs it holds.
func CheckPrivateAccess(rootDir string, registry map[string][]string) ([]EncapsulationViolation, error) {
	return oarch.CheckPrivateAccess(rootDir, registry)
}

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
