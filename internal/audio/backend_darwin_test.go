package audio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bright/internal/domain"
)

func TestMediaControlPicksTheToolByApp(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	b := &darwinBackend{}
	tool := func(name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	check := func(app, want string) {
		t.Helper()
		got, err := b.MediaControl(t.Context(), app, domain.MediaOpNext)
		if err != nil {
			got = err.Error()
		}
		if !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q in it", app, got, want)
		}
	}

	check("Chrome", "brew install media-control")
	tool("osascript", "exit 0")
	tool("nowplaying-cli", `[ "$1" = next ]`)
	check("Chrome", "via nowplaying-cli")
	tool("media-control", `[ "$1" = next-track ]`)
	check("Chrome", "via media-control")
	check("Now Playing", "via media-control")
	check("spotify", "spotify: next")
	tool("media-control", "echo nothing plays; exit 1")
	tool("nowplaying-cli", "echo nothing plays; exit 1")
	check("Chrome", "nothing plays")
}
