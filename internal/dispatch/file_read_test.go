package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestReadFileFindsTheFileOfARecord(t *testing.T) {
	st, d, _ := finderGateway(t)
	ctx := context.Background()
	dir := t.TempDir()
	manifest := filepath.Join(dir, "plan.json")
	if err := os.WriteFile(manifest, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	run, err := st.Create(ctx, "run", "r1", map[string]any{"title": "R", "worktreePath": dir, "manifestPath": manifest})
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		args map[string]any
		path string
		says string
	}{
		"a file before a folder":  {map[string]any{"kind": "run", "id": run.ID}, manifest, "json"},
		"the property that I say": {map[string]any{"kind": "run", "id": run.ID, "property": "worktreePath"}, dir, "folder"},
		"a path of its own":       {map[string]any{"path": manifest}, manifest, "json"},
	} {
		res, err := d.Execute(ctx, "record.read_file", c.args)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := domain.FormatValue(res.Meta["path"]); got != c.path || !strings.Contains(res.Message, c.says) {
			t.Errorf("%s: %q, says %q", name, got, res.Message)
		}
	}
	if _, err := d.Execute(ctx, "record.read_file", map[string]any{"path": filepath.Join(dir, "none.md")}); err == nil || !strings.Contains(err.Error(), "is gone") {
		t.Errorf("a file that is gone says %v", err)
	}
	if _, err := d.Execute(ctx, "file.pick", map[string]any{"path": dir}); err == nil || !strings.Contains(err.Error(), "window") {
		t.Errorf("the picker without a window says %v", err)
	}
}
