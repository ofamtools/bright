package mdweb

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
)

const reverseProxyMethods = "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS"

var reverseProxyRequestHeaders = []string{
	"Content-Type", "Content-Language", "Range", "If-Range", "If-None-Match", "If-Modified-Since",
	"If-Match", "If-Unmodified-Since", "Access-Control-Request-Method", "Access-Control-Request-Headers",
}

func proxyAllowMethod(w http.ResponseWriter, r *http.Request, methods string) bool {
	if slices.Contains(strings.Split(methods, ", "), r.Method) {
		return true
	}
	w.Header().Set("Allow", methods)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

func proxyCORS(w http.ResponseWriter, r *http.Request, methods string) bool {
	out := w.Header()
	out.Set("Access-Control-Allow-Origin", "*")
	out.Set("Access-Control-Expose-Headers", "X-Md-Proxy-Strategy, X-Md-Proxy-Final-Url, X-Md-Proxy-Headers-Applied")
	if r.Method != http.MethodOptions || r.Header.Get("Access-Control-Request-Method") == "" {
		return false
	}
	if !slices.Contains(strings.Split(methods, ", "), r.Header.Get("Access-Control-Request-Method")) {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return true
	}
	out.Set("Access-Control-Allow-Methods", methods)
	out.Set("Access-Control-Allow-Headers", r.Header.Get("Access-Control-Request-Headers"))
	out.Add("Vary", "Access-Control-Request-Method, Access-Control-Request-Headers")
	w.WriteHeader(http.StatusNoContent)
	return true
}

func setProxyRequestBody(w http.ResponseWriter, r, req *http.Request) bool {
	for _, name := range reverseProxyRequestHeaders {
		if values := r.Header.Values(name); len(values) > 0 {
			req.Header[name] = values
		}
	}
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	if r.ContentLength > proxyMaxBody {
		http.Error(w, "proxy request body is too large", http.StatusRequestEntityTooLarge)
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, proxyMaxBody))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "proxy request body is too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "proxy could not read request body", http.StatusBadRequest)
		}
		return false
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	return true
}

func copyProxyResponseHeaders(out, in http.Header) {
	hopHeaders := make(map[string]bool)
	for _, value := range in.Values("Connection") {
		for name := range strings.SplitSeq(value, ",") {
			hopHeaders[http.CanonicalHeaderKey(strings.TrimSpace(name))] = true
		}
	}
	for name, values := range in {
		key := http.CanonicalHeaderKey(name)
		if proxyDroppedResponseHeaders[key] || hopHeaders[key] ||
			strings.HasPrefix(key, "Access-Control-") || strings.HasPrefix(key, "X-Md-Proxy-") {
			continue
		}
		out[key] = slices.Clone(values)
	}
}

func streamProxyBody(w http.ResponseWriter, r *http.Request, resp *http.Response) {
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, io.LimitReader(resp.Body, proxyMaxBody))
	}
}

func writeTransformedProxyBody(w http.ResponseWriter, r *http.Request, resp *http.Response, transform func([]byte) []byte) {
	out := w.Header()
	for _, name := range []string{"Content-Length", "Etag", "Accept-Ranges", "Digest", "Content-Md5", "Content-Encoding"} {
		out.Del(name)
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(resp.StatusCode)
		return
	}
	if resp.Header.Get("Content-Encoding") != "" {
		http.Error(w, "proxy could not decode upstream response", http.StatusBadGateway)
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, proxyMaxBody+1))
	if err != nil || len(body) > proxyMaxBody {
		http.Error(w, fmt.Sprintf("proxy could not read page within %d MB", proxyMaxBody>>20), http.StatusBadGateway)
		return
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(transform(body))
}

func proxySitePath(target *url.URL) string {
	uri := target.RequestURI()
	if !strings.HasPrefix(uri, "/") {
		uri = "/" + uri
	}
	return "/proxy/site/" + target.Scheme + "/" + url.PathEscape(target.Host) + uri
}

func (h *Handler) handleProxySite(w http.ResponseWriter, r *http.Request, rest string) {
	w.Header().Set("X-Md-Proxy-Strategy", "site")
	scheme, tail, ok := strings.Cut(rest, "/")
	host, requestPath, hasPath := strings.Cut(tail, "/")
	host, err := url.PathUnescape(host)
	if !ok || err != nil || (scheme != "http" && scheme != "https") || strings.ContainsAny(host, "/?#@\\") {
		http.Error(w, "invalid proxy site path", http.StatusBadRequest)
		return
	}
	if !hasPath {
		requestPath = ""
	}
	target, err := parseProxyTarget(scheme + "://" + host + "/" + requestPath)
	if err != nil {
		http.Error(w, "invalid proxy site target", http.StatusBadRequest)
		return
	}
	target.RawQuery, target.ForceQuery = r.URL.RawQuery, r.URL.ForceQuery
	h.serveReverseProxy(w, r, target, reverseProxyRoute{strategy: "site"})
}

