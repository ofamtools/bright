package dedup

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	MaxHashFileBytes          = 1 << 20
	SettingContentHashDedup   = "signals.content_hash_dedup"
	SettingIgnoreRulesEnabled = "signals.ignore_rules_enabled"
	SettingProjectReviewPage  = "ui.project_review_page"

	ReviewUnreviewed = "unreviewed"
	ReviewAdded      = "added"
	ReviewContext    = "context"
	ReviewDismissed  = "dismissed"
	ReviewIgnored    = "ignored"

	MatchKindHash  = "hash"
	MatchKindRegex = "regex"
	MatchKindGlob  = "glob"

	IgnoreRuleKind = "ignore_rule"
)

// IsReviewableKind reports whether kind participates in content-hash dedup and project review.
func IsReviewableKind(kind string) bool {
	switch kind {
	case "context", "document", "code_file", "link", "snippet", "page":
		return true
	default:
		return false
	}
}

// ValidReviewStatus reports whether status is a known reviewStatus enum value.
func ValidReviewStatus(status string) bool {
	switch status {
	case ReviewUnreviewed, ReviewAdded, ReviewContext, ReviewDismissed, ReviewIgnored:
		return true
	default:
		return false
	}
}

// ValidMatchKind reports whether matchKind is a supported ignore_rule matcher kind.
func ValidMatchKind(matchKind string) bool {
	switch matchKind {
	case MatchKindHash, MatchKindRegex, MatchKindGlob:
		return true
	default:
		return false
	}
}

// ComputeContentHash extracts the primary content payload (value/body/code/url or file bytes at
// path, falling back to cleaned path) and returns its lowercase SHA-256 hex digest and payload length.
func ComputeContentHash(kind string, props map[string]any, readFile func(string) ([]byte, error)) (string, int) {
	if len(props) == 0 {
		return "", 0
	}
	for _, key := range []string{"value", "body", "code"} {
		if raw := strProp(props, key); strings.TrimSpace(raw) != "" {
			return sha256Hex([]byte(raw)), len(raw)
		}
	}
	if u := strings.TrimSpace(strProp(props, "url")); u != "" {
		return sha256Hex([]byte(u)), len(u)
	}
	if p := strings.TrimSpace(strProp(props, "path")); p != "" {
		clean := cleanPath(p)
		reader := readFile
		if reader == nil {
			reader = readBoundedFile
		}
		if data, err := reader(clean); err == nil && len(data) > 0 {
			return sha256Hex(data), len(data)
		}
		return sha256Hex([]byte(clean)), len(clean)
	}
	_ = kind
	return "", 0
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func cleanPath(raw string) string {
	p := strings.TrimSpace(raw)
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = filepath.Join(home, p[2:])
		}
	}
	return filepath.Clean(p)
}

func readBoundedFile(p string) ([]byte, error) {
	info, err := os.Stat(p)
	if err != nil || info.IsDir() || !info.Mode().IsRegular() {
		return nil, os.ErrNotExist
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, MaxHashFileBytes))
}

// Rule is a plain value representation of one ignore_rule record.
type Rule struct {
	ID         string
	Title      string
	MatchKind  string
	Pattern    string
	TargetKind string
	ProjectID  string
	Enabled    bool
	Reason     string
}

// RulesFrom builds a slice of Rule values from an indexed source of record IDs and props maps.
func RulesFrom(n int, at func(i int) (string, map[string]any)) []Rule {
	out := make([]Rule, 0, n)
	for i := range n {
		id, props := at(i)
		enabled := true
		if raw, ok := props["enabled"]; ok && raw != nil {
			enabled = boolProp(raw)
		}
		out = append(out, Rule{
			ID:         id,
			Title:      strProp(props, "title"),
			MatchKind:  strings.ToLower(strings.TrimSpace(strProp(props, "matchKind"))),
			Pattern:    strings.TrimSpace(strProp(props, "pattern")),
			TargetKind: strings.TrimSpace(strProp(props, "targetKind")),
			ProjectID:  strings.TrimSpace(strProp(props, "projectId")),
			Enabled:    enabled,
			Reason:     strings.TrimSpace(strProp(props, "reason")),
		})
	}
	return out
}

type compiledRule struct {
	rule Rule
	hash string
	re   *regexp.Regexp
	glob string
}

// IgnoreMatcher compiles enabled ignore rules and tests captured items by hash, regex, or glob.
// Strictly encapsulated: zero exported fields.
type IgnoreMatcher struct {
	rules []compiledRule
}

