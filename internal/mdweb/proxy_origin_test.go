package mdweb

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type testProxyOrigin struct {
	Strategy       string
	ProxyURL       string
	IsolatedOrigin bool
}

func decodeProxyOrigin(t *testing.T, rec *httptest.ResponseRecorder, strategy string) testProxyOrigin {
	t.Helper()
	var result testProxyOrigin
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil ||
		!result.IsolatedOrigin || result.Strategy != strategy {
		t.Fatalf("origin registration failed: %d %s", rec.Code, rec.Body)
	}
	assertProxySandbox(t, rec.Header())
	return result
}

func TestProxyOriginUsesRealPathsAndCloses(t *testing.T) {
	var upstreamURL string
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/store/42":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'; script-src 'self'")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Set-Cookie", "session=upstream; Domain=127.0.0.1; Secure; SameSite=None; Path=/")
			_, _ = fmt.Fprintf(w, `<html><head></head><body><img src="%s/asset.png"></body></html>`, upstreamURL)
		case "/graphql":
			data, _ := io.ReadAll(r.Body)
			want := "POST|mode=real|query|Basic injected|session=upstream|" + upstreamURL + "|" + upstreamURL + "/"
			got := strings.Join([]string{r.Method, r.URL.RawQuery, string(data), r.Header.Get("Authorization"),
				r.Header.Get("Cookie"), r.Header.Get("Origin"), r.Referer()}, "|")
			if got != want {
				t.Errorf("unexpected forwarded GraphQL request")
				http.Error(w, "unexpected forwarded request", http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprint(w, "graphql ok")
		case "/old":
			w.Header().Set("Location", upstreamURL+"/store/42?state=1#top")
			w.WriteHeader(http.StatusFound)
		default:
			t.Errorf("unexpected upstream path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	upstreamURL = up.URL
	h := NewHandler(Config{BasePath: "/md", ProxyClient: up.Client(), ProxyHeaders: map[string]map[string]string{"127.0.0.1": {"Authorization": "Basic injected"}}})
	t.Cleanup(h.Close)
	main := httptest.NewServer(h.WrapHostDispatch(h))
	t.Cleanup(main.Close)
	route := strategyURL("origin", up.URL+"/store/42?path=kept")
	rec := strategyRequest(h, "GET", route+"&format=json", nil, nil)
	info := decodeProxyOrigin(t, rec, "origin")
	real, err := url.Parse(info.ProxyURL)
	if err != nil || real.Hostname() != "127.0.0.1" || real.Port() == "" || real.Path != "/store/42" || real.RawQuery != "path=kept" ||
		strings.HasPrefix(info.ProxyURL, up.URL+"/") || strings.HasPrefix(info.ProxyURL, main.URL+"/") {
		t.Fatalf("invalid isolated URL %q", info.ProxyURL)
	}
	reuse := strategyRequest(h, "GET", route, nil, nil)
	if reuse.Code != 302 || reuse.Header().Get("Location") != info.ProxyURL {
		t.Fatalf("listener was not reused: %d %v", reuse.Code, reuse.Header())
	}
	browser := proxyURLOrigin(real)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Timeout: 2 * time.Second, Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	page, err := client.Get(info.ProxyURL)
	if err != nil {
		t.Fatal(err)
	}
	html, _ := io.ReadAll(page.Body)
	page.Body.Close()
	policies := strings.Join(page.Header.Values("Content-Security-Policy"), "; ")
	cookies := strings.Join(page.Header.Values("Set-Cookie"), "; ")
	if page.StatusCode != 200 || page.Header.Get("X-Frame-Options") != "" || strings.Contains(policies, "frame-ancestors") ||
		strings.Contains(policies, proxySandboxCSP) || strings.Contains(string(html), "<base ") ||
		!strings.Contains(string(html), browser+"/asset.png") || !strings.Contains(string(html), "window.__mdSbsShim") ||
		!strings.Contains(cookies, "session=upstream") || strings.Contains(cookies, "Secure") ||
		strings.Contains(cookies, "Domain=") || strings.Contains(cookies, "SameSite=None") {
		t.Fatalf("isolated HTML response status=%d headers=%v body=%s", page.StatusCode, page.Header, html)
	}
	post, _ := http.NewRequest("POST", browser+"/graphql?mode=real", strings.NewReader("query"))
	post.Header.Set("Origin", browser)
	post.Header.Set("Referer", info.ProxyURL)
	post.Header.Set("Authorization", "Basic browser")
	post.AddCookie(&http.Cookie{Name: "ambient", Value: "mdweb"})
	resp, err := client.Do(post)
	if err != nil {
		t.Fatal(err)
	}
	result, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(result) != "graphql ok" || resp.Header.Get("X-Md-Proxy-Headers-Applied") != "Authorization" {
		t.Fatalf("graphql response %d: %s", resp.StatusCode, result)
	}
	resp, err = client.Get(browser + "/old")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 302 || resp.Header.Get("Location") != browser+"/store/42?state=1#top" {
		t.Errorf("redirect response %d, headers %v", resp.StatusCode, resp.Header)
	}
	for _, blocked := range []string{"/mcp", "/md/api/doc", "/files/private.md"} {
		resp, err = client.Get(browser + blocked)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Errorf("isolated %s status = %d", blocked, resp.StatusCode)
		}
	}
	h.Close()
	if conn, err := net.DialTimeout("tcp", real.Host, time.Second); err == nil {
		conn.Close()
		t.Fatal("ephemeral listener stayed open after Handler.Close")
	}
}

func requestProxyHost(handler http.Handler, method, target string, headers http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for name, values := range headers {
		req.Header[name] = values
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestProxyHostDispatchIsolatesSubdomains(t *testing.T) {
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/store" || r.Header.Get("X-Upstream") != "injected" {
			t.Errorf("incorrect upstream path or headers")
		}
		_, _ = fmt.Fprint(w, "upstream store")
	})
	h := NewHandler(Config{ProxyClient: up.Client(), ProxyHeaders: map[string]map[string]string{"127.0.0.1": {"X-Upstream": "injected"}}})
	t.Cleanup(h.Close)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" {
			_, _ = fmt.Fprint(w, "real mcp")
			return
		}
		h.ServeHTTP(w, r)
	})
	handler := h.WrapHostDispatch(next)
	base := "http://127.0.0.1:65432"
	route := base + strategyURL("sub", up.URL+"/store")
	info := decodeProxyOrigin(t, requestProxyHost(handler, "GET", route+"&format=json", nil), "sub")
	proxied, _ := url.Parse(info.ProxyURL)
	if !strings.HasPrefix(proxied.Hostname(), "h-") || !strings.HasSuffix(proxied.Hostname(), proxySubdomainSuffix) || proxied.Port() != "65432" {
		t.Fatalf("bad isolated host: %s", info.ProxyURL)
	}
	rec := requestProxyHost(handler, "GET", route, nil)
	if rec.Code != 302 || rec.Header().Get("Location") != info.ProxyURL {
		t.Fatalf("subdomain redirect: %d %v", rec.Code, rec.Header())
	}
	rec = requestProxyHost(handler, "GET", info.ProxyURL, nil)
	if rec.Code != 200 || rec.Body.String() != "upstream store" || rec.Header().Get("X-Md-Proxy-Strategy") != "sub" {
		t.Fatalf("registered subdomain: %d %s", rec.Code, rec.Body)
	}
	for _, address := range []string{proxyURLOrigin(proxied), "http://" + strings.ToUpper(proxied.Host),
		"http://unknown.BRIGHT-PROXY.LOCALHOST:65432", "http://" + proxied.Hostname() + ".:65432"} {
		for _, route := range []string{"/mcp", "/md/", "/files/"} {
			if rec := requestProxyHost(handler, "GET", address+route, nil); rec.Code != 404 || strings.Contains(rec.Body.String(), "real mcp") {
				t.Errorf("host dispatch yielded %d %s for %s%s", rec.Code, rec.Body, address, route)
			}
		}
	}
	if rec := requestProxyHost(handler, "GET", base+"/mcp", nil); rec.Code != 200 || rec.Body.String() != "real mcp" {
		t.Fatalf("main host MCP should be routed normally: %d %s", rec.Code, rec.Body)
	}
}

