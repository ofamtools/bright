package project

import (
	"cmp"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/o-tui/value"
)

const (
	tabReview, tabContext, tabTracked, tabRules, tabOverview                     = "review", "context", "tracked", "rules", "overview"
	statusUnreviewed, statusAdded, statusContext, statusDismissed, statusIgnored = "unreviewed", "added", "context", "dismissed", "ignored"
)

var (
	tabOrder    = []string{tabReview, tabContext, tabTracked, tabRules, tabOverview}
	reviewKinds = []string{"context", "document", "code_file", "link", "snippet", "page"}
)

type itemRow struct {
	Key, Section, KindLabel, KindColor, Title, Meta string
	Record                                          domain.Record
	Starred, Pinned, HasHash, Reviewable            bool
	IsRule, Dismissed                               bool
}

type tabCounts struct{ Review, Context, Tracked, Rules, Overview int }

// loadProjectItems reads every noun without the filters of the window: a project shows what is in
// it, also while the window is filtered to another one.
func loadProjectItems(s page.Snapshot, projID, tab string) (domain.Record, []itemRow, tabCounts) {
	var proj domain.Record
	if s == nil {
		return proj, nil, tabCounts{}
	}
	if projID != "" {
		proj, _ = s.Record(domain.Ref{Kind: "project", ID: projID})
	}
	if proj.ID == "" {
		for p := range s.Records("project") {
			if !p.BoolProp("archived") {
				proj, projID = p, p.ID
				break
			}
		}
	}
	if projID == "" {
		return proj, nil, tabCounts{}
	}

	var reviewRows, ctxRows, trackedRows, dismissedRows, ruleRows, overviewRows []itemRow
	seen := map[domain.Ref]bool{}
	for _, kind := range reviewKinds {
		for _, rec := range s.Find(kind, "") {
			if rec.BoolProp("archived") || seen[rec.Ref()] || !belongsToProject(s, rec, projID) {
				continue
			}
			seen[rec.Ref()] = true
			r := buildItemRow(s, rec, "", true)
			switch effectiveReviewStatus(rec) {
			case statusContext:
				ctxRows = append(ctxRows, r)
			case statusAdded:
				trackedRows = append(trackedRows, r)
			case statusDismissed, statusIgnored:
				r.Section, r.Dismissed = "DISMISSED & IGNORED", true
				dismissedRows = append(dismissedRows, r)
			default:
				reviewRows = append(reviewRows, r)
			}
		}
	}
	for rec := range s.Records("ignore_rule") {
		if rp := strings.TrimSpace(rec.StringProp("projectId")); !rec.BoolProp("archived") && (rp == "" || rp == projID) {
			ruleRows = append(ruleRows, buildRuleRow(s, rec))
		}
	}
	for _, part := range []struct {
		section string
		records []domain.Record
	}{{"DIRECTORIES", s.Find("dir", "")}, {"TASKS", s.TaskTree()}} {
		for _, rec := range part.records {
			if !rec.BoolProp("archived") && belongsToProject(s, rec, projID) {
				overviewRows = append(overviewRows, buildItemRow(s, rec, part.section, false))
			}
		}
	}
	for _, list := range []*[]itemRow{&reviewRows, &ctxRows, &trackedRows, &ruleRows, &dismissedRows} {
		sortItemRows(*list)
	}
	overviewRows = append(overviewRows, dismissedRows...)
	counts := tabCounts{len(reviewRows), len(ctxRows), len(trackedRows), len(ruleRows), len(overviewRows)}
	byTab := map[string][]itemRow{tabReview: reviewRows, tabContext: ctxRows, tabTracked: trackedRows, tabRules: ruleRows, tabOverview: overviewRows}
	return proj, byTab[cmp.Or(tab, tabReview)], counts
}

func belongsToProject(s page.Snapshot, rec domain.Record, projID string) bool {
	if strings.TrimSpace(rec.StringProp("projectId")) == projID {
		return true
	}
	return slices.ContainsFunc(s.Projects(rec.Ref()), func(p domain.Record) bool { return p.ID == projID })
}

func effectiveReviewStatus(rec domain.Record) string {
	return cmp.Or(strings.ToLower(strings.TrimSpace(rec.StringProp("reviewStatus"))), statusUnreviewed)
}

func buildItemRow(s page.Snapshot, rec domain.Record, section string, reviewable bool) itemRow {
	icon, color := s.Style(rec.Kind)
	pinned, hasHash := rec.BoolProp("pinned"), strings.TrimSpace(rec.StringProp("contentHash")) != ""
	var tags []string
	if pinned {
		tags = append(tags, "PIN")
	}
	if hasHash {
		tags = append(tags, "DEDUP")
	}
	if rs := effectiveReviewStatus(rec); rs == statusDismissed || rs == statusIgnored {
		tags = append(tags, strings.ToUpper(rs))
	} else if st := strings.TrimSpace(rec.StringProp("status")); st != "" && rec.Kind == "task" {
		tags = append(tags, st)
	}
	return itemRow{
		Key: rec.Ref().String(), Section: section, Record: rec,
		KindLabel: strings.TrimSpace(icon + " " + shortKindLabel(rec.Kind)), KindColor: cmp.Or(color, "cyan"),
		Title: cmp.Or(strings.TrimSpace(rec.Title()), humanKind(rec.Kind)), Meta: strings.Join(tags, " · "),
		Starred: s.Starred(rec), Pinned: pinned, HasHash: hasHash, Reviewable: reviewable,
	}
}

