package mdweb

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Main-origin proxy responses give upstream documents an opaque origin.
// Live reverse proxies can also run on a separate host or listener.
const (
	// proxySandboxCSP is added to main-origin proxy responses as its own policy,
	// so it holds whatever the upstream's policy says (policies intersect).
	// It has no allow-same-origin. side_by_side.js sets the same sandbox on
	// the frame.
	proxySandboxCSP = "sandbox allow-scripts allow-forms allow-popups"
	// proxyTimeout bounds one upstream fetch, redirects and body included.
	proxyTimeout = 15 * time.Second
	// proxyMaxBody is the most upstream body the proxy passes on.
	proxyMaxBody = 20 << 20
	// proxyMaxRedirects is the most redirect hops the proxy follows.
	proxyMaxRedirects = 10
)

// proxyRequestHeaders are the only browser request headers sent upstream.
// Cookie, Authorization and Referer from the browser are never forwarded.
var proxyRequestHeaders = []string{"Accept", "Accept-Language", "User-Agent"}

// proxyDroppedResponseHeaders are upstream response headers the proxy does not
// pass on: hop-by-hop headers, cookies, frame blocking, and headers that would
// change the state of mdweb's own origin. Content-Security-Policy is rewritten
// instead (rewriteCSP), and Access-Control-* is dropped by prefix.
var proxyDroppedResponseHeaders = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Proxy-Authorization": true,
	"Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
	"Set-Cookie": true, "Set-Cookie2": true, "Www-Authenticate": true,
	"Refresh":         true,
	"X-Frame-Options": true, "Content-Security-Policy": true, "Content-Security-Policy-Report-Only": true,
	"Strict-Transport-Security": true, "Clear-Site-Data": true, "Alt-Svc": true, "Service-Worker-Allowed": true,
}

// ProxyShimJS is the script injected into proxied HTML: scroll sync over
// postMessage and link handling (assets/proxy_shim.js).
//
//go:embed assets/proxy_shim.js
var ProxyShimJS []byte

// proxyShimHash is the CSP source that allows exactly ProxyShimJS inline.
var proxyShimHash = proxyScriptHash(string(ProxyShimJS))

