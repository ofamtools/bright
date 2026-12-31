package domain

import "ofam.dev/o-hostkit/dedup"

type IgnoreMatcher = dedup.IgnoreMatcher

var ComputeContentHash = dedup.ComputeContentHash

func NewIgnoreMatcher(rules []Record) *IgnoreMatcher {
	return dedup.NewIgnoreMatcher(dedup.RulesFrom(len(rules), func(i int) (string, map[string]any) { return rules[i].ID, rules[i].Props }))
}
