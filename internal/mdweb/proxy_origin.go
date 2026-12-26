package mdweb

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	proxySubdomainSuffix = ".bright-proxy.localhost"
	proxyOriginIdleTTL   = 15 * time.Minute
	proxyOriginLimit     = 16
)

type proxyOriginRegistration struct {
	upstream *url.URL
	strategy string
}

type originProxyListener struct {
	server   *http.Server
	listener net.Listener
	address  string
	timer    *time.Timer
	lastUsed time.Time
	active   int
}

type originProxyPool struct {
	mu      sync.Mutex
	entries map[string]*originProxyListener
	closed  bool
}

func (pool *originProxyPool) listen(h *Handler, bind string, origin proxyOriginRegistration) (string, error) {
	key := bind + "|" + origin.strategy + "|" + proxyURLOrigin(origin.upstream)
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.closed {
		return "", http.ErrServerClosed
	}
	if existing := pool.entries[key]; existing != nil {
		existing.lastUsed = time.Now()
		existing.timer.Reset(proxyOriginIdleTTL)
		return existing.address, nil
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(bind, "0"))
	if err != nil {
		return "", err
	}
	if pool.entries == nil {
		pool.entries = make(map[string]*originProxyListener)
	}
	if len(pool.entries) >= proxyOriginLimit {
		oldestKey := ""
		var oldest *originProxyListener
		for key, entry := range pool.entries {
			if oldest == nil || entry.active == 0 && oldest.active > 0 ||
				(entry.active == 0) == (oldest.active == 0) && entry.lastUsed.Before(oldest.lastUsed) {
				oldestKey, oldest = key, entry
			}
		}
		pool.remove(oldestKey, oldest)
	}
	entry := &originProxyListener{listener: ln, address: ln.Addr().String(), lastUsed: time.Now()}
	scope := "bright_" + rand.Text() + "_"
	entry.server = &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       time.Minute,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != entry.address {
				http.NotFound(w, r)
				return
			}
			pool.mu.Lock()
			entry.active++
			pool.mu.Unlock()
			defer func() {
				pool.mu.Lock()
				defer pool.mu.Unlock()
				entry.active--
				entry.lastUsed = time.Now()
				if pool.entries[key] == entry {
					entry.timer.Reset(proxyOriginIdleTTL)
				}
			}()
			h.serveIsolatedProxy(w, r, origin, scope)
		}),
	}
	pool.entries[key] = entry
	entry.timer = time.AfterFunc(proxyOriginIdleTTL, func() {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		if pool.entries[key] != entry {
			return
		}
		if idle := time.Since(entry.lastUsed); entry.active == 0 && idle >= proxyOriginIdleTTL {
			pool.remove(key, entry)
		} else if entry.active > 0 {
			entry.timer.Reset(proxyOriginIdleTTL)
		} else {
			entry.timer.Reset(proxyOriginIdleTTL - idle)
		}
	})
	// Register the listener before returning its address so Close also works
	// if it races a newly launched server's Serve call.
	go func() { _ = entry.server.Serve(ln) }()
	return entry.address, nil
}

func (pool *originProxyPool) remove(key string, entry *originProxyListener) {
	delete(pool.entries, key)
	entry.timer.Stop()
	_ = entry.server.Close()
	_ = entry.listener.Close()
}

func (pool *originProxyPool) Close() {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	pool.closed = true
	for key, entry := range pool.entries {
		pool.remove(key, entry)
	}
}

type subOriginRegistry struct {
	mu      sync.RWMutex
	entries map[string]proxyOriginRegistration
}

func (registry *subOriginRegistry) register(origin proxyOriginRegistration) (string, bool) {
	sum := sha256.Sum256([]byte(origin.strategy + "|" + proxyURLOrigin(origin.upstream)))
	name := "h-" + hex.EncodeToString(sum[:4]) + proxySubdomainSuffix
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.entries == nil {
		registry.entries = make(map[string]proxyOriginRegistration)
	}
	if existing, ok := registry.entries[name]; ok && (existing.strategy != origin.strategy || !proxySameOrigin(existing.upstream, origin.upstream)) {
		return "", false
	}
	registry.entries[name] = origin
	return name, true
}