var (
	proxyBaseTagRE     = regexp.MustCompile(`(?is)<base\b[^>]*\bhref\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)[^>]*>`)
	proxyHeadTagRE     = regexp.MustCompile(`(?is)<head\b[^>]*>`)
	proxyHTMLTagRE     = regexp.MustCompile(`(?is)<html\b[^>]*>`)
	proxyDoctypeRE     = regexp.MustCompile(`(?is)<!doctype\b[^>]*>`)
	proxyMetaCSPRE     = regexp.MustCompile(`(?is)<meta\b[^>]*\bhttp-equiv\s*=\s*["']?content-security-policy["']?[^>]*>`)
	proxyMetaAttrRE    = regexp.MustCompile(`(?is)\bcontent\s*=\s*("[^"]*"|'[^']*')`)
	proxyLinkTagRE     = regexp.MustCompile(`(?is)<link(?:\s[^>]*|/?)>`)
	proxyImgTagRE      = regexp.MustCompile(`(?is)<img(?:\s[^>]*|/?)>`)
	proxyScriptTagRE   = regexp.MustCompile(`(?is)<script(?:\s[^>]*|/?)>`)
	proxyCrossOriginRE = regexp.MustCompile(`(?is)\s+\bcrossorigin(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+))?`)
	proxyIntegrityRE   = regexp.MustCompile(`(?is)\s+\bintegrity\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
	proxyTypeModuleRE  = regexp.MustCompile(`(?is)\btype\s*=\s*(?:"module"|'module'|module(?:\s|>))`)
	proxyRelModPreRE   = regexp.MustCompile(`(?is)\brel\s*=\s*(?:"[^"]*\bmodulepreload\b[^"]*"|'[^']*\bmodulepreload\b[^']*'|modulepreload(?:\s|>))`)
	proxySrcAttrRE     = regexp.MustCompile(`(?is)\s+src\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)
	proxyHrefAttrRE    = regexp.MustCompile(`(?is)\s+href\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)
)

// parseProxyTarget accepts only an absolute http or https URL with a host.
func parseProxyTarget(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, errors.New("invalid upstream URL")
	}
	if err := checkProxyURL(u); err != nil {
		return nil, err
	}
	u.Fragment = ""
	return u, nil
}

func checkProxyURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("url must be an absolute http:// or https:// URL")
	}
	if u.Hostname() == "" || u.User != nil {
		return errors.New("url must have a host and no embedded credentials")
	}
	return nil
}

// proxyClient returns the upstream client: Config.ProxyClient (or a plain one)
// with the proxy's timeout and redirect rule. It never carries a cookie jar.
func (h *Handler) proxyClient(initial *http.Request, rules map[string]map[string]string) *http.Client {
	client := http.Client{}
	if h.cfg.ProxyClient != nil {
		client = *h.cfg.ProxyClient
	}
	client.Jar = nil
	if client.Timeout == 0 {
		client.Timeout = proxyTimeout
	}
	forwarded := initial.Header.Clone()
	injected := make(map[string]struct{})
	apply := func(req *http.Request) {
		// net/http can copy the initial headers onto each redirect. Remember
		// every injected key so even earlier hops' values are cleared.
		for name := range injected {
			req.Header.Del(name)
			if values := forwarded[name]; len(values) != 0 {
				req.Header[name] = values
			}
		}
		for name, values := range proxyHeadersForHost(rules, req.URL.Hostname()) {
			req.Header[name] = values
			injected[name] = struct{}{}
		}
	}
	apply(initial)
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > proxyMaxRedirects {
			return fmt.Errorf("stopped after %d redirects", proxyMaxRedirects)
		}
		if err := checkProxyURL(req.URL); err != nil {
			return err
		}
		apply(req)
		return nil
	}
	return &client
}

// handleProxyRoute serves the proxy strategy routes on the mdweb origin.
func (h *Handler) handleProxyRoute(w http.ResponseWriter, r *http.Request, subPath string) {
	if !h.proxyEnabled() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", proxySandboxCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Header.Get("Service-Worker") != "" {
		http.Error(w, "service workers are not proxied", http.StatusForbidden)
		return
	}
	strategy := strings.TrimPrefix(subPath, "/")
	switch {
	case strategy == "lab":
		// The lab is a trusted mdweb document. Its previews have their own sandbox.
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; connect-src 'self'; script-src "+proxyScriptHash(proxyLabJS)+"; frame-src http: https:; form-action 'self'; base-uri 'none'")
		h.handleProxyLab(w, r)
		return
	case strings.HasPrefix(subPath, "/site/"):
		h.handleProxySite(w, r, strings.TrimPrefix(r.URL.EscapedPath(), h.basePath+"/proxy/site/"))
		return
	case strategy == "":
		strategy = "classic"
	case strategy == "shot.img":
		strategy = "shot"
	}
	switch strategy {
	case "classic", "static", "origin", "site", "sub", "shim", "sw", "render", "shot":
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Md-Proxy-Strategy", strategy)
	methods := "GET, HEAD"
	if strategy == "shim" {
		methods = "GET, HEAD, POST, OPTIONS"
		if proxyCORS(w, r, methods) {
			return
		}
	}
	if !proxyAllowMethod(w, r, methods) {
		return
	}
	target, err := parseProxyTarget(r.URL.Query().Get("url"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if proxyIsCurrentServer(r, target) {
		http.Error(w, "target resolves to this proxy listener", http.StatusBadRequest)
		return
	}
	rules := h.activeProxyHeaders()
	writeProxyDiagnostics(w.Header(), strategy, target, rules)
	switch strategy {
	case "site":
		http.Redirect(w, r, h.basePath+proxySitePath(target), http.StatusFound)
	case "origin", "sub", "sw":
		h.handleProxyOrigin(w, r, target, strategy)
	case "render", "shot":
		h.handleProxySnapshot(w, r, target, rules, strategy, subPath == "/shot.img")
	default:
		h.handleQueryProxy(w, r, target, rules, strategy)
	}
}

func (h *Handler) proxyEnabled() bool {
	return !h.cfg.DisableSideBySide && !h.cfg.DisableSideBySideProxy
}

func (h *Handler) handleQueryProxy(w http.ResponseWriter, r *http.Request, target *url.URL, rules map[string]map[string]string, strategy string) {
	req, err := proxyUpstreamRequest(r, target)
	if err != nil {
		http.Error(w, "invalid upstream request", http.StatusBadRequest)
		return
	}
	if strategy == "shim" {
		if !setProxyRequestBody(w, r, req) {
			return
		}
		rewriteProxyRequestOrigin(r, req, target)
	}
	client := h.proxyClient(req, rules)
	checkRedirect := client.CheckRedirect
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if proxyIsCurrentServer(r, next.URL) {
			return errors.New("upstream redirected to this proxy listener")
		}
		return checkRedirect(next, via)
	}
	resp, err := client.Do(req)
	if err != nil {
		writeProxyFetchError(w, err)
		return
	}
	defer resp.Body.Close()
	writeProxyDiagnostics(w.Header(), strategy, resp.Request.URL, rules)
	h.writeProxyResponse(w, r, resp, rules, strategy)
}

func writeProxyDiagnostics(out http.Header, strategy string, final *url.URL, rules map[string]map[string]string) {
	out.Set("X-Md-Proxy-Strategy", strategy)
	out.Set("X-Md-Proxy-Final-Url", final.String())
	out.Set("X-Md-Proxy-Headers-Applied", proxyHeaderNames(proxyHeadersForHost(rules, final.Hostname())))
}

func proxyHeaderNames(headers http.Header) string {
	return strings.Join(slices.Sorted(maps.Keys(headers)), ", ")
}

func writeProxyUnauthorized(w http.ResponseWriter, target *url.URL, matched bool) {
	rule := "No matching rule in proxy_headers.json."
	if matched {
		rule = "A matching rule exists in proxy_headers.json."
	}
	writeProxyHTML(w, http.StatusUnauthorized, "<!doctype html><meta charset=utf-8><title>Upstream authentication required</title><main><h1>Upstream authentication required</h1><p>"+
		html.EscapeString(target.Hostname())+" returned HTTP 401.</p><p>"+rule+"</p></main>")
}

func writeProxyHTML(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func proxyUpstreamRequest(r *http.Request, target *url.URL) (*http.Request, error) {
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), nil)
	if err != nil {
		return nil, err
	}
	for _, name := range proxyRequestHeaders {
		if v := r.Header.Get(name); v != "" {
			req.Header.Set(name, v)
		}
	}
	return req, nil
}

func writeProxyFetchError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		status = http.StatusGatewayTimeout
	}
	http.Error(w, "proxy could not fetch the upstream response", status)
}

func writeProxyResponseHeaders(out http.Header, resp *http.Response, servedInsecure bool, proxyOrigin, assetEndpoint string) {
	final := resp.Request.URL
	copyProxyResponseHeaders(out, resp.Header)
	for _, policy := range resp.Header.Values("Content-Security-Policy") {
		for _, one := range strings.Split(policy, ",") {
			if rewritten := rewriteCSP(one, final, servedInsecure, proxyOrigin, assetEndpoint); rewritten != "" {
				out.Add("Content-Security-Policy", rewritten)
			}
		}
	}

}

func proxySelfURLs(r *http.Request, basePath string) (origin, endpoint string) {
	path := basePath + "/proxy"
	if r == nil || r.Host == "" {
		return "", path
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	origin = scheme + "://" + r.Host
	return origin, origin + path
}

func isHTMLContentType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0])
	}
	return strings.EqualFold(mediaType, "text/html") || strings.EqualFold(mediaType, "application/xhtml+xml")
}

// rewriteCSP makes one upstream policy fit a page served from mdweb's origin
// inside a frame. It drops frame-ancestors (the frame block) and base-uri (it
// would refuse the injected <base>), drops upgrade-insecure-requests and
// block-all-mixed-content when mdweb itself is served over plain http, points
// 'self' at the upstream origin so the site's own scripts, styles and images
// still load, and allows the injected shim by its hash (allowProxyShim). Every
// other directive is kept.
func rewriteCSP(policy string, upstream *url.URL, servedInsecure bool, proxyOrigin, assetEndpoint string) string {
	origin := upstream.Scheme + "://" + upstream.Host
	var kept [][]string
	for _, directive := range strings.Split(policy, ";") {
		fields := strings.Fields(directive)
		if len(fields) == 0 {
			continue
		}
		fields[0] = strings.ToLower(fields[0])
		switch fields[0] {
		case "frame-ancestors", "base-uri":
			continue
		case "upgrade-insecure-requests", "block-all-mixed-content":
			if servedInsecure {
				continue
			}
		}
		for i := 1; i < len(fields); i++ {
			if strings.EqualFold(fields[i], "'self'") {
				fields[i] = origin
			}
		}
		if proxyOrigin != "" && (fields[0] == "script-src" || fields[0] == "script-src-elem") {
			fields = appendUnique(fields, proxyOrigin)
		}
		kept = append(kept, fields)
	}
	kept = allowProxyAssetSources(kept, assetEndpoint)
	kept = allowProxyShim(kept)
	out := make([]string, len(kept))
	for i, fields := range kept {
		out[i] = strings.Join(fields, " ")
	}
	return strings.Join(out, "; ")
}

func appendUnique(slice []string, v string) []string {
	for _, s := range slice[1:] {
		if s == v || s == "*" {
			return slice
		}
	}
	return append(slice, v)
}

// Keep default-src and style-src in place for other resource types. Add the
// proxy endpoint only to the policies that govern the rewritten asset tags.
func allowProxyAssetSources(directives [][]string, endpoint string) [][]string {
	if endpoint == "" {
		return directives
	}
	for _, names := range [][]string{
		{"style-src-elem", "style-src", "default-src"},
		{"img-src", "default-src"},
	} {
		for _, name := range names {
			if at := proxyDirectiveIndex(directives, name); at >= 0 {
				directives = allowProxyAssetSource(directives, at, names[0], endpoint)
				break
			}
		}
	}
	// An explicit script policy already allows the proxy origin for modules.
	if proxyDirectiveIndex(directives, "script-src-elem") < 0 && proxyDirectiveIndex(directives, "script-src") < 0 {
		if at := proxyDirectiveIndex(directives, "default-src"); at >= 0 {
			directives = allowProxyAssetSource(directives, at, "script-src-elem", endpoint)
		}
	}
	return directives
}

func allowProxyAssetSource(directives [][]string, at int, name, endpoint string) [][]string {
	fields := directives[at]
	if len(fields) == 1 || (len(fields) == 2 && strings.EqualFold(fields[1], "'none'")) {
		return directives
	}
	sources := append([]string{name}, fields[1:]...)
	withProxy := appendUnique(sources, endpoint)
	if len(withProxy) == len(sources) {
		return directives
	}
	if fields[0] == name {
		directives[at] = withProxy
		return directives
	}
	return append(directives, withProxy)
}

func proxyDirectiveIndex(directives [][]string, name string) int {
	for i, fields := range directives {
		if fields[0] == name {
			return i
		}
	}
	return -1
}

// allowProxyShim adds proxyShimHash to the directive that governs inline
// scripts: script-src-elem, else script-src, else a new script-src copied
// from default-src. A directive that already allows every inline script
// ('unsafe-inline' with no nonce or hash) is left alone, because a hash beside
// it would switch 'unsafe-inline' off for the page's own scripts.
func allowProxyShim(directives [][]string) [][]string {
	at, fromDefault := proxyDirectiveIndex(directives, "script-src-elem"), false
	if at < 0 {
		at = proxyDirectiveIndex(directives, "script-src")
	}
	if at < 0 {
		at, fromDefault = proxyDirectiveIndex(directives, "default-src"), true
	}
	if at < 0 {
		return directives
	}
	sources := []string{"script-src"}
	unsafeInline, strict := false, false
	for _, source := range directives[at][1:] {
		lower := strings.ToLower(source)
		switch {
		case lower == "'none'":
			continue
		case lower == "'unsafe-inline'":
			unsafeInline = true
		case isStrictProxyScriptSource(lower):
			strict = true
		}
		sources = append(sources, source)
	}
	if unsafeInline && !strict {
		return directives
	}
	sources = append(sources, proxyShimHash)
	if fromDefault {
		return append(directives, sources)
	}
	sources[0] = directives[at][0]
	directives[at] = sources
	return directives
}

func isStrictProxyScriptSource(source string) bool {
	return strings.HasPrefix(source, "'nonce-") || strings.HasPrefix(source, "'sha256-") ||
		strings.HasPrefix(source, "'sha384-") || strings.HasPrefix(source, "'sha512-") || source == "'strict-dynamic'"
}

// rewriteProxiedHTML gives the page a <base href> of its upstream URL, so
// relative styles, images, scripts and links resolve against the site,
// injects ProxyShimJS, and rewrites <meta http-equiv="Content-Security-Policy">
// like the header. An existing <base> is kept; a relative one is resolved
// against the upstream.
// (A <meta> X-Frame-Options needs no handling: browsers ignore it.)
func rewriteProxiedHTML(body []byte, final *url.URL, servedInsecure bool, proxyOrigin, proxyEndpoint string, rules map[string]map[string]string) []byte {
	assetEndpoint := ""
	if rules != nil {
		assetEndpoint = proxyEndpoint
	}
	body = rewriteProxyMetaCSP(body, final, servedInsecure, proxyOrigin, assetEndpoint)
	body, inject, base := prepareProxyHTMLBase(body, final)
	body = rewriteProxyAssetTags(body, final, base, proxyEndpoint, rules)
	at := 0
	for _, re := range []*regexp.Regexp{proxyHeadTagRE, proxyHTMLTagRE, proxyDoctypeRE} {
		if loc := re.FindIndex(body); loc != nil {
			at = loc[1]
			break
		}
	}
	return bytes.Join([][]byte{body[:at], inject, body[at:]}, nil)
}

func rewriteProxyMetaCSP(body []byte, final *url.URL, servedInsecure bool, proxyOrigin, assetEndpoint string) []byte {
	return proxyMetaCSPRE.ReplaceAllFunc(body, func(tag []byte) []byte {
		return proxyMetaAttrRE.ReplaceAllFunc(tag, func(attr []byte) []byte {
			value := attr[bytes.IndexByte(attr, '=')+1:]
			value = bytes.TrimSpace(value)
			policy := html.UnescapeString(string(value[1 : len(value)-1]))
			return []byte(`content="` + html.EscapeString(rewriteCSP(policy, final, servedInsecure, proxyOrigin, assetEndpoint)) + `"`)
		})
	})
}

func rewriteProxyAssetTags(body []byte, final, base *url.URL, endpoint string, rules map[string]map[string]string) []byte {
	matchHost := func(host string) bool { return proxyHeadersForHost(rules, host) != nil }
	for _, asset := range []struct {
		tag, attr, module *regexp.Regexp
		stripCrossorigin  bool
	}{
		{proxyLinkTagRE, proxyHrefAttrRE, proxyRelModPreRE, true},
		{proxyImgTagRE, proxySrcAttrRE, nil, true},
		{proxyScriptTagRE, proxySrcAttrRE, proxyTypeModuleRE, false},
	} {
		body = asset.tag.ReplaceAllFunc(body, func(tag []byte) []byte {
			if endpoint != "" && rules != nil {
				if out := rewriteTagAttrToProxy(tag, asset.attr, base, endpoint, matchHost); out != nil {
					return proxyCrossOriginRE.ReplaceAll(out, nil)
				}
			}
			// Modules have always used the proxy for CORS, including on pages
			// without configured headers. Ordinary links and images use no-cors.
			if endpoint != "" && asset.module != nil && asset.module.Match(tag) {
				if out := rewriteTagAttrToProxy(tag, asset.attr, final, endpoint, nil); out != nil {
					return out
				}
				return tag
			}
			if asset.stripCrossorigin {
				return proxyCrossOriginRE.ReplaceAll(tag, nil)
			}
			return tag
		})
	}
	return body
}

func prepareProxyHTMLBase(body []byte, final *url.URL) ([]byte, []byte, *url.URL) {
	inject := []byte("<script>" + string(ProxyShimJS) + "</script>")
	loc := proxyBaseTagRE.FindSubmatchIndex(body)
	if loc == nil {
		inject = append([]byte(`<base href="`+html.EscapeString(final.String())+`">`), inject...)
		return body, inject, final
	}
	ref, err := parseProxyHTMLRef(body[loc[2]:loc[3]])
	if err != nil {
		return body, inject, final
	}
	base := final.ResolveReference(ref)
	if !ref.IsAbs() {
		abs := `"` + html.EscapeString(base.String()) + `"`
		body = bytes.Join([][]byte{body[:loc[2]], []byte(abs), body[loc[3]:]}, nil)
	}
	return body, inject, base
}

func parseProxyHTMLRef(value []byte) (*url.URL, error) {
	raw := strings.Trim(string(value), `"'`)
	return url.Parse(strings.TrimSpace(html.UnescapeString(raw)))
}

func rewriteTagAttrToProxy(tag []byte, attrRE *regexp.Regexp, base *url.URL, proxyEndpoint string, matchHost func(string) bool) []byte {
	loc := attrRE.FindSubmatchIndex(tag)
	if loc == nil {
		return nil
	}
	ref, err := parseProxyHTMLRef(tag[loc[2]:loc[3]])
	if err != nil {
		return nil
	}
	resolved := base.ResolveReference(ref)
	if err := checkProxyURL(resolved); err != nil {
		return nil
	}
	if matchHost != nil && !matchHost(resolved.Hostname()) {
		return nil
	}
	proxied := proxyEndpoint + "?url=" + url.QueryEscape(resolved.String())
	out := bytes.Join([][]byte{tag[:loc[2]], []byte(`"` + html.EscapeString(proxied) + `"`), tag[loc[3]:]}, nil)
	return proxyIntegrityRE.ReplaceAll(out, nil)
}

func proxyScriptHash(script string) string {
	sum := sha256.Sum256([]byte(script))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}
