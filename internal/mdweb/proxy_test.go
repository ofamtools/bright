package mdweb

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const proxyTestOrigin = "http://mdweb.example.test"

// proxyGet sends one request for target through a handler built from cfg.
func proxyGet(t *testing.T, cfg Config, method, target string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	if cfg.RootDir == "" {
		cfg.RootDir = t.TempDir()
	}
	if cfg.ProxyHeaders == nil && cfg.ProxyHeadersPath == "" {
		cfg.ProxyHeaders = map[string]map[string]string{}
	}
	h := NewHandler(cfg)
	defer h.Close()
	return proxyTestRequest(h, method, target, header)
}

func proxyTestRequest(h *Handler, method, target string, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, proxyTestOrigin+h.basePath+"/proxy?url="+url.QueryEscape(target), nil)
	for name, values := range header {
		req.Header[name] = values
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func upstream(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func TestProxyStripsFrameBlockingHeaders(t *testing.T) {
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy-Report-Only", "frame-ancestors 'none'")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; upgrade-insecure-requests; base-uri 'none'; img-src data: 'self'")
		w.Header().Set("Strict-Transport-Security", "max-age=1")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, _ = w.Write([]byte("<html><head></head><body>hi</body></html>"))
	})
	rec := proxyGet(t, Config{ProxyClient: up.Client()}, http.MethodGet, up.URL+"/page", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
	}
	for _, gone := range []string{"X-Frame-Options", "Content-Security-Policy-Report-Only", "Strict-Transport-Security", "Access-Control-Allow-Origin"} {
		if v := rec.Header().Get(gone); v != "" {
			t.Errorf("%s: want stripped, got %q", gone, v)
		}
	}
	// 'self' now names the upstream, so the site's own assets keep loading.
	// 'self' now names the upstream; the shim is allowed by hash in a
	// script-src copied from default-src; the sandbox is its own policy.
	want := []string{"default-src " + up.URL + "; img-src data: " + up.URL + "; script-src " + up.URL + " " + proxyShimHash, proxySandboxCSP}
	if got := rec.Header().Values("Content-Security-Policy"); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("Content-Security-Policy = %q, want %q", got, want)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q, want it preserved", got)
	}
}

func TestRewriteCSPKeepsUpgradeOverTLS(t *testing.T) {
	u, _ := url.Parse("https://example.test/a")
	got := rewriteCSP("upgrade-insecure-requests; frame-ancestors 'self'; script-src 'nonce-x'", u, false, "", "")
	if want := "upgrade-insecure-requests; script-src 'nonce-x' " + proxyShimHash; got != want {
		t.Errorf("rewriteCSP = %q, want %q", got, want)
	}
	if got := rewriteCSP("frame-ancestors 'none'", u, true, "", ""); got != "" {
		t.Errorf("a policy of only frame-ancestors: want empty, got %q", got)
	}
}

