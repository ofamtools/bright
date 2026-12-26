package mdweb

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var frozenProxyCSP = "script-src " + proxyShimHash + "; object-src 'none'; frame-src 'none'; worker-src 'none'"

type proxyHTMLTransform struct {
	script, afterScript  string
	base                 string
	rewrite, rewriteText func(string) string
	freeze, stripMetaCSP bool
}

var (
	proxyHTMLToken = regexp.MustCompile(`(?is)<!--.*?(?:--!?>|$)|<![^>]*>|</?([a-z][a-z0-9:_-]*)(?:[^"'<>]|"[^"]*"|'[^']*')*>`)
	proxyHTMLAttr  = regexp.MustCompile(`(?is)\s+([^\s/=>]+)(?:\s*=\s*("[^"]*"|'[^']*'|[^\s>]+))?`)
	proxyCSSURL    = regexp.MustCompile(`(?is)\burl\(\s*(?:"([^"]*)"|'([^']*)'|([^\s)'"]+))\s*\)`)
	proxyCSSImport = regexp.MustCompile(`(?is)(@import\s+)(?:"([^"]*)"|'([^']*)')`)
	proxyRawEnd    = map[string]*regexp.Regexp{
		"script":   regexp.MustCompile(`(?i)</script[\s/>][^>]*>|</script>`),
		"style":    regexp.MustCompile(`(?i)</style[\s/>][^>]*>|</style>`),
		"title":    regexp.MustCompile(`(?i)</title[\s/>][^>]*>|</title>`),
		"textarea": regexp.MustCompile(`(?i)</textarea[\s/>][^>]*>|</textarea>`),
		"xmp":      regexp.MustCompile(`(?i)</xmp[\s/>][^>]*>|</xmp>`),
		"iframe":   regexp.MustCompile(`(?i)</iframe[\s/>][^>]*>|</iframe>`),
	}
)

// transformProxyHTML preserves upstream markup and skips raw-text contents when
// finding tags. The frozen response also uses a hash-only CSP for script execution.
func transformProxyHTML(body []byte, options proxyHTMLTransform) []byte {
	var out bytes.Buffer
	inject := proxyScriptElement(options.script)
	if options.base != "" {
		inject += `<base href="` + html.EscapeString(options.base) + `">`
	}
	inject += proxyScriptElement(options.afterScript)
	fallback, insertion, hasHead := 0, 0, false
	for len(body) > 0 {
		at := proxyHTMLToken.FindSubmatchIndex(body)
		if at == nil {
			out.Write(body)
			break
		}
		out.Write(body[:at[0]])
		tag := string(body[at[0]:at[1]])
		if at[2] < 0 {
			out.WriteString(tag)
			if strings.HasPrefix(strings.ToLower(tag), "<!doctype") {
				fallback = out.Len()
			}
			body = body[at[1]:]
			continue
		}
		name := strings.ToLower(string(body[at[2]:at[3]]))
		body = body[at[1]:]
		if strings.HasPrefix(tag, "</") {
			out.WriteString(tag)
			continue
		}
		raw, closeTag := []byte(nil), []byte(nil)
		if end := proxyRawEnd[name]; end != nil {
			if at := end.FindIndex(body); at != nil {
				raw, closeTag, body = body[:at[0]], body[at[0]:at[1]], body[at[1]:]
			} else {
				raw, body = body, nil
			}
		}
		if options.freeze && name == "script" || name == "meta" && proxyStripMeta(tag, options) {
			continue
		}
		if options.rewrite != nil {
			tag = rewriteProxyTag(tag, options.rewrite, options.freeze, name)
			if name == "style" {
				raw = []byte(rewriteProxyCSS(string(raw), options.rewrite))
			}
		}
		if options.rewriteText != nil && name == "script" {
			raw = []byte(options.rewriteText(string(raw)))
		}
		out.WriteString(tag)
		out.Write(raw)
		out.Write(closeTag)
		if name == "head" && !hasHead {
			insertion, hasHead = out.Len(), true
		}
		if name == "html" {
			fallback = out.Len()
		}
	}
	if !hasHead {
		insertion = fallback
		inject = "<head>" + inject + "</head>"
	}
	result := out.Bytes()
	return bytes.Join([][]byte{result[:insertion], []byte(inject), result[insertion:]}, nil)
}

