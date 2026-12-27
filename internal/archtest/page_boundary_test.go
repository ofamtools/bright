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
	// internal/modal and internal/structdoc know nothing of Bright: text with Vim keys, and the
	// structure of JSON, CSV and Markdown.
	// internal/tui knows nothing of Bright either: it turns lines and a view that is data into cells.
	allowed := []string{"bright/internal/tui/fb", "bright/internal/tui/presenter", "bright/internal/tui/renderer", "bright/internal/tui/value", "bright/internal/tui/views", "bright/internal/domain", "bright/internal/modal", "bright/internal/structdoc", "bright/internal/render", "bright/internal/textedit", "bright/internal/view", "bright/internal/vt"}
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
			if strings.HasPrefix(name, "bright/") && !strings.HasPrefix(name+"/", "bright/internal/page/") && !slices.Contains(allowed, name) {
				t.Errorf("%s imports %s: a page asks for this with a Snapshot method or an Effect", path, name)
			}
		}
		return nil
	})
	if err != nil || seen == 0 {
		t.Fatalf("checked %d page files: %v", seen, err)
	}
}
