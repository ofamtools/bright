package domain

import (
	"slices"
	"strings"
)

// FacetTermKind classifies one parsed clause inside a structured Facet query.
type FacetTermKind int

const (
	FacetText  FacetTermKind = iota // free-text term (or !negated exclusion)
	FacetField                      // key:val (or !key:val)
	FacetTag                        // #tag (or !#tag)
)

// FacetTerm is one parsed clause of a structured facet query.
type FacetTerm struct {
	Kind    FacetTermKind
	Key     string
	Value   string
	Values  []string // comma-separated OR alternatives for FacetField
	Negated bool
	Raw     string
}

// FacetPill is a compact, renderable chip representing one active facet clause
// (key:val, #tag, or !exclude) in a filter bar.
type FacetPill struct {
	Label   string
	Color   string
	Negated bool
}

// FacetQuery is a compiled structured query supporting key:val, #tag, !negation,
// and free-text terms combined with AND semantics.
type FacetQuery struct {
	raw   string
	terms []FacetTerm
}

// ParseFacetQuery parses raw into a structured FacetQuery supporting
// key:val, key:"quoted", key:a,b, #tag, !negation, and free-text terms.
func ParseFacetQuery(raw string) FacetQuery {
	q := FacetQuery{raw: strings.TrimSpace(raw)}
	for _, tok := range splitFacetTokens(q.raw) {
		if term, ok := parseFacetToken(tok); ok {
			q.terms = append(q.terms, term)
		}
	}
	return q
}

func (q FacetQuery) IsEmpty() bool      { return len(q.terms) == 0 }
func (q FacetQuery) Terms() []FacetTerm { return slices.Clone(q.terms) }

// HasStructured reports whether the query contains any key:val, #tag, or !negation clause.
func (q FacetQuery) HasStructured() bool {
	return slices.ContainsFunc(q.terms, func(t FacetTerm) bool { return t.Kind != FacetText || t.Negated })
}

// Pills returns visual pills for structured clauses (key:val, #tag, !exclude).
func (q FacetQuery) Pills() []FacetPill {
	var out []FacetPill
	for _, t := range q.terms {
		switch {
		case t.Negated:
			out = append(out, FacetPill{Label: t.pillLabel(), Color: "rose", Negated: true})
		case t.Kind == FacetTag:
			out = append(out, FacetPill{Label: "#" + t.Value, Color: "violet"})
		case t.Kind == FacetField:
			out = append(out, FacetPill{Label: t.Key + ":" + t.Value, Color: "cyan"})
		}
	}
	return out
}

func (t FacetTerm) pillLabel() string {
	switch t.Kind {
	case FacetTag:
		return "!#" + t.Value
	case FacetField:
		return "!" + t.Key + ":" + t.Value
	default:
		return "!" + t.Value
	}
}

func splitFacetTokens(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case ch == '"':
			inQuote = !inQuote
		case !inQuote && (ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r'):
			flush()
		default:
			cur.WriteByte(ch)
		}
	}
	flush()
	return out
}

func parseFacetToken(tok string) (FacetTerm, bool) {
	raw := strings.TrimSpace(tok)
	if raw == "" {
		return FacetTerm{}, false
	}
	neg, body := false, raw
	if strings.HasPrefix(body, "!") {
		neg, body = true, strings.TrimSpace(body[1:])
	} else if strings.HasPrefix(body, "-") && len(body) > 1 && (body[1] == '#' || strings.Contains(body[1:], ":")) {
		neg, body = true, strings.TrimSpace(body[1:])
	}
	if body == "" {
		return FacetTerm{}, false
	}
	if strings.HasPrefix(body, "#") {
		if tag := NormalizeTagName(body); tag != "" {
			return FacetTerm{Kind: FacetTag, Value: tag, Negated: neg, Raw: raw}, true
		}
		return FacetTerm{}, false
	}
	if colon := strings.IndexByte(body, ':'); colon > 0 {
		key, val := strings.TrimSpace(body[:colon]), strings.TrimSpace(body[colon+1:])
		if key != "" && val != "" && !strings.ContainsAny(key, " /\\") {
			var vals []string
			for _, part := range strings.Split(val, ",") {
				if p := strings.TrimSpace(part); p != "" {
					vals = append(vals, p)
				}
			}
			if len(vals) == 0 {
				return FacetTerm{}, false
			}
			if (strings.EqualFold(key, "tag") || strings.EqualFold(key, "tags")) && len(vals) == 1 {
				return FacetTerm{Kind: FacetTag, Value: NormalizeTagName(vals[0]), Negated: neg, Raw: raw}, true
			}
			return FacetTerm{Kind: FacetField, Key: strings.ToLower(key), Value: val, Values: vals, Negated: neg, Raw: raw}, true
		}
	}
	return FacetTerm{Kind: FacetText, Value: body, Negated: neg, Raw: raw}, true
}

