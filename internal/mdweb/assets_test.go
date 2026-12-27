package mdweb

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAssetOverrideDirectoryPrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("BRIGHT_MDWEB_DIR", "")
	wantDefault := filepath.Join(home, ".config", "bright", "mdweb")
	if got := resolveAssetsDir(""); got != wantDefault {
		t.Fatalf("default override directory = %q, want %q", got, wantDefault)
	}

	envDir, explicitDir := t.TempDir(), t.TempDir()
	t.Setenv("BRIGHT_MDWEB_DIR", envDir)
	if got := resolveAssetsDir(""); got != envDir {
		t.Fatalf("environment override directory = %q, want %q", got, envDir)
	}
	if got := resolveAssetsDir(explicitDir); got != explicitDir {
		t.Fatalf("explicit override directory = %q, want %q", got, explicitDir)
	}
}

func TestAssetOverridesReadFreshBytes(t *testing.T) {
	dir := t.TempDir()
	h := NewHandler(Config{AssetsDir: dir, BasePath: "/md"})
	t.Cleanup(h.Close)
	get := func(route, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, route, nil)
		req.Header.Set("If-None-Match", etag)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for _, tt := range []struct {
		name string
		data []byte
	}{
		{"app.css", AppCSS},
		{"app.js", AppJS},
		{"side_by_side.js", SideBySideJS},
		{"index.js", IndexJS},
		{"index_picker.js", IndexPickerJS},
	} {
		t.Run(tt.name, func(t *testing.T) {
			route := "/md/static/" + tt.name
			original := get(route, "")
			embeddedETag := original.Header().Get("ETag")
			embeddedCache := original.Header().Get("Cache-Control")
			if original.Code != http.StatusOK || original.Body.String() != string(tt.data) ||
				embeddedETag == "" || embeddedCache != "public, max-age=300, must-revalidate" {
				t.Fatalf("embedded asset status = %d, headers = %v", original.Code, original.Header())
			}

			override := filepath.Join(dir, tt.name)
			mustWriteFile(t, override, "/* v1 */")
			first := get(route, embeddedETag)
			firstETag := first.Header().Get("ETag")
			if first.Code != http.StatusOK || first.Body.String() != "/* v1 */" ||
				firstETag == "" || firstETag == embeddedETag || first.Header().Get("Cache-Control") != "no-cache" {
				t.Fatalf("first disk asset status = %d, headers = %v, body = %q", first.Code, first.Header(), first.Body)
			}

			mustWriteFile(t, override, "/* v2 */")
			updated := get(route, firstETag)
			updatedETag := updated.Header().Get("ETag")
			if updated.Code != http.StatusOK || updated.Body.String() != "/* v2 */" || updatedETag == "" || updatedETag == firstETag {
				t.Fatalf("updated disk asset status = %d, headers = %v, body = %q", updated.Code, updated.Header(), updated.Body)
			}
			if unchanged := get(route, updatedETag); unchanged.Code != http.StatusNotModified || unchanged.Body.Len() != 0 {
				t.Fatalf("conditional disk request status = %d, body length = %d", unchanged.Code, unchanged.Body.Len())
			}

			if err := os.Remove(override); err != nil {
				t.Fatal(err)
			}
			fallback := get(route, updatedETag)
			if fallback.Code != http.StatusOK || fallback.Body.String() != string(tt.data) ||
				fallback.Header().Get("ETag") != embeddedETag || fallback.Header().Get("Cache-Control") != embeddedCache {
				t.Fatalf("embedded fallback status = %d, headers = %v", fallback.Code, fallback.Header())
			}
			overrideURL := route + "?overrides=" + tt.name
			if stale := get(overrideURL, updatedETag); stale.Code != http.StatusOK || stale.Header().Get("Cache-Control") != "no-cache" {
				t.Fatalf("fallback at the override URL status = %d, headers = %v", stale.Code, stale.Header())
			}
		})
	}
}

