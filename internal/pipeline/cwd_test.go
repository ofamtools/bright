package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/store"
)

func TestShellStepCwd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	eng := NewEngine(st, nil, nil)

	for cwd, want := range map[string]string{
		"~/work": filepath.Join(home, "work"),
		"~/gone": "folder does not exist: " + filepath.Join(home, "gone"),
	} {
		pipe, err := st.Create(ctx, "pipeline", "", map[string]any{
			"title": "cwd", "cwd": cwd,
			"steps": []any{map[string]any{"id": "s1", "name": "Where", "kind": "shell", "command": "pwd -L"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		run, err := eng.Run(ctx, pipe.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		for _, step := range ParseStepLogs(run) {
			out.WriteString(step.Output)
		}
		if !strings.Contains(out.String(), want) {
			t.Errorf("cwd %q: output %q, want %q", cwd, out.String(), want)
		}
	}
}