func TestProxyInjectsBaseHref(t *testing.T) {
	pages := map[string]string{
		"/head":     `<!doctype html><html><head><title>t</title></head><body></body></html>`,
		"/nohead":   `<!doctype html><p>bare</p>`,
		"/based":    `<html><head><base href="https://cdn.example.test/x/"></head></html>`,
		"/relbase":  `<html><head><base href="/assets/"></head></html>`,
		"/metacsp":  `<html><head><meta http-equiv="Content-Security-Policy" content="default-src 'self'; frame-ancestors 'none'"></head></html>`,
		"/data.txt": `<head></head>`,
	}
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".txt") {
			w.Header().Set("Content-Type", "text/plain")
		} else {
			w.Header().Set("Content-Type", "text/html")
		}
		_, _ = w.Write([]byte(pages[r.URL.Path]))
	})
	shim := "<script>" + string(ProxyShimJS) + "</script>"
	// get returns the proxied body with the injected shim cut out, after
	// checking it is there once for HTML and absent otherwise.
	get := func(path string) string {
		rec := proxyGet(t, Config{ProxyClient: up.Client()}, http.MethodGet, up.URL+path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d", path, rec.Code)
		}
		body := rec.Body.String()
		want := 1
		if strings.HasSuffix(path, ".txt") {
			want = 0
		}
		if got := strings.Count(body, shim); got != want {
			t.Errorf("%s: shim injected %d times, want %d", path, got, want)
		}
		return strings.Replace(body, shim, "", 1)
	}

	// The href is HTML-escaped: the query's & becomes &amp;.
	if got, want := get("/head?a=1&b=2"), `<head><base href="`+up.URL+`/head?a=1&amp;b=2"><title>`; !strings.Contains(got, want) {
		t.Errorf("/head: want %q in %q", want, got)
	}
	if got, want := get("/nohead"), `<!doctype html><base href="`+up.URL+`/nohead"><p>bare</p>`; got != want {
		t.Errorf("/nohead = %q, want %q", got, want)
	}
	if got := get("/based"); got != pages["/based"] {
		t.Errorf("/based: an absolute <base> must be kept as is, got %q", got)
	}
	if got, want := get("/relbase"), `<base href="`+up.URL+`/assets/">`; !strings.Contains(got, want) || strings.Count(got, "<base") != 1 {
		t.Errorf("/relbase: want one %q, got %q", want, got)
	}
	if got, want := get("/metacsp"), `content="default-src `+up.URL+`; script-src `+up.URL+` `+html.EscapeString(proxyShimHash)+`"`; !strings.Contains(got, want) {
		t.Errorf("/metacsp: want %q in %q", want, got)
	}
	if got := get("/data.txt"); got != pages["/data.txt"] {
		t.Errorf("/data.txt: a non-HTML body must pass through untouched, got %q", got)
	}
}

func TestProxyRejectsBadTargetsAndMethods(t *testing.T) {
	// A client that fails the test on any use: no rejected request may reach upstream.
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected upstream request to %s", r.URL)
		return nil, http.ErrUseLastResponse
	})}
	for _, target := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "data:text/html,x", "/relative/path", "//example.test/x", "ftp://example.test/x", "http://"} {
		if rec := proxyGet(t, Config{ProxyClient: client}, http.MethodGet, target, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("url=%q: status=%d, want 400", target, rec.Code)
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions} {
		rec := proxyGet(t, Config{ProxyClient: client}, method, "https://example.test/", nil)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: status=%d Allow=%q, want 405 with GET, HEAD", method, rec.Code, rec.Header().Get("Allow"))
		}
	}
	rec := proxyGet(t, Config{ProxyClient: client}, http.MethodGet, "https://example.test/sw.js", http.Header{"Service-Worker": {"script"}})
	if rec.Code != http.StatusForbidden {
		t.Errorf("service worker script: status=%d, want 403", rec.Code)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProxyForwardsNoCredentials(t *testing.T) {
	var seen http.Header
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "upstream"})
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	})
	rec := proxyGet(t, Config{ProxyClient: up.Client()}, http.MethodGet, up.URL, http.Header{
		"Cookie":          {"mdweb=secret"},
		"Authorization":   {"Bearer secret"},
		"Referer":         {proxyTestOrigin + "/md/view?file=private.md"},
		"Accept-Language": {"ja"},
	})
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body)
	}
	for _, banned := range []string{"Cookie", "Authorization", "Referer"} {
		if v := seen.Get(banned); v != "" {
			t.Errorf("upstream got %s: %q", banned, v)
		}
	}
	if seen.Get("Accept-Language") != "ja" {
		t.Errorf("Accept-Language: want it forwarded, got %q", seen.Get("Accept-Language"))
	}
	if v := rec.Header().Values("Set-Cookie"); len(v) != 0 {
		t.Errorf("Set-Cookie: want stripped, got %q", v)
	}
}

