package page

import (
	"iter"

	"ofam.dev/mabuchii/internal/domain"
)

// Asks is everything that somebody asked: what agents want decided and what the owner asked.
func Asks(s Snapshot) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, kind := range []string{"decision", "question"} {
			for rec := range s.Records(kind) {
				if !yield(rec) {
					return
				}
			}
		}
	}
}

// IsAsk is true for the nouns that Asks goes through.
func IsAsk(kind string) bool { return kind == "decision" || kind == "question" }
