package domain

import (
	"sort"
	"strings"
)

const (
	ScoreExactID        = 1000
	ScoreExactLabel     = 900
	ScoreLabelPrefix    = 700
	ScoreLabelWord      = 600
	ScoreLabelSubstring = 500
	ScoreLabelFuzzy     = 300
	ScoreFieldSubstring = 150
	ScoreFieldFuzzy     = 50
)

// FuzzySubseq scores tighter subsequences higher, ignoring case.
func FuzzySubseq(haystack, needle string) (int, bool) {
	want := []rune(strings.ToLower(needle))
	if len(want) == 0 {
		return 99, true
	}
	matched, gaps := 0, 0
	for _, ch := range strings.ToLower(haystack) {
		if ch == want[matched] {
			matched++
			if matched == len(want) {
				return max(0, 99-gaps), true
			}
		} else if matched > 0 {
			gaps++
		}
	}
	return 0, false
}

func MatchRecord(rec Record, labelProp, query string) (int, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 1, true
	}
	if strings.EqualFold(rec.ID, strings.TrimPrefix(q, strings.ToLower(rec.Kind)+":")) {
		return ScoreExactID, true
	}
	label := strings.ToLower(rec.Label(labelProp))
	if strings.EqualFold(label, q) {
		return ScoreExactLabel, true
	}
	if strings.HasPrefix(label, q) {
		return ScoreLabelPrefix + max(0, 50-len(label)+len(q)), true
	}
	if strings.Contains(label, q) {
		for _, sep := range " -_/·." {
			if strings.Contains(label, string(sep)+q) {
				return ScoreLabelWord, true
			}
		}
		return ScoreLabelSubstring, true
	}
	if bonus, ok := FuzzySubseq(label, q); ok {
		return ScoreLabelFuzzy + bonus, true
	}
	fields := rec.SearchText(labelProp)
	if strings.Contains(fields, q) {
		return ScoreFieldSubstring, true
	}
	if bonus, ok := FuzzySubseq(fields, q); ok {
		return ScoreFieldFuzzy + bonus/2, true
	}
	return 0, false
}

// IDMatches are the records that an ID means: the one that has it, else those whose label is
// exactly this text, else those whose ID begins with it. Nothing that is only similar counts.
func IDMatches(records []Record, labelProp, query string) []Record {
	var labelled, begun []Record
	for _, rec := range records {
		score, _ := MatchRecord(rec, labelProp, query)
		id := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(query)), strings.ToLower(rec.Kind)+":")
		switch {
		case score == ScoreExactID:
			return []Record{rec}
		case score == ScoreExactLabel:
			labelled = append(labelled, rec)
		case strings.HasPrefix(strings.ToLower(rec.ID), id):
			begun = append(begun, rec)
		}
	}
	if len(labelled) > 0 {
		return labelled
	}
	return begun
}

// ReferenceMatches returns the winning record or the competing candidates
// when a reference cannot be uniquely resolved.
func ReferenceMatches(records []Record, labelProp, query string) []Record {
	var matches []Record
	scores := make(map[Ref]int)
	for _, rec := range records {
		if score, ok := MatchRecord(rec, labelProp, query); ok {
			scores[rec.Ref()] = score
			matches = append(matches, rec)
		}
	}
	if len(matches) < 2 {
		return matches
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if d := scores[a.Ref()] - scores[b.Ref()]; d != 0 {
			return d > 0
		}
		if d := len(a.Label(labelProp)) - len(b.Label(labelProp)); d != 0 {
			return d < 0
		}
		return a.ID < b.ID
	})
	top, second := scores[matches[0].Ref()], scores[matches[1].Ref()]
	if top >= ScoreExactLabel {
		for i, m := range matches {
			if scores[m.Ref()] != top {
				return matches[:i]
			}
		}
	} else if top-second >= 200 {
		return matches[:1]
	}
	return matches[:min(5, len(matches))]
}
