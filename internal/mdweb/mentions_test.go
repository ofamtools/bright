package mdweb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Paths of Markdown files open in the viewer, however they are written.
func TestMarkdownPathsBecomeLinks(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("HOME", repo)
	for _, dir := range []string{".git", "docs/plans"} {
		if err := os.MkdirAll(filepath.Join(repo, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"README.md", "docs/a_b.md", "docs/plans/next.md"} {
		if err := os.WriteFile(filepath.Join(repo, f), []byte("# x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	doc := filepath.Join(repo, "docs/plans/now.md")
	link := func(p, text string) string {
		path, fragment, cut := strings.Cut(p, "#")
		if cut {
			fragment = "#" + fragment
		}
		return `<a href="` + ViewURL("/md", filepath.Join(repo, path)) + fragment + `">` + text + `</a>`
	}
	abs := filepath.Join(repo, "docs/a_b.md")
	cases := []struct{ name, src, want string }{
		{"absolute in text", "See " + abs + ".", "See " + link("docs/a_b.md", abs) + "."},
		{"absolute in code", "`" + abs + "`", "<code>" + link("docs/a_b.md", abs) + "</code>"},
		{"line number stays text", abs + ":12", link("docs/a_b.md", abs) + ":12"},
		{"home", "(~/README.md)", "(" + link("README.md", "~/README.md") + ")"},
		{"file URL", "file://" + abs, link("docs/a_b.md", "file://"+abs)},
		{"next to the document", "next.md#two", link("docs/plans/next.md#two", "next.md#two")},
		{"from the top of the repo", "`docs/a_b.md`", "<code>" + link("docs/a_b.md", "docs/a_b.md") + "</code>"},
		{"code block", "```\ncat " + abs + "\n```", "cat " + link("docs/a_b.md", abs)},
		{"written link", "[it](" + abs + "#two)", link("docs/a_b.md#two", "it")},
		{"written home link", "[it](~/README.md)", link("README.md", "it")},
		{"no link in a link", "[README.md](https://example.com)", ">README.md</a>"},
		{"missing file", "gone.md", "<p data-line=\"1\">gone.md</p>"},
		{"longer name", "README.md.bak", "README.md.bak</p>"},
		{"web address", "https://example.com/README.md", "https://example.com/README.md</p>"},
	}
	for _, tc := range cases {
		body, _ := RenderDocumentHTML(ParseMarkdown(tc.src, ParseOptions{File: doc}), "/md", doc)
		if !strings.Contains(body, tc.want) {
			t.Errorf("%s: missing %q in\n%s", tc.name, tc.want, body)
		}
	}
}
