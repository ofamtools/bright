package review

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-hostkit/dedup"
)

var matcherCache struct {
	mu      sync.RWMutex
	store   *store.Store
	epoch   int64
	matcher *dedup.IgnoreMatcher
}

const (
	SettingContentHashDedup   = "signals.content_hash_dedup"
	SettingIgnoreRulesEnabled = "signals.ignore_rules_enabled"
	SettingProjectReviewPage  = "ui.project_review_page"
)

// CheckResult reports whether a candidate capture should be dropped (ignored),
// deduplicated against an existing record, or created with its computed contentHash.
type CheckResult struct {
	Ignored     bool
	Duplicate   bool
	Existing    domain.Record
	ContentHash string
	ValueLen    int
	MatchedRule dedup.Rule
}

// BoolSetting reads a boolean setting from st, falling back when absent or unreadable.
func BoolSetting(ctx context.Context, st *store.Store, id string, fallback bool) bool {
	if st == nil {
		return fallback
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return fallback
	}
	val, ok := rec.Prop("value")
	if !ok || val == nil {
		return fallback
	}
	switch b := val.(type) {
	case bool:
		return b
	case string:
		s := strings.ToLower(strings.TrimSpace(b))
		if s == "" {
			return fallback
		}
		return s != "false" && s != "0" && s != "no" && s != "off"
	default:
		return fallback
	}
}

// LoadMatcher loads all active non-archived ignore_rule records into a compiled IgnoreMatcher,
// cached per (store, epoch) so repeated capture checks within one scan avoid redundant queries
// and regex recompilation.
func LoadMatcher(ctx context.Context, st *store.Store) *dedup.IgnoreMatcher {
	if st == nil {
		return nil
	}
	epoch := st.Epoch()
	matcherCache.mu.RLock()
	if matcherCache.store == st && matcherCache.epoch == epoch {
		m := matcherCache.matcher
		matcherCache.mu.RUnlock()
		return m
	}
	matcherCache.mu.RUnlock()

	rules, err := st.List(ctx, domain.Query{Kind: dedup.IgnoreRuleKind})
	if err != nil {
		return nil
	}
	var m *dedup.IgnoreMatcher
	if len(rules) > 0 {
		m = domain.NewIgnoreMatcher(rules)
	}
	matcherCache.mu.Lock()
	matcherCache.store = st
	matcherCache.epoch = epoch
	matcherCache.matcher = m
	matcherCache.mu.Unlock()
	return m
}

// CheckCapture computes contentHash, evaluates ignore rules, and checks for existing
// non-archived duplicates (or previously ignored records) of the same kind.
func CheckCapture(ctx context.Context, st *store.Store, kind string, props map[string]any, projectIDs []string) CheckResult {
	hash, vlen := dedup.ComputeContentHash(kind, props, nil)
	res := CheckResult{ContentHash: hash, ValueLen: vlen}
	if st == nil {
		return res
	}
	if BoolSetting(ctx, st, SettingIgnoreRulesEnabled, true) {
		if m := LoadMatcher(ctx, st); m != nil {
			if rule, ok := m.Match(kind, hash, props, projectIDs...); ok {
				res.Ignored = true
				res.MatchedRule = rule
				return res
			}
		}
	}
	if hash == "" || !dedup.IsReviewableKind(kind) || !BoolSetting(ctx, st, SettingContentHashDedup, true) {
		return res
	}
	recs, err := st.List(ctx, domain.Query{Kind: kind, Filters: map[string]string{"contentHash": hash}})
	if err != nil || len(recs) == 0 {
		return res
	}
	for _, existing := range recs {
		if existing.BoolProp("archived") {
			continue
		}
		if existing.StringProp("reviewStatus") == dedup.ReviewIgnored {
			res.Ignored = true
			res.Existing = existing
			res.MatchedRule = dedup.Rule{Title: "Previously ignored content", MatchKind: dedup.MatchKindHash, Pattern: hash}
			return res
		}
		if vlen > len(hash) || len(projectIDs) == 0 || recordInAnyProject(ctx, st, existing, projectIDs) {
			res.Duplicate = true
			res.Existing = existing
			return res
		}
	}
	return res
}

// IsIgnoredRecord reports whether an already-stored record is marked ignored or matches active ignore rules.
func IsIgnoredRecord(ctx context.Context, st *store.Store, rec domain.Record, projectIDs []string) bool {
	if rec.StringProp("reviewStatus") == dedup.ReviewIgnored {
		return true
	}
	if st == nil || !BoolSetting(ctx, st, SettingIgnoreRulesEnabled, true) {
		return false
	}
	hash := strings.TrimSpace(rec.StringProp("contentHash"))
	if hash == "" {
		hash, _ = dedup.ComputeContentHash(rec.Kind, rec.Props, nil)
	}
	if m := LoadMatcher(ctx, st); m != nil {
		_, matched := m.Match(rec.Kind, hash, rec.Props, projectIDs...)
		return matched
	}
	return false
}