func (registry *subOriginRegistry) lookup(name string) (proxyOriginRegistration, bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	origin, ok := registry.entries[name]
	return origin, ok
}

// WrapHostDispatch gives the reserved subdomains their own route surface
// before the application's path mux can process any request.
func (h *Handler) WrapHostDispatch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := proxyHostName(r.Host)
		if !strings.HasSuffix(name, proxySubdomainSuffix) {
			next.ServeHTTP(w, r)
			return
		}
		origin, ok := h.proxySubOrigins.lookup(name)
		if !ok {
			http.NotFound(w, r)
			return
		}
		sum := sha256.Sum256([]byte(name + "|" + r.Host))
		h.serveIsolatedProxy(w, r, origin, "bright_"+hex.EncodeToString(sum[:8])+"_")
	})
}

func proxyHostName(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return strings.ToLower(strings.TrimRight(strings.Trim(host, "[]"), "."))
}

func proxyLoopbackHost(host string) bool {
	host = proxyHostName(host)
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || net.ParseIP(host).IsLoopback()
}

func proxyBindHost(r *http.Request) string {
	requestIP := net.ParseIP(proxyHostName(r.Host))
	local, _ := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if requestIP != nil && !requestIP.IsLoopback() && local != nil && requestIP.Equal(local.IP) {
		return local.IP.String()
	}
	return "127.0.0.1"
}

func (h *Handler) handleProxyOrigin(w http.ResponseWriter, r *http.Request, target *url.URL, strategy string) {
	origin := proxyOriginRegistration{upstream: proxyOriginRoot(target), strategy: strategy}
	var browser string
	if strategy == "sub" || strategy == "sw" && proxyLoopbackHost(r.Host) {
		name, ok := h.proxySubOrigins.register(origin)
		if ok {
			_, port, _ := net.SplitHostPort(r.Host)
			if port != "" {
				name = net.JoinHostPort(name, port)
			}
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			browser = scheme + "://" + name
		} else if strategy == "sub" {
			http.Error(w, "proxy subdomain is already registered to another origin", http.StatusConflict)
			return
		}
	}
	if browser == "" {
		bind := proxyBindHost(r)
		address, err := h.proxyOrigins.listen(h, bind, origin)
		if err != nil && bind != "127.0.0.1" {
			address, err = h.proxyOrigins.listen(h, "127.0.0.1", origin)
		}
		if err != nil {
			http.Error(w, "proxy could not open an isolated listener", http.StatusServiceUnavailable)
			return
		}
		browser = "http://" + address
	}

	location := browser + target.RequestURI()
	if strategy == "sw" {
		location = browser + "/__bright_sw_boot?target=" + url.QueryEscape(target.RequestURI())
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("format") != "json" {
		http.Redirect(w, r, location, http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Strategy       string `json:"strategy"`
		ProxyURL       string `json:"proxyUrl"`
		IsolatedOrigin bool   `json:"isolatedOrigin"`
	}{strategy, location, true})
}

func (h *Handler) serveIsolatedProxy(w http.ResponseWriter, r *http.Request, origin proxyOriginRegistration, scope string) {
	if !h.proxyEnabled() || proxyReservedPath(r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	select {
	case <-h.done:
		http.NotFound(w, r)
		return
	default:
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Md-Proxy-Strategy", origin.strategy)
	if origin.strategy == "sw" && h.handleProxyServiceWorker(w, r, origin, scope) {
		return
	}
	if r.Header.Get("Service-Worker") != "" {
		http.Error(w, "service workers are not proxied", http.StatusForbidden)
		return
	}
	target := *origin.upstream
	target.Path, target.RawPath = r.URL.Path, r.URL.RawPath
	target.RawQuery, target.ForceQuery = r.URL.RawQuery, r.URL.ForceQuery
	h.serveReverseProxy(w, r, &target, reverseProxyRoute{strategy: origin.strategy, cookieScope: scope})
}
