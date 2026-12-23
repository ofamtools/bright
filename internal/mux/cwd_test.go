package mux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpawnCwd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := New(nil)

	info, err := m.Spawn(SpawnOptions{ID: "tilde", Command: "true", Cwd: " ~/work "})
	if err != nil {
		t.Fatalf("spawn in ~/work: %v", err)
	}
	defer m.Close("tilde")
	if want := filepath.Join(home, "work"); info.Cwd != want {
		t.Fatalf("cwd = %q, want %q", info.Cwd, want)
	}

	_, err = m.Spawn(SpawnOptions{ID: "gone", Command: "true", Cwd: "~/gone"})
	if want := "folder does not exist: " + filepath.Join(home, "gone"); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
}
