package domain

import (
	"regexp"
	"sync"
)

const regexCacheMaxEntries = 64

var compiledRegexCache struct {
	mu    sync.RWMutex
	items map[string]*regexp.Regexp
	order []string
}

// CompileRegex compiles a dynamic user-supplied regular expression and caches
// valid patterns in a small bounded FIFO table so hot highlight/filter paths
// do not recompile identical expressions per row.
func CompileRegex(pattern string) (*regexp.Regexp, error) {
	compiledRegexCache.mu.RLock()
	if re, ok := compiledRegexCache.items[pattern]; ok {
		compiledRegexCache.mu.RUnlock()
		return re, nil
	}
	compiledRegexCache.mu.RUnlock()

	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}

	compiledRegexCache.mu.Lock()
	if compiledRegexCache.items == nil {
		compiledRegexCache.items = make(map[string]*regexp.Regexp, regexCacheMaxEntries)
	}
	if _, exists := compiledRegexCache.items[pattern]; !exists {
		if len(compiledRegexCache.order) >= regexCacheMaxEntries {
			evict := compiledRegexCache.order[0]
			compiledRegexCache.order = compiledRegexCache.order[1:]
			delete(compiledRegexCache.items, evict)
		}
		compiledRegexCache.items[pattern] = re
		compiledRegexCache.order = append(compiledRegexCache.order, pattern)
	}
	compiledRegexCache.mu.Unlock()
	return re, nil
}