func proxyScriptElement(script string) string {
	if script == "" {
		return ""
	}
	return "<script>" + script + "</script>"
}

func proxyStripMeta(tag string, options proxyHTMLTransform) bool {
	for _, match := range proxyHTMLAttr.FindAllStringSubmatch(tag, -1) {
		if strings.EqualFold(match[1], "http-equiv") {
			value := proxyAttrValue(match[2])
			return options.stripMetaCSP && strings.EqualFold(value, "Content-Security-Policy") || options.freeze && strings.EqualFold(value, "refresh")
		}
	}
	return false
}

func proxyAttrValue(raw string) string {
	return strings.TrimSpace(html.UnescapeString(strings.Trim(raw, `"'`)))
}

func rewriteProxyTag(tag string, rewrite func(string) string, freeze bool, name string) string {
	changedURL := false
	out := proxyHTMLAttr.ReplaceAllStringFunc(tag, func(attr string) string {
		match := proxyHTMLAttr.FindStringSubmatch(attr)
		key, raw := strings.ToLower(match[1]), proxyAttrValue(match[2])
		var value string
		switch key {
		case "style":
			value = rewriteProxyCSS(raw, rewrite)
		case "srcset", "imagesrcset":
			value = rewriteProxySrcset(raw, rewrite)
		case "src", "href", "action", "poster", "formaction", "xlink:href":
			if freeze && (key == "href" && name == "a" || name == "base") {
				return attr
			}
			value = rewrite(raw)
		default:
			return attr
		}
		if value == raw {
			return attr
		}
		changedURL = changedURL || key == "src" || key == "href"
		return " " + match[1] + `="` + html.EscapeString(value) + `"`
	})
	if changedURL {
		out = proxyIntegrityRE.ReplaceAllString(out, "")
	}
	return out
}

func rewriteProxySrcset(raw string, rewrite func(string) string) string {
	// A srcset URL is collected up to whitespace, with trailing commas
	// separating candidates that have no descriptors. Data URLs may contain commas.
	var out strings.Builder
	for len(raw) > 0 {
		prefix := strings.TrimLeft(raw, " ,\t\r\n\f")
		out.WriteString(raw[:len(raw)-len(prefix)])
		raw = prefix
		at := strings.IndexAny(raw, " \t\r\n\f")
		if at == -1 {
			out.WriteString(rewrite(strings.TrimRight(raw, ",")))
			out.WriteString(raw[len(strings.TrimRight(raw, ",")):])
			break
		}
		token := raw[:at]
		source := strings.TrimRight(token, ",")
		out.WriteString(rewrite(source))
		out.WriteString(token[len(source):])
		raw = raw[at:]
		if source == token {
			descriptor, rest, more := strings.Cut(raw, ",")
			out.WriteString(descriptor)
			if more {
				out.WriteByte(',')
			}
			raw = rest
		}
	}
	return out.String()
}

func rewriteProxyCSS(css string, rewrite func(string) string) string {
	quote := func(value string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\a `, "\r", `\d `).Replace(value) + `"`
	}
	css = proxyCSSURL.ReplaceAllStringFunc(css, func(token string) string {
		match := proxyCSSURL.FindStringSubmatch(token)
		raw := match[1] + match[2] + match[3]
		if value := rewrite(raw); value != raw {
			return "url(" + quote(value) + ")"
		}
		return token
	})
	return proxyCSSImport.ReplaceAllStringFunc(css, func(token string) string {
		match := proxyCSSImport.FindStringSubmatch(token)
		raw := match[2] + match[3]
		if value := rewrite(raw); value != raw {
			return match[1] + quote(value)
		}
		return token
	})
}

func proxyMatchedAssetURL(base *url.URL, endpoint string, rules map[string]map[string]string) func(string) string {
	return func(raw string) string {
		if raw == "" || strings.HasPrefix(raw, "#") {
			return raw
		}
		target, err := base.Parse(raw)
		if err != nil || checkProxyURL(target) != nil || proxyHeadersForHost(rules, target.Hostname()) == nil {
			return raw
		}
		return endpoint + "?url=" + url.QueryEscape(target.String())
	}
}