// MatchRecord evaluates every clause of the facet query against rec.
func (q FacetQuery) MatchRecord(rec Record, labelProp string) (int, bool) {
	if len(q.terms) == 0 {
		return 1, true
	}
	best := 0
	for _, t := range q.terms {
		hit, sc := matchFacetTermRecord(rec, labelProp, t)
		if t.Negated {
			if hit {
				return 0, false
			}
			continue
		}
		if !hit {
			return 0, false
		}
		best = max(best, sc)
	}
	if best == 0 {
		return ScoreLabelSubstring, true
	}
	return best, true
}

func matchFacetTermRecord(rec Record, labelProp string, t FacetTerm) (bool, int) {
	switch t.Kind {
	case FacetTag:
		return recordHasTag(rec, labelProp, t.Value), ScoreLabelWord
	case FacetField:
		return recordMatchesField(rec, labelProp, t.Key, t.Values), ScoreLabelWord
	default:
		needle, label := strings.ToLower(t.Value), strings.ToLower(rec.Label(labelProp))
		switch {
		case label == needle:
			return true, ScoreExactLabel
		case strings.HasPrefix(label, needle):
			return true, ScoreLabelPrefix
		case strings.Contains(label, needle):
			return true, ScoreLabelSubstring
		case strings.Contains(strings.ToLower(rec.ID), needle):
			return true, ScoreFieldSubstring + 100
		case strings.Contains(rec.SearchText(labelProp), needle):
			return true, ScoreFieldSubstring
		}
		for _, tag := range rec.Tags() {
			if strings.Contains(strings.ToLower(tag), needle) {
				return true, ScoreFieldSubstring
			}
		}
		return false, 0
	}
}

func recordHasTag(rec Record, labelProp, want string) bool {
	wl := strings.ToLower(NormalizeTagName(want))
	if wl == "" {
		return false
	}
	return slices.ContainsFunc(rec.Tags(), func(tag string) bool { return strings.EqualFold(tag, wl) }) ||
		strings.Contains(rec.SearchText(labelProp), "#"+wl)
}

func recordMatchesField(rec Record, labelProp, key string, wants []string) bool {
	matchAny := func(hay string) bool {
		hl := strings.ToLower(strings.TrimSpace(hay))
		return hl != "" && slices.ContainsFunc(wants, func(w string) bool {
			wl := strings.ToLower(strings.TrimSpace(w))
			return wl != "" && (hl == wl || strings.Contains(hl, wl))
		})
	}
	switch key {
	case "kind", "type":
		return matchAny(rec.Kind)
	case "id":
		return matchAny(rec.ID)
	case "tag", "tags":
		return slices.ContainsFunc(wants, func(w string) bool { return recordHasTag(rec, labelProp, w) })
	case "status", "state":
		return slices.ContainsFunc([]string{"status", "laneStatus", "runStatus", "state", "checks"}, func(p string) bool { return matchAny(rec.StringProp(p)) })
	case "project", "proj":
		return slices.ContainsFunc([]string{"project", "projectId", "projectTitle", "projectName", "repo", "repoId"}, func(p string) bool { return matchAny(rec.StringProp(p)) })
	case "title", "name":
		return matchAny(rec.Label(labelProp)) || matchAny(rec.Title())
	}
	if v, ok := rec.Prop(key); ok {
		return facetValueMatches(v, matchAny)
	}
	for k, v := range rec.Props {
		if strings.EqualFold(k, key) && facetValueMatches(v, matchAny) {
			return true
		}
	}
	return false
}

