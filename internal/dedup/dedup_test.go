package dedup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComputeContentHash(t *testing.T) {
	body := strings.Repeat("architecture notes ", 6)
	h1, n1 := ComputeContentHash("context", map[string]any{"body": body}, nil)
	if len(h1) != 64 || n1 != len(body) {
		t.Fatalf("body hash = (%q, %d), want 64-char sha256 and len %d", h1, n1, len(body))
	}
	h2, _ := ComputeContentHash("context", map[string]any{"body": body}, nil)
	if h1 != h2 {
		t.Fatalf("same body produced different hashes: %s vs %s", h1, h2)
	}

	// Title-only records produce no content hash so they never falsely dedup.
	if h, n := ComputeContentHash("document", map[string]any{"title": "Untitled"}, nil); h != "" || n != 0 {
		t.Fatalf("title-only hash = (%q, %d), want empty", h, n)
	}

	// Two files at different paths with identical file bytes produce the same content hash.
	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.md")
	f2 := filepath.Join(dir, "b.md")
	payload := []byte(strings.Repeat("shared pipeline doc content\n", 4))
	if err := os.WriteFile(f1, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	hf1, nf1 := ComputeContentHash("document", map[string]any{"path": f1}, nil)
	hf2, nf2 := ComputeContentHash("document", map[string]any{"path": f2}, nil)
	if hf1 == "" || hf1 != hf2 || nf1 != len(payload) || nf2 != len(payload) {
		t.Fatalf("identical files hash mismatch: (%s,%d) vs (%s,%d)", hf1, nf1, hf2, nf2)
	}
}

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		pattern, target string
		want            bool
	}{
		{"**/.local/share/bright/runs/**", "/Users/me/.local/share/bright/runs/run-1/manifest.json", true},
		{"**/.cache/bright-release/**", "/Users/me/.cache/bright-release/programs/bright-v1", true},
		{"/private/tmp/**", "/private/tmp/scratch/out.md", true},
		{"/private/tmp/**", "/tmp/server.md", false},
		{"*.log", "/var/log/app.log", true},
		{"*.log", "/var/log/app.md", false},
	}
	for _, tc := range cases {
		if got := MatchGlob(tc.pattern, tc.target); got != tc.want {
			t.Errorf("MatchGlob(%q, %q) = %v, want %v", tc.pattern, tc.target, got, tc.want)
		}
	}
}

func TestIgnoreMatcherHashRegexGlobAndScope(t *testing.T) {
	body := strings.Repeat("noisy repeated report ", 5)
	hash, _ := ComputeContentHash("document", map[string]any{"body": body}, nil)
	m := NewIgnoreMatcher([]Rule{
		{ID: "r1", Title: "By Hash", MatchKind: MatchKindHash, Pattern: strings.ToUpper(hash), Enabled: true},
		{ID: "r2", Title: "By Regex", MatchKind: MatchKindRegex, Pattern: `manifest\.json$`, TargetKind: "document", ProjectID: "proj-a", Enabled: true},
		{ID: "r3", Title: "By Glob", MatchKind: MatchKindGlob, Pattern: "**/.local/share/bright/runs/**", Enabled: true},
		{ID: "r4", Title: "Disabled", MatchKind: MatchKindGlob, Pattern: "**/disabled/**", Enabled: false},
	})
	if m.Len() != 3 {
		t.Fatalf("Len = %d, want 3", m.Len())
	}
	if r, ok := m.Match("document", hash, map[string]any{"body": body}); !ok || r.ID != "r1" {
		t.Fatalf("hash match = (%+v, %v), want r1", r, ok)
	}
	if r, ok := m.Match("document", "", map[string]any{"path": "/work/manifest.json"}, "proj-a"); !ok || r.ID != "r2" {
		t.Fatalf("regex scoped match = (%+v, %v), want r2", r, ok)
	}
	if _, ok := m.Match("document", "", map[string]any{"path": "/work/manifest.json"}, "proj-b"); ok {
		t.Fatal("regex rule scoped to proj-a should not match proj-b")
	}
	if _, ok := m.Match("link", "", map[string]any{"url": "https://x/manifest.json"}, "proj-a"); ok {
		t.Fatal("regex rule restricted to targetKind=document should not match link")
	}
	if r, ok := m.Match("document", "", map[string]any{"path": "/Users/me/.local/share/bright/runs/r9/out.md"}); !ok || r.ID != "r3" {
		t.Fatalf("glob match = (%+v, %v), want r3", r, ok)
	}
	if _, ok := m.Match("document", "", map[string]any{"path": "/a/disabled/x.md"}); ok {
		t.Fatal("disabled rule must not match")
	}
}