func freezeProxyHTML(body []byte, final *url.URL, endpoint string, rules map[string]map[string]string) []byte {
	base := final
	if at := proxyBaseTagRE.FindSubmatchIndex(body); at != nil {
		if ref, err := parseProxyHTMLRef(body[at[2]:at[3]]); err == nil {
			base = final.ResolveReference(ref)
		}
	}
	return transformProxyHTML(body, proxyHTMLTransform{
		base: base.String(), afterScript: string(ProxyShimJS), freeze: true, stripMetaCSP: true,
		rewrite: proxyMatchedAssetURL(base, endpoint, rules),
	})
}

func proxyNavigationShim(strategy string, target *url.URL, browserOrigin, basePath string) string {
	navigation := "location.assign(to.href + hash);"
	if strategy == "site" {
		navigation = "location.assign(rewriteSiteLink(to) + hash);"
		config, _ := json.Marshal([]string{proxyURLOrigin(target), browserOrigin + basePath + proxySitePath(proxyOriginRoot(target))})
		navigation = `const [upstream, endpoint] = ` + string(config) + `;
    const rewriteSiteLink = (url) => url.origin === upstream ? endpoint + url.pathname.slice(1) + url.search : url.href;
    ` + navigation
	}
	return strings.Replace(string(ProxyShimJS),
		"location.assign(location.protocol + '//' + location.host + location.pathname + '?url=' + encodeURIComponent(to.href) + hash);",
		navigation, 1)
}

func proxyCookieBootstrap(scope string) string {
	name, _ := json.Marshal(scope)
	return `(() => {
const prefix = ` + string(name) + `;
const cookie = Object.getOwnPropertyDescriptor(Document.prototype, 'cookie');
if (!cookie?.get || !cookie.set) return;
try {
  Object.defineProperty(document, 'cookie', {
    configurable: true,
    get() {
      return cookie.get.call(document).split(';').map(part => part.trim())
        .filter(part => part.startsWith(prefix)).map(part => part.slice(prefix.length)).join('; ');
    },
    set(value) {
      const [pair, ...attributes] = String(value).split(';');
      if (!pair.includes('=')) return;
      const scoped = attributes.filter(part => !/^\s*(domain\s*=|secure\s*(=|$)|samesite\s*=\s*none\s*$)/i.test(part));
      cookie.set.call(document, [prefix + pair.trimStart(), ...scoped].join(';'));
    }
  });
} catch (_) {}
})();`
}

func proxyScriptConfig(target *url.URL, browserOrigin, endpoint, strategy string, rules map[string]map[string]string) string {
	patterns := make([]string, 0, len(rules))
	for host := range rules {
		patterns = append(patterns, strings.ToLower(host))
	}
	slices.Sort(patterns)
	data, _ := json.Marshal(struct {
		Target, Origin, Endpoint, Strategy string
		Hosts                              []string
	}{target.String(), browserOrigin, endpoint, strategy, patterns})
	return string(data)
}

const proxyJSMatchHost = `
const matched = (host) => config.Hosts.some(pattern => pattern === host ||
  (pattern.startsWith('*.') && host.length > pattern.length - 1 && host.endsWith(pattern.slice(1))));
`

