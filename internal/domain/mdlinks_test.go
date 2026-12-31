package domain_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	mdweb "github.com/ofamtools/o-mdweb"

	"ofam.dev/mabuchii/internal/domain"
)

func TestRewriteMarkdownWebLinks(t *testing.T) {
	const base = "http://127.0.0.1:7420"

	existing := map[string]bool{
		"/Users/demo/proj/main.go":     true,
		"/Users/demo/proj/README.md":   true,
		"/Users/demo/proj/diagram.mmd": true,
		"/Users/demo/proj/docs":        true,
	}
	exists := func(p string) bool { return existing[p] }

	t.Run("rewrites file:// links, existing abs path links, and backticked paths", func(t *testing.T) {
		in := strings.Join([]string{
			"See [main](file:///Users/demo/proj/main.go#L12-L20) and [spec](file:///Users/demo/proj/README.md).",
			"Also check [code](/Users/demo/proj/main.go) and [missing](/Users/demo/proj/nope.go).",
			"Direct ref `/Users/demo/proj/main.go` and doc `/Users/demo/proj/README.md` and missing `/Users/demo/proj/ghost.go`.",
			"Web route [Dash](/page/dashboard) and external [site](https://example.com/a) stay untouched.",
			"Keep backtick inside existing link label [`/Users/demo/proj/main.go`](https://example.com/x) intact.",
		}, "\n")

		got := domain.RewriteMarkdownWebLinks(in, base, exists)

		wantMainURL := base + mdweb.PathURL("/md", "/Users/demo/proj/main.go", false)
		wantReadmeURL := base + mdweb.PathURL("/md", "/Users/demo/proj/README.md", false)

		want := strings.Join([]string{
			"See [main](" + wantMainURL + "#L12-L20) and [spec](" + wantReadmeURL + ").",
			"Also check [code](" + wantMainURL + ") and [missing](/Users/demo/proj/nope.go).",
			"Direct ref [main.go](" + wantMainURL + ") and doc [README.md](" + wantReadmeURL + ") and missing `/Users/demo/proj/ghost.go`.",
			"Web route [Dash](/page/dashboard) and external [site](https://example.com/a) stay untouched.",
			"Keep backtick inside existing link label [`/Users/demo/proj/main.go`](https://example.com/x) intact.",
		}, "\n")

		if got != want {
			t.Fatalf("RewriteMarkdownWebLinks mismatch:\ngot:\n%s\n\nwant:\n%s", got, want)
		}
	})

	t.Run("preserves fenced code blocks verbatim", func(t *testing.T) {
		in := strings.Join([]string{
			"Before `/Users/demo/proj/main.go`",
			"```markdown",
			"[main](file:///Users/demo/proj/main.go)",
			"[code](/Users/demo/proj/main.go)",
			"`/Users/demo/proj/README.md`",
			"```",
			"~~~bash",
			"cat `/Users/demo/proj/main.go`",
			"~~~",
			"After [readme](file:///Users/demo/proj/README.md)",
		}, "\n")

		got := domain.RewriteMarkdownWebLinks(in, base, exists)

		wantMainURL := base + mdweb.PathURL("/md", "/Users/demo/proj/main.go", false)
		wantReadmeURL := base + mdweb.PathURL("/md", "/Users/demo/proj/README.md", false)
		want := strings.Join([]string{
			"Before [main.go](" + wantMainURL + ")",
			"```markdown",
			"[main](file:///Users/demo/proj/main.go)",
			"[code](/Users/demo/proj/main.go)",
			"`/Users/demo/proj/README.md`",
			"```",
			"~~~bash",
			"cat `/Users/demo/proj/main.go`",
			"~~~",
			"After [readme](" + wantReadmeURL + ")",
		}, "\n")

		if got != want {
			t.Fatalf("fenced block mismatch:\ngot:\n%s\n\nwant:\n%s", got, want)
		}
	})

	t.Run("empty base URL is a no-op", func(t *testing.T) {
		in := "Check [f](file:///Users/demo/proj/main.go) and `/Users/demo/proj/main.go`"
		if got := domain.RewriteMarkdownWebLinks(in, "", exists); got != in {
			t.Fatalf("empty base URL changed text: got %q, want %q", got, in)
		}
	})

	t.Run("real filesystem check detects files and directories when fileExists is nil", func(t *testing.T) {
		dir := t.TempDir()
		file := filepath.Join(dir, "notes.md")
		if err := os.WriteFile(file, []byte("# Notes\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		in := "Open `" + file + "` or `" + dir + "`"
		got := domain.RewriteMarkdownWebLinks(in, base+"/", nil)
		wantFile := base + mdweb.PathURL("/md", file, false)
		wantDir := base + mdweb.PathURL("/md", dir, true)
		want := "Open [notes.md](" + wantFile + ") or [" + filepath.Base(dir) + "](" + wantDir + ")"
		if got != want {
			t.Fatalf("real FS rewrite mismatch:\ngot:  %s\nwant: %s", got, want)
		}
	})
}

func TestPreserveCheckedBoxesDomain(t *testing.T) {
	t.Run("preserves checked markdown checkboxes and ignores fenced code", func(t *testing.T) {
		existing := strings.Join([]string{
			"# Checklist",
			"- [x] Build binary",
			"* [X]  Sign   artifact ",
			"1. [x] Publish tag",
			"```md",
			"- [x] Inside Fence",
			"```",
			"- [ ] Still open",
		}, "\n")
		incoming := strings.Join([]string{
			"# Checklist",
			"- [ ] Build binary",
			"* [ ] Sign artifact",
			"1. [ ] Publish tag",
			"- [ ] Inside Fence",
			"```md",
			"- [ ] Build binary",
			"```",
			"- [ ] Still open",
		}, "\n")

		got := domain.PreserveMarkdownCheckboxes(existing, incoming)
		want := strings.Join([]string{
			"# Checklist",
			"- [x] Build binary",
			"* [x] Sign artifact",
			"1. [x] Publish tag",
			"- [ ] Inside Fence",
			"```md",
			"- [ ] Build binary",
			"```",
			"- [ ] Still open",
		}, "\n")

		if got != want {
			t.Fatalf("PreserveMarkdownCheckboxes mismatch:\ngot:\n%s\n\nwant:\n%s", got, want)
		}
	})

	t.Run("preserves checked declarative block checklist items", func(t *testing.T) {
		existing := []any{
			map[string]any{
				"type": "checklist",
				"items": []any{
					map[string]any{"label": "Tag release", "done": true},
					map[string]any{"label": "Upgrade daemon", "done": false},
				},
			},
		}
		incoming := []any{
			map[string]any{
				"type": "checklist",
				"items": []any{
					map[string]any{"label": "  tag   release ", "done": false},
					map[string]any{"label": "Upgrade daemon", "done": false},
				},
			},
		}

		got := domain.PreserveBlockCheckboxes(existing, incoming)
		blocks := got.([]any)
		items := blocks[0].(map[string]any)["items"].([]any)
		if items[0].(map[string]any)["done"] != true {
			t.Fatalf("expected first checklist item to remain done=true, got %+v", items[0])
		}
		if items[1].(map[string]any)["done"] != false {
			t.Fatalf("expected second checklist item to remain done=false, got %+v", items[1])
		}
	})

	t.Run("PageSlug derives clean deterministic slug", func(t *testing.T) {
		if got := domain.PageSlug("Deterministic Wave B: Audit & Plan!"); got != "deterministic-wave-b-audit-plan" {
			t.Fatalf("PageSlug = %q", got)
		}
		if got := domain.PageSlug("!!!"); got != "" {
			t.Fatalf("PageSlug punctuation-only = %q, want empty", got)
		}
	})
}