func TestProxyFollowsRedirects(t *testing.T) {
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.SetCookie(w, &http.Cookie{Name: "hop", Value: "1"})
			http.Redirect(w, r, "/mid", http.StatusFound)
		case "/mid":
			http.Redirect(w, r, "/final/page", http.StatusMovedPermanently)
		case "/final/page":
			if c := r.Header.Get("Cookie"); c != "" {
				t.Errorf("a redirect hop's cookie reached the next hop: %q", c)
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<head></head>"))
		case "/escape":
			http.Redirect(w, r, "ftp://example.test/secret", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		}
	})
	cfg := Config{ProxyClient: up.Client()}
	rec := proxyGet(t, cfg, http.MethodGet, up.URL+"/start", nil)
	final := up.URL + "/final/page"
	if rec.Code != http.StatusOK || rec.Header().Get("X-Md-Proxy-Final-Url") != final || !strings.Contains(rec.Body.String(), `<base href="`+final+`">`) {
		t.Errorf("redirect chain: status=%d final=%q body=%q", rec.Code, rec.Header().Get("X-Md-Proxy-Final-Url"), rec.Body)
	}
	if rec := proxyGet(t, cfg, http.MethodGet, up.URL+"/escape", nil); rec.Code != http.StatusBadGateway {
		t.Errorf("redirect to a non-http(s) scheme: status=%d, want 502", rec.Code)
	}
	if rec := proxyGet(t, cfg, http.MethodGet, up.URL+"/loop", nil); rec.Code != http.StatusBadGateway {
		t.Errorf("redirect loop: status=%d, want 502", rec.Code)
	}
}

func TestProxyHeadAndUpstreamStatus(t *testing.T) {
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/missing" {
			w.WriteHeader(http.StatusNotFound)
		}
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte("<head></head>"))
		}
	})
	cfg := Config{ProxyClient: up.Client()}
	rec := proxyGet(t, cfg, http.MethodHead, up.URL+"/page", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != "" {
		t.Errorf("HEAD: status=%d body=%d bytes Content-Length=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}
	if rec := proxyGet(t, cfg, http.MethodGet, up.URL+"/missing", nil); rec.Code != http.StatusNotFound {
		t.Errorf("an upstream 404 must pass through, got %d", rec.Code)
	}
	dead := upstream(t, func(http.ResponseWriter, *http.Request) {})
	deadURL := dead.URL
	dead.Close()
	if rec := proxyGet(t, cfg, http.MethodGet, deadURL, nil); rec.Code != http.StatusBadGateway {
		t.Errorf("unreachable upstream: status=%d, want 502", rec.Code)
	}
}

func TestProxyCapsHTMLBody(t *testing.T) {
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write(make([]byte, proxyMaxBody+1))
	})
	if rec := proxyGet(t, Config{ProxyClient: up.Client()}, http.MethodGet, up.URL, nil); rec.Code != http.StatusBadGateway {
		t.Errorf("an HTML body over the cap: status=%d, want 502", rec.Code)
	}
}

func TestProxyOptOutAndBasePath(t *testing.T) {
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<head></head>"))
	})
	for name, cfg := range map[string]Config{
		"DisableSideBySideProxy": {DisableSideBySideProxy: true},
		"DisableSideBySide":      {DisableSideBySide: true},
	} {
		cfg.ProxyClient = up.Client()
		if rec := proxyGet(t, cfg, http.MethodGet, up.URL, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status=%d, want 404", name, rec.Code)
		}
	}

	cfg := Config{BasePath: "/md", ProxyClient: up.Client(), RootDir: t.TempDir()}
	if rec := proxyGet(t, cfg, http.MethodGet, up.URL, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `<base href="`+up.URL+`">`) {
		t.Errorf("/md/proxy: status=%d body=%q", rec.Code, rec.Body)
	}
	h := NewHandler(cfg)
	defer h.Close()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/proxy?url="+url.QueryEscape(up.URL), nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("/proxy outside the base path: status=%d, want 404", rec.Code)
	}
}