func proxyFetchBootstrap(target *url.URL, browserOrigin, endpoint, strategy string, rules map[string]map[string]string) string {
	return `(() => {
const config = ` + proxyScriptConfig(target, browserOrigin, endpoint, strategy, rules) + `;
` + proxyJSMatchHost + `
const upstream = new URL(config.Target);
const rewrite = (input) => {
  try {
    let url = new URL(input, config.Strategy === 'shim' ? (document.querySelector('base[href]')?.href || upstream.href) : upstream.href);
    if (!/^https?:$/.test(url.protocol)) return input;
    if (url.origin === config.Origin) {
      if (url.href.startsWith(config.Endpoint + '?') || url.href.startsWith(config.Endpoint + '/')) return input;
      url = new URL(upstream.origin + url.pathname + url.search + url.hash);
    }
    if (url.origin !== upstream.origin && !matched(url.hostname)) return input;
    if (config.Strategy === 'site') {
      return config.Endpoint + '/' + url.protocol.slice(0, -1) + '/' + encodeURIComponent(url.host) + url.pathname + url.search;
    }
    return config.Endpoint + '?url=' + encodeURIComponent(url.href);
  } catch (_) { return input; }
};
const fetch = window.fetch;
window.fetch = function(input, init) {
  const original = input instanceof Request ? input.url : String(input);
  const rewritten = rewrite(original);
  if (rewritten === original) return fetch.call(this, input, init);
  if (input instanceof Request) {
    const request = new Request(input, init);
    init = {method: request.method, headers: request.headers, signal: request.signal,
      mode: 'cors', credentials: 'omit', redirect: request.redirect};
    // Chromium requires HTTP/2 for a streaming upload. Materialize the
    // Request's body so it can also be sent to the local HTTP/1 listener.
    if (request.body) return request.arrayBuffer().then(body => fetch.call(this, rewritten, {...init, body}));
  } else {
    init = Object.assign({}, init, {mode: 'cors', credentials: 'omit'});
  }
  return fetch.call(this, rewritten, init);
};
const open = XMLHttpRequest.prototype.open;
XMLHttpRequest.prototype.open = function(method, url, ...rest) {
  return open.call(this, method, rewrite(String(url)), ...rest);
};
const beacon = navigator.sendBeacon;
if (beacon) navigator.sendBeacon = function(url, data) {
  return beacon.call(this, rewrite(String(url)), data);
};
})();`
}

const proxySWBootstrap = `(() => {
const status = document.querySelector('p');
const target = new URL(document.querySelector('a').href);
const go = () => location.replace(target.href);
if (!navigator.serviceWorker) {
  status.textContent = 'Service workers require a secure browser origin.';
  return;
}
(async () => {
  await navigator.serviceWorker.register('/__bright_sw.js', {scope: '/'});
  await navigator.serviceWorker.ready;
  await new Promise(resolve => {
    if (navigator.serviceWorker.controller) resolve();
    else navigator.serviceWorker.addEventListener('controllerchange', resolve, {once:true});
  });
  go();
})().catch(() => { status.textContent = 'Service worker registration failed.'; });
})();`

