package mdweb

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func strategyRequest(h *Handler, method, route string, body io.Reader, headers http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, proxyTestOrigin+h.basePath+route, body)
	for key, values := range headers {
		req.Header[key] = values
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func strategyURL(strategy, target string) string {
	route := "/proxy"
	if strategy != "classic" {
		route += "/" + strategy
	}
	return route + "?url=" + url.QueryEscape(target)
}

func assertProxySandbox(t *testing.T, headers http.Header) {
	t.Helper()
	policies := strings.Join(headers.Values("Content-Security-Policy"), "; ")
	if !strings.Contains(policies, proxySandboxCSP) || strings.Contains(policies, "allow-same-origin") {
		t.Fatalf("expected opaque proxy sandbox, got %q", policies)
	}
}

func TestProxyStrategyAuthenticationDiagnostic(t *testing.T) {
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		for key, value := range map[string]string{
			"Content-Type": "text/html", "WWW-Authenticate": `Basic realm="private-realm"`,
			"X-Md-Proxy-Headers-Applied": "forged-secret",
		} {
			w.Header().Set(key, value)
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, "<script>private-upstream-body</script>")
	})
	for _, tc := range []struct {
		name, wantRule, wantNames string
		rules                     map[string]map[string]string
	}{
		{"matched", "A matching rule exists", "Authorization, X-Token", map[string]map[string]string{
			"127.0.0.1": {"X-Token": "token-secret", "Authorization": "Basic auth-secret"},
		}},
		{"unmatched", "No matching rule", "", map[string]map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHandler(Config{ProxyClient: up.Client(), ProxyHeaders: tc.rules})
			t.Cleanup(h.Close)
			for _, strategy := range []string{"classic", "static", "shim", "site"} {
				route := strategyURL(strategy, up.URL)
				if strategy == "site" {
					target, _ := url.Parse(up.URL)
					route = proxySitePath(target)
				}
				rec := strategyRequest(h, "GET", route, nil, nil)
				assertProxySandbox(t, rec.Header())
				if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") != "" || rec.Header().Get("X-Md-Proxy-Strategy") != strategy {
					t.Fatalf("%s status=%d, headers=%v", strategy, rec.Code, rec.Header())
				}
				if names := rec.Header().Get("X-Md-Proxy-Headers-Applied"); names != tc.wantNames {
					t.Errorf("%s applied headers = %q, want %q", strategy, names, tc.wantNames)
				}
				if rec.Header().Get("X-Md-Proxy-Final-Url") == "" ||
					!strings.Contains(rec.Body.String(), tc.wantRule+" in proxy_headers.json") || !strings.Contains(rec.Body.String(), "127.0.0.1") {
					t.Errorf("%s missing authentication diagnostic: %s", strategy, rec.Body)
				}
				for _, forbidden := range []string{"auth-secret", "token-secret", "forged-secret", "private-realm", "private-upstream-body"} {
					if strings.Contains(rec.Body.String()+fmt.Sprint(rec.Header()), forbidden) {
						t.Errorf("%s leaked %q", strategy, forbidden)
					}
				}
			}
		})
	}
}