// A proxied page's scripts run, but in an opaque origin: every response,
// whatever its type or the upstream's policy, carries the sandbox policy
// without allow-same-origin, and nothing blocks the page's own scripts.
func TestProxySandboxesEveryResponse(t *testing.T) {
	if proxySandboxCSP != "sandbox allow-scripts allow-forms allow-popups" {
		t.Fatalf("proxySandboxCSP = %q", proxySandboxCSP)
	}
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/svg":
			w.Header().Set("Content-Type", "image/svg+xml")
		case "/permissive":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Security-Policy", "script-src 'self' 'unsafe-inline' https://cdn.example.test")
		default:
			w.Header().Set("Content-Type", "text/html")
		}
		if r.URL.Path == "/missing" {
			w.WriteHeader(http.StatusNotFound)
		}
		_, _ = w.Write([]byte("<head></head><script>app()</script>"))
	})
	for _, path := range []string{"/html", "/svg", "/permissive", "/missing"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := proxyGet(t, Config{ProxyClient: up.Client()}, method, up.URL+path, nil)
			assertProxySandboxPolicies(t, method, path, rec.Header().Values("Content-Security-Policy"))
			if method == http.MethodGet && path != "/svg" && !strings.Contains(rec.Body.String(), "<script>app()</script>") {
				t.Errorf("%s: the page's own script was removed", path)
			}
		}
	}
	// With no upstream policy, the sandbox is the only one: scripts are free.
	if got := proxyGet(t, Config{ProxyClient: up.Client()}, http.MethodGet, up.URL+"/html", nil).Header().Values("Content-Security-Policy"); len(got) != 1 {
		t.Errorf("no upstream policy: Content-Security-Policy = %q, want only the sandbox", got)
	}
	// 'unsafe-inline' already allows the shim; a hash would switch it off.
	rec := proxyGet(t, Config{ProxyClient: up.Client()}, http.MethodGet, up.URL+"/permissive", nil)
	if got, want := rec.Header().Values("Content-Security-Policy")[0], "script-src "+up.URL+" 'unsafe-inline' https://cdn.example.test "+proxyTestOrigin; got != want {
		t.Errorf("permissive upstream policy = %q, want %q", got, want)
	}
}

func assertProxySandboxPolicies(t *testing.T, method, path string, policies []string) {
	t.Helper()
	if len(policies) == 0 || policies[len(policies)-1] != proxySandboxCSP {
		t.Errorf("%s %s: Content-Security-Policy = %q, want its own %q policy", method, path, policies, proxySandboxCSP)
	}
	for _, policy := range policies {
		if strings.Contains(policy, "allow-same-origin") || strings.Contains(policy, "'none'") {
			t.Errorf("%s %s: policy %q must not grant the origin or block scripts", method, path, policy)
		}
	}
}

