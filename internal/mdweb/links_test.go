package mdweb

import (
	"strings"
	"testing"
)

func TestResolveLink(t *testing.T) {
	abs := LinkContext{BasePath: "/md", DocFile: "/Users/me/docs/plan.md"}
	rel := LinkContext{DocFile: "docs/plan.md"}
	cases := []struct {
		name string
		lc   LinkContext
		href string
		want string
	}{
		{"external http", abs, "https://example.com/a.md", "https://example.com/a.md"},
		{"mailto", abs, "mailto:a@example.com", "mailto:a@example.com"},
		{"tel", abs, "tel:+123", "tel:+123"},
		{"data", abs, "data:text/plain,hi", "data:text/plain,hi"},
		{"javascript", abs, "javascript:alert(1)", "javascript:alert(1)"},
		{"fragment only", abs, "#top", "#top"},
		{"already routed", abs, "/md/view?file=%2Fx.md", "/md/view?file=%2Fx.md"},
		{"protocol relative", abs, "//example.com/x", "//example.com/x"},
		{"empty", abs, "", ""},

		{"markdown sibling", abs, "other.md", "/md/view?file=%2FUsers%2Fme%2Fdocs%2Fother.md"},
		{"markdown keeps fragment", abs, "../notes/a.md#sec-2", "/md/view?file=%2FUsers%2Fme%2Fnotes%2Fa.md#sec-2"},
		{"mermaid", abs, "./flow.mmd", "/md/view?file=%2FUsers%2Fme%2Fdocs%2Fflow.mmd"},
		{"image", abs, "img/a b.png", "/md/files/Users/me/docs/img/a%20b.png"},
		{"escaped href", abs, "img/a%20b.png", "/md/files/Users/me/docs/img/a%20b.png"},
		{"directory", abs, "assets/", "/md/files/Users/me/docs/assets/"},
		{"parent directory", abs, "..", "/md/files/Users/me/"},
		{"html keeps fragment", abs, "site/index.html#intro", "/md/files/Users/me/docs/site/index.html#intro"},
		{"other file keeps query", abs, "data.json?v=2", "/md/files/Users/me/docs/data.json?v=2"},
		{"go source", abs, "../main.go", "/md/files/Users/me/main.go"},

		{"rooted markdown", rel, "sub/b.md#x", "/view?file=docs%2Fsub%2Fb.md#x"},
		{"rooted up to root", rel, "../README.md", "/view?file=README.md"},
		{"rooted file", rel, "report.pdf", "/files/docs/report.pdf"},
		{"rooted directory is root", rel, "../", "/files/"},
		{"rooted escape left alone", rel, "../../etc/passwd", "../../etc/passwd"},
	}
	for _, tc := range cases {
		if got := tc.lc.ResolveLink(tc.href); got != tc.want {
			t.Errorf("%s: ResolveLink(%q) = %q, want %q", tc.name, tc.href, got, tc.want)
		}
	}
}

func TestResolveImage(t *testing.T) {
	abs := LinkContext{BasePath: "/md", DocFile: "/Users/me/docs/plan.md"}
	cases := []struct {
		lc        LinkContext
		src, want string
	}{
		{abs, "shots/one.png", "/md/files/Users/me/docs/shots/one.png"},
		{abs, "../logo.svg", "/md/files/Users/me/logo.svg"},
		{abs, "https://example.com/x.png", "https://example.com/x.png"},
		{abs, "data:image/png;base64,AAAA", "data:image/png;base64,AAAA"},
		{abs, "/md/files/x.png", "/md/files/x.png"},
		{LinkContext{DocFile: "demo.md"}, "images/logo.svg", "/files/images/logo.svg"},
		// An indexed document outside the served root keeps the legacy route.
		{LinkContext{DocFile: "/elsewhere/doc.md", AssetsViaQuery: true}, "a.png", "/assets?file=%2Felsewhere%2Fdoc.md&src=a.png"},
	}
	for _, tc := range cases {
		if got := tc.lc.ResolveImage(tc.src); got != tc.want {
			t.Errorf("ResolveImage(%q) = %q, want %q", tc.src, got, tc.want)
		}
	}
}

func TestRenderRewritesRelativeLinksAndImages(t *testing.T) {
	src := "See [the spec](specs/api.md#auth), [site](out/index.html) and [ext](https://example.com).\n\n![shot](img/s.png)\n"
	ir := ParseMarkdown(src, ParseOptions{File: "/w/doc.md"})
	body, _ := RenderDocumentHTML(ir, "/md", "/w/doc.md")
	for _, want := range []string{
		`href="/md/view?file=%2Fw%2Fspecs%2Fapi.md#auth"`,
		`href="/md/files/w/out/index.html"`,
		`href="https://example.com" target="_blank"`,
		`src="/md/files/w/img/s.png"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered body missing %q\n%s", want, body)
		}
	}
}
