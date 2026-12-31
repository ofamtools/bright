package archtest

import (
	"go/ast"
	"go/token"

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
	return oarch.WalkPackages(root, visit)
}

func sourcePath(dir string, fset *token.FileSet, file *ast.File) string {
	return oarch.SourcePath(dir, fset, file)
}