func buildRuleRow(s page.Snapshot, rec domain.Record) itemRow {
	mk := strings.ToUpper(cmp.Or(strings.TrimSpace(rec.StringProp("matchKind")), "glob"))
	state, scope := "ON", "global"
	if rec.Props["enabled"] != nil && !rec.BoolProp("enabled") {
		state = "OFF"
	}
	if strings.TrimSpace(rec.StringProp("projectId")) != "" {
		scope = "project"
	}
	return itemRow{
		Key: rec.Ref().String(), Record: rec, KindLabel: "⊘ " + mk, KindColor: "rose",
		Title: cmp.Or(strings.TrimSpace(rec.Title()), rec.StringProp("pattern")), Meta: state + " · " + scope,
		Starred: s.Starred(rec), IsRule: true,
	}
}

func sortItemRows(rows []itemRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Pinned != rows[j].Pinned {
			return rows[i].Pinned
		}
		if rows[i].Starred != rows[j].Starred {
			return rows[i].Starred
		}
		return rows[i].Record.UpdatedAt.After(rows[j].Record.UpdatedAt)
	})
}

func toDeclarativeLines(rows []itemRow) []declarative.Line {
	lines := make([]declarative.Line, len(rows))
	for i, r := range rows {
		row, begins, first := r, r.Section != "" && (i == 0 || rows[i-1].Section != r.Section), i == 0
		lines[i] = declarative.Line{
			Key: row.Key, Section: row.Section, Record: row.Record,
			Values: func() []value.Field {
				return []value.Field{
					declarative.Flag("starred", row.Starred), declarative.Flag("begins", begins), declarative.Flag("first", first),
					declarative.Text("groupTitle", row.Section), declarative.Toned("kindBadge", row.KindLabel, row.KindColor),
					declarative.Text("title", row.Title), declarative.Text("meta", row.Meta),
				}
			},
		}
	}
	return lines
}

func previewFields(r itemRow, has bool) []value.Field {
	if !has {
		return []value.Field{
			declarative.Text("pTitle", "No item selected"), declarative.Text("pBadges", ""),
			declarative.Flag("hasPath", false), declarative.Flag("hasHash", false), declarative.Flag("hasBody", false),
		}
	}
	rec, badges := r.Record, []string{r.KindLabel}
	if r.IsRule {
		state := "enabled"
		if rec.Props["enabled"] != nil && !rec.BoolProp("enabled") {
			state = "disabled"
		}
		badges = append(badges, state)
		if tk := strings.TrimSpace(rec.StringProp("targetKind")); tk != "" {
			badges = append(badges, "kind: "+humanKind(tk))
		}
	} else {
		badges = append(badges, "review: "+effectiveReviewStatus(rec))
		if r.Pinned {
			badges = append(badges, "pinned")
		}
		if r.Starred {
			badges = append(badges, "starred")
		}
	}
	loc := cmp.Or(strings.TrimSpace(rec.StringProp("pattern")), strings.TrimSpace(rec.StringProp("path")), strings.TrimSpace(rec.StringProp("url")))
	hashLabel := ""
	if hash := strings.TrimSpace(rec.StringProp("contentHash")); hash != "" {
		if len(hash) > 16 {
			hash = hash[:16] + "…"
		}
		hashLabel = "Content hash: " + hash
	}
	body := strings.TrimSpace(cmp.Or(rec.StringProp("body"), rec.StringProp("code"), rec.StringProp("summary"), rec.StringProp("reason"), rec.StringProp("description")))
	if runes := []rune(body); len(runes) > 900 {
		body = string(runes[:900]) + "…"
	}
	return []value.Field{
		declarative.Text("pTitle", r.Title), declarative.Text("pBadges", strings.Join(badges, " · ")),
		declarative.Flag("hasPath", loc != ""), declarative.Text("pPath", loc),
		declarative.Flag("hasHash", hashLabel != ""), declarative.Text("pHash", hashLabel),
		declarative.Flag("hasBody", body != ""), declarative.Text("pBody", body),
	}
}

func shortKindLabel(kind string) string {
	labels := map[string]string{"context": "Context", "document": "Document", "code_file": "Code", "link": "Link", "snippet": "Snippet", "page": "Page", "dir": "Folder", "task": "Task"}
	return cmp.Or(labels[kind], humanKind(kind))
}

func humanKind(kind string) string {
	if kind == "" {
		return "Item"
	}
	s := strings.ReplaceAll(kind, "_", " ")
	return strings.ToUpper(s[:1]) + s[1:]
}

func stepTab(cur string, step int) string {
	n := len(tabOrder)
	return tabOrder[((max(0, slices.Index(tabOrder, cur))+step)%n+n)%n]
}

func emptyMessage(tab string) string {
	msgs := map[string]string{
		tabReview:  "All caught up — no unreviewed items in this project.",
		tabContext: "No curated context items yet. Press c on an item in Review to add it to context.",
		tabTracked: "No tracked items yet. Press a, p, or s on an item in Review.",
		tabRules:   "No ignore rules yet. Press n to create a hash, regex, or glob rule.",
	}
	return cmp.Or(msgs[tab], "No directories, tasks, or dismissed items in this project.")
}

func hintForTab(tab string) string {
	switch tab {
	case tabRules:
		return "j/k rule · n new rule · space on/off · enter open · tab view · esc back"
	case tabOverview:
		return "j/k item · enter open · r restore to review · tab view · esc back"
	default:
		return "a add · p add+pin · s add+star · c context · x dismiss · I ignore+rule · enter open · tab view · esc back"
	}
}
