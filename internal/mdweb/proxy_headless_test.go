package mdweb

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type mockHeadlessRenderer struct {
	renderCalls, shotCalls int
	lastURL                string
	lastRules              map[string]map[string]string
	lastOptions            HeadlessOptions
	err                    error
}

func (m *mockHeadlessRenderer) RenderDOM(_ context.Context, target string, rules map[string]map[string]string, opts HeadlessOptions) ([]byte, error) {
	m.renderCalls++
	m.lastURL, m.lastRules, m.lastOptions = target, rules, opts
	return fmt.Appendf(nil, `<html><head><script src="danger.js"></script><style>.page { font-weight: bold }</style></head><body>Rendered %d</body></html>`, m.renderCalls), m.err
}

func (m *mockHeadlessRenderer) Screenshot(_ context.Context, target string, rules map[string]map[string]string, opts HeadlessOptions) ([]byte, error) {
	m.shotCalls++
	m.lastURL, m.lastRules, m.lastOptions = target, rules, opts
	return []byte{137, 'P', 'N', 'G', byte(m.shotCalls)}, m.err
}

func TestHeadlessProxyRenderCacheAndFresh(t *testing.T) {
	renderer := &mockHeadlessRenderer{}
	target := "https://upstream.example/page"
	h := NewHandler(Config{HeadlessRenderer: renderer, ProxyHeaders: map[string]map[string]string{
		"upstream.example": {"X-Token": "secret"},
	}})
	t.Cleanup(h.Close)
	for _, tc := range []struct {
		query string
		calls int
	}{
		{"&w=640&h=480&dpr=2", 1},
		{"&w=640&h=480&dpr=2", 1},
		{"&w=640&h=480&dpr=2&fresh=1", 2},
		{"&w=640&h=480&dpr=2", 2},
	} {
		rec := strategyRequest(h, "GET", strategyURL("render", target)+tc.query, nil, nil)
		assertProxySandbox(t, rec.Header())
		if rec.Code != 200 || renderer.renderCalls != tc.calls || rec.Header().Get("X-Md-Proxy-Strategy") != "render" ||
			rec.Header().Get("X-Md-Proxy-Headers-Applied") != "X-Token" {
			t.Fatalf("render status %d, calls %d, headers %v", rec.Code, renderer.renderCalls, rec.Header())
		}
		body := rec.Body.String()
		if !strings.Contains(body, fmt.Sprintf("Rendered %d", tc.calls)) || !strings.Contains(body, "font-weight: bold") ||
			!strings.Contains(body, string(ProxyShimJS)) || strings.Contains(body, "danger.js") || strings.Contains(body, "secret") {
			t.Fatalf("snapshot was not frozen: %s", body)
		}
	}
	if renderer.lastURL != target || renderer.lastOptions != (HeadlessOptions{Width: 640, Height: 480, DeviceScaleFactor: 2}) ||
		renderer.lastRules["upstream.example"]["X-Token"] != "secret" {
		t.Fatal("renderer did not receive target, viewport and scoped rules")
	}
	for key, entry := range h.proxySnapshots.entries {
		entry.at = time.Now().Add(-proxySnapshotTTL)
		h.proxySnapshots.entries[key] = entry
	}
	rec := strategyRequest(h, "GET", strategyURL("render", target)+"&w=640&h=480&dpr=2", nil, nil)
	if rec.Code != 200 || renderer.renderCalls != 3 {
		t.Fatalf("expired capture was reused: status=%d calls=%d", rec.Code, renderer.renderCalls)
	}
}

