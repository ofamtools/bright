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
	_ = writeExe(first, "bright")
	laterMabu := writeExe(second, "mabu")

	// Obsolete bright binaries are ignored, so resolution falls through to later PATH mabu.
	t.Setenv("PATH", first+string(os.PathListSeparator)+second)
	got, err := ResolveExecutablePath()
	if err != nil {
		t.Fatalf("ResolveExecutablePath: %v", err)
	}
	if got != laterMabu {
		t.Fatalf("ResolveExecutablePath() = %q, want later PATH mabu %q (ignoring obsolete bright)", got, laterMabu)
	}

	// Earlier PATH directory's mabuchii must win over later PATH directory's mabu.
	earlierMabuchii := writeExe(first, "mabuchii")
	got, err = ResolveExecutablePath()
	if err != nil {
		t.Fatalf("ResolveExecutablePath earlier dir: %v", err)
	}
	if got != earlierMabuchii {
		t.Fatalf("ResolveExecutablePath() = %q, want earlier PATH mabuchii %q (not later mabu %q)", got, earlierMabuchii, laterMabu)
	}

	// Within the same directory, precedence is mabu > mab > mabuchii.
	earlierMab := writeExe(first, "mab")
	got, err = ResolveExecutablePath()
	if err != nil {
		t.Fatalf("ResolveExecutablePath same dir: %v", err)
	}
	if got != earlierMab {
		t.Fatalf("ResolveExecutablePath() = %q, want same-dir mab %q", got, earlierMab)
	}
	earlierMabu := writeExe(first, "mabu")
	got, err = ResolveExecutablePath()
	if err != nil {
		t.Fatalf("ResolveExecutablePath same dir: %v", err)
	}
	if got != earlierMabu {
		t.Fatalf("ResolveExecutablePath() = %q, want same-dir mabu %q", got, earlierMabu)
	}
}

func TestResolveExecutablePathSkipsEmptyAndRelativeEntries(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cwd, abs := filepath.Join(root, "cwd"), filepath.Join(root, "abs")
	want := filepath.Join(abs, "mabuchii")
	for _, p := range []string{filepath.Join(cwd, "mabu"), filepath.Join(cwd, "sub", "mabu"), filepath.Join(cwd, "mab"), filepath.Join(cwd, "sub", "mab"), want} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(cwd)

	sep := string(os.PathListSeparator)
	for _, entry := range []string{"", ".", "sub"} {
		t.Setenv("PATH", entry+sep+abs)
		if got, err := ResolveExecutablePath(); err != nil || got != want {
			t.Errorf("entry %q before %q: got %q, %v; want %q", entry, abs, got, err, want)
		}
		t.Setenv("PATH", entry+sep)
		if got, err := ResolveExecutablePath(); err == nil {
			t.Errorf("only entry %q: got %q, want an error", entry, got)
		}
	}
}