func facetValueMatches(v any, match func(string) bool) bool {
	switch tv := v.(type) {
	case []string:
		return slices.ContainsFunc(tv, match)
	case []any:
		return slices.ContainsFunc(tv, func(item any) bool { return match(FormatValue(item)) })
	default:
		return match(FormatValue(v))
	}
}

// MatchText evaluates the facet query against plain text (e.g. Show spots, outlines, branches).
func (q FacetQuery) MatchText(text string) (int, bool) { return q.MatchFields(text, "", text) }

// MatchFields evaluates the facet query against primary text, ID, and full haystack text.
func (q FacetQuery) MatchFields(primary, id, fullHaystack string) (int, bool) {
	if len(q.terms) == 0 {
		return 1, true
	}
	pl, idl, hay := strings.ToLower(primary), strings.ToLower(id), strings.ToLower(fullHaystack)
	if hay == "" {
		hay = pl + " " + idl
	}
	best := 0
	for _, t := range q.terms {
		hit, sc := matchFacetTermFields(pl, idl, hay, t)
		if t.Negated {
			if hit {
				return 0, false
			}
			continue
		}
		if !hit {
			return 0, false
		}
		best = max(best, sc)
	}
	if best == 0 {
		return ScoreLabelSubstring, true
	}
	return best, true
}

func matchFacetTermFields(pl, idl, hay string, t FacetTerm) (bool, int) {
	switch t.Kind {
	case FacetTag:
		tl := strings.ToLower(t.Value)
		if strings.Contains(hay, "#"+tl) || containsWord(hay, tl) {
			return true, ScoreLabelWord
		}
		return false, 0
	case FacetField:
		for _, w := range t.Values {
			wl := strings.ToLower(w)
			if wl == "" {
				continue
			}
			if t.Key == "id" && strings.Contains(idl, wl) {
				return true, ScoreLabelWord + 100
			}
			if strings.Contains(hay, t.Key+":"+wl) || strings.Contains(hay, t.Key+"="+wl) || strings.Contains(hay, wl) {
				return true, ScoreLabelWord
			}
		}
		return false, 0
	default:
		nl := strings.ToLower(t.Value)
		switch {
		case pl == nl:
			return true, ScoreExactLabel + 200
		case strings.HasPrefix(pl, nl):
			return true, ScoreLabelPrefix + 200
		case strings.Contains(pl, nl):
			return true, ScoreLabelSubstring + 200
		case idl != "" && strings.Contains(idl, nl):
			return true, ScoreLabelSubstring + 150
		case strings.Contains(hay, nl):
			return true, ScoreLabelSubstring
		}
		return false, 0
	}
}

func containsWord(hay, word string) bool {
	for off := 0; word != "" && off <= len(hay)-len(word); {
		idx := strings.Index(hay[off:], word)
		if idx < 0 {
			return false
		}
		start, end := off+idx, off+idx+len(word)
		leftOK := start == 0 || !isIdentByte(hay[start-1])
		rightOK := end == len(hay) || !isIdentByte(hay[end])
		if leftOK && rightOK {
			return true
		}
		off = start + 1
	}
	return false
}

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

// Spans returns merged highlight spans for positive terms/tags/values in text.
func (q FacetQuery) Spans(text string) []Span {
	if len(q.terms) == 0 || text == "" {
		return nil
	}
	var spans []Span
	for _, t := range q.terms {
		if t.Negated {
			continue
		}
		switch t.Kind {
		case FacetTag:
			spans = append(spans, substringSpans("#"+t.Value, text)...)
			spans = append(spans, substringSpans(t.Value, text)...)
		case FacetField:
			for _, w := range t.Values {
				spans = append(spans, substringSpans(w, text)...)
			}
		default:
			spans = append(spans, substringSpans(t.Value, text)...)
		}
	}
	return MergeSpans(spans)
}
