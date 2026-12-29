package archtest

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestPrototypesStayInMemory keeps template packages free of app state, I/O and goroutines.
func TestPrototypesStayInMemory(t *testing.T) {
	// proto/kit and proto/sample are for every model, and held to the same rule here.
	family := []string{"render", "vt", "keymap", "textedit", "domain", "proto", "proto/kit", "proto/sample"}
	banned := []string{"os", "os/exec", "net", "net/http", "syscall", "io/fs", "database/sql"}
	err := walkPackages(filepath.Join("..", "..", "internal", "proto"), func(dir string, fset *token.FileSet, files []*ast.File) {
		if dir == "gallery" || dir == "prototest" {
			return
		}
		owner, _, _ := strings.Cut(filepath.ToSlash(dir), "/")
		for _, file := range files {
			path := sourcePath(dir, fset, file)
			for _, imp := range file.Imports {
				name, _ := strconv.Unquote(imp.Path.Value)
				local, ours := strings.CutPrefix(name, "ofam.dev/mabuchii/internal/")
				own := strings.HasPrefix(local+"/", "proto/"+owner+"/")
				if slices.Contains(banned, name) || (ours && !own && !slices.Contains(family, local)) {
					t.Errorf("internal/proto/%s must not import %s", path, name)
				}
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if g, ok := n.(*ast.GoStmt); ok {
					t.Errorf("internal/proto/%s:%d starts a goroutine", path, fset.Position(g.Pos()).Line)
				}
				return true
			})
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}