func TestStaticProxyFreezesHTMLAndRewritesAssets(t *testing.T) {
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/assets/page.css" {
			w.Header().Set("Content-Type", "text/css")
			_, _ = fmt.Fprint(w, `@import "more.css"; main {background-image:url(bg.png)}`)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head title="x > y"><base href="/assets/">
<script data-value=">">upstreamScript()</script><SCRIPT src="/boot.js"></SCRIPT>
<link rel="stylesheet" href="page.css"><style>main {background: url('page.png')}</style></head>
<body><img src="preview.png" style="background: url(inline.png)"><source srcset="small.png 1x, big.png 2x">
<img src="https://unmatched.example/p.png"></body></html>`)
	})
	h := NewHandler(Config{BasePath: "/md", ProxyClient: up.Client(), ProxyHeaders: map[string]map[string]string{"127.0.0.1": {"Authorization": "secret"}}})
	t.Cleanup(h.Close)
	rec := strategyRequest(h, "GET", strategyURL("static", up.URL+"/page"), nil, nil)
	assertProxySandbox(t, rec.Header())
	policy := strings.Join(rec.Header().Values("Content-Security-Policy"), "; ")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(policy, "script-src "+proxyShimHash) || strings.Count(body, "<script>") != 1 ||
		!strings.Contains(body, string(ProxyShimJS)) || strings.Contains(body, "upstreamScript") || strings.Contains(body, "boot.js") {
		t.Fatalf("status %d, CSP %q, body %s", rec.Code, policy, body)
	}
	for _, asset := range []string{"page.css", "page.png", "preview.png", "inline.png", "small.png", "big.png"} {
		if !strings.Contains(body, "/md"+strategyURL("static", up.URL+"/assets/"+asset)) {
			t.Errorf("missing asset rewrite for %s in %s", asset, body)
		}
	}
	if !strings.Contains(body, "https://unmatched.example/p.png") {
		t.Error("unmatched asset changed")
	}
	rec = strategyRequest(h, "GET", strategyURL("static", up.URL+"/assets/page.css"), nil, nil)
	for _, asset := range []string{"more.css", "bg.png"} {
		if !strings.Contains(rec.Body.String(), strategyURL("static", up.URL+"/assets/"+asset)) {
			t.Errorf("stylesheet missing rewrite for %s: %s", asset, rec.Body)
		}
	}
}

func TestProxySiteAndShimMethods(t *testing.T) {
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/graphql":
			body, _ := io.ReadAll(r.Body)
			if got := r.Header.Get("Authorization"); got != "Basic configured" || r.Header.Get("Cookie") != "" {
				t.Errorf("upstream credential forwarding is wrong")
			}
			if r.Header.Get("Content-Type") != "application/json" {
				t.Error("missing upstream content type")
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, "%s:%s:%s", r.Method, r.URL.RawQuery, body)
		case "/old":
			w.Header().Set("Location", "/page?ok=1#top")
			w.WriteHeader(http.StatusTemporaryRedirect)
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
			_, _ = fmt.Fprint(w, `<html><head><script>fetch('/graphql')</script></head><body><img src="/preview.png"></body></html>`)
		}
	})
	h := NewHandler(Config{BasePath: "/md", ProxyClient: up.Client(), ProxyHeaders: map[string]map[string]string{"127.0.0.1": {"Authorization": "Basic configured"}}})
	t.Cleanup(h.Close)
	page, _ := url.Parse(up.URL + "/page")
	init := strategyRequest(h, "GET", strategyURL("site", page.String()), nil, nil)
	if init.Code != 302 || init.Header().Get("Location") != "/md"+proxySitePath(page) {
		t.Fatalf("site init status %d, headers %v", init.Code, init.Header())
	}
	for _, strategy := range []string{"site", "shim"} {
		t.Run(strategy, func(t *testing.T) {
			route := func(path string) string {
				target, _ := url.Parse(up.URL + path)
				if strategy == "site" {
					return proxySitePath(target)
				}
				return strategyURL(strategy, target.String())
			}
			rec := strategyRequest(h, "OPTIONS", route("/graphql"), nil, http.Header{
				"Origin": {"null"}, "Access-Control-Request-Method": {"POST"}, "Access-Control-Request-Headers": {"content-type"},
			})
			assertProxySandbox(t, rec.Header())
			if rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != "*" ||
				!strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "POST") || rec.Header().Get("Access-Control-Allow-Headers") != "content-type" {
				t.Fatalf("preflight status %d, headers %v", rec.Code, rec.Header())
			}
			methods := []string{"POST"}
			if strategy == "site" {
				methods = append(methods, "PUT", "PATCH", "DELETE")
			}
			for _, method := range methods {
				rec = strategyRequest(h, method, route("/graphql?x=1"), strings.NewReader(`{"query":1}`), http.Header{
					"Authorization": {"browser-secret"}, "Cookie": {"browser=secret"}, "Content-Type": {"application/json"},
				})
				assertProxySandbox(t, rec.Header())
				if rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != "*" || rec.Body.String() != method+`:x=1:{"query":1}` {
					t.Fatalf("%s status=%d, headers=%v, body=%s", method, rec.Code, rec.Header(), rec.Body)
				}
			}
			rec = strategyRequest(h, "GET", route("/page"), nil, nil)
			assertProxySandbox(t, rec.Header())
			body := rec.Body.String()
			bootstrap, upstreamScript := strings.Index(body, "window.fetch ="), strings.Index(body, "<script>fetch('/graphql')</script>")
			if rec.Code != 200 || !strings.Contains(body, "<head><script>") || bootstrap < 0 || upstreamScript <= bootstrap ||
				!strings.Contains(body, "XMLHttpRequest.prototype.open") || !strings.Contains(body, "request.arrayBuffer()") ||
				strings.Contains(body, "Basic configured") {
				t.Fatalf("response does not have the early fetch/XHR bootstrap: %s", body)
			}
			if strategy == "site" {
				if !strings.Contains(body, "/md"+route("/preview.png")) {
					t.Error("site image URL is missing the path prefix")
				}
				rec = strategyRequest(h, "GET", route("/old"), nil, nil)
				if rec.Code != 307 || rec.Header().Get("Location") != proxyTestOrigin+"/md"+route("/page?ok=1")+"#top" {
					t.Errorf("same-origin upstream redirect was not rewritten: %d %v", rec.Code, rec.Header())
				}
			}
		})
	}
}

func TestProxyLabShowsNineRoutesAndOnlyHeaderNames(t *testing.T) {
	h := NewHandler(Config{BasePath: "/md", ProxyHeaders: map[string]map[string]string{"example.test": {"Authorization": "private-value"}}})
	t.Cleanup(h.Close)
	target := "https://example.test/shop"
	rec := strategyRequest(h, "GET", strategyURL("lab", target), nil, nil)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "Authorization") || strings.Contains(body, "private-value") ||
		!strings.Contains(body, "/md/static/app.css") || strings.Count(body, "<iframe") != 2 || !strings.Contains(body, "data-isolated") {
		t.Fatalf("invalid lab: %d %s", rec.Code, body)
	}
	for _, strategy := range []string{"classic", "static", "origin", "site", "sub", "shim", "sw", "render", "shot"} {
		if !strings.Contains(body, `href="/md`+strategyURL(strategy, target)+`"`) {
			t.Errorf("missing lab link for %s", strategy)
		}
	}
}