func TestProxyStripsCrossOriginStylesAndProxiesModules(t *testing.T) {
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = w.Write([]byte("export const ok = true;"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><head><link rel="stylesheet" href="/_nuxt/entry.css" crossorigin><link rel="modulepreload" href="/_nuxt/chunk.js" crossorigin><script type="module" src="/_nuxt/app.js" crossorigin integrity="sha384-abc"></script></head><body>hi</body></html>`))
	})
	rec := proxyGet(t, Config{BasePath: "/md", ProxyClient: up.Client()}, http.MethodGet, up.URL+"/page", nil)
	body := rec.Body.String()
	if strings.Contains(body, `entry.css" crossorigin`) {
		t.Fatalf("expected crossorigin stripped from stylesheet link: %s", body)
	}
	if !strings.Contains(body, `href="/_nuxt/entry.css"`) {
		t.Fatalf("expected stylesheet href preserved: %s", body)
	}
	wantMod := `src="` + proxyTestOrigin + `/md/proxy?url=` + url.QueryEscape(up.URL+"/_nuxt/app.js") + `"`
	if !strings.Contains(body, wantMod) {
		t.Fatalf("expected module script proxied (%s), got: %s", wantMod, body)
	}
	if strings.Contains(body, "integrity=") {
		t.Fatalf("expected integrity stripped on proxied module tag: %s", body)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("HTML proxy response must not set ACAO, got %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}
	jsRec := proxyGet(t, Config{BasePath: "/md", ProxyClient: up.Client()}, http.MethodGet, up.URL+"/_nuxt/app.js", nil)
	if got := jsRec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("non-HTML proxy asset ACAO = %q, want *", got)
	}
}

// The shim must run under any upstream script policy without loosening it
// for anything else.
func TestAllowProxyShim(t *testing.T) {
	u, _ := url.Parse("https://example.test/")
	for policy, want := range map[string]string{
		"img-src *":                                 "img-src *",
		"script-src 'none'":                         "script-src " + proxyShimHash,
		"script-src 'unsafe-inline'":                "script-src 'unsafe-inline'",
		"script-src 'unsafe-inline' 'nonce-a'":      "script-src 'unsafe-inline' 'nonce-a' " + proxyShimHash,
		"script-src 'strict-dynamic' 'nonce-a'":     "script-src 'strict-dynamic' 'nonce-a' " + proxyShimHash,
		"script-src a.test; script-src-elem b.test": "script-src a.test; script-src-elem b.test " + proxyShimHash,
		"default-src 'unsafe-inline' c.test":        "default-src 'unsafe-inline' c.test",
		"default-src 'none'":                        "default-src 'none'; script-src " + proxyShimHash,
	} {
		if got := rewriteCSP(policy, u, false, "", ""); got != want {
			t.Errorf("rewriteCSP(%q) = %q, want %q", policy, got, want)
		}
	}
	for _, marker := range []string{"sbs: 'metrics'", "'scrollTo'", "location.assign("} {
		if !strings.Contains(string(ProxyShimJS), marker) {
			t.Errorf("proxy_shim.js: want %q", marker)
		}
	}
	if strings.Contains(strings.ToLower(string(ProxyShimJS)), "</script") {
		t.Error("proxy_shim.js must not contain </script: it is injected inline")
	}
}

func proxyTestClient(handler http.HandlerFunc) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		resp := rec.Result()
		resp.Request = req
		return resp, nil
	})}
}

