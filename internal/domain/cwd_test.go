package domain

import (
	"path/filepath"
	"testing"
)

func TestResolveCwd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for in, want := range map[string]string{
		"":              "",
		"   ":           "",
		"~":             home,
		"~/proj/bright": filepath.Join(home, "proj/bright"),
		" ~/proj \n":    filepath.Join(home, "proj"),
		"/abs/path ":    "/abs/path",
		"rel/path":      "rel/path",
		"~other/x":      "~other/x",
		"/a/~/b":        "/a/~/b",
	} {
		if got := ResolveCwd(in); got != want {
			t.Errorf("ResolveCwd(%q) = %q, want %q", in, got, want)
		}
	}
}
