package domain

import (
	"regexp"
	"strings"
)

// FixedNumbersUntil is the last release whose notes name a page by its fixed number: g 4 in
// them is Tasks. Later notes say {page:tasks} instead.
const FixedNumbersUntil = "v0.3.117"

var (
	pageWord   = regexp.MustCompile(`\{page:([a-z_]+)\}`)
	fixedKey   = regexp.MustCompile(`\bg ([1-9])\b`)
	fixedTitle = regexp.MustCompile(`\[([1-9])\] `)
)

// PageWords puts the keys that open a page now into a note: for {page:tasks}, and for g 4 in a
// note from the time of the fixed numbers. way gives the keys for a page.
func PageWords(text string, fixed bool, way func(id string) string) string {
	text = pageWord.ReplaceAllStringFunc(text, func(s string) string { return way(pageWord.FindStringSubmatch(s)[1]) })
	if !fixed {
		return text
	}
	page := func(n string) string {
		for _, p := range MainPages() {
			if p.Key == n {
				return way(p.ID)
			}
		}
		return ""
	}
	text = fixedKey.ReplaceAllStringFunc(text, func(s string) string { return page(strings.TrimPrefix(s, "g ")) })
	return fixedTitle.ReplaceAllStringFunc(text, func(s string) string {
		n, ok := strings.CutPrefix(page(s[1:2]), "g ")
		if !ok || len(n) != 1 || n < "1" || n > "9" {
			return ""
		}
		return "[" + n + "] "
	})
}

// PageSteps does the same for the steps of a note. The search for a page is two keys to press
// and a name to type.
func PageSteps(steps []ChangeStep, fixed bool, way func(id string) string) []ChangeStep {
	for i, s := range steps {
		key := PageWords(s.Key, fixed, way)
		if name, ok := strings.CutPrefix(key, "g j "); ok && key != s.Key {
			key, s.Does = "g j", "type "+name+", then enter: "+s.Does
		}
		steps[i].Key, steps[i].Does = key, PageWords(s.Does, fixed, way)
	}
	return steps
}
