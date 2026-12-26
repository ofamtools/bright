package domain

import (
	"cmp"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// MaxAutoTags caps the number of semantic feature/topic tags produced per summary run.
const MaxAutoTags = 4

// CanonicalFeatureTags are the core semantic feature/topic tags preferred by both
// headless summary agents and the deterministic heuristic auto-tagger.
var CanonicalFeatureTags = []string{
	"tasks",
	"navigation",
	"agents",
	"pipelines",
	"data",
	"files",
	"summary",
	"attachments",
	"scope",
	"bug",
	"ui",
	"perf",
}

var structuralTagSet = map[string]bool{
	"ai":             true,
	"binding":        true,
	"document":       true,
	"draft":          true,
	"harness":        true,
	"lane":           true,
	"link":           true,
	"mode":           true,
	"noun":           true,
	"pane":           true,
	"pipeline":       true,
	"pomodoro":       true,
	"pr":             true,
	"profile":        true,
	"project":        true,
	"prompt":         true,
	"question":       true,
	"decision":       true,
	"record":         true,
	"schedule":       true,
	"service":        true,
	"setting":        true,
	"slack_message":  true,
	"slack-message":  true,
	"snippet":        true,
	"step_signal":    true,
	"step-signal":    true,
	"summary_report": true,
	"summary-report": true,
	"tag":            true,
	"task":           true,
	"theme":          true,
	"today-sweep":    true,
	"turn":           true,
	"video":          true,
	"view":           true,
}

type heuristicTagRule struct {
	tag      string
	keywords []string
}

var heuristicTagRules = []heuristicTagRule{
	{tag: "bug", keywords: []string{"bug", "fix", "fixed", "crash", "panic", "error", "broken", "regression", "race", "deadlock", "flaky", "failing", "failure"}},
	{tag: "perf", keywords: []string{"perf", "performance", "latency", "slow", "cpu", "memory", "benchmark", "debounce", "throttle", "cache", "optimize", "optimization"}},
	{tag: "ui", keywords: []string{"ui", "tui", "layout", "render", "renderer", "modal", "theme", "color", "focus", "viewport", "scroll", "border", "gutter", "highlight", "sidebar", "overlay", "badge"}},
	{tag: "tasks", keywords: []string{"task", "tasks", "subtask", "subtasks", "outliner", "today", "checklist", "todo", "backlog", "priority"}},
	{tag: "navigation", keywords: []string{"nav", "navigation", "keymap", "keybind", "keybinding", "binding", "bindings", "shortcut", "jump", "route", "tab", "fuzzy", "finder"}},
	{tag: "agents", keywords: []string{"agent", "agents", "harness", "claude", "codex", "gemini", "pty", "pane", "panes", "spawn", "prompt", "turn", "turns", "reply", "worker"}},
	{tag: "pipelines", keywords: []string{"pipeline", "pipelines", "stage", "stages", "workflow", "schedule", "cron", "trigger"}},
	{tag: "data", keywords: []string{"data", "store", "sqlite", "schema", "record", "records", "relation", "relations", "query", "migration", "seed", "graph"}},
	{tag: "files", keywords: []string{"file", "files", "diff", "patch", "picker", "directory", "filepath", "filesystem"}},
	{tag: "summary", keywords: []string{"summary", "summarize", "summarizer", "summarization", "digest", "report", "tldr", "autotag", "auto-tag", "tagging", "tagger"}},
	{tag: "attachments", keywords: []string{"attachment", "attachments", "upload", "image", "screenshot", "media", "paste", "clipboard"}},
	{tag: "scope", keywords: []string{"scope", "scoped", "filter", "filtering", "workspace", "context"}},
	{tag: "lanes", keywords: []string{"lane", "lanes", "workstream", "wave", "forest", "orchestrate", "orchestrator"}},
	{tag: "feed", keywords: []string{"feed", "unread", "inbox", "notification", "stream"}},
	{tag: "mcp", keywords: []string{"mcp", "json-rpc", "jsonrpc", "tool", "tools"}},
	{tag: "cli", keywords: []string{"cli", "subcommand", "flag", "flags", "command"}},
	{tag: "testing", keywords: []string{"test", "tests", "testing", "archtest", "coverage", "unit-test", "integration"}},
	{tag: "docs", keywords: []string{"doc", "docs", "readme", "markdown", "changelog", "guide", "documentation"}},
	{tag: "config", keywords: []string{"config", "setting", "settings", "opt-out", "preference"}},
	{tag: "git", keywords: []string{"git", "branch", "commit", "merge", "rebase", "pull-request"}},
	{tag: "worktree", keywords: []string{"worktree", "worktrees"}},
	{tag: "security", keywords: []string{"security", "secret", "secrets", "auth", "oauth", "codesign", "permission", "token"}},
	{tag: "refactor", keywords: []string{"refactor", "encapsulation", "cleanup", "decouple", "extract"}},
	{tag: "release", keywords: []string{"release", "version", "install", "upgrade", "daemon", "deploy"}},
}

// IsStructuralTag reports whether a tag is a record-kind or internal structural tag
// that should not be propagated as a semantic feature/topic tag.
func IsStructuralTag(tag string) bool {
	norm := strings.ToLower(NormalizeTagName(tag))
	if norm == "" {
		return true
	}
	return structuralTagSet[norm]
}

// NormalizeAutoTag normalizes a generated or suggested tag into a concise lowercase slug.
func NormalizeAutoTag(raw string) string {
	s := strings.ToLower(NormalizeTagName(raw))
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	lastDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == '/' || unicode.IsSpace(r):
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 32 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" || isAllDigits(out) {
		return ""
	}
	return out
}

