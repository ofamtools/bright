package prompts

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/searchbox"
)

type navLevelKind string

const (
	levelRoot       navLevelKind = "root"
	levelSummarize  navLevelKind = "summarize"
	levelByKind     navLevelKind = "by_kind"
	levelKind       navLevelKind = "kind"
	levelByProject  navLevelKind = "by_project"
	levelProject    navLevelKind = "project"
	levelByCategory navLevelKind = "by_category"
	levelCategory   navLevelKind = "category"
	levelGeneral    navLevelKind = "general"
	levelDictations navLevelKind = "dictations"
	levelAll        navLevelKind = "all"
)

type rowKind uint8

const (
	rowBack rowKind = iota
	rowFolder
	rowPrompt
)

type navTarget struct {
	level navLevelKind
	key   string
	label string
}

type navRow struct {
	kind    rowKind
	section string
	icon    string
	color   string
	label   string
	badge   string
	detail  string
	target  navTarget
	rec     domain.Record
}

func promptCategory(rec domain.Record) string {
	cat := strings.ToLower(strings.TrimSpace(rec.StringProp("category")))
	if cat == "" {
		return "general"
	}
	return cat
}

func promptScopeKind(rec domain.Record) string {
	if s := strings.ToLower(strings.TrimSpace(rec.StringProp("scopeKind"))); s != "" {
		return s
	}
	return strings.ToLower(strings.TrimSpace(rec.StringProp("group")))
}

func promptGroup(rec domain.Record) string {
	return strings.ToLower(strings.TrimSpace(rec.StringProp("group")))
}

func promptTargetKind(rec domain.Record) string {
	return strings.ToLower(strings.TrimSpace(rec.StringProp("targetKind")))
}

func promptProjectID(rec domain.Record) string {
	return strings.TrimSpace(rec.StringProp("projectId"))
}

func promptModel(rec domain.Record) string {
	return strings.TrimSpace(rec.StringProp("model"))
}

func promptBody(rec domain.Record) string {
	for _, key := range []string{"body", "prompt", "transcript"} {
		if s := rec.StringProp(key); strings.TrimSpace(s) != "" {
			return s
		}
	}
	return "" // not the title: the page says that the body is empty
}

func isDictationPrompt(rec domain.Record) bool {
	return domain.IsDictationPrompt(rec)
}

func isSummarizePrompt(rec domain.Record) bool {
	cat := promptCategory(rec)
	if cat == "summarize" || strings.HasPrefix(cat, "summarize:") || strings.HasPrefix(cat, "summarize/") {
		return true
	}
	return rec.HasTag("summarize") || rec.HasTag("summary_prompt") || rec.BoolProp("isSummaryPrompt")
}

