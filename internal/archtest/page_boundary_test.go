package archtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Pages read a Snapshot and return Effects, so they never need the app, the store or the
// dispatcher. Anything new they import should be a deliberate choice here.
func TestPagePackagesStayIndependent(t *testing.T) {
	// internal/view is the shared renderer for layouts that are data. It reads only what a
	// page hands it.
	// internal/modal and internal/structdoc know nothing of Mabuchii: text with Vim keys, and the
	// structure of JSON, CSV and Markdown.
	// internal/tui knows nothing of Mabuchii either: it turns lines and a view that is data into cells.
	// internal/tries counts the tries of a release the same way for the book and for the pages. It reads
	// only what it is handed.
	allowed := []string{"ofam.dev/o-tui/fb", "ofam.dev/o-tui/presenter", "ofam.dev/o-tui/renderer", "ofam.dev/o-tui/value", "ofam.dev/o-tui/views", "ofam.dev/mabuchii/internal/domain", "ofam.dev/mabuchii/internal/extrpc", "ofam.dev/mabuchii/internal/keymap", "ofam.dev/o-edit/modal", "ofam.dev/o-edit/structdoc", "ofam.dev/mabuchii/internal/render", "ofam.dev/o-edit/textedit", "ofam.dev/mabuchii/internal/tries", "ofam.dev/mabuchii/internal/view", "ofam.dev/o-term/vt"}
	seen := 0
	err := filepath.WalkDir(filepath.Join("..", "page"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		seen++
		for _, spec := range f.Imports {
			name, _ := strconv.Unquote(spec.Path.Value)
			if strings.HasPrefix(name, "ofam.dev/mabuchii/") && !strings.HasPrefix(name+"/", "ofam.dev/mabuchii/internal/page/") && !slices.Contains(allowed, name) {
				t.Errorf("%s imports %s: a page asks for this with a Snapshot method or an Effect", path, name)
			}
		}
		return nil
	})
	if err != nil || seen == 0 {
		t.Fatalf("checked %d page files: %v", seen, err)
	}
}