// NormalizeAutoTags normalizes, deduplicates, and optionally caps a list of tags.
func NormalizeAutoTags(raw []string, limit int) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		norm := NormalizeAutoTag(item)
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// FilterSemanticTags normalizes tags and removes noisy structural/kind tags.
func FilterSemanticTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(tags))
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		norm := NormalizeAutoTag(raw)
		if norm == "" || IsStructuralTag(norm) || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// MergeRecordTags non-destructively merges incoming tags onto existing record tags.
// All existing tags are preserved; only new unique normalized tags are added.
// Returns the sorted merged tag list and whether any new tag was appended.
func MergeRecordTags(existing, incoming []string) ([]string, bool) {
	seen := make(map[string]bool, len(existing)+len(incoming))
	out := make([]string, 0, len(existing)+len(incoming))
	for _, raw := range existing {
		norm := NormalizeTagName(raw)
		if norm == "" {
			continue
		}
		key := strings.ToLower(norm)
		if !seen[key] {
			seen[key] = true
			out = append(out, norm)
		}
	}
	changed := false
	for _, raw := range incoming {
		norm := NormalizeTagName(raw)
		if norm == "" {
			continue
		}
		key := strings.ToLower(norm)
		if !seen[key] {
			seen[key] = true
			out = append(out, norm)
			changed = true
		}
	}
	sort.Strings(out)
	return out, changed
}

// PromptTagHints combines canonical feature tags with existing workspace tags
// (filtering structural tags and bounding count) for injection into summarizer prompts.
func PromptTagHints(existingTags []string) []string {
	const maxHints = 24
	seen := make(map[string]bool, maxHints)
	out := make([]string, 0, maxHints)
	add := func(raw string) {
		if len(out) >= maxHints {
			return
		}
		norm := NormalizeAutoTag(raw)
		if norm == "" || IsStructuralTag(norm) || seen[norm] {
			return
		}
		seen[norm] = true
		out = append(out, norm)
	}
	for _, t := range CanonicalFeatureTags {
		add(t)
	}
	for _, t := range existingTags {
		add(t)
	}
	return out
}

