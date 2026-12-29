package buildinfo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveExecutablePathRespectsPathOrder(t *testing.T) {
	first, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	second, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeExe := func(dir, name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	earlierBright := writeExe(first, "bright")
	laterMab := writeExe(second, "mab")

	// Earlier PATH directory's bright must win over later PATH directory's mab.
	t.Setenv("PATH", first+string(os.PathListSeparator)+second)
	got, err := ResolveExecutablePath()
	if err != nil {
		t.Fatalf("ResolveExecutablePath: %v", err)
	}
	if got != earlierBright {
		t.Fatalf("ResolveExecutablePath() = %q, want earlier PATH bright %q (not later mab %q)", got, earlierBright, laterMab)
	}

	// Within the same directory, mab takes precedence over bright.
	earlierMab := writeExe(first, "mab")
	got, err = ResolveExecutablePath()
	if err != nil {
		t.Fatalf("ResolveExecutablePath same dir: %v", err)
	}
	if got != earlierMab {
		t.Fatalf("ResolveExecutablePath() = %q, want same-dir mab %q", got, earlierMab)
	}
}
