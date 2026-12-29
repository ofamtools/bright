package domain

import (
	"cmp"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Span is a half-open rune index interval [Start, End) within a text string.
type Span struct {
	Start int
	End   int
}

// FilterModeSpec describes a first-class, data-driven `filter_mode` record.
// Every filterable surface (modals, pickers, page search bars, tables, trees)
// evaluates queries through the same FilterModeSpec and FilterMatcher pipeline.
type FilterModeSpec struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	TargetKind  string   `json:"targetKind"` // "*" for global, or a specific noun kind like "binding"
	MatchType   string   `json:"matchType"`  // "fuzzy", "substring", "regex", "exact"
	Fields      []string `json:"fields,omitempty"`
	Badge       string   `json:"badge,omitempty"`
	Color       string   `json:"color,omitempty"`
	Order       int      `json:"order,omitempty"`
	Enabled     bool     `json:"enabled"`
	Description string   `json:"description,omitempty"`

	// keepRows is set by KeepingRows. It is no property of a filter_mode record.
	keepRows bool
}

// KeepingRows is the mode as a search: it marks what matches and hides nothing. It has an ID of
// its own, so that what a page worked out for the filter is not taken for the search.
func (s FilterModeSpec) KeepingRows() FilterModeSpec {
	if !s.keepRows {
		s.ID, s.keepRows = s.ID+searchModeSuffix, true
	}
	return s
}

const (
	searchModeSuffix = "+search"

	// UnifiedFilterModesSetting enables the unified 5-mode set (Fuzzy, Substring,
	// Regex, Exact, Facet) and interactive pill / facet-chip / count filter bar.
	UnifiedFilterModesSetting = "ui.unified_filter_modes"
)

// KeepsRows reports whether the mode only marks its matches: see KeepingRows.
func (s FilterModeSpec) KeepsRows() bool { return s.keepRows }

// Narrowing is the mode as a filter, which tells the rows that match from the others.
func (s FilterModeSpec) Narrowing() FilterModeSpec {
	s.ID, s.keepRows = strings.TrimSuffix(s.ID, searchModeSuffix), false
	return s
}

// NormalizeMatchType normalizes a filter match type to one of:
// "fuzzy", "substring", "regex", "exact", or "facet".
func NormalizeMatchType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "substring", "substr", "contains":
		return "substring"
	case "regex", "regexp":
		return "regex"
	case "exact":
		return "exact"
	case "facet", "structured", "query":
		return "facet"
	default:
		return "fuzzy"
	}
}

// DefaultFilterModes returns the built-in filter mode specs matching the seeded
// `filter_mode` records: global fuzzy/substring/regex/exact/facet plus Bindings key & action modes.
func DefaultFilterModes() []FilterModeSpec {
	return []FilterModeSpec{
		{
			ID:          "fuzzy",
			Name:        "Fuzzy",
			TargetKind:  "*",
			MatchType:   "fuzzy",
			Badge:       "FUZZY",
			Color:       "violet",
			Order:       10,
			Enabled:     true,
			Description: "Subsequence and prefix matching across all searchable fields.",
		},
		{
			ID:          "substring",
			Name:        "Substring",
			TargetKind:  "*",
			MatchType:   "substring",
			Badge:       "SUBSTR",
			Color:       "cyan",
			Order:       20,
			Enabled:     true,
			Description: "Case-insensitive literal substring match.",
		},
		{
			ID:          "regex",
			Name:        "Regex",
			TargetKind:  "*",
			MatchType:   "regex",
			Badge:       "REGEX",
			Color:       "amber",
			Order:       30,
			Enabled:     true,
			Description: "Case-insensitive regular expression match.",
		},
		{
			ID:          "exact",
			Name:        "Exact",
			TargetKind:  "*",
			MatchType:   "exact",
			Badge:       "EXACT",
			Color:       "emerald",
			Order:       35,
			Enabled:     true,
			Description: "Case-insensitive exact phrase, ID, or field value match.",
		},
		{
			ID:          "facet",
			Name:        "Facet",
			TargetKind:  "*",
			MatchType:   "facet",
			Badge:       "FACET",
			Color:       "blue",
			Order:       38,
			Enabled:     true,
			Description: "Structured query (key:val, #tag, !exclude) combined with free-text terms.",
		},
		{
			ID:          "binding.key",
			Name:        "Key",
			TargetKind:  "binding",
			MatchType:   "substring",
			Fields:      []string{"key"},
			Badge:       "KEY",
			Color:       "amber",
			Order:       40,
			Enabled:     true,
			Description: "Match keybindings by key chord only.",
		},
		{
			ID:          "binding.action",
			Name:        "Action / Label",
			TargetKind:  "binding",
			MatchType:   "fuzzy",
			Fields:      []string{"action", "label"},
			Badge:       "ACTION",
			Color:       "blue",
			Order:       50,
			Enabled:     true,
			Description: "Match keybindings by action ID and human label.",
		},
	}
}