type reverseProxyRoute struct {
	strategy    string
	cookieScope string
	crossHost   bool
}

func (route reverseProxyRoute) isolated() bool    { return route.strategy != "site" }
func (route reverseProxyRoute) name() string      { return route.strategy }
func (route reverseProxyRoute) scope() string     { return route.cookieScope }
func (route reverseProxyRoute) isCrossHost() bool { return route.crossHost }

func (h *Handler) serveReverseProxy(w http.ResponseWriter, r *http.Request, target *url.URL, route reverseProxyRoute) {
	w.Header().Set("X-Md-Proxy-Strategy", route.name())
	if !route.isolated() && proxyCORS(w, r, reverseProxyMethods) {
		return
	}
	if !proxyAllowMethod(w, r, reverseProxyMethods) {
		return
	}
	if proxyIsCurrentServer(r, target) {
		http.Error(w, "target resolves to this proxy listener", http.StatusBadRequest)
		return
	}
	rules := h.activeProxyHeaders()
	matched := proxyHeadersForHost(rules, target.Hostname()) != nil
	if route.isCrossHost() && !matched {
		http.NotFound(w, r)
		return
	}
	req, err := proxyUpstreamRequest(r, target)
	if err != nil {
		http.Error(w, "invalid upstream request", http.StatusBadRequest)
		return
	}
	if !setProxyRequestBody(w, r, req) {
		return
	}
	rewriteProxyRequestOrigin(r, req, target)
	if route.isolated() {
		for _, cookie := range r.Cookies() {
			if name, ok := strings.CutPrefix(cookie.Name, route.scope()); ok && name != "" {
				req.AddCookie(&http.Cookie{Name: name, Value: cookie.Value, Quoted: cookie.Quoted})
			}
		}
	}
	writeProxyDiagnostics(w.Header(), route.name(), target, rules)
	client := h.proxyClient(req, rules)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		writeProxyFetchError(w, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized && isHTMLContentType(resp.Header.Get("Content-Type")) {
		writeProxyUnauthorized(w, target, matched)
		return
	}
	h.writeReverseProxyResponse(w, r, resp, route, rules)
}

func rewriteProxyRequestOrigin(r, req *http.Request, target *url.URL) {
	if r.Header.Get("Origin") != "" {
		req.Header.Set("Origin", proxyURLOrigin(target))
	}
	if r.Referer() != "" {
		req.Header.Set("Referer", proxyURLOrigin(target)+"/")
	}
}

func (h *Handler) writeReverseProxyResponse(w http.ResponseWriter, r *http.Request, resp *http.Response, route reverseProxyRoute, rules map[string]map[string]string) {
	out := w.Header()
	copyProxyResponseHeaders(out, resp.Header)
	out.Set("Cache-Control", "no-store")
	target := resp.Request.URL
	browserOrigin, endpoint := proxySelfURLs(r, h.basePath)
	browserURL := func(upstream *url.URL) string {
		if !route.isolated() {
			return browserOrigin + h.basePath + proxySitePath(upstream)
		}
		if !route.isCrossHost() && proxySameOrigin(upstream, target) {
			return browserOrigin + upstream.RequestURI()
		}
		if route.isCrossHost() && proxyHeadersForHost(rules, upstream.Hostname()) != nil {
			return browserOrigin + "/__bright_proxy?url=" + url.QueryEscape(upstream.String())
		}
		clean := *upstream
		clean.Fragment = ""
		return clean.String()
	}
	if raw := out.Get("Location"); raw != "" {
		out.Del("Location")
		if resolved, err := target.Parse(raw); err == nil && checkProxyURL(resolved) == nil {
			out.Set("Location", proxyURLWithFragment(browserURL(resolved), resolved))
		}
	}
	if route.isolated() {
		for _, cookie := range resp.Cookies() {
			cookie.Name = route.scope() + cookie.Name
			cookie.Domain, cookie.Secure = "", false
			if cookie.SameSite == http.SameSiteNoneMode {
				cookie.SameSite = http.SameSiteDefaultMode
			}
			out.Add("Set-Cookie", cookie.String())
		}
	}
	isHTML := isHTMLContentType(resp.Header.Get("Content-Type"))
	if !route.isolated() && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/css") {
		writeTransformedProxyBody(w, r, resp, func(body []byte) []byte {
			return []byte(rewriteProxyCSS(string(body), func(value string) string {
				if ref, err := target.Parse(value); value != "" && !strings.HasPrefix(value, "#") &&
					err == nil && checkProxyURL(ref) == nil && proxySameOrigin(target, ref) {
					return proxyURLWithFragment(browserURL(ref), ref)
				}
				return value
			}))
		})
		return
	}
	if !isHTML {
		streamProxyBody(w, r, resp)
		return
	}

	shim := proxyNavigationShim(route.name(), target, browserOrigin, h.basePath)
	bootstrap := ""
	if route.isolated() {
		bootstrap = proxyCookieBootstrap(route.scope())
	} else {
		bootstrap = proxyFetchBootstrap(target, browserOrigin, endpoint+"/site", route.name(), rules)
	}
	for _, policy := range resp.Header.Values("Content-Security-Policy") {
		for one := range strings.SplitSeq(policy, ",") {
			out.Add("Content-Security-Policy", reverseProxyCSP(one, target, browserOrigin, r.TLS == nil, shim, bootstrap))
		}
	}
	writeTransformedProxyBody(w, r, resp, func(body []byte) []byte {
		rewrite := func(raw string) string {
			if route.isolated() && !strings.HasPrefix(raw, "//") {
				if ref, err := url.Parse(raw); err != nil || !ref.IsAbs() {
					return raw
				}
			}
			resolved, err := target.Parse(raw)
			if raw == "" || strings.HasPrefix(raw, "#") || err != nil || checkProxyURL(resolved) != nil || !proxySameOrigin(resolved, target) {
				return raw
			}
			return proxyURLWithFragment(browserURL(resolved), resolved)
		}
		return transformProxyHTML(body, proxyHTMLTransform{
			script: bootstrap, afterScript: shim, rewrite: rewrite, stripMetaCSP: true,
			rewriteText: func(value string) string {
				return strings.ReplaceAll(value, proxyURLOrigin(target)+"/", browserURL(proxyOriginRoot(target)))
			},
		})
	})
}

