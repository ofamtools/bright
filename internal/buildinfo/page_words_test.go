package buildinfo

import (
	"regexp"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// The owner can move the pages, so a new note names a page and not its number.
func TestNewNotesNamePagesNotNumbers(t *testing.T) {
	number := regexp.MustCompile(`\bg [1-9]\b`)
	for _, e := range Changelog() {
		if !Newer(e.Version, domain.FixedNumbersUntil) {
			continue
		}
		for _, d := range e.Details {
			texts := []string{d.Where, d.Look, d.Expect}
			for _, s := range d.Steps {
				texts = append(texts, s.Key, s.Does)
			}
			for _, text := range texts {
				if number.MatchString(text) {
					t.Errorf("%s: write {page:tasks} for the keys that open Tasks, not a number: %q", e.Version, text)
				}
			}
		}
	}
}