// DefaultFilterModeRecords projects DefaultFilterModes into Record values for
// fallback display when the store has not yet seeded `filter_mode` records.
func DefaultFilterModeRecords() []Record {
	defs := DefaultFilterModes()
	out := make([]Record, len(defs))
	for i, m := range defs {
		out[i] = Record{
			ID:   m.ID,
			Kind: "filter_mode",
			Props: map[string]any{
				"name":        m.Name,
				"title":       m.Name,
				"targetKind":  m.TargetKind,
				"matchType":   m.MatchType,
				"fields":      slices.Clone(m.Fields),
				"badge":       m.Badge,
				"color":       m.Color,
				"order":       m.Order,
				"enabled":     m.Enabled,
				"description": m.Description,
			},
		}
	}
	return out
}

// FilterModeFromRecord projects a stored `filter_mode` record into a FilterModeSpec.
func FilterModeFromRecord(rec Record) FilterModeSpec {
	mt := NormalizeMatchType(cmp.Or(rec.StringProp("matchType"), rec.ID))
	target := strings.TrimSpace(rec.StringProp("targetKind"))
	if target == "" {
		target = "*"
	}
	name := cmp.Or(strings.TrimSpace(rec.StringProp("name")), strings.TrimSpace(rec.StringProp("title")), rec.ID)
	badge := strings.TrimSpace(rec.StringProp("badge"))
	if badge == "" {
		badge = defaultBadgeForMatchType(mt)
	}
	color := strings.TrimSpace(rec.StringProp("color"))
	if color == "" || strings.EqualFold(color, "focus") {
		color = defaultColorForMatchType(mt)
	}
	enabled := true
	if raw, ok := rec.Props["enabled"]; ok && raw != nil {
		enabled = Truthy(raw)
	}
	return FilterModeSpec{
		ID:          rec.ID,
		Name:        name,
		TargetKind:  target,
		MatchType:   mt,
		Fields:      Strings(rec.Props["fields"]),
		Badge:       badge,
		Color:       color,
		Order:       rec.IntProp("order"),
		Enabled:     enabled,
		Description: rec.StringProp("description"),
	}
}

func defaultBadgeForMatchType(mt string) string {
	switch NormalizeMatchType(mt) {
	case "substring":
		return "SUBSTR"
	case "regex":
		return "REGEX"
	case "exact":
		return "EXACT"
	case "facet":
		return "FACET"
	default:
		return "FUZZY"
	}
}

func defaultColorForMatchType(mt string) string {
	switch NormalizeMatchType(mt) {
	case "substring":
		return "cyan"
	case "regex":
		return "amber"
	case "exact":
		return "emerald"
	case "facet":
		return "blue"
	default:
		return "violet"
	}
}

// Glyph returns a crisp visual symbol identifying the filter mode.
func (s FilterModeSpec) Glyph() string {
	if s.ID == "binding.key" {
		return "⌨"
	}
	switch NormalizeMatchType(s.MatchType) {
	case "substring":
		return "⊂"
	case "regex":
		return ".*"
	case "exact":
		return "="
	case "facet":
		return "⌕"
	default:
		return "≈"
	}
}

// EffectiveBadge returns the non-empty badge label for the mode.
func (s FilterModeSpec) EffectiveBadge() string {
	if s.keepRows {
		return "SEARCH " + s.Narrowing().EffectiveBadge()
	}
	if b := strings.TrimSpace(s.Badge); b != "" {
		return b
	}
	return defaultBadgeForMatchType(s.MatchType)
}