// InferHeuristicTags deterministically infers 1-4 concise lowercase feature/topic tags
// from title and text, preferring relevant existing canonical/workspace tags.
func InferHeuristicTags(title, text string, existingTags []string) []string {
	titleNorm := strings.TrimSpace(title)
	textNorm := strings.TrimSpace(text)
	if titleNorm == "" && textNorm == "" {
		return nil
	}

	titleTokens := tokenizeTagText(titleNorm)
	textTokens := tokenizeTagText(textNorm)
	titleLower := strings.ToLower(titleNorm)
	textLower := strings.ToLower(textNorm)

	existingSet := make(map[string]bool, len(existingTags))
	for _, raw := range existingTags {
		norm := NormalizeAutoTag(raw)
		if norm != "" && !IsStructuralTag(norm) {
			existingSet[norm] = true
		}
	}

	canonicalRank := make(map[string]int, len(CanonicalFeatureTags))
	for i, c := range CanonicalFeatureTags {
		canonicalRank[c] = i + 1
	}

	scores := map[string]int{}
	addScore := func(tag string, pts int) {
		norm := NormalizeAutoTag(tag)
		if norm == "" || IsStructuralTag(norm) || pts <= 0 {
			return
		}
		scores[norm] += pts
	}

	// 1. Explicit #hashtag mentions in title and text.
	for _, ht := range extractHashtags(titleNorm) {
		addScore(ht, 6)
	}
	for _, ht := range extractHashtags(textNorm) {
		addScore(ht, 4)
	}

	// 2. Curated canonical & domain feature keyword rules.
	for _, rule := range heuristicTagRules {
		pts := 0
		for _, kw := range rule.keywords {
			if matchesTagKeyword(kw, titleLower, titleTokens) {
				pts += 4
			} else if matchesTagKeyword(kw, textLower, textTokens) {
				pts += 2
			}
			if pts >= 10 {
				break
			}
		}
		if pts > 0 {
			if existingSet[rule.tag] {
				pts += 2
			}
			addScore(rule.tag, pts)
		}
	}

	// 3. Direct reuse of existing workspace tags mentioned in title or text.
	for tag := range existingSet {
		if matchesTagKeyword(tag, titleLower, titleTokens) {
			addScore(tag, 5)
		} else if matchesTagKeyword(tag, textLower, textTokens) {
			addScore(tag, 3)
		}
	}

	if len(scores) == 0 {
		return nil
	}

	type scoredTag struct {
		tag      string
		score    int
		existing bool
		canon    int
	}
	ranked := make([]scoredTag, 0, len(scores))
	for tag, sc := range scores {
		cr := canonicalRank[tag]
		if cr == 0 {
			cr = 999
		}
		ranked = append(ranked, scoredTag{
			tag:      tag,
			score:    sc,
			existing: existingSet[tag],
			canon:    cr,
		})
	}
	slices.SortFunc(ranked, func(a, b scoredTag) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		if a.existing != b.existing {
			if a.existing {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.canon, b.canon); c != 0 {
			return c
		}
		return cmp.Compare(a.tag, b.tag)
	})

	limit := min(MaxAutoTags, len(ranked))
	out := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		out = append(out, ranked[i].tag)
	}
	return out
}

// BuildOutgoingPromptSummary produces a fast, deterministic 1-line summary for an outgoing prompt.
func BuildOutgoingPromptSummary(prompt string) string {
	line := firstMeaningfulLine(prompt)
	line = strings.TrimLeft(line, "#*-•> \t")
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}
	return trimLine(line, 120)
}

func tokenizeTagText(s string) map[string]bool {
	tokens := map[string]bool{}
	if s == "" {
		return tokens
	}
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tok := strings.Trim(cur.String(), "-")
			if tok != "" {
				tokens[tok] = true
				if strings.ContainsRune(tok, '-') {
					for _, part := range strings.Split(tok, "-") {
						if len(part) >= 2 {
							tokens[part] = true
						}
					}
				}
			}
			cur.Reset()
		}
	}
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}

func matchesTagKeyword(kw, lowerText string, tokens map[string]bool) bool {
	if kw == "" || lowerText == "" {
		return false
	}
	if tokens[kw] {
		return true
	}
	if strings.ContainsRune(kw, '-') {
		spaced := strings.ReplaceAll(kw, "-", " ")
		if strings.Contains(lowerText, spaced) || strings.Contains(lowerText, kw) {
			return true
		}
	}
	return false
}

func extractHashtags(s string) []string {
	if !strings.ContainsRune(s, '#') {
		return nil
	}
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] != '#' {
			continue
		}
		if i > 0 {
			prev := rune(s[i-1])
			if unicode.IsLetter(prev) || unicode.IsDigit(prev) || prev == '#' {
				continue
			}
		}
		j := i + 1
		for j < len(s) {
			ch := s[j]
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
				j++
			} else {
				break
			}
		}
		if j <= i+1 {
			continue
		}
		raw := s[i+1 : j]
		if isHexColor(raw) || isAllDigits(raw) {
			continue
		}
		if norm := NormalizeAutoTag(raw); norm != "" && !IsStructuralTag(norm) {
			out = append(out, norm)
		}
		i = j - 1
	}
	return out
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isHexColor(s string) bool {
	if len(s) != 3 && len(s) != 6 {
		return false
	}
	for _, r := range strings.ToLower(s) {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

func parseSummaryTagsField(raw any) []string {
	switch v := raw.(type) {
	case []string:
		return NormalizeAutoTags(v, MaxAutoTags)
	case []any:
		list := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(FormatValue(item)); s != "" {
				list = append(list, s)
			}
		}
		return NormalizeAutoTags(list, MaxAutoTags)
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return NormalizeAutoTags(strings.Split(v, ","), MaxAutoTags)
	default:
		return nil
	}
}