func TestAssetOverrideLinksRefreshWithPage(t *testing.T) {
	root, assets := t.TempDir(), t.TempDir()
	filename := "a & b.md"
	doc := filepath.Join(root, filename)
	mustWriteFile(t, doc, "# Example\n")
	h := NewHandler(Config{RootDir: root, AssetsDir: assets, BasePath: "/md"})
	t.Cleanup(h.Close)

	get := func(route string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, route, nil))
		return rec
	}
	viewURL := "/md/view?file=" + url.QueryEscape(filename)
	for _, route := range []string{viewURL, "/md/index"} {
		page := get(route)
		body := page.Body.String()
		if page.Code != http.StatusOK || !strings.Contains(body, `href="/md/static/app.css"`) || strings.Contains(body, "/static/custom.css") {
			t.Fatalf("page %q should link just the embedded stylesheet, status = %d", route, page.Code)
		}
		if route == viewURL && !strings.Contains(body, `data-copy-path="`+escapeHTML(doc)+`"`) {
			t.Fatalf("view %q is missing the resolved absolute copy path %q", route, doc)
		}
	}

	mustWriteFile(t, filepath.Join(assets, "app.css"), "/* app */")
	custom := filepath.Join(assets, "custom.css")
	mustWriteFile(t, custom, "/* custom */")
	const overrideQuery = "?overrides=app.css,custom.css"
	for _, route := range []string{viewURL, "/md/index"} {
		page := get(route)
		body := page.Body.String()
		appIndex := strings.Index(body, `href="/md/static/app.css`+overrideQuery+`"`)
		customIndex := strings.Index(body, `href="/md/static/custom.css`+overrideQuery+`"`)
		if page.Code != http.StatusOK || appIndex == -1 || customIndex <= appIndex {
			t.Fatalf("page %q should link both disk stylesheets in order, status = %d", route, page.Code)
		}
	}
	customURL := "/md/static/custom.css" + overrideQuery
	if res := get(customURL); res.Code != http.StatusOK || res.Body.String() != "/* custom */" || res.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("custom stylesheet status = %d, headers = %v, body = %q", res.Code, res.Header(), res.Body)
	}
	if err := os.Remove(custom); err != nil {
		t.Fatal(err)
	}
	if res := get(customURL); res.Code != http.StatusNotFound || res.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("removed custom stylesheet status = %d, headers = %v", res.Code, res.Header())
	}
	if page := get(viewURL); strings.Contains(page.Body.String(), "/static/custom.css") {
		t.Fatal("document still links the removed custom stylesheet")
	}
}

func TestAssetsProxyStrategyStyles(t *testing.T) {
	css := string(AppCSS)
	for _, want := range []string{
		`.proxy-bar {`, `position: sticky; top: var(--topbar-h, 52px); z-index: 25;`,
		`background: color-mix(in srgb, var(--bg) 92%, transparent);`, `backdrop-filter: blur(10px);`,
		`.proxy-badges`, `.proxy-pager`, `.proxy-select`, `.sbs-proxy-controls`,
		`@media (max-width: 960px)`, `.proxy-badges button[aria-checked="true"]`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("missing strategy style %q", want)
		}
	}
}

func TestAssetsProxyStrategyBehavior(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is required for JavaScript behavior checks")
	}
	cmd := exec.Command(node, "-e", proxyStrategyBehaviorTest)
	cmd.Stdin = strings.NewReader(string(SideBySideJS))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("proxy strategy behavior: %v\n%s", err, out)
	}
}

