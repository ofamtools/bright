package mdweb

import (
	"cmp"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

const proxyHeadersFilename = "proxy_headers.json"

func resolveProxyHeadersPath(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if dir := os.Getenv("BRIGHT_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, proxyHeadersFilename)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "bright", proxyHeadersFilename)
}

type proxyHeadersCache struct {
	mu    sync.Mutex
	info  os.FileInfo
	rules map[string]map[string]string
}

func (h *Handler) activeProxyHeaders() map[string]map[string]string {
	if h.cfg.ProxyHeaders != nil {
		return h.cfg.ProxyHeaders
	}
	return h.proxyHeaders.load(h.cfg.ProxyHeadersPath)
}

func (c *proxyHeadersCache) load(path string) map[string]map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		c.info, c.rules = nil, nil
		return nil
	}
	if c.info != nil && c.info.ModTime().Equal(info.ModTime()) && c.info.Size() == info.Size() {
		return c.rules
	}
	data, err := os.ReadFile(path)
	if err != nil {
		c.info, c.rules = nil, nil
		return nil
	}
	var rules map[string]map[string]string
	if err := json.Unmarshal(data, &rules); err != nil {
		rules = nil
	}
	// Replace the map so in-flight requests keep their current rules.
	c.info, c.rules = info, rules
	return rules
}

// proxyHeadersForHost merges matching rules from broadest to most specific.
func proxyHeadersForHost(rules map[string]map[string]string, host string) http.Header {
	host = strings.ToLower(host)
	type match struct {
		pattern     string
		specificity int
	}
	var matches []match
	for pattern := range rules {
		if rank := proxyHeaderPatternSpecificity(strings.ToLower(pattern), host); rank > 0 {
			matches = append(matches, match{pattern, rank})
		}
	}
	if len(matches) == 0 {
		return nil
	}
	slices.SortFunc(matches, func(a, b match) int {
		return cmp.Or(cmp.Compare(a.specificity, b.specificity), strings.Compare(a.pattern, b.pattern))
	})
	headers := make(http.Header)
	for _, match := range matches {
		entries := rules[match.pattern]
		for _, name := range slices.Sorted(maps.Keys(entries)) {
			headers.Set(name, entries[name])
		}
	}
	return headers
}

func proxyHeaderPatternSpecificity(pattern, host string) int {
	if pattern == host {
		return len(host)
	}
	suffix, wildcard := strings.CutPrefix(pattern, "*")
	if wildcard && strings.HasPrefix(suffix, ".") && len(suffix) > 1 && len(host) > len(suffix) && strings.HasSuffix(host, suffix) {
		return len(suffix)
	}
	return 0
}
