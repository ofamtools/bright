package mdweb

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderedPageLayout(t *testing.T) {
	file := "docs/report.md"
	path := `/workspace/docs/report & "notes".md`
	source := "\n# Report\n\n#### Work\n\n<&>\n"
	page := RenderFullPage(PageRenderOptions{
		IR: ParseMarkdown(source, ParseOptions{File: file}), Source: source,
		Files: []string{file}, AbsolutePath: path,
	})

	if got := strings.Count(page, `role="tab"`); got != 3 {
		t.Errorf("tab count = %d, want 3", got)
	}
	for _, snippet := range []string{
		`role="tab" id="tab-rendered" aria-controls="pane-rendered" aria-selected="true">Rendered</button>`,
		`role="tab" id="tab-source" aria-controls="pane-source" aria-selected="false" tabindex="-1">Live .md Source</button>`,
		`role="tab" id="tab-actions" aria-controls="pane-actions" aria-selected="false" tabindex="-1">Action Stream</button>`,
		`role="tabpanel" id="pane-rendered" aria-labelledby="tab-rendered" tabindex="0">`,
		`role="tabpanel" id="pane-source" aria-labelledby="tab-source" tabindex="0" hidden>`,
		`role="tabpanel" id="pane-actions" aria-labelledby="tab-actions" tabindex="0" hidden>`,
		`id="action-list"`,
		`id="live-source">` + "\n" + escapeHTML(source),
		`id="toc-rail" open>`,
		`href="#work">Work</a>`,
		`data-copy-path="/workspace/docs/report &amp; &#34;notes&#34;.md" title="Copy absolute path"`,
	} {
		if !strings.Contains(page, snippet) {
			t.Errorf("page missing %q", snippet)
		}
	}
	_, afterPicker, foundPicker := strings.Cut(page, "</select>")
	if !foundPicker || !strings.HasPrefix(strings.TrimSpace(afterPicker), `<button type="button" class="bar-btn copy-path"`) {
		t.Error("the copy path button must immediately follow the file picker")
	}
	tocAt := strings.Index(page, `id="toc-rail"`)
	mainAt := strings.Index(page, "<main ")
	if tocAt < 0 || mainAt < 0 || tocAt > mainAt {
		t.Error("the TOC rail must precede the main document")
	}
	for _, snippet := range []string{"drawer-toggle", "with-drawer", `id="drawer"`, "Source &amp; Actions"} {
		if strings.Contains(page, snippet) {
			t.Errorf("page still has old drawer markup %q", snippet)
		}
	}
}

func TestRenderedPageHidesTOCWithOneHeading(t *testing.T) {
	ir := ParseMarkdown("# Report\n", ParseOptions{File: "/workspace/report.md"})
	page := RenderFullPage(PageRenderOptions{IR: ir})
	if !strings.Contains(page, `id="toc-rail" open hidden>`) || strings.Contains(page, `<nav class="toc"`) {
		t.Error("the TOC rail must stay hidden with fewer than two headings")
	}
	if !strings.Contains(page, `data-copy-path="/workspace/report.md"`) {
		t.Error("copy path must fall back to the IR file")
	}
}

func TestRenderedProxyStrategyControls(t *testing.T) {
	ir := ParseMarkdown("# Strategies\n", ParseOptions{File: "strategies.md"})
	for _, mode := range []string{"", "shot"} {
		page := RenderFullPage(PageRenderOptions{IR: ir, BasePath: "/md", SideBySideProxyMode: mode})
		if mode == "" {
			mode = "classic"
		}
		for _, want := range []string{
			"</header>\n<div class=\"proxy-bar\">", `id="proxy-prev"`, `id="proxy-next"`,
			`id="proxy-mode-select"`, `id="proxy-route-hint"`, `id="proxy-lab-link" href="/md/proxy/lab" target="_blank"`,
			`id="sbs-proxy-prev"`, `id="sbs-proxy-next"`, `id="sbs-proxy-select"`, `id="sbs-proxy-badges"`,
			`id="sbs-proxy-lab" href="/md/proxy/lab" target="_blank"`,
			`"sideBySideProxyBar":true`, `"sideBySideProxyMode":"` + mode + `"`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("mode %q: missing %s", mode, want)
			}
		}
		for _, strategy := range []string{"classic", "static", "origin", "sub", "site", "shim", "sw", "render", "shot"} {
			if got := strings.Count(page, `data-proxy-mode="`+strategy+`"`); got != 2 {
				t.Errorf("%s badges = %d, want one per surface", strategy, got)
			}
		}
		if strings.Count(page, `role="radiogroup" aria-label="Proxy strategy"`) != 2 ||
			strings.Count(page, `aria-checked="true" data-proxy-mode="`+mode+`"`) != 2 ||
			strings.Count(page, `value="`+mode+`" selected`) != 2 {
			t.Error("both surfaces must render accessible controls with the configured selection")
		}
	}
}

func TestRenderedProxyStrategyOptOut(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "strategies.md"), "# Strategies\n")
	for _, opts := range []Config{
		{DisableSideBySideProxyBar: true}, {DisableSideBySideProxy: true}, {DisableSideBySide: true},
	} {
		opts.RootDir, opts.BasePath, opts.SideBySideProxyMode = root, "/md", "origin"
		h := NewHandler(opts)
		t.Cleanup(h.Close)
		response := httptest.NewRecorder()
		h.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/md/view?file=strategies.md", nil))
		if response.Code != http.StatusOK {
			t.Fatalf("view status = %d", response.Code)
		}
		page := response.Body.String()
		for _, unwanted := range []string{`class="proxy-bar"`, `class="sbs-proxy-controls"`, `data-proxy-mode=`} {
			if strings.Contains(page, unwanted) {
				t.Errorf("%+v: unexpected %s", opts, unwanted)
			}
		}
		if !strings.Contains(page, `"sideBySideProxyBar":false`) || !strings.Contains(page, `"sideBySideProxyMode":"origin"`) {
			t.Error("opt-out and configured strategy must reach the view bootstrap")
		}
	}
}