func TestProxyInjectsMatchingHeaders(t *testing.T) {
	rules := map[string]map[string]string{
		"EXACT.EXAMPLE.TEST":     {"Authorization": "mock-exact"},
		"app.example.test":       {"authorization": "mock-app", "X-App": "exact"},
		"*.app.example.test":     {"Authorization": "mock-narrow", "X-App": "subdomain"},
		"*.EXAMPLE.TEST":         {"Authorization": "mock-broad", "X-Shared": "wildcard"},
		"*.another.example.test": {"X-Shared": "specific"},
	}
	tests := []struct {
		host string
		want http.Header
	}{
		{"Exact.Example.Test:443", http.Header{"Authorization": {"mock-exact"}, "X-Shared": {"wildcard"}}},
		{"app.example.test", http.Header{"Authorization": {"mock-app"}, "X-App": {"exact"}, "X-Shared": {"wildcard"}}},
		{"a.b.app.example.test", http.Header{"Authorization": {"mock-narrow"}, "X-App": {"subdomain"}, "X-Shared": {"wildcard"}}},
		{"a.another.example.test", http.Header{"Authorization": {"mock-broad"}, "X-Shared": {"specific"}}},
		{"cdn.example.test", http.Header{"Authorization": {"mock-broad"}, "X-Shared": {"wildcard"}}},
		{"example.test", http.Header{}},
		{"notexample.test", http.Header{}},
		{"outside.other.test", http.Header{}},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			client := proxyTestClient(func(w http.ResponseWriter, r *http.Request) {
				if !reflect.DeepEqual(r.Header, tt.want) {
					t.Errorf("upstream headers = %v, want %v", r.Header, tt.want)
				}
				w.WriteHeader(http.StatusNoContent)
			})
			cfg := Config{ProxyClient: client, ProxyHeaders: rules}
			if rec := proxyGet(t, cfg, http.MethodGet, "https://"+tt.host+"/page", nil); rec.Code != http.StatusNoContent {
				t.Fatalf("proxy status = %d, body = %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestProxyRedirectReappliesHostHeaders(t *testing.T) {
	const initial = "app.example.test"
	const intermediate = "api.app.example.test"
	const unrelated = "other.app.example.test"
	rules := map[string]map[string]string{
		initial:      {"Authorization": "mock-initial", "X-Initial": "initial", "Accept": "text/plain"},
		intermediate: {"Authorization": "mock-intermediate", "X-Intermediate": "intermediate"},
	}
	hops := []struct {
		host, location string
		headers        map[string]string
	}{
		{initial, "https://" + intermediate + "/hop", map[string]string{
			"Authorization": "mock-initial", "X-Initial": "initial", "X-Intermediate": "", "Accept": "text/plain",
		}},
		{intermediate, "https://" + unrelated + "/final", map[string]string{
			"Authorization": "mock-intermediate", "X-Initial": "", "X-Intermediate": "intermediate", "Accept": "text/html",
		}},
		{unrelated, "", map[string]string{
			"Authorization": "", "X-Initial": "", "X-Intermediate": "", "Accept": "text/html",
		}},
	}
	i := 0
	client := proxyTestClient(func(w http.ResponseWriter, r *http.Request) {
		if i >= len(hops) {
			t.Fatalf("unexpected request to %s", r.URL)
		}
		hop := hops[i]
		i++
		if host := r.URL.Hostname(); host != hop.host {
			t.Errorf("redirect host = %q, want %q", host, hop.host)
		}
		for name, want := range hop.headers {
			if got := r.Header.Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", hop.host, name, got, want)
			}
		}
		if hop.location != "" {
			w.Header().Set("Location", hop.location)
			w.WriteHeader(http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	cfg := Config{ProxyClient: client, ProxyHeaders: rules}
	target := "https://" + initial + "/start"
	rec := proxyGet(t, cfg, http.MethodGet, target, http.Header{"Accept": {"text/html"}})
	if rec.Code != http.StatusNoContent || i != len(hops) {
		t.Fatalf("proxy status = %d, hops = %d, want %d", rec.Code, i, len(hops))
	}
}

func TestResolveProxyHeadersPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("BRIGHT_CONFIG_DIR", "")
	if got, want := resolveProxyHeadersPath(""), filepath.Join(home, ".config", "bright", "proxy_headers.json"); got != want {
		t.Errorf("home config path = %q, want %q", got, want)
	}
	dir := t.TempDir()
	t.Setenv("BRIGHT_CONFIG_DIR", dir)
	if got, want := resolveProxyHeadersPath(""), filepath.Join(dir, "proxy_headers.json"); got != want {
		t.Errorf("environment config path = %q, want %q", got, want)
	}
	if got, want := resolveProxyHeadersPath("overrides.json"), "overrides.json"; got != want {
		t.Errorf("explicit config path = %q, want %q", got, want)
	}
}

func TestProxyHeadersLiveReload(t *testing.T) {
	const target = "https://app.example.test/"
	root := t.TempDir()
	path := filepath.Join(root, "overrides.json")
	client := proxyTestClient(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(r.Header.Get("X-Example")))
	})
	cfg := Config{RootDir: root, ProxyClient: client, ProxyHeadersPath: path}
	h := NewHandler(cfg)
	defer h.Close()

	write := func(contents string, mtime time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	check := func(label, want string) {
		t.Helper()
		rec := proxyTestRequest(h, http.MethodGet, target, nil)
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("%s: proxy status = %d, header = %q, want %q", label, rec.Code, rec.Body, want)
		}
	}

	check("missing file", "")
	first := time.Unix(100, 0)
	write(`{"app.example.test":{"X-Example":"first"}}`, first)
	check("created file", "first")
	second := first.Add(time.Second)
	write(`{"app.example.test":{"X-Example":"later"}}`, second)
	check("changed mtime", "later")
	write(`{"app.example.test":{"X-Example":"a longer value"}}`, second)
	check("changed size", "a longer value")

	cfg.ProxyHeaders = map[string]map[string]string{}
	if rec := proxyGet(t, cfg, http.MethodGet, target, nil); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("explicit empty rules must bypass disk: status=%d, header=%q", rec.Code, rec.Body)
	}
	write(`{"app.example.test":{"X-Example":"partial"},"*.example.test":true}`, second)
	check("invalid rules", "")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check("removed file", "")
}

func TestProxyRewritesConfiguredAssetHosts(t *testing.T) {
	const page = "https://app.example.test/pages/view"
	const endpoint = proxyTestOrigin + "/md/proxy"
	const stylesheet = "https://app.example.test/assets/theme.css"
	const script = "https://static.assets.example.test/main.js?v=1&mode=prod"
	const image = "https://app.example.test/logo.png"
	client := proxyTestClient(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.String() {
		case page:
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; img-src 'self'")
			_, _ = w.Write([]byte(`<html><head>
<base href="/assets/">
<meta http-equiv="Content-Security-Policy" content="style-src-elem 'self'; img-src 'none'">
<link rel="stylesheet" href="theme.css" crossorigin integrity="mock-sri">
<script src="//static.assets.example.test/main.js?v=1&amp;mode=prod" crossorigin="anonymous" integrity="mock-sri"></script>
<link rel="stylesheet" href="https://third.example.test/theme.css">
<script src="https://third.example.test/external.js" crossorigin integrity="external-sri"></script>
</head><body>
<img src="/logo.png" crossorigin integrity="mock-sri">
<img src="https://third.example.test/photo.png">
</body></html>`))
		case stylesheet, script, image:
			if r.Header.Get("Authorization") != "mock-asset" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("asset"))
		default:
			t.Errorf("unexpected upstream request: %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	cfg := Config{BasePath: "/md", ProxyClient: client, ProxyHeaders: map[string]map[string]string{
		"app.example.test":      {"Authorization": "mock-asset"},
		"*.assets.example.test": {"Authorization": "mock-asset"},
	}}
	rec := proxyGet(t, cfg, http.MethodGet, page, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("proxy page status = %d, body = %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	for _, asset := range []struct{ target, prefix, suffix string }{
		{stylesheet, `<link rel="stylesheet" href=`, `>`},
		{script, `<script src=`, `></script>`},
		{image, `<img src=`, `>`},
	} {
		want := asset.prefix + `"` + endpoint + "?url=" + url.QueryEscape(asset.target) + `"` + asset.suffix
		if !strings.Contains(body, want) {
			t.Errorf("expected rewritten tag %s", want)
		}
		loaded := proxyGet(t, cfg, http.MethodGet, asset.target, nil)
		if loaded.Code != http.StatusOK || loaded.Body.String() != "asset" {
			t.Errorf("asset %s: proxy status=%d, body=%q", asset.target, loaded.Code, loaded.Body)
		}
	}
	for _, want := range []string{
		`<link rel="stylesheet" href="https://third.example.test/theme.css">`,
		`<script src="https://third.example.test/external.js" crossorigin integrity="external-sri"></script>`,
		`<img src="https://third.example.test/photo.png">`,
		`content="style-src-elem https://app.example.test ` + endpoint + `; img-src &#39;none&#39;"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("expected %s", want)
		}
	}
	assertProxyAssetPolicy(t, rec.Header().Get("Content-Security-Policy"), endpoint)
}

func assertProxyAssetPolicy(t *testing.T, policy, endpoint string) {
	t.Helper()
	for _, directive := range []string{"style-src-elem", "img-src", "script-src-elem"} {
		if !strings.Contains(policy, directive+" https://app.example.test "+endpoint) {
			t.Errorf("policy %q does not allow %s from the proxy endpoint", policy, directive)
		}
	}
}