func TestHeadlessProxyScreenshotShellAndImageShareCapture(t *testing.T) {
	renderer := &mockHeadlessRenderer{}
	h := NewHandler(Config{BasePath: "/md", HeadlessRenderer: renderer, ProxyHeaders: map[string]map[string]string{}})
	t.Cleanup(h.Close)
	target := "https://upstream.example/page"
	for _, fresh := range []string{"", "&fresh=1"} {
		rec := strategyRequest(h, "GET", strategyURL("shot", target)+"&w=780"+fresh, nil, nil)
		assertProxySandbox(t, rec.Header())
		body := rec.Body.String()
		if rec.Code != 200 || !strings.Contains(body, "/md/proxy/shot.img?") || !strings.Contains(body, "w=780") ||
			strings.Contains(body, "fresh=1") || !strings.Contains(body, string(ProxyShimJS)) {
			t.Fatalf("shot shell response %d: %s", rec.Code, body)
		}
		calls := renderer.shotCalls
		rec = strategyRequest(h, "GET", strategyURL("shot.img", target)+"&w=780", nil, nil)
		assertProxySandbox(t, rec.Header())
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("X-Md-Proxy-Strategy") != "shot" ||
			!bytes.Equal(rec.Body.Bytes(), []byte{137, 'P', 'N', 'G', byte(calls)}) || renderer.shotCalls != calls {
			t.Fatalf("shot image response %d, headers %v, calls %d", rec.Code, rec.Header(), renderer.shotCalls)
		}
	}
	if renderer.shotCalls != 2 || renderer.renderCalls != 0 {
		t.Fatalf("shot count=%d, DOM count=%d", renderer.shotCalls, renderer.renderCalls)
	}
}

func TestHeadlessProxyUnavailableWithoutStartingChrome(t *testing.T) {
	for _, renderer := range []HeadlessRenderer{nil, &mockHeadlessRenderer{err: ErrHeadlessUnavailable}} {
		h := NewHandler(Config{HeadlessChromePath: t.TempDir() + "/missing-chrome", HeadlessRenderer: renderer, ProxyHeaders: map[string]map[string]string{}})
		t.Cleanup(h.Close)
		for _, strategy := range []string{"render", "shot", "shot.img"} {
			rec := strategyRequest(h, "GET", strategyURL(strategy, "https://upstream.example/page"), nil, nil)
			assertProxySandbox(t, rec.Header())
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Headless Chrome unavailable") {
				t.Errorf("%s unavailable diagnostic: %d %s", strategy, rec.Code, rec.Body)
			}
		}
	}
}

func TestHeadlessCDPAppliesHeadersPerRequestHost(t *testing.T) {
	var commands bytes.Buffer
	cdp := proxyCDP{
		write: &commands,
		rules: map[string]map[string]string{
			"*.example.test":   {"X-Global": "global"},
			"api.example.test": {"Authorization": "Basic scoped"},
		},
		blocked: func(u *url.URL) bool { return u.Host == "127.0.0.1:1234" },
	}
	for _, tc := range []struct {
		url, want, exclude string
	}{
		{"https://api.example.test/graphql", "Basic scoped", "Basic browser"},
		{"https://images.example.test/a.png", `"value":"global"`, "Basic scoped"},
		{"https://other.test/", `"method":"Fetch.continueRequest"`, "global"},
		{"http://127.0.0.1:1234/mcp", `"method":"Fetch.failRequest"`, "Basic scoped"},
	} {
		commands.Reset()
		event := proxyCDPMessage{Session: "page", Method: "Fetch.requestPaused", Params: fmt.Appendf(nil,
			`{"requestId":"r","request":{"url":%q,"headers":{"authorization":"Basic browser"}}}`, tc.url)}
		if err := cdp.event(event); err != nil {
			t.Fatal(err)
		}
		if got := commands.String(); !strings.Contains(got, tc.want) || strings.Contains(got, tc.exclude) {
			t.Errorf("unexpected browser interception for %s", tc.url)
		}
	}
}

func TestProxyHeadlessRejectsCurrentListenerAsUpstream(t *testing.T) {
	renderer := &mockHeadlessRenderer{}
	h := NewHandler(Config{HeadlessRenderer: renderer, ProxyHeaders: map[string]map[string]string{}})
	t.Cleanup(h.Close)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	resp, err := srv.Client().Get(srv.URL + strategyURL("render", srv.URL+"/mcp"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || renderer.renderCalls != 0 {
		t.Fatalf("same listener sent to Chrome: %d, calls %d", resp.StatusCode, renderer.renderCalls)
	}
}
