package archtest

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The modal input library is made to be used outside Bright, so it imports nothing of it. See
// docs/reports/modal-input-lib-report.md.
func TestModalLibraryStandsAlone(t *testing.T) {
	for _, dir := range []string{"modal", "structdoc", "textedit"} {
		files, _ := filepath.Glob(filepath.Join("..", dir, "*.go"))
		if len(files) == 0 {
			t.Errorf("there is no package %s", dir)
		}
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, spec := range f.Imports {
				if name, _ := strconv.Unquote(spec.Path.Value); strings.HasPrefix(name, "bright/") {
					t.Errorf("%s imports %s, so other programs can not use the package", path, name)
				}
			}
		}
	}
}