// NewIgnoreMatcher compiles all enabled rules into an immutable IgnoreMatcher.
func NewIgnoreMatcher(rules []Rule) *IgnoreMatcher {
	out := make([]compiledRule, 0, len(rules))
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		pat := strings.TrimSpace(r.Pattern)
		if pat == "" {
			continue
		}
		mk := strings.ToLower(strings.TrimSpace(r.MatchKind))
		switch mk {
		case MatchKindHash:
			out = append(out, compiledRule{rule: r, hash: strings.ToLower(pat)})
		case MatchKindRegex:
			re, err := regexp.Compile(pat)
			if err != nil {
				continue
			}
			out = append(out, compiledRule{rule: r, re: re})
		case MatchKindGlob:
			out = append(out, compiledRule{rule: r, glob: normalizeSlash(pat)})
		}
	}
	return &IgnoreMatcher{rules: out}
}

// Len returns the number of active compiled rules.
func (m *IgnoreMatcher) Len() int {
	if m == nil {
		return 0
	}
	return len(m.rules)
}

// Match reports whether an item matches any active ignore rule, respecting optional targetKind and projectId.
func (m *IgnoreMatcher) Match(kind, contentHash string, props map[string]any, projectIDs ...string) (Rule, bool) {
	if m == nil || len(m.rules) == 0 {
		return Rule{}, false
	}
	if pid := strings.TrimSpace(strProp(props, "projectId")); pid != "" && !slices.Contains(projectIDs, pid) {
		projectIDs = append(slices.Clone(projectIDs), pid)
	}
	hashLower := strings.ToLower(strings.TrimSpace(contentHash))
	regexTargets := collectProps(props, "path", "url", "title", "body", "value", "code")
	globTargets := collectProps(props, "path", "url", "title")

	for _, c := range m.rules {
		if c.rule.TargetKind != "" && !strings.EqualFold(c.rule.TargetKind, kind) {
			continue
		}
		if c.rule.ProjectID != "" && !slices.Contains(projectIDs, c.rule.ProjectID) {
			continue
		}
		switch c.rule.MatchKind {
		case MatchKindHash:
			if hashLower != "" && hashLower == c.hash {
				return c.rule, true
			}
		case MatchKindRegex:
			for _, t := range regexTargets {
				if c.re.MatchString(t) {
					return c.rule, true
				}
			}
		case MatchKindGlob:
			for _, t := range globTargets {
				if MatchGlob(c.glob, t) {
					return c.rule, true
				}
			}
		}
	}
	return Rule{}, false
}

// MatchGlob matches target against a glob pattern supporting ** across path segments as well as *, ?, and [...].
func MatchGlob(pattern, target string) bool {
	pat := normalizeSlash(strings.TrimSpace(pattern))
	tgt := normalizeSlash(strings.TrimSpace(target))
	if pat == "" || tgt == "" {
		return false
	}
	if !strings.Contains(pat, "/") && !strings.Contains(pat, "**") {
		if ok, _ := path.Match(pat, tgt); ok {
			return true
		}
		if ok, _ := path.Match(pat, path.Base(tgt)); ok {
			return true
		}
		return false
	}
	pSegs := splitSegments(pat)
	tSegs := splitSegments(tgt)
	return matchSegments(pSegs, tSegs)
}

func normalizeSlash(s string) string {
	return strings.ReplaceAll(s, "\\", "/")
}

func splitSegments(s string) []string {
	s = strings.TrimPrefix(s, "/")
	if s == "" {
		return nil
	}
	return strings.Split(s, "/")
}

func matchSegments(pat, tgt []string) bool {
	// Iterative DP matching pat[i:] against tgt[j:] with ** matching 0+ segments.
	n, m := len(pat), len(tgt)
	dp := make([]bool, m+1)
	dp[m] = true
	for i := n - 1; i >= 0; i-- {
		next := make([]bool, m+1)
		if pat[i] == "**" {
			next[m] = dp[m]
			for j := m - 1; j >= 0; j-- {
				next[j] = dp[j] || next[j+1]
			}
		} else {
			for j := m - 1; j >= 0; j-- {
				if ok, err := path.Match(pat[i], tgt[j]); err == nil && ok {
					next[j] = dp[j+1]
				}
			}
		}
		dp = next
	}
	return dp[0]
}

func collectProps(props map[string]any, keys ...string) []string {
	var out []string
	for _, k := range keys {
		if v := strings.TrimSpace(strProp(props, k)); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func strProp(props map[string]any, key string) string {
	if props == nil {
		return ""
	}
	s, _ := props[key].(string)
	return s
}

func boolProp(raw any) bool {
	switch b := raw.(type) {
	case bool:
		return b
	case string:
		s := strings.ToLower(strings.TrimSpace(b))
		return s != "false" && s != "0" && s != "no" && s != "off"
	default:
		return true
	}
}