// EffectiveColor returns a non-Focus semantic color name for the mode.
func (s FilterModeSpec) EffectiveColor() string {
	c := strings.TrimSpace(s.Color)
	if c == "" || strings.EqualFold(c, "focus") {
		return defaultColorForMatchType(s.MatchType)
	}
	return c
}

// AppliesTo reports whether this mode applies when filtering records of targetKind.
func (s FilterModeSpec) AppliesTo(targetKind string) bool {
	if !s.Enabled {
		return false
	}
	tk := strings.TrimSpace(s.TargetKind)
	if tk == "" || tk == "*" {
		return true
	}
	want := strings.TrimSpace(targetKind)
	if want == "" || want == "*" {
		return false
	}
	return strings.EqualFold(tk, want)
}

// ApplicableFilterModes returns enabled FilterModeSpecs applicable to targetKind,
// ordered deterministically by Order then ID. When records is empty it falls back
// to DefaultFilterModes.
func ApplicableFilterModes(records []Record, targetKind string) []FilterModeSpec {
	var all []FilterModeSpec
	if len(records) == 0 {
		all = DefaultFilterModes()
	} else {
		all = make([]FilterModeSpec, 0, len(records))
		for _, rec := range records {
			if rec.Kind != "" && rec.Kind != "filter_mode" {
				continue
			}
			all = append(all, FilterModeFromRecord(rec))
		}
	}
	out := make([]FilterModeSpec, 0, len(all))
	for _, spec := range all {
		if spec.AppliesTo(targetKind) {
			out = append(out, spec)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	if len(out) == 0 {
		return []FilterModeSpec{DefaultFilterModes()[0]}
	}
	return out
}

// ResolveFilterMode finds the mode matching idOrMatchType among modes.
// If idOrMatchType is an explicit match type like "exact" not in modes,
// it synthesizes a matching global FilterModeSpec so explicit mode selection
// always works cleanly.
func ResolveFilterMode(modes []FilterModeSpec, idOrMatchType string) FilterModeSpec {
	if len(modes) == 0 {
		modes = DefaultFilterModes()
	}
	raw := strings.TrimSpace(idOrMatchType)
	if raw == "" {
		return modes[0]
	}
	for _, m := range modes {
		if strings.EqualFold(m.ID, raw) {
			return m
		}
	}
	norm := NormalizeMatchType(raw)
	// Exact alias match only when raw explicitly named a match type.
	switch strings.ToLower(raw) {
	case "fuzzy", "substring", "substr", "contains", "regex", "regexp", "exact", "facet", "structured", "query":
		for _, m := range modes {
			if len(m.Fields) == 0 && strings.EqualFold(m.MatchType, norm) {
				return m
			}
		}
		return FilterModeSpec{
			ID:         norm,
			Name:       strings.ToUpper(norm[:1]) + norm[1:],
			TargetKind: "*",
			MatchType:  norm,
			Badge:      defaultBadgeForMatchType(norm),
			Color:      defaultColorForMatchType(norm),
			Enabled:    true,
		}
	}
	return modes[0]
}

// CycleFilterMode returns the next mode after currentID in modes, wrapping around.
func CycleFilterMode(modes []FilterModeSpec, currentID string) FilterModeSpec {
	if len(modes) == 0 {
		modes = DefaultFilterModes()
	}
	cur := ResolveFilterMode(modes, currentID)
	for i, m := range modes {
		if strings.EqualFold(m.ID, cur.ID) {
			return modes[(i+1)%len(modes)]
		}
	}
	return modes[0]
}

// MatchSpans returns sorted, non-overlapping rune index spans within text that
// match query under matchType ("fuzzy", "substring", "regex", "exact").
func MatchSpans(query, text, matchType string) []Span {
	q := strings.TrimSpace(query)
	if q == "" || text == "" {
		return nil
	}
	mt := NormalizeMatchType(matchType)
	switch mt {
	case "exact":
		if strings.EqualFold(strings.TrimSpace(text), q) || strings.EqualFold(text, q) {
			return []Span{{Start: 0, End: utf8.RuneCountInString(text)}}
		}
		return nil
	case "facet":
		return ParseFacetQuery(q).Spans(text)
	case "regex":
		re, err := regexp.Compile("(?i)" + q)
		if err != nil {
			return nil
		}
		return regexSpans(re, text)
	case "substring":
		return substringSpans(q, text)
	default:
		if spans := substringSpans(q, text); len(spans) > 0 {
			return spans
		}
		return fuzzySpans(q, text)
	}
}

// SpanContains reports whether runeIndex falls within any span in spans.
func SpanContains(spans []Span, runeIndex int) bool {
	for _, sp := range spans {
		if runeIndex >= sp.Start && runeIndex < sp.End {
			return true
		}
	}
	return false
}

// MergeSpans sorts and merges overlapping or adjacent spans.
func MergeSpans(spans []Span) []Span {
	if len(spans) == 0 {
		return nil
	}
	clean := make([]Span, 0, len(spans))
	for _, sp := range spans {
		if sp.End > sp.Start && sp.Start >= 0 {
			clean = append(clean, sp)
		}
	}
	if len(clean) == 0 {
		return nil
	}
	sort.Slice(clean, func(i, j int) bool {
		if clean[i].Start != clean[j].Start {
			return clean[i].Start < clean[j].Start
		}
		return clean[i].End < clean[j].End
	})
	merged := []Span{clean[0]}
	for _, sp := range clean[1:] {
		last := &merged[len(merged)-1]
		if sp.Start <= last.End {
			if sp.End > last.End {
				last.End = sp.End
			}
		} else {
			merged = append(merged, sp)
		}
	}
	return merged
}

func lowerRunes(s string) []rune {
	out := []rune(s)
	for i, r := range out {
		out[i] = unicode.ToLower(r)
	}
	return out
}

func substringSpans(query, text string) []Span {
	needle := lowerRunes(query)
	hay := lowerRunes(text)
	if len(needle) == 0 || len(needle) > len(hay) {
		return nil
	}
	var spans []Span
	for i := 0; i <= len(hay)-len(needle); {
		match := true
		for j := range needle {
			if hay[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			spans = append(spans, Span{Start: i, End: i + len(needle)})
			i += len(needle)
		} else {
			i++
		}
	}
	return MergeSpans(spans)
}

func isWordStart(runes []rune, idx int) bool {
	if idx <= 0 {
		return true
	}
	prev := runes[idx-1]
	return unicode.IsSpace(prev) || prev == '-' || prev == '_' || prev == '/' || prev == '.' || prev == ':' || prev == '·'
}

func fuzzySpans(query, text string) []Span {
	needle := lowerRunes(query)
	hay := lowerRunes(text)
	if len(needle) == 0 || len(needle) > len(hay) {
		return nil
	}
	// Prefer subsequences with word-boundary starts and tighter total span.
	var bestPos []int
	bestScore := -1 << 30
	for start := 0; start <= len(hay)-len(needle); start++ {
		if hay[start] != needle[0] {
			continue
		}
		pos := make([]int, 0, len(needle))
		pos = append(pos, start)
		mi := 1
		for i := start + 1; i < len(hay) && mi < len(needle); i++ {
			if hay[i] == needle[mi] {
				pos = append(pos, i)
				mi++
			}
		}
		if mi == len(needle) {
			spanLen := pos[len(pos)-1] - pos[0] + 1
			boundaries := 0
			for _, p := range pos {
				if isWordStart(hay, p) {
					boundaries++
				}
			}
			score := boundaries*6 - spanLen
			if bestPos == nil || score > bestScore {
				bestPos = pos
				bestScore = score
			}
		}
	}
	if len(bestPos) == 0 {
		return nil
	}
	spans := make([]Span, 0, len(bestPos))
	for _, p := range bestPos {
		spans = append(spans, Span{Start: p, End: p + 1})
	}
	return MergeSpans(spans)
}

func regexSpans(re *regexp.Regexp, text string) []Span {
	if re == nil || text == "" {
		return nil
	}
	locs := re.FindAllStringIndex(text, -1)
	if len(locs) == 0 {
		return nil
	}
	spans := make([]Span, 0, len(locs))
	for _, loc := range locs {
		if loc[1] <= loc[0] {
			continue
		}
		rs := utf8.RuneCountInString(text[:loc[0]])
		reIdx := rs + utf8.RuneCountInString(text[loc[0]:loc[1]])
		spans = append(spans, Span{Start: rs, End: reIdx})
	}
	return MergeSpans(spans)
}

// FilterMatcher evaluates queries and produces highlight spans for a FilterModeSpec.
type FilterMatcher struct {
	spec     FilterModeSpec
	query    string
	lower    string
	re       *regexp.Regexp
	regexErr bool
	facet    FacetQuery
}

// CompileFilterMode compiles a FilterMatcher for spec and rawQuery.
func CompileFilterMode(spec FilterModeSpec, rawQuery string) FilterMatcher {
	spec.MatchType = NormalizeMatchType(spec.MatchType)
	q := strings.TrimSpace(rawQuery)
	m := FilterMatcher{
		spec:  spec,
		query: q,
		lower: strings.ToLower(q),
	}
	switch spec.MatchType {
	case "regex":
		if q != "" {
			re, err := regexp.Compile("(?i)" + q)
			if err != nil {
				m.regexErr = true
			} else {
				m.re = re
			}
		}
	case "facet":
		m.facet = ParseFacetQuery(q)
	}
	return m
}

// MatchFilter evaluates query against text using spec through the canonical filter pipeline.
func MatchFilter(spec FilterModeSpec, query, text string) (int, bool) {
	return CompileFilterMode(spec, query).MatchText(text)
}

// MatchFilterRecord evaluates query against rec using spec through the canonical filter pipeline.
func MatchFilterRecord(spec FilterModeSpec, query string, rec Record, labelProp string) (int, bool) {
	return CompileFilterMode(spec, query).MatchRecord(rec, labelProp)
}

func (m FilterMatcher) IsEmpty() bool {
	if m.spec.MatchType == "facet" {
		return m.facet.IsEmpty()
	}
	return m.query == ""
}

// Fuzzy reports whether letters may stand apart in what matches.
func (m FilterMatcher) Fuzzy() bool { return m.spec.MatchType == "fuzzy" || m.spec.MatchType == "" }

// KeepsRows reports whether every text is let through: see FilterModeSpec.KeepingRows.
func (m FilterMatcher) KeepsRows() bool      { return m.spec.KeepsRows() }
func (m FilterMatcher) keepsAll() bool       { return m.IsEmpty() || m.spec.KeepsRows() }
func (m FilterMatcher) RegexInvalid() bool   { return m.regexErr }
func (m FilterMatcher) Spec() FilterModeSpec { return m.spec }
func (m FilterMatcher) Query() string        { return m.query }

// FacetPills returns active structured facet pills (key:val, #tag, !exclude) when in facet mode.
func (m FilterMatcher) FacetPills() []FacetPill {
	if m.spec.MatchType != "facet" {
		return nil
	}
	return m.facet.Pills()
}

// Badge returns the display label and semantic color token for the matcher's mode.
// Invalid regex queries surface "REGEX!" in "rose" (never "focus").
func (m FilterMatcher) Badge() (label, colorToken string) {
	if m.regexErr {
		return "REGEX!", "rose"
	}
	return m.spec.EffectiveBadge(), m.spec.EffectiveColor()
}

// PillBadge returns the rich interactive pill label (glyph + mode + key that
// changes it) and non-Focus semantic color token. An empty key is left out.
func (m FilterMatcher) PillBadge(key string) (label, colorToken string) {
	label, colorToken = m.spec.Glyph()+" "+m.spec.EffectiveBadge(), m.spec.EffectiveColor()
	if m.regexErr {
		label, colorToken = "! REGEX!", "rose"
	}
	if key != "" {
		label += " · " + key
	}
	return label, colorToken
}

// LiteralSpans are the spans of text that is there as it was typed, or that a regex finds. It is
// for text of any kind, where a fuzzy subsequence would mark letters that nobody looked for.
func (m FilterMatcher) LiteralSpans(text string) []Span {
	if m.spec.MatchType == "regex" || m.spec.MatchType == "facet" {
		return m.Spans(text)
	}
	if m.query == "" || text == "" {
		return nil
	}
	return substringSpans(m.query, text)
}

// MatchText scores text against the compiled filter query.
func (m FilterMatcher) MatchText(text string) (int, bool) {
	if m.keepsAll() {
		return 1, true
	}
	if text == "" {
		return 0, false
	}
	switch m.spec.MatchType {
	case "exact":
		if strings.EqualFold(strings.TrimSpace(text), m.query) || strings.EqualFold(text, m.query) {
			return ScoreExactLabel, true
		}
		return 0, false
	case "facet":
		return m.facet.MatchText(text)
	case "substring":
		tl := strings.ToLower(text)
		if tl == m.lower {
			return ScoreExactLabel, true
		}
		if strings.HasPrefix(tl, m.lower) {
			return ScoreLabelPrefix + max(0, 50-len(tl)+len(m.lower)), true
		}
		if strings.Contains(tl, m.lower) {
			return ScoreLabelSubstring, true
		}
		return 0, false
	case "regex":
		if m.regexErr || m.re == nil {
			return 0, false
		}
		if loc := m.re.FindStringIndex(text); loc != nil {
			if loc[0] == 0 && loc[1] == len(text) {
				return ScoreExactLabel, true
			}
			if loc[0] == 0 {
				return ScoreLabelPrefix, true
			}
			return ScoreLabelSubstring, true
		}
		return 0, false
	default: // fuzzy
		tl := strings.ToLower(text)
		if tl == m.lower {
			return ScoreExactLabel, true
		}
		if strings.HasPrefix(tl, m.lower) {
			return ScoreLabelPrefix + max(0, 50-len(tl)+len(m.lower)), true
		}
		if strings.Contains(tl, m.lower) {
			for _, sep := range " -_/·." {
				if strings.Contains(tl, string(sep)+m.lower) {
					return ScoreLabelWord, true
				}
			}
			return ScoreLabelSubstring, true
		}
		if bonus, ok := FuzzySubseq(tl, m.lower); ok {
			return ScoreLabelFuzzy + bonus, true
		}
		return 0, false
	}
}

// MatchFields scores a primary text, ID, and full haystack text (for pickers/actions).
func (m FilterMatcher) MatchFields(primary, id, fullHaystack string) (int, bool) {
	if m.keepsAll() {
		return 1, true
	}
	if m.spec.MatchType == "facet" {
		return m.facet.MatchFields(primary, id, fullHaystack)
	}
	best := 0
	matched := false
	if sc, ok := m.MatchText(primary); ok {
		best = sc + 200
		matched = true
	}
	if id != "" {
		if sc, ok := m.MatchText(id); ok && sc+150 > best {
			best = sc + 150
			matched = true
		}
	}
	if fullHaystack != "" {
		if sc, ok := m.MatchText(fullHaystack); ok && sc > best {
			best = sc
			matched = true
		}
	}
	return best, matched
}

// MatchRecord evaluates rec against the matcher, honoring spec.Fields when set.
func (m FilterMatcher) MatchRecord(rec Record, labelProp string) (int, bool) {
	if m.keepsAll() {
		return 1, true
	}
	if len(m.spec.Fields) > 0 {
		best := 0
		matched := false
		for i, field := range m.spec.Fields {
			val := rec.StringProp(field)
			if val == "" {
				continue
			}
			if sc, ok := m.MatchText(val); ok {
				weighted := sc + max(0, (len(m.spec.Fields)-i)*50)
				if !matched || weighted > best {
					best = weighted
					matched = true
				}
			}
		}
		return best, matched
	}
	if m.spec.MatchType == "fuzzy" {
		return MatchRecord(rec, labelProp, m.query)
	}
	if m.spec.MatchType == "facet" {
		return m.facet.MatchRecord(rec, labelProp)
	}
	best := 0
	matched := false
	idTarget := strings.TrimPrefix(m.query, strings.ToLower(rec.Kind)+":")
	if m.spec.MatchType == "exact" && strings.EqualFold(rec.ID, idTarget) {
		return ScoreExactID, true
	}
	if sc, ok := m.MatchText(rec.ID); ok {
		best = sc + 150
		matched = true
	}
	if sc, ok := m.MatchText(rec.Label(labelProp)); ok && sc+100 > best {
		best = sc + 100
		matched = true
	}
	if m.spec.MatchType != "exact" {
		if sc, ok := m.MatchText(rec.SearchText(labelProp)); ok && sc > best {
			best = sc
			matched = true
		}
	} else {
		// In exact mode also check individual property values.
		for _, v := range rec.Props {
			if sc, ok := m.MatchText(FormatValue(v)); ok && sc > best {
				best = sc
				matched = true
			}
		}
	}
	return best, matched
}

// Spans returns highlighted rune spans for text under this compiled matcher.
func (m FilterMatcher) Spans(text string) []Span {
	if m.query == "" || text == "" {
		return nil
	}
	if m.spec.MatchType == "regex" {
		if m.regexErr || m.re == nil {
			return nil
		}
		return regexSpans(m.re, text)
	}
	if m.spec.MatchType == "facet" {
		return m.facet.Spans(text)
	}
	return MatchSpans(m.query, text, m.spec.MatchType)
}

// SpansForField returns highlighted rune spans for text only when fieldName is
// included in the mode's Fields (or when the mode matches all fields).
func (m FilterMatcher) SpansForField(fieldName, text string) []Span {
	if m.query == "" || text == "" {
		return nil
	}
	if len(m.spec.Fields) > 0 {
		found := false
		for _, f := range m.spec.Fields {
			if strings.EqualFold(f, fieldName) {
				found = true
				break
			}
		}
		if !found {
			return nil
		}
	}
	return m.Spans(text)
}

// FilterImmunity preserves active insert-mode editing targets (and their tree
// ancestors) so a record being created or edited in insert mode is never hidden
// while a tree or list filter is active.
type FilterImmunity struct {
	Editing   bool
	ActiveID  string
	PinnedIDs map[string]bool
}

// IsImmune reports whether id is directly immune from filtering.
func (fi FilterImmunity) IsImmune(id string) bool {
	if !fi.Editing || id == "" {
		return false
	}
	return id == fi.ActiveID || fi.PinnedIDs[id]
}

// ImmuneTreeIDs returns the set of record IDs that must remain visible because
// they are directly immune or are ancestors (via parentProp) of an immune record.
func (fi FilterImmunity) ImmuneTreeIDs(records []Record, parentProp string) map[string]bool {
	if !fi.Editing {
		return nil
	}
	byID := make(map[string]Record, len(records))
	for _, r := range records {
		byID[r.ID] = r
	}
	immune := map[string]bool{}
	markAncestors := func(id string) {
		for cur := id; cur != "" && !immune[cur]; {
			immune[cur] = true
			if parentProp == "" {
				break
			}
			rec, ok := byID[cur]
			if !ok {
				break
			}
			cur = strings.TrimSpace(rec.StringProp(parentProp))
		}
	}
	if fi.ActiveID != "" {
		markAncestors(fi.ActiveID)
	}
	for id, pinned := range fi.PinnedIDs {
		if pinned && id != "" {
			markAncestors(id)
		}
	}
	return immune
}

// FilterRecordsWithImmunity filters records using matcher while preserving
// insert-mode immune records (and, when parentProp != "", ancestor paths for
// both matched and immune records) in their original order.
func FilterRecordsWithImmunity(records []Record, matcher FilterMatcher, labelProp, parentProp string, immunity FilterImmunity) []Record {
	if matcher.IsEmpty() {
		return slices.Clone(records)
	}
	byID := make(map[string]Record, len(records))
	for _, r := range records {
		byID[r.ID] = r
	}
	keep := immunity.ImmuneTreeIDs(records, parentProp)
	if keep == nil {
		keep = map[string]bool{}
	}
	markWithAncestors := func(id string) {
		for cur := id; cur != "" && !keep[cur]; {
			keep[cur] = true
			if parentProp == "" {
				break
			}
			rec, ok := byID[cur]
			if !ok {
				break
			}
			cur = strings.TrimSpace(rec.StringProp(parentProp))
		}
	}
	for _, rec := range records {
		if _, ok := matcher.MatchRecord(rec, labelProp); ok {
			markWithAncestors(rec.ID)
		}
	}
	out := make([]Record, 0, len(keep))
	for _, rec := range records {
		if keep[rec.ID] {
			out = append(out, rec)
		}
	}
	return out
}
