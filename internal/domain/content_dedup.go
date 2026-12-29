package domain

import "ofam.dev/mabuchii/internal/dedup"

type IgnoreMatcher = dedup.IgnoreMatcher

var ComputeContentHash = dedup.ComputeContentHash

func NewIgnoreMatcher(rules []Record) *IgnoreMatcher {
	return dedup.NewIgnoreMatcher(dedup.RulesFrom(len(rules), func(i int) (string, map[string]any) { return rules[i].ID, rules[i].Props }))
}