// StampCapture populates contentHash and default reviewStatus="unreviewed" on props for reviewable kinds.
func StampCapture(kind string, props map[string]any, hash string) {
	if props == nil || !dedup.IsReviewableKind(kind) {
		return
	}
	if hash != "" {
		props["contentHash"] = hash
	}
	if s, _ := props["reviewStatus"].(string); strings.TrimSpace(s) == "" {
		props["reviewStatus"] = dedup.ReviewUnreviewed
	}
}

// ExcludeFromProjectContext reports whether rec should be omitted from project.context by default.
func ExcludeFromProjectContext(rec domain.Record, includeDismissed bool) bool {
	if includeDismissed {
		return false
	}
	rs := rec.StringProp("reviewStatus")
	return rs == dedup.ReviewDismissed || rs == dedup.ReviewIgnored
}

func recordInAnyProject(ctx context.Context, st *store.Store, rec domain.Record, projectIDs []string) bool {
	if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" && slices.Contains(projectIDs, pid) {
		return true
	}
	rels, err := st.Related(ctx, rec.Ref(), "")
	if err != nil {
		return false
	}
	for _, rel := range rels {
		if rel.Edge != "in_project" && rel.Edge != "projectId" {
			continue
		}
		other := rel.To
		if other == rec.Ref() {
			other = rel.From
		}
		if other.Kind == "project" && slices.Contains(projectIDs, other.ID) {
			return true
		}
	}
	return false
}

// ReviewItem updates reviewStatus (plus optional pin/star/project association) and creates an
// ignore_rule automatically when status == "ignored".
func ReviewItem(ctx context.Context, st *store.Store, args map[string]any) (rec domain.Record, createdRule *domain.Record, msg string, err error) {
	kind := strings.TrimSpace(domain.FormatValue(args["kind"]))
	id := strings.TrimSpace(domain.FormatValue(args["id"]))
	status := strings.ToLower(strings.TrimSpace(domain.FormatValue(args["status"])))
	if kind == "" || id == "" {
		return domain.Record{}, nil, "", errors.New("kind and id are required")
	}
	if !dedup.ValidReviewStatus(status) {
		return domain.Record{}, nil, "", fmt.Errorf("invalid review status %q (want added, context, dismissed, ignored, or unreviewed)", status)
	}
	ref := domain.Ref{Kind: kind, ID: id}
	existing, err := st.Get(ctx, ref)
	if err != nil {
		return domain.Record{}, nil, "", err
	}
	hash := strings.TrimSpace(existing.StringProp("contentHash"))
	if hash == "" {
		hash, _ = dedup.ComputeContentHash(existing.Kind, existing.Props, nil)
	}
	pin := argBool(args, "pin")
	star := argBool(args, "star")
	projID := strings.TrimSpace(domain.FormatValue(args["projectId"]))

	patch := map[string]any{"reviewStatus": status}
	if hash != "" && existing.StringProp("contentHash") == "" {
		patch["contentHash"] = hash
	}
	if pin {
		patch["pinned"] = true
	}
	if star {
		patch["starred"] = true
	}
	if projID != "" && strings.TrimSpace(existing.StringProp("projectId")) == "" {
		if nounRec, nerr := st.Get(ctx, domain.Ref{Kind: "noun", ID: existing.Kind}); nerr == nil {
			if _, ok := nounRec.NounSchema().PropertySpec("projectId"); ok {
				patch["projectId"] = projID
			}
		}
	}
	rec, err = st.Patch(ctx, ref, patch)
	if err != nil {
		return domain.Record{}, nil, "", err
	}
	if (status == dedup.ReviewAdded || status == dedup.ReviewContext) && projID != "" {
		_, _ = st.Relate(ctx, ref, "in_project", domain.Ref{Kind: "project", ID: projID}, nil)
	}

	var notes []string
	notes = append(notes, status)
	if pin {
		notes = append(notes, "pinned")
	}
	if star {
		notes = append(notes, "starred")
	}
	if status == dedup.ReviewIgnored {
		ruleArgs := map[string]any{
			"title":      "Ignore: " + rec.Title(),
			"targetKind": rec.Kind,
			"projectId":  projID,
			"reason":     fmt.Sprintf("Ignored from project review (%s)", rec.Ref()),
		}
		if hash != "" {
			ruleArgs["matchKind"] = dedup.MatchKindHash
			ruleArgs["pattern"] = hash
		} else if target := cmp.Or(strings.TrimSpace(rec.StringProp("path")), strings.TrimSpace(rec.StringProp("url"))); target != "" {
			ruleArgs["matchKind"] = dedup.MatchKindGlob
			ruleArgs["pattern"] = target
		}
		if pat, _ := ruleArgs["pattern"].(string); pat != "" {
			if r, _, rerr := CreateIgnoreRule(ctx, st, ruleArgs); rerr == nil {
				createdRule = &r
				notes = append(notes, "ignore rule saved")
			}
		}
	}
	msg = fmt.Sprintf("%s -> %s", rec.Title(), strings.Join(notes, " · "))
	return rec, createdRule, msg, nil
}