func reverseProxyCSP(policy string, target *url.URL, browserOrigin string, insecure bool, scripts ...string) string {
	policy = rewriteCSP(policy, target, insecure, browserOrigin, browserOrigin)
	var directives [][]string
	for directive := range strings.SplitSeq(policy, ";") {
		fields := strings.Fields(directive)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "connect-src", "form-action", "worker-src", "font-src", "media-src", "manifest-src":
			fields = appendUnique(fields, browserOrigin)
		case "default-src":
			fields = appendUnique(fields, browserOrigin)
		}
		if fields[0] == "script-src" || fields[0] == "script-src-elem" {
			for _, script := range scripts {
				if script != "" && (!slices.Contains(fields, "'unsafe-inline'") || slices.ContainsFunc(fields, isStrictProxyScriptSource)) {
					fields = appendUnique(fields, proxyScriptHash(script))
				}
			}
		}
		directives = append(directives, fields)
	}
	out := make([]string, len(directives))
	for i, fields := range directives {
		out[i] = strings.Join(fields, " ")
	}
	return strings.Join(out, "; ")
}

func proxyURLWithFragment(raw string, target *url.URL) string {
	if target.Fragment != "" {
		return raw + "#" + target.EscapedFragment()
	}
	return raw
}

func proxyOriginRoot(target *url.URL) *url.URL {
	return &url.URL{Scheme: target.Scheme, Host: target.Host, Path: "/"}
}

func proxyURLOrigin(target *url.URL) string { return target.Scheme + "://" + target.Host }

func proxySameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && proxyPort(a) == proxyPort(b)
}

func proxyPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

func proxyIsCurrentServer(r *http.Request, target *url.URL) bool {
	browser, err := url.Parse("http://" + r.Host)
	if err == nil && strings.EqualFold(browser.Hostname(), target.Hostname()) &&
		(browser.Port() == proxyPort(target) || browser.Port() == "" && proxyPort(target) == proxyRequestDefaultPort(r)) {
		return true
	}
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if local == nil {
		return false
	}
	host, port, err := net.SplitHostPort(local.String())
	return err == nil && port == proxyPort(target) && (proxyLoopbackHost(target.Hostname()) || host == target.Hostname())
}

func proxyRequestDefaultPort(r *http.Request) string {
	if r.TLS != nil {
		return "443"
	}
	return "80"
}

func proxyReservedPath(raw string) bool {
	clean := strings.ToLower(path.Clean("/" + raw))
	for _, prefix := range []string{"/mcp", "/md", "/files"} {
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			return true
		}
	}
	return false
}