const proxyStrategyBehaviorTest = `
const assert = require('node:assert/strict');
const vm = require('node:vm');
const source = require('node:fs').readFileSync(0, 'utf8');
const modes = ['classic', 'static', 'origin', 'sub', 'site', 'shim', 'sw', 'render', 'shot'];
const opaque = 'allow-scripts allow-forms allow-popups';
const isolated = 'allow-scripts allow-same-origin allow-forms allow-popups';
class Element {
  constructor() {
    this.dataset = {}; this.attrs = {}; this.events = {}; this.style = {setProperty() {}, removeProperty() {}};
    this.classList = {add() {}, remove() {}, toggle() {}}; this.hidden = false; this.children = []; this.textContent = '';
  }
  setAttribute(k, v) { this.attrs[k] = v; }
  addEventListener(k, f) { (this.events[k] ||= []).push(f); }
  fire(k, extra = {}) { for (const f of this.events[k] || []) f({target: this, ...extra}); }
  append(...children) { this.children.push(...children); }
  replaceWith(next) { this.replacement = next; }
  remove() {}
  focus() {}
  querySelectorAll() { return []; }
}
function boot({query = '', saved, configured = 'classic', enabled = true, bar = true, storageThrows = false} = {}) {
  const nodes = new Map();
  for (const id of ['doc-body', 'sbs-lightbox', 'sbs-grid', 'sbs-title', 'sbs-count', 'sbs-prev', 'sbs-next', 'sbs-sync', 'sbs-progress',
    'sbs-close', 'sbs-reload', 'sbs-top', 'proxy-mode-select', 'sbs-proxy-select', 'proxy-route-hint', 'proxy-lab-link', 'sbs-proxy-lab',
    'proxy-prev', 'proxy-next', 'sbs-proxy-prev', 'sbs-proxy-next']) nodes.set(id, new Element());
  nodes.get('sbs-lightbox').hidden = true;
  const badges = [...modes, ...modes].map(mode => { const el = new Element(); el.dataset.proxyMode = mode; return el; });
  const topbar = new Element(); topbar.offsetHeight = 87;
  const root = new Element();
  const measured = {};
  root.style.setProperty = (k, v) => measured[k] = v;
  const document = {getElementById: id => nodes.get(id), createElement: () => new Element(), documentElement: root,
    querySelector: () => topbar, querySelectorAll: () => badges};
  const location = {href: 'http://localhost:9000/md/view?file=a.md' + query, origin: 'http://localhost:9000'};
  const storage = new Map(saved ? [['mdweb.proxyMode', saved]] : []);
  const context = {document, location, URL, Element, HTMLAnchorElement: Element, HTMLInputElement: Element,
    localStorage: {getItem: k => { if (storageThrows) throw Error(); return storage.get(k); }, setItem: (k,v) => { if (storageThrows) throw Error(); storage.set(k,v); }},
    history: {state: {keep: true}, replaceState(state, _, href) { assert.equal(state.keep, true); location.href = href; }},
    getComputedStyle: () => ({paddingLeft:'0', paddingRight:'0', columnGap:'0'}),
    ResizeObserver: class { constructor(f) { this.f = f; } observe() { this.f(); } },
    fetch: async () => ({ok: true, json: async () => ({proxyUrl: 'http://localhost:9001/store', isolatedOrigin: true})})};
  context.window = context;
  context.addEventListener = () => {};
  context.__MD_LIVE__ = {sideBySide: true, sideBySideProxy: enabled, sideBySideProxyBar: bar, sideBySideProxyMode: configured, basePath: '/md'};
  vm.createContext(context);
  vm.runInContext(source.replace('  enhance();\n})();', '  window.test = {frameSrc, setProxyMode, stepProxyMode, openLightbox, closeLightbox, onKey, onFrameMessage, get mode() { return proxyMode; }, get panes() { return panes; }};\n})();'), context);
  return {context, api: context.test, nodes, badges, measured, storage};
}
const settle = () => new Promise(resolve => setImmediate(resolve));
(async () => {
  assert.equal(boot({query: '&proxyMode=shot', saved:'static', configured:'sw'}).api.mode, 'shot');
  assert.equal(boot({query: '&proxyMode=invalid', saved:'static', configured:'sw'}).api.mode, 'static');
  assert.equal(boot({saved:'invalid', configured:'sw'}).api.mode, 'sw');
  assert.equal(boot({configured:'invalid'}).api.mode, 'classic');
  assert.equal(boot({storageThrows:true, configured:'sub'}).api.mode, 'sub');
  const b = boot();
  const {api, context, nodes, badges} = b;
  assert.equal(b.measured['--topbar-h'], '87px');
  for (const mode of modes) {
    const route = '/md/proxy' + (mode === 'classic' ? '' : '/' + mode);
    assert.equal(api.frameSrc('https://example.org/a?q=1#section', mode), route + '?url=https%3A%2F%2Fexample.org%2Fa%3Fq%3D1#section');
  }
  assert.equal(api.frameSrc('http://localhost:9000/md/view?file=b.md'), 'http://localhost:9000/md/view?file=b.md');
  assert.equal(api.frameSrc('mailto:a@example.org'), 'mailto:a@example.org');
  const frames = [{src: 'https://example.org/a#part', title:'A'}, {src:'http://localhost:9000/md/view?file=b.md', title:'Local'}, {src:'https://other.org/b', title:'B'}];
  api.openLightbox(frames, {title:'Compare'});
  const local = api.panes[1].iframe;
  let requests = [];
  context.fetch = async url => { requests.push(url); return {ok:true, json:async () => ({proxyUrl:'http://localhost:9001/store', isolatedOrigin:true})}; };
  for (const mode of modes) {
    requests = [];
    api.setProxyMode(mode);
    await settle();
    if (['origin','sub','sw'].includes(mode)) {
      assert.equal(requests.length, 2);
      const request = new URL(requests[0], context.location.href);
      assert.equal(request.pathname, '/md/proxy/' + mode);
      assert.equal(request.searchParams.get('format'), 'json');
      assert.equal(request.searchParams.get('url'), 'https://example.org/a');
      assert.equal(api.panes[0].iframe.src, 'http://localhost:9001/store#part');
    } else assert.equal(requests.length, 0);
    const remote = api.panes[0].iframe;
    assert.equal(remote.attrs.sandbox, ['origin','sub','sw'].includes(mode) ? isolated : opaque);
    assert.equal(api.panes[1].iframe, local, 'strategy switch must not reload local frames');
    assert.equal(api.panes.length, 3);
    assert.equal(api.panes[2].iframe.attrs.sandbox, remote.attrs.sandbox, 'every external frame switches');
    assert.equal(nodes.get('sbs-title').textContent, 'Compare');
    assert.equal(nodes.get('sbs-lightbox').hidden, false);
    assert.equal(nodes.get('proxy-mode-select').value, mode);
    assert.equal(nodes.get('sbs-proxy-select').value, mode);
    assert.equal(badges.filter(el => el.attrs['aria-checked'] === 'true').length, 2);
  }
  assert.equal(b.storage.get('mdweb.proxyMode'), 'shot');
  assert.equal(new URL(context.location.href).searchParams.get('proxyMode'), 'shot');
  assert.equal(new URL(context.location.href).searchParams.get('file'), 'a.md');
  assert.equal(nodes.get('sbs-proxy-lab').href, '/md/proxy/lab?url=https%3A%2F%2Fexample.org%2Fa%23part');
  nodes.get('proxy-next').fire('click'); assert.equal(api.mode, 'classic');
  nodes.get('sbs-proxy-prev').fire('click'); assert.equal(api.mode, 'shot');
  nodes.get('proxy-prev').fire('click'); assert.equal(api.mode, 'render');
  nodes.get('sbs-proxy-next').fire('click'); assert.equal(api.mode, 'shot');
  nodes.get('sbs-proxy-select').value = 'static'; nodes.get('sbs-proxy-select').fire('change'); assert.equal(api.mode, 'static');
  nodes.get('proxy-mode-select').value = 'shot'; nodes.get('proxy-mode-select').fire('change'); assert.equal(api.mode, 'shot');
  badges[0].fire('click'); assert.equal(api.mode, 'classic');
  badges[10].fire('click'); assert.equal(api.mode, 'static');
  api.onKey({key:']', preventDefault() {}}); assert.equal(api.mode, 'origin');
  api.onKey({key:'[', preventDefault() {}}); assert.equal(api.mode, 'static');
  api.onKey({key:']', target: {nodeType:1, tagName:'INPUT'}}); assert.equal(api.mode, 'static');
  api.onKey({key:']', ctrlKey:true}); assert.equal(api.mode, 'static');
  // Unconfirmed, main-origin, non-network and malformed resolver replies stay opaque.
  for (const result of [
    {proxyUrl: 'http://localhost:9000/mcp', isolatedOrigin:true},
    {proxyUrl: 'http://localhost:9001/store', isolatedOrigin:false},
    {proxyUrl: 'http://localhost:9001/store', isolatedOrigin:'true'},
    {proxyUrl: 'javascript:alert(1)', isolatedOrigin:true},
    {proxyUrl: '/md/proxy', isolatedOrigin:true}, null,
  ]) {
    api.setProxyMode('classic');
    context.fetch = async () => ({ok:true, json: async () => result});
    api.setProxyMode('origin'); await settle();
    assert.equal(api.panes[0].iframe.attrs.sandbox, opaque);
    assert.ok(api.panes[0].iframe.src.startsWith('/md/proxy/origin?url='));
  }
  for (const failure of [async () => { throw Error('network'); }, async () => ({ok:false}), async () => ({ok:true, json:async () => { throw Error('json'); }})]) {
    api.setProxyMode('classic'); context.fetch = failure;
    api.setProxyMode('sw'); await settle();
    assert.equal(api.panes[0].iframe.attrs.sandbox, opaque);
    assert.ok(api.panes[0].iframe.src.startsWith('/md/proxy/sw?url='));
  }
  let resolve;
  context.fetch = () => new Promise(r => resolve = r);
  api.closeLightbox();
  api.openLightbox([frames[0]], {title:'Race'});
  api.setProxyMode('origin');
  const pendingFrame = api.panes[0].iframe;
  api.setProxyMode('static');
  resolve({ok:true, json:async () => ({proxyUrl:'http://localhost:9001/store', isolatedOrigin:true})});
  await settle();
  assert.equal(pendingFrame.attrs.sandbox, opaque, 'stale resolution must not grant privileges');
  assert.ok(api.panes[0].iframe.src.startsWith('/md/proxy/static?url='));
  api.setProxyMode('origin'); const closingFrame = api.panes[0].iframe;
  api.closeLightbox();
  resolve({ok:true, json:async () => ({proxyUrl:'http://localhost:9001/store', isolatedOrigin:true})});
  await settle();
  assert.equal(closingFrame.attrs.sandbox, opaque, 'closed frame must not receive a late resolution');
  assert.equal(nodes.get('proxy-lab-link').href, '/md/proxy/lab');
  api.onKey({key:']'}); assert.equal(api.mode, 'origin', 'closed lightbox ignores strategy keys');
  const disabled = boot({enabled:false});
  assert.equal(disabled.api.frameSrc(frames[0].src), frames[0].src);
  disabled.api.setProxyMode('shot'); assert.equal(disabled.api.mode, 'classic');
  const noBar = boot({bar:false, configured:'static'});
  noBar.api.setProxyMode('shot'); assert.equal(noBar.api.mode, 'static');
})().catch(error => { console.error(error); process.exitCode = 1; });
`