// CreateIgnoreRule creates (or reuses an identical active) ignore_rule record.
func CreateIgnoreRule(ctx context.Context, st *store.Store, args map[string]any) (domain.Record, bool, error) {
	matchKind := strings.ToLower(strings.TrimSpace(cmp.Or(domain.FormatValue(args["matchKind"]), dedup.MatchKindGlob)))
	if !dedup.ValidMatchKind(matchKind) {
		return domain.Record{}, false, fmt.Errorf("invalid matchKind %q (want hash, regex, or glob)", matchKind)
	}
	pattern := strings.TrimSpace(domain.FormatValue(args["pattern"]))
	if pattern == "" {
		return domain.Record{}, false, errors.New("pattern is required")
	}
	if matchKind == dedup.MatchKindRegex {
		if _, err := regexp.Compile(pattern); err != nil {
			return domain.Record{}, false, fmt.Errorf("invalid regex pattern %q: %w", pattern, err)
		}
	}
	if matchKind == dedup.MatchKindHash {
		pattern = strings.ToLower(pattern)
	}
	targetKind := strings.TrimSpace(domain.FormatValue(args["targetKind"]))
	projectID := strings.TrimSpace(domain.FormatValue(args["projectId"]))
	reason := strings.TrimSpace(domain.FormatValue(args["reason"]))
	title := strings.TrimSpace(domain.FormatValue(args["title"]))
	if title == "" {
		short := pattern
		if r := []rune(short); len(r) > 36 {
			short = string(r[:36]) + "…"
		}
		title = fmt.Sprintf("Ignore %s: %s", matchKind, short)
	}

	if existing, err := st.List(ctx, domain.Query{Kind: dedup.IgnoreRuleKind}); err == nil {
		for _, r := range existing {
			if r.BoolProp("archived") {
				continue
			}
			if strings.EqualFold(r.StringProp("matchKind"), matchKind) &&
				r.StringProp("pattern") == pattern &&
				strings.EqualFold(r.StringProp("targetKind"), targetKind) &&
				r.StringProp("projectId") == projectID {
				return r, true, nil
			}
		}
	}

	props := map[string]any{
		"title":      title,
		"matchKind":  matchKind,
		"pattern":    pattern,
		"targetKind": targetKind,
		"projectId":  projectID,
		"enabled":    true,
		"reason":     reason,
	}
	rec, err := st.Create(ctx, dedup.IgnoreRuleKind, "", props)
	if err != nil {
		return domain.Record{}, false, err
	}
	if projectID != "" {
		_, _ = st.Relate(ctx, rec.Ref(), "in_project", domain.Ref{Kind: "project", ID: projectID}, nil)
	}
	return rec, false, nil
}

// ListIgnoreRules lists non-archived ignore_rule records optionally filtered by projectId (includes global) and matchKind.
func ListIgnoreRules(ctx context.Context, st *store.Store, projectID, matchKind string) ([]domain.Record, error) {
	all, err := st.List(ctx, domain.Query{Kind: dedup.IgnoreRuleKind})
	if err != nil {
		return nil, err
	}
	projectID = strings.TrimSpace(projectID)
	matchKind = strings.ToLower(strings.TrimSpace(matchKind))
	var out []domain.Record
	for _, r := range all {
		if r.BoolProp("archived") {
			continue
		}
		if projectID != "" {
			if rp := strings.TrimSpace(r.StringProp("projectId")); rp != "" && rp != projectID {
				continue
			}
		}
		if matchKind != "" && !strings.EqualFold(r.StringProp("matchKind"), matchKind) {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].Title()) < strings.ToLower(out[j].Title())
	})
	return out, nil
}

// DispatchAction executes project.review_item, ignore_rule.create, or ignore_rule.list.
func DispatchAction(ctx context.Context, st *store.Store, actionID string, args map[string]any) (msg string, done any, data any, err error) {
	switch actionID {
	case "project.review_item":
		rec, rule, m, rerr := ReviewItem(ctx, st, args)
		if rerr != nil {
			return "", nil, nil, rerr
		}
		if rule != nil {
			return m, map[string]any{"record": rec, "ignoreRule": *rule}, rec, nil
		}
		return m, rec, rec, nil
	case "ignore_rule.create":
		rec, reused, cerr := CreateIgnoreRule(ctx, st, args)
		if cerr != nil {
			return "", nil, nil, cerr
		}
		if reused {
			return fmt.Sprintf("Reused existing ignore rule %q", rec.Title()), rec, rec, nil
		}
		return fmt.Sprintf("Created ignore rule %q (%s)", rec.Title(), rec.StringProp("matchKind")), rec, rec, nil
	case "ignore_rule.list":
		rules, lerr := ListIgnoreRules(ctx, st, domain.FormatValue(args["projectId"]), domain.FormatValue(args["matchKind"]))
		if lerr != nil {
			return "", nil, nil, lerr
		}
		return fmt.Sprintf("%d ignore rule(s)", len(rules)), nil, rules, nil
	default:
		return "", nil, nil, fmt.Errorf("unknown review action %q", actionID)
	}
}

func argBool(args map[string]any, key string) bool {
	if args == nil {
		return false
	}
	switch v := args[key].(type) {
	case bool:
		return v
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		return s == "true" || s == "1" || s == "yes"
	default:
		return false
	}
}