func TestProxyServiceWorkerIsRootScopedOnlyOnIsolatedHost(t *testing.T) {
	up := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cdn" || r.Header.Get("X-Upstream") != "private-token" {
			t.Errorf("unexpected SW subresource request")
		}
		_, _ = fmt.Fprint(w, "cdn response")
	})
	h := NewHandler(Config{BasePath: "/md", ProxyClient: up.Client(), ProxyHeaders: map[string]map[string]string{"127.0.0.1": {"X-Upstream": "private-token"}}})
	t.Cleanup(h.Close)
	handler := h.WrapHostDispatch(h)
	base := "http://127.0.0.1:65432"
	route := base + "/md" + strategyURL("sw", up.URL+"/store?mode=1")
	info := decodeProxyOrigin(t, requestProxyHost(handler, "GET", route+"&format=json", nil), "sw")
	boot, _ := url.Parse(info.ProxyURL)
	if boot.Path != "/__bright_sw_boot" || boot.Query().Get("target") != "/store?mode=1" {
		t.Fatalf("bad bootstrap: %s", info.ProxyURL)
	}
	if rec := requestProxyHost(handler, "GET", route, nil); rec.Code != 302 || rec.Header().Get("Location") != info.ProxyURL {
		t.Fatalf("SW redirect response %d %v", rec.Code, rec.Header())
	}
	rec := requestProxyHost(handler, "GET", info.ProxyURL, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "navigator.serviceWorker.register") ||
		!strings.Contains(rec.Body.String(), "/store?mode=1") || rec.Header().Get("Service-Worker-Allowed") != "" {
		t.Fatalf("bad bootstrap response: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	worker := proxyURLOrigin(boot) + "/__bright_sw.js"
	rec = requestProxyHost(handler, "GET", worker, http.Header{"Service-Worker": {"script"}})
	if rec.Code != 200 || rec.Header().Get("Service-Worker-Allowed") != "/" ||
		!strings.Contains(rec.Body.String(), "/__bright_proxy") || strings.Contains(rec.Body.String(), "private-token") {
		t.Fatalf("isolated worker response %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	rec = requestProxyHost(handler, "GET", proxyURLOrigin(boot)+"/__bright_proxy?url="+url.QueryEscape(up.URL+"/cdn"), nil)
	if rec.Code != 200 || rec.Body.String() != "cdn response" {
		t.Fatalf("matched subresource response: %d %s", rec.Code, rec.Body)
	}
	rec = requestProxyHost(handler, "GET", proxyURLOrigin(boot)+"/__bright_proxy?url="+url.QueryEscape("https://unmatched.example/cdn"), nil)
	if rec.Code != 404 {
		t.Fatalf("unmatched SW target status=%d", rec.Code)
	}
	for _, mainRoute := range []string{"/__bright_sw.js", "/md/__bright_sw.js", "/md/proxy/sw", "/md/proxy/site/http/example.test/__bright_sw.js"} {
		rec = requestProxyHost(handler, "GET", base+mainRoute, http.Header{"Service-Worker": {"script"}})
		if rec.Code < 400 || rec.Header().Get("Service-Worker-Allowed") != "" {
			t.Errorf("main-origin worker route %s yielded %d %v", mainRoute, rec.Code, rec.Header())
		}
	}
}