// summarizeCategories returns the sub-category buckets for a summarize prompt.
func summarizeCategories(rec domain.Record) []string {
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		v := strings.ToLower(strings.TrimSpace(raw))
		if v == "" || v == "ai" || v == "prompt" || v == "summarize" || v == "summary_prompt" {
			return
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	cat := promptCategory(rec)
	if after, ok := strings.CutPrefix(cat, "summarize:"); ok {
		add(after)
	} else if after, ok := strings.CutPrefix(cat, "summarize/"); ok {
		add(after)
	}
	if grp := promptGroup(rec); grp != "" && grp != "kind" && grp != "project" && grp != "category" {
		add(grp)
	}
	for _, tag := range rec.Tags() {
		add(tag)
	}
	if len(out) == 0 {
		return []string{"general"}
	}
	return out
}

func allPrompts(s page.Snapshot) []domain.Record {
	var recs []domain.Record
	seenDict := map[string]bool{}
	seenPrompt := map[string]bool{}
	for _, r := range s.Latest("prompt", 500) {
		if r.BoolProp("archived") {
			continue
		}
		recs = append(recs, r)
		seenPrompt[r.ID] = true
		if did := strings.TrimSpace(r.StringProp("dictationId")); did != "" {
			seenDict[did] = true
		}
	}
	for _, d := range s.Latest(domain.DictationKind, 500) {
		if d.BoolProp("archived") || seenDict[d.ID] {
			continue
		}
		if pid := strings.TrimSpace(d.StringProp("promptId")); pid != "" && seenPrompt[pid] {
			continue
		}
		recs = append(recs, d)
	}
	slices.SortFunc(recs, func(a, b domain.Record) int {
		aStar, bStar := s.Starred(a), s.Starred(b)
		if aStar != bStar {
			if aStar {
				return -1
			}
			return 1
		}
		return cmp.Or(
			cmp.Compare(promptCategory(a), promptCategory(b)),
			cmp.Compare(strings.ToLower(a.Title()), strings.ToLower(b.Title())),
			cmp.Compare(a.ID, b.ID),
		)
	})
	return recs
}

func projectIndex(s page.Snapshot) (map[string]domain.Record, []domain.Record) {
	projs := slices.Clone(s.Latest("project", 500))
	byID := make(map[string]domain.Record, len(projs))
	for _, pr := range projs {
		byID[pr.ID] = pr
	}
	return byID, projs
}

func resolveProjectLabel(rec domain.Record, projByID map[string]domain.Record, s page.Snapshot) string {
	pid := promptProjectID(rec)
	if pid != "" {
		if pr, ok := projByID[pid]; ok && pr.Title() != "" {
			return pr.Title()
		}
	}
	if title := strings.TrimSpace(page.ProjectTitle(s, rec)); title != "" {
		return title
	}
	return pid
}

// lookup is what was typed in the search of the page, with the app's filter mode.
type lookup struct {
	text  string
	match domain.FilterMatcher
}

func (l lookup) empty() bool { return strings.TrimSpace(l.text) == "" }

func (l lookup) finds(title string, more ...string) bool {
	return searchbox.Matches(l.match, l.text, title, more...)
}

// score is how well a prompt matches. Fuzzy letters count in its title only: scattered over a
// long body they would match nearly every prompt.
func (l lookup) score(rec domain.Record) (int, bool) {
	sc, ok := l.match.MatchRecord(rec, "title")
	return sc, ok && (!l.match.Fuzzy() || l.match.KeepsRows() || sc >= domain.ScoreFieldSubstring)
}

func filterPrompts(recs []domain.Record, needle lookup) []domain.Record {
	if needle.empty() {
		return recs
	}
	type scored struct {
		rec   domain.Record
		score int
	}
	var hits []scored
	for _, rec := range recs {
		if sc, ok := needle.score(rec); ok {
			hits = append(hits, scored{rec: rec, score: sc})
		}
	}
	slices.SortStableFunc(hits, func(a, b scored) int {
		return cmp.Compare(b.score, a.score)
	})
	out := make([]domain.Record, len(hits))
	for i, h := range hits {
		out[i] = h.rec
	}
	return out
}

func promptRow(rec domain.Record, section string, projByID map[string]domain.Record, s page.Snapshot) navRow {
	cat := promptCategory(rec)
	color := "violet"
	icon := "✦"
	badge := cat
	if isDictationPrompt(rec) {
		color = "emerald"
		icon = "🎙"
		badge = "🎙 dictation"
	} else if isSummarizePrompt(rec) {
		color = "cyan"
		icon = "◈"
	} else if cat == "review" {
		color = "amber"
	}
	var meta []string
	if isDictationPrompt(rec) {
		meta = append(meta, "🎙 dictation")
	}
	if tk := promptTargetKind(rec); tk != "" {
		meta = append(meta, "kind:"+tk)
	}
	if pLabel := resolveProjectLabel(rec, projByID, s); pLabel != "" {
		meta = append(meta, "@"+pLabel)
	}
	if m := promptModel(rec); m != "" {
		meta = append(meta, "model:"+m)
	}
	if len(meta) == 0 {
		if body := strings.TrimSpace(promptBody(rec)); body != "" {
			first, _, _ := strings.Cut(body, "\n")
			meta = append(meta, strings.TrimSpace(first))
		}
	}
	return navRow{
		kind:    rowPrompt,
		section: section,
		icon:    icon,
		color:   color,
		label:   rec.Title(),
		badge:   badge,
		detail:  strings.Join(meta, " · "),
		rec:     rec,
	}
}

func backRow(parentLabel string) navRow {
	return navRow{
		kind:   rowBack,
		icon:   "←",
		color:  "muted",
		label:  "← Back",
		detail: "return to " + cmp.Or(parentLabel, "Prompts"),
	}
}

func buildRows(s page.Snapshot, level navLevelKind, key, parentLabel string, needle lookup, nested bool) []navRow {
	all := allPrompts(s)
	projByID, projs := projectIndex(s)

	if !nested {
		filtered := filterPrompts(all, needle)
		out := make([]navRow, 0, len(filtered))
		for _, rec := range filtered {
			out = append(out, promptRow(rec, "SAVED PROMPTS", projByID, s))
		}
		return out
	}

	var summarize, general, dictations []domain.Record
	for _, rec := range all {
		if isDictationPrompt(rec) {
			dictations = append(dictations, rec)
		}
		if isSummarizePrompt(rec) {
			summarize = append(summarize, rec)
		} else {
			general = append(general, rec)
		}
	}

	switch level {
	case levelRoot:
		return buildRootRows(all, summarize, general, dictations, needle, projByID, s)
	case levelSummarize:
		return buildSummarizeRows(summarize, projs, parentLabel, needle, projByID, s)
	case levelByKind:
		return buildByKindRows(summarize, parentLabel, needle, s)
	case levelKind:
		return buildKindPromptsRows(summarize, key, parentLabel, needle, projByID, s)
	case levelByProject:
		return buildByProjectRows(summarize, projs, parentLabel, needle, projByID, s)
	case levelProject:
		return buildProjectPromptsRows(summarize, key, parentLabel, needle, projByID, s)
	case levelByCategory:
		return buildByCategoryRows(summarize, parentLabel, needle)
	case levelCategory:
		return buildCategoryPromptsRows(summarize, key, parentLabel, needle, projByID, s)
	case levelGeneral:
		return buildFlatFolderRows(general, "GENERAL PROMPTS", parentLabel, needle, projByID, s)
	case levelDictations:
		return buildFlatFolderRows(dictations, "DICTATIONS", parentLabel, needle, projByID, s)
	case levelAll:
		return buildFlatFolderRows(all, "ALL PROMPTS", parentLabel, needle, projByID, s)
	default:
		return buildRootRows(all, summarize, general, dictations, needle, projByID, s)
	}
}

func buildRootRows(all, summarize, general, dictations []domain.Record, needle lookup, projByID map[string]domain.Record, s page.Snapshot) []navRow {
	folders := []navRow{
		{
			kind:    rowFolder,
			section: "PROMPT LIBRARY",
			icon:    "◈",
			color:   "cyan",
			label:   "Summarize",
			badge:   fmt.Sprintf("%d", len(summarize)),
			detail:  "By Kind · By Project · By Category · summary prompts",
			target:  navTarget{level: levelSummarize, key: "summarize", label: "Summarize"},
		},
		{
			kind:    rowFolder,
			section: "PROMPT LIBRARY",
			icon:    "✦",
			color:   "violet",
			label:   "General Prompts",
			badge:   fmt.Sprintf("%d", len(general)),
			detail:  "Reusable prompts for review, coding, planning & workflows",
			target:  navTarget{level: levelGeneral, key: "general", label: "General Prompts"},
		},
		{
			kind:    rowFolder,
			section: "PROMPT LIBRARY",
			icon:    "▤",
			color:   "emerald",
			label:   "All Prompts",
			badge:   fmt.Sprintf("%d", len(all)),
			detail:  "Flat searchable list of every saved prompt & dictation",
			target:  navTarget{level: levelAll, key: "all", label: "All Prompts"},
		},
	}
	if len(dictations) > 0 {
		folders = append(folders, navRow{
			kind:    rowFolder,
			section: "PROMPT LIBRARY",
			icon:    "🎙",
			color:   "emerald",
			label:   "Dictations",
			badge:   fmt.Sprintf("%d", len(dictations)),
			detail:  "Voice dictations saved in the prompt bank",
			target:  navTarget{level: levelDictations, key: "dictations", label: "Dictations"},
		})
	}
	if needle.empty() {
		return folders
	}
	var out []navRow
	for _, f := range folders {
		if needle.finds(f.label, f.detail) {
			out = append(out, f)
		}
	}
	for _, rec := range filterPrompts(all, needle) {
		out = append(out, promptRow(rec, "MATCHING PROMPTS", projByID, s))
	}
	return out
}

func buildSummarizeRows(summarize, projs []domain.Record, parentLabel string, needle lookup, projByID map[string]domain.Record, s page.Snapshot) []navRow {
	kindCount := countKinds(summarize, s)
	projCount := countProjects(summarize, projs)
	catCount := countSummarizeCategories(summarize)

	out := []navRow{backRow(parentLabel)}
	subfolders := []navRow{
		{
			kind:    rowFolder,
			section: "SUMMARIZE GROUPS",
			icon:    "❖",
			color:   "blue",
			label:   "By Kind",
			badge:   fmt.Sprintf("%d kinds", kindCount),
			detail:  "Noun schemas & summary_prompt targets",
			target:  navTarget{level: levelByKind, key: "kind", label: "By Kind"},
		},
		{
			kind:    rowFolder,
			section: "SUMMARIZE GROUPS",
			icon:    "◉",
			color:   "emerald",
			label:   "By Project",
			badge:   fmt.Sprintf("%d projects", projCount),
			detail:  "Project-scoped summarization prompts",
			target:  navTarget{level: levelByProject, key: "project", label: "By Project"},
		},
		{
			kind:    rowFolder,
			section: "SUMMARIZE GROUPS",
			icon:    "♯",
			color:   "amber",
			label:   "By Category",
			badge:   fmt.Sprintf("%d groups", catCount),
			detail:  "Grouped by summarize group or tag",
			target:  navTarget{level: levelByCategory, key: "category", label: "By Category"},
		},
	}
	for _, f := range subfolders {
		if needle.finds(f.label, f.detail) {
			out = append(out, f)
		}
	}
	for _, rec := range filterPrompts(summarize, needle) {
		out = append(out, promptRow(rec, "SUMMARIZE PROMPTS", projByID, s))
	}
	return out
}

type kindBucket struct {
	kind   string
	plural string
	icon   string
	color  string
	items  []domain.Record
}

func collectKindBuckets(summarize []domain.Record, s page.Snapshot) []kindBucket {
	byKind := map[string]*kindBucket{}
	ensure := func(k string) *kindBucket {
		k = strings.ToLower(strings.TrimSpace(k))
		if b, ok := byKind[k]; ok {
			return b
		}
		icon, col := s.Style(k)
		b := &kindBucket{
			kind:   k,
			plural: titleWord(k),
			icon:   cmp.Or(icon, "◆"),
			color:  cmp.Or(col, "cyan"),
		}
		byKind[k] = b
		return b
	}
	for _, sc := range s.Schemas() {
		if strings.TrimSpace(sc.Kind) == "" {
			continue
		}
		b := ensure(sc.Kind)
		if sc.Plural != "" {
			b.plural = sc.Plural
		}
		if sc.Icon != "" {
			b.icon = sc.Icon
		}
		if sc.Color != "" {
			b.color = sc.Color
		}
	}
	for _, rec := range summarize {
		if tk := promptTargetKind(rec); tk != "" {
			b := ensure(tk)
			b.items = append(b.items, rec)
		}
	}
	buckets := make([]kindBucket, 0, len(byKind))
	for _, b := range byKind {
		buckets = append(buckets, *b)
	}
	slices.SortFunc(buckets, func(a, b kindBucket) int {
		aHas, bHas := len(a.items) > 0, len(b.items) > 0
		if aHas != bHas {
			if aHas {
				return -1
			}
			return 1
		}
		return cmp.Or(
			cmp.Compare(len(b.items), len(a.items)),
			cmp.Compare(strings.ToLower(a.plural), strings.ToLower(b.plural)),
			cmp.Compare(a.kind, b.kind),
		)
	})
	return buckets
}

func countKinds(summarize []domain.Record, s page.Snapshot) int {
	return len(collectKindBuckets(summarize, s))
}

func buildByKindRows(summarize []domain.Record, parentLabel string, needle lookup, s page.Snapshot) []navRow {
	out := []navRow{backRow(parentLabel)}
	for _, b := range collectKindBuckets(summarize, s) {
		detail := "No summary_prompt yet · press n to add"
		if len(b.items) > 0 {
			detail = "summary_prompt: " + b.items[0].Title()
			if len(b.items) > 1 {
				detail += fmt.Sprintf(" (+%d more)", len(b.items)-1)
			}
		}
		row := navRow{
			kind:    rowFolder,
			section: "BY NOUN KIND",
			icon:    b.icon,
			color:   b.color,
			label:   b.plural,
			badge:   fmt.Sprintf("%d", len(b.items)),
			detail:  fmt.Sprintf("%s · %s", b.kind, detail),
			target:  navTarget{level: levelKind, key: b.kind, label: b.plural},
		}
		if needle.finds(b.kind, b.plural, detail) {
			out = append(out, row)
		}
	}
	return out
}

func buildKindPromptsRows(summarize []domain.Record, targetKind, parentLabel string, needle lookup, projByID map[string]domain.Record, s page.Snapshot) []navRow {
	out := []navRow{backRow(parentLabel)}
	want := strings.ToLower(strings.TrimSpace(targetKind))
	var matched []domain.Record
	for _, rec := range summarize {
		if promptTargetKind(rec) == want {
			matched = append(matched, rec)
		}
	}
	sec := strings.ToUpper(want) + " SUMMARIZE PROMPTS"
	for _, rec := range filterPrompts(matched, needle) {
		out = append(out, promptRow(rec, sec, projByID, s))
	}
	return out
}

type projectBucket struct {
	id    string
	label string
	items []domain.Record
}

func collectProjectBuckets(summarize, projs []domain.Record, projByID map[string]domain.Record, s page.Snapshot) []projectBucket {
	byID := map[string]*projectBucket{}
	ensure := func(id, label string) *projectBucket {
		if b, ok := byID[id]; ok {
			return b
		}
		b := &projectBucket{id: id, label: cmp.Or(label, id)}
		byID[id] = b
		return b
	}
	for _, pr := range projs {
		ensure(pr.ID, pr.Title())
	}
	for _, rec := range summarize {
		pid := promptProjectID(rec)
		if pid == "" {
			continue
		}
		label := resolveProjectLabel(rec, projByID, s)
		b := ensure(pid, label)
		b.items = append(b.items, rec)
	}
	buckets := make([]projectBucket, 0, len(byID))
	for _, b := range byID {
		buckets = append(buckets, *b)
	}
	slices.SortFunc(buckets, func(a, b projectBucket) int {
		return cmp.Or(
			cmp.Compare(len(b.items), len(a.items)),
			cmp.Compare(strings.ToLower(a.label), strings.ToLower(b.label)),
			cmp.Compare(a.id, b.id),
		)
	})
	return buckets
}

func countProjects(summarize, projs []domain.Record) int {
	seen := map[string]bool{}
	for _, pr := range projs {
		seen[pr.ID] = true
	}
	for _, rec := range summarize {
		if pid := promptProjectID(rec); pid != "" {
			seen[pid] = true
		}
	}
	return len(seen)
}

func buildByProjectRows(summarize, projs []domain.Record, parentLabel string, needle lookup, projByID map[string]domain.Record, s page.Snapshot) []navRow {
	out := []navRow{backRow(parentLabel)}
	for _, b := range collectProjectBuckets(summarize, projs, projByID, s) {
		detail := "No project summarize prompts yet · press n to add"
		if len(b.items) > 0 {
			detail = b.items[0].Title()
			if len(b.items) > 1 {
				detail += fmt.Sprintf(" (+%d more)", len(b.items)-1)
			}
		}
		row := navRow{
			kind:    rowFolder,
			section: "BY PROJECT",
			icon:    "◉",
			color:   "emerald",
			label:   b.label,
			badge:   fmt.Sprintf("%d", len(b.items)),
			detail:  detail,
			target:  navTarget{level: levelProject, key: b.id, label: b.label},
		}
		if needle.finds(b.id, b.label, detail) {
			out = append(out, row)
		}
	}
	return out
}

func buildProjectPromptsRows(summarize []domain.Record, projectID, parentLabel string, needle lookup, projByID map[string]domain.Record, s page.Snapshot) []navRow {
	out := []navRow{backRow(parentLabel)}
	var matched []domain.Record
	for _, rec := range summarize {
		if promptProjectID(rec) == projectID {
			matched = append(matched, rec)
		}
	}
	title := projectID
	if pr, ok := projByID[projectID]; ok && pr.Title() != "" {
		title = pr.Title()
	}
	sec := strings.ToUpper(title) + " PROMPTS"
	for _, rec := range filterPrompts(matched, needle) {
		out = append(out, promptRow(rec, sec, projByID, s))
	}
	return out
}

type categoryBucket struct {
	name  string
	items []domain.Record
}

func collectCategoryBuckets(summarize []domain.Record) []categoryBucket {
	byName := map[string]*categoryBucket{}
	for _, rec := range summarize {
		for _, cat := range summarizeCategories(rec) {
			b, ok := byName[cat]
			if !ok {
				b = &categoryBucket{name: cat}
				byName[cat] = b
			}
			b.items = append(b.items, rec)
		}
	}
	buckets := make([]categoryBucket, 0, len(byName))
	for _, b := range byName {
		buckets = append(buckets, *b)
	}
	slices.SortFunc(buckets, func(a, b categoryBucket) int {
		return cmp.Or(
			cmp.Compare(len(b.items), len(a.items)),
			cmp.Compare(a.name, b.name),
		)
	})
	return buckets
}

func countSummarizeCategories(summarize []domain.Record) int {
	return len(collectCategoryBuckets(summarize))
}

func buildByCategoryRows(summarize []domain.Record, parentLabel string, needle lookup) []navRow {
	out := []navRow{backRow(parentLabel)}
	for _, b := range collectCategoryBuckets(summarize) {
		detail := b.items[0].Title()
		if len(b.items) > 1 {
			detail += fmt.Sprintf(" (+%d more)", len(b.items)-1)
		}
		label := titleWord(b.name)
		row := navRow{
			kind:    rowFolder,
			section: "BY CATEGORY",
			icon:    "♯",
			color:   "amber",
			label:   label,
			badge:   fmt.Sprintf("%d", len(b.items)),
			detail:  detail,
			target:  navTarget{level: levelCategory, key: b.name, label: label},
		}
		if needle.finds(b.name, label, detail) {
			out = append(out, row)
		}
	}
	return out
}

func buildCategoryPromptsRows(summarize []domain.Record, catName, parentLabel string, needle lookup, projByID map[string]domain.Record, s page.Snapshot) []navRow {
	out := []navRow{backRow(parentLabel)}
	want := strings.ToLower(strings.TrimSpace(catName))
	var matched []domain.Record
	for _, rec := range summarize {
		if slices.Contains(summarizeCategories(rec), want) {
			matched = append(matched, rec)
		}
	}
	sec := strings.ToUpper(want) + " SUMMARIZE PROMPTS"
	for _, rec := range filterPrompts(matched, needle) {
		out = append(out, promptRow(rec, sec, projByID, s))
	}
	return out
}

func buildFlatFolderRows(recs []domain.Record, section, parentLabel string, needle lookup, projByID map[string]domain.Record, s page.Snapshot) []navRow {
	out := []navRow{backRow(parentLabel)}
	for _, rec := range filterPrompts(recs, needle) {
		out = append(out, promptRow(rec, section, projByID, s))
	}
	return out
}

func titleWord(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "_", " "))
	if s == "" {
		return ""
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

func prefillPropsForContext(level navLevelKind, key string, focused *navRow) map[string]any {
	props := map[string]any{
		"category":  "general",
		"scopeKind": "general",
	}
	switch level {
	case levelRoot:
		if focused != nil && focused.kind == rowFolder && focused.target.level == levelSummarize {
			props["category"] = "summarize"
		}
	case levelSummarize:
		props["category"] = "summarize"
		props["scopeKind"] = "general"
		if focused != nil && focused.kind == rowFolder {
			switch focused.target.level {
			case levelByKind:
				props["scopeKind"] = "kind"
			case levelByProject:
				props["scopeKind"] = "project"
			case levelByCategory:
				props["scopeKind"] = "category"
			}
		}
	case levelByKind:
		props["category"] = "summarize"
		props["scopeKind"] = "kind"
		if focused != nil && focused.kind == rowFolder && focused.target.key != "" {
			props["targetKind"] = focused.target.key
		}
	case levelKind:
		props["category"] = "summarize"
		props["scopeKind"] = "kind"
		if key != "" {
			props["targetKind"] = key
		}
	case levelByProject:
		props["category"] = "summarize"
		props["scopeKind"] = "project"
		if focused != nil && focused.kind == rowFolder && focused.target.key != "" {
			props["projectId"] = focused.target.key
		}
	case levelProject:
		props["category"] = "summarize"
		props["scopeKind"] = "project"
		if key != "" {
			props["projectId"] = key
		}
	case levelByCategory:
		props["category"] = "summarize"
		props["scopeKind"] = "category"
		if focused != nil && focused.kind == rowFolder && focused.target.key != "" {
			props["group"] = focused.target.key
		}
	case levelCategory:
		props["category"] = "summarize"
		props["scopeKind"] = "category"
		if key != "" {
			props["group"] = key
		}
	case levelGeneral, levelAll:
		props["category"] = "general"
		props["scopeKind"] = "general"
	}
	return props
}
