package dispatch

import (
	"path/filepath"
	"testing"
)

func TestAttachmentDirXDGAndFallback(t *testing.T) {
	dir, err := resolveAttachmentDir(
		func(k string) string {
			if k == "XDG_DATA_HOME" {
				return "/custom/xdg/data"
			}
			return ""
		},
		func() (string, error) { return "/Users/ignored", nil },
	)
	if err != nil {
		t.Fatalf("xdg dir err: %v", err)
	}
	want := filepath.Join("/custom/xdg/data", "mabuchii", "attachments")
	if dir != want {
		t.Fatalf("xdg dir = %q, want %q", dir, want)
	}

	fallback, err := resolveAttachmentDir(
		func(string) string { return "" },
		func() (string, error) { return "/Users/alice", nil },
	)
	if err != nil {
		t.Fatalf("fallback dir err: %v", err)
	}
	wantFallback := filepath.Join("/Users/alice", ".local", "share", "mabuchii", "attachments")
	if fallback != wantFallback {
		t.Fatalf("fallback dir = %q, want %q", fallback, wantFallback)
	}
}
