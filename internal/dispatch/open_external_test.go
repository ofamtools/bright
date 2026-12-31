package dispatch_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// With MABUCHII_NO_EXEC=1 no action may open anything on the real machine. The fake
// openers record what they are asked to open, and the second half proves that they work.
func TestNoExecNeverOpensLinks(t *testing.T) {
	st, _, d := newGateway(t, nil)
	bin := t.TempDir()
	opened := filepath.Join(bin, "opened")
	script := "#!/bin/sh\necho \"$@\" >> '" + opened + "'\n"
	for _, name := range []string{"open", "xdg-open", "mtm"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)

	ctx := context.Background()
	open := func(kind, action, prop string) {
		t.Helper()
		rec, err := st.Create(ctx, kind, "noexec-"+kind, map[string]any{"title": kind, prop: "fake://" + kind})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Execute(ctx, action, map[string]any{"id": rec.ID}); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	open("service", "service.open", "url")
	open("link", "link.open", "url")
	open("pr", "pr.open", "url")
	open("video", "video.play", "path")
	open("document", "document.open", "path")
	time.Sleep(300 * time.Millisecond) // links open in the background
	if got, err := os.ReadFile(opened); err == nil {
		t.Fatalf("opened with MABUCHII_NO_EXEC=1: %s", got)
	}

	// Even when MABUCHII_NO_EXEC is unset, running under `go test` must never open real links.
	t.Setenv("MABUCHII_NO_EXEC", "")
	if _, err := d.Execute(ctx, "pr.open", map[string]any{"id": "noexec-pr"}); err != nil {
		t.Fatalf("pr.open with unset MABUCHII_NO_EXEC: %v", err)
	}
	time.Sleep(250 * time.Millisecond)
	if got, err := os.ReadFile(opened); err == nil {
		t.Fatalf("opened inside go test with MABUCHII_NO_EXEC unset: %s", got)
	}

	// Explicit MABUCHII_NO_EXEC=0 lets tests verify the real opener against the fake PATH script.
	t.Setenv("MABUCHII_NO_EXEC", "0")
	if _, err := d.Execute(ctx, "service.open", map[string]any{"id": "noexec-service"}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if got, _ := os.ReadFile(opened); strings.Contains(string(got), "fake://service") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("service.open must open its link when MABUCHII_NO_EXEC=0")
		}
	}
}