func (h *Handler) handleProxyServiceWorker(w http.ResponseWriter, r *http.Request, origin proxyOriginRegistration, scope string) bool {
	switch r.URL.Path {
	case "/__bright_sw_boot":
		if !proxyAllowMethod(w, r, "GET, HEAD") {
			return true
		}
		target := r.URL.Query().Get("target")
		ref, err := url.Parse(target)
		if err != nil || !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") ||
			strings.ContainsAny(target, "\\\r\n\t") || ref.Host != "" || ref.IsAbs() || proxyReservedPath(ref.Path) {
			http.Error(w, "invalid service worker target path", http.StatusBadRequest)
			return true
		}
		browser, _ := proxySelfURLs(r, h.basePath)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src "+proxyScriptHash(proxySWBootstrap)+"; worker-src 'self'; base-uri 'none'")
		writeProxyHTML(w, http.StatusOK, `<!doctype html><meta charset=utf-8><title>Proxy service worker</title><main><p>Starting the proxy service worker.</p><a href="`+
			html.EscapeString(browser+ref.RequestURI())+`">Continue to the page</a></main>`+proxyScriptElement(proxySWBootstrap))
	case "/__bright_sw.js":
		if !proxyAllowMethod(w, r, "GET, HEAD") {
			return true
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Service-Worker-Allowed", "/")
		w.Header().Set("Cache-Control", "no-store")
		browser, _ := proxySelfURLs(r, h.basePath)
		_, _ = w.Write([]byte(proxyServiceWorkerJS(proxyScriptConfig(origin.upstream, browser, "/__bright_proxy", "sw", h.activeProxyHeaders()))))
	case "/__bright_proxy":
		if r.Header.Get("Service-Worker") != "" {
			http.Error(w, "service workers are not proxied", http.StatusForbidden)
			return true
		}
		target, err := parseProxyTarget(r.URL.Query().Get("url"))
		if err != nil {
			http.Error(w, "invalid service worker proxy target", http.StatusBadRequest)
			return true
		}
		sum := proxyCrossHostScope(scope, target)
		h.serveReverseProxy(w, r, target, reverseProxyRoute{strategy: "sw", cookieScope: sum, crossHost: true})
	default:
		return false
	}
	return true
}

func proxyCrossHostScope(scope string, target *url.URL) string {
	// Delimit the base and cross-host namespaces, including for upstream cookies
	// named like one of these prefixes.
	sum := sha256.Sum256([]byte(proxyURLOrigin(target)))
	return "cross_" + scope + hex.EncodeToString(sum[:8]) + "_"
}

func proxyServiceWorkerJS(config string) string {
	return `const config = ` + config + `;` + proxyJSMatchHost + `
self.addEventListener('install', event => event.waitUntil(self.skipWaiting()));
self.addEventListener('activate', event => event.waitUntil(self.clients.claim()));
self.addEventListener('fetch', event => {
  const request = event.request;
  const url = new URL(request.url);
  if (!/^https?:$/.test(url.protocol) || url.origin === self.location.origin || !matched(url.hostname)) return;
  const endpoint = config.Endpoint + '?url=' + encodeURIComponent(url.href);
  event.respondWith((async () => {
    const options = {method: request.method, headers: request.headers, redirect: request.redirect};
    if (request.method !== 'GET' && request.method !== 'HEAD') options.body = await request.arrayBuffer();
    return fetch(endpoint, options);
  })());
});`
}

func (h *Handler) writeProxyResponse(w http.ResponseWriter, r *http.Request, resp *http.Response, rules map[string]map[string]string, strategy string) {
	final := resp.Request.URL
	proxyOrigin, endpoint := proxySelfURLs(r, h.basePath)
	isHTML := isHTMLContentType(resp.Header.Get("Content-Type"))
	matched := proxyHeadersForHost(rules, final.Hostname()) != nil
	if resp.StatusCode == http.StatusUnauthorized && isHTML {
		writeProxyUnauthorized(w, final, matched)
		return
	}
	if strategy != "classic" {
		endpoint += "/" + strategy
	}
	out := w.Header()
	if strategy == "classic" {
		assetEndpoint := ""
		if matched && isHTML {
			assetEndpoint = endpoint
		}
		out.Del("Content-Security-Policy")
		writeProxyResponseHeaders(out, resp, r.TLS == nil, proxyOrigin, assetEndpoint)
		out.Add("Content-Security-Policy", proxySandboxCSP)
	} else {
		copyProxyResponseHeaders(out, resp.Header)
	}
	if !isHTML || strategy == "shim" {
		out.Set("Access-Control-Allow-Origin", "*")
	}
	if matched {
		out.Set("Cache-Control", "no-store")
	}
	encoding := resp.Header.Get("Content-Encoding")
	switch {
	case isHTML && strategy == "static":
		out.Add("Content-Security-Policy", frozenProxyCSP)
		writeTransformedProxyBody(w, r, resp, func(body []byte) []byte {
			return freezeProxyHTML(body, final, endpoint, rules)
		})
	case isHTML && strategy == "shim":
		writeTransformedProxyBody(w, r, resp, func(body []byte) []byte {
			body = rewriteProxiedHTML(body, final, r.TLS == nil, proxyOrigin, endpoint, rules)
			bootstrap := proxyFetchBootstrap(final, proxyOrigin, endpoint, strategy, rules)
			return transformProxyHTML(body, proxyHTMLTransform{script: bootstrap, stripMetaCSP: true})
		})
	case strategy == "static" && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/css"):
		writeTransformedProxyBody(w, r, resp, func(body []byte) []byte {
			return []byte(rewriteProxyCSS(string(body), proxyMatchedAssetURL(final, endpoint, rules)))
		})
	case isHTML && encoding == "":
		if !matched {
			rules = nil
		}
		writeTransformedProxyBody(w, r, resp, func(body []byte) []byte {
			return rewriteProxiedHTML(body, final, r.TLS == nil, proxyOrigin, endpoint, rules)
		})
	default:
		streamProxyBody(w, r, resp)
	}
}
