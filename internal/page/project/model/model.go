// Package model builds the structured Project Show sections, official vs suggested context
// ranking, styled open/done task splits, and newest-to-oldest project dots strip.
package model

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/project/dirs"
)

const (
	TabReview, TabContext, TabTracked, TabRules, TabOverview = "review", "context", "tracked", "rules", "overview"
	GroupByType, GroupTimeline, GroupOfficial                = "by_type", "timeline", "official"
	stUnreviewed, stAdded, stContext, stDismissed, stIgnored = "unreviewed", "added", "context", "dismissed", "ignored"
)

var (
	contextKinds = []string{"context", "document", "code_file", "link", "snippet", "page", "pr", "artifact", "file", "image"}
	reviewKinds  = []string{"context", "document", "code_file", "link", "snippet", "page"}
	extraKinds   = []string{"lane", "pane", "decision", "question"}
)

// Counts reports tab badge and header totals for the Project Show page.
type Counts struct {
	review, context, tracked, rules, overview int
	openTasks, doneTasks, baseDirs, sparseDir int
	official, suggested                       int
}

func (c Counts) Review() int     { return c.review }
func (c Counts) Context() int    { return c.context }
func (c Counts) Tracked() int    { return c.tracked }
func (c Counts) Rules() int      { return c.rules }
func (c Counts) Overview() int   { return c.overview }
func (c Counts) OpenTasks() int  { return c.openTasks }
func (c Counts) DoneTasks() int  { return c.doneTasks }
func (c Counts) BaseDirs() int   { return c.baseDirs }
func (c Counts) SparseDirs() int { return c.sparseDir }
func (c Counts) Official() int   { return c.official }
func (c Counts) Suggested() int  { return c.suggested }

// DotEntry is one project dot ordered newest-to-oldest left-to-right.
type DotEntry struct {
	record                        domain.Record
	icon, kindLabel, color, title string
	status                        string
	updatedAt                     time.Time
}

func (d DotEntry) Record() domain.Record { return d.record }
func (d DotEntry) Icon() string          { return d.icon }
func (d DotEntry) KindLabel() string     { return d.kindLabel }
func (d DotEntry) Color() string         { return d.color }
func (d DotEntry) Title() string         { return d.title }
func (d DotEntry) Status() string        { return d.status }
func (d DotEntry) UpdatedAt() time.Time  { return d.updatedAt }

// before orders dots newest first.
func (d DotEntry) before(o DotEntry) bool {
	if !d.updatedAt.Equal(o.updatedAt) {
		return d.updatedAt.After(o.updatedAt)
	}
	return d.record.Ref().String() < o.record.Ref().String()
}

// Item is one clickable/focusable ref-pill item inside a Project Show section card.
type Item struct {
	key, icon, kindLabel, color, title, badge, dirPath string
	record                                             domain.Record
	freq                                               int
	starred, pinned, done                              bool
	isDir, isBaseDir, isCWD                            bool
	isOfficial, isSuggested, isDismissed               bool
	isRule, reviewable                                 bool
}

func (i Item) Key() string           { return i.key }
func (i Item) Record() domain.Record { return i.record }
func (i Item) Icon() string          { return i.icon }
func (i Item) KindLabel() string     { return i.kindLabel }
func (i Item) Color() string         { return i.color }
func (i Item) Title() string         { return i.title }
func (i Item) Badge() string         { return i.badge }
func (i Item) DirPath() string       { return i.dirPath }
func (i Item) Freq() int             { return i.freq }
func (i Item) Starred() bool         { return i.starred }
func (i Item) Pinned() bool          { return i.pinned }
func (i Item) Done() bool            { return i.done }
func (i Item) IsDir() bool           { return i.isDir }
func (i Item) IsBaseDir() bool       { return i.isBaseDir }
func (i Item) IsCWD() bool           { return i.isCWD }
func (i Item) IsOfficial() bool      { return i.isOfficial }
func (i Item) IsSuggested() bool     { return i.isSuggested }
func (i Item) IsDismissed() bool     { return i.isDismissed }
func (i Item) IsRule() bool          { return i.isRule }
func (i Item) Reviewable() bool      { return i.reviewable }

// PillLabel formats an item as "(ICON NOUN_NAME) Title".
func (i Item) PillLabel() string {
	return "(" + strings.TrimSpace(i.icon+" "+i.kindLabel) + ") " + i.title
}

// curated is the item with its place in the project context: dismissed, official or, with
// neither, suggested with its score as the badge.
func (i Item) curated(official, dismissed bool, score int) Item {
	i.isDismissed, i.isOfficial, i.isSuggested = dismissed, official, !dismissed && !official
	switch {
	case dismissed:
		i.badge = cmp.Or(i.badge, "DISMISSED")
	case i.isSuggested && score > 0:
		i.badge = fmt.Sprintf("×%d", score)
	}
	return i
}

// matches reports whether the kind filter and the lower-case search q leave the item.
func (i Item) matches(filterKind, q string) bool {
	if filterKind != "" && i.record.Kind != filterKind && !(filterKind == "dir" && i.isDir) {
		return false
	}
	return q == "" || strings.Contains(strings.ToLower(i.title+" "+i.kindLabel+" "+i.badge+" "+i.dirPath+" "+i.record.StringProp("url")+" "+i.record.StringProp("path")), q)
}

func (i Item) newerThan(o Item) bool { return i.record.UpdatedAt.After(o.record.UpdatedAt) }

// standsBefore orders pinned items first, then starred ones, then the newest.
func (i Item) standsBefore(o Item) bool {
	if i.pinned != o.pinned {
		return i.pinned
	}
	if i.starred != o.starred {
		return i.starred
	}
	return i.newerThan(o)
}

// usedMoreThan orders by reference count, then starred items first, then the newest.
func (i Item) usedMoreThan(o Item) bool {
	if i.freq != o.freq {
		return i.freq > o.freq
	}
	if i.starred != o.starred {
		return i.starred
	}
	return i.newerThan(o)
}

// Section is one bordered card on the Project Show page, paginated by ui.project_page_size.
type Section struct {
	id, title, subtitle, tone string
	items                     []Item
	pageIdx, pageSize         int
}

func (s Section) ID() string       { return s.id }
func (s Section) Title() string    { return s.title }
func (s Section) Subtitle() string { return s.subtitle }
func (s Section) Tone() string     { return s.tone }
func (s Section) Total() int       { return len(s.items) }
func (s Section) PageSize() int    { return max(1, s.pageSize) }
func (s Section) TotalPages() int {
	if len(s.items) == 0 {
		return 1
	}
	ps := max(1, s.pageSize)
	return (len(s.items) + ps - 1) / ps
}
func (s Section) Page() int { return max(0, min(s.pageIdx, s.TotalPages()-1)) }
func (s Section) PageItems() []Item {
	if len(s.items) == 0 {
		return nil
	}
	ps := max(1, s.pageSize)
	start := s.Page() * ps
	return s.items[start:min(len(s.items), start+ps)]
}

// Snapshot holds all computed Project Show data for one frame.
type Snapshot struct {
	project    domain.Record
	sections   []Section
	dots       []DotEntry
	baseDirs   []dirs.Entry
	sparseDirs []dirs.Entry
	counts     Counts
	kinds      []string
	pageSize   int
}

func (s Snapshot) Project() domain.Record   { return s.project }
func (s Snapshot) Sections() []Section      { return s.sections }
func (s Snapshot) Dots() []DotEntry         { return s.dots }
func (s Snapshot) BaseDirs() []dirs.Entry   { return s.baseDirs }
func (s Snapshot) SparseDirs() []dirs.Entry { return s.sparseDirs }
func (s Snapshot) Counts() Counts           { return s.counts }
func (s Snapshot) Kinds() []string          { return s.kinds }
func (s Snapshot) PageSize() int            { return s.pageSize }

// Build computes the Project Show Snapshot for projID, honoring tab, inline filter,
// grouping mode, live search, and per-section pagination.
func Build(s page.Snapshot, projID, tab, filterKind, groupMode, search string, pages map[string]int) Snapshot {
	if s == nil {
		return Snapshot{pageSize: 10}
	}
	proj := resolveProject(s, projID)
	if proj.ID == "" {
		return Snapshot{pageSize: dirs.PageSize(s)}
	}
	ps := dirs.PageSize(s)
	offSet := dirs.ToSet(dirs.StringListProp(proj, "officialContext"))
	disSet := dirs.ToSet(dirs.StringListProp(proj, "dismissedContext"))
	freq := frequencyMap(s)

	var allRecs []domain.Record
	seenAll := map[domain.Ref]bool{}
	track := func(r domain.Record) {
		if r.ID != "" && !seenAll[r.Ref()] {
			seenAll[r.Ref()] = true
			allRecs = append(allRecs, r)
		}
	}

	var reviewItems, trackedItems, dismissedItems, officialItems, suggestedItems []Item
	seenCtx := map[domain.Ref]bool{}
	for _, kind := range contextKinds {
		for _, rec := range s.Find(kind, "") {
			if rec.BoolProp("archived") || seenCtx[rec.Ref()] || !belongsToProject(s, rec, proj.ID) {
				continue
			}
			seenCtx[rec.Ref()] = true
			track(rec)
			rs, refStr := reviewStatus(rec), rec.Ref().String()
			inRev := slices.Contains(reviewKinds, kind)
			isDis := disSet[refStr] || rs == stDismissed || rs == stIgnored
			isOff := !isDis && (offSet[refStr] || rs == stContext || rec.BoolProp("pinned") || strings.TrimSpace(rec.StringProp("promptId")) != "")
			score := freq[rec.Ref()] + dirs.IntProp(rec, "useCount")

			it := makeItem(s, rec, score, inRev).curated(isOff, isDis, score)
			if isDis {
				dismissedItems = append(dismissedItems, it)
			} else if isOff {
				officialItems = append(officialItems, it)
			} else {
				suggestedItems = append(suggestedItems, it)
			}
			if inRev {
				switch rs {
				case stAdded:
					trackedItems = append(trackedItems, it)
				case stContext, stDismissed, stIgnored:
				default:
					if !disSet[refStr] {
						reviewItems = append(reviewItems, it)
					}
				}
			}
		}
	}

	var dirRecs []domain.Record
	for _, rec := range s.Find("dir", "") {
		if !rec.BoolProp("archived") && belongsToProject(s, rec, proj.ID) {
			dirRecs = append(dirRecs, rec)
			track(rec)
		}
	}
	baseDirs, sparseDirs := dirs.Classify(proj, dirRecs)

	var openTasks, doneTasks []Item
	for _, rec := range s.TaskTree() {
		if rec.BoolProp("archived") || !belongsToProject(s, rec, proj.ID) {
			continue
		}
		track(rec)
		if it := makeTaskItem(s, rec); it.Done() {
			doneTasks = append(doneTasks, it)
		} else {
			openTasks = append(openTasks, it)
		}
	}

	var extraRel []Item
	for _, kind := range extraKinds {
		for _, rec := range s.Find(kind, "") {
			if !rec.BoolProp("archived") && belongsToProject(s, rec, proj.ID) {
				track(rec)
				extraRel = append(extraRel, makeItem(s, rec, freq[rec.Ref()], false))
			}
		}
	}

	var ruleItems []Item
	for rec := range s.Records("ignore_rule") {
		if rp := strings.TrimSpace(rec.StringProp("projectId")); !rec.BoolProp("archived") && (rp == "" || rp == proj.ID) {
			ruleItems = append(ruleItems, makeRuleItem(s, rec))
		}
	}

	sortStandard(reviewItems)
	sortStandard(trackedItems)
	sortStandard(officialItems)
	sortByFreq(suggestedItems)
	sortStandard(dismissedItems)
	sortStandard(ruleItems)
	sortOpenTasks(openTasks)
	sortByUpdated(doneTasks)
	sortByUpdated(extraRel)

	counts := Counts{
		review: len(reviewItems), context: len(officialItems) + len(suggestedItems),
		tracked: len(trackedItems), rules: len(ruleItems),
		overview:  len(dirRecs) + len(openTasks) + len(doneTasks) + len(dismissedItems),
		openTasks: len(openTasks), doneTasks: len(doneTasks),
		baseDirs: len(baseDirs), sparseDir: len(sparseDirs),
		official: len(officialItems), suggested: len(suggestedItems),
	}

	dots := buildProjectDots(s, proj, allRecs, filterKind)
	kinds := availableKinds(allRecs, len(baseDirs)+len(sparseDirs) > 0)
	q := strings.ToLower(strings.TrimSpace(search))
	keep := func(items []Item) []Item { return filterItems(items, filterKind, q) }
	mkSec := func(id, title, sub, tone string, items []Item) Section {
		return Section{id: id, title: title, subtitle: sub, tone: tone, items: items, pageIdx: pages[id], pageSize: ps}
	}
	var sections []Section
	add := func(sec Section) {
		if sec.Total() > 0 {
			sections = append(sections, sec)
		}
	}

	switch cmp.Or(tab, TabReview) {
	case TabReview:
		add(mkSec("review", "Unreviewed Captures", "triage & curate", "cyan", keep(reviewItems)))
	case TabContext:
		if groupMode == GroupTimeline {
			merged := append(slices.Clone(officialItems), suggestedItems...)
			sortByUpdated(merged)
			add(mkSec("ctx_timeline", "Project Context — Newest to Oldest", "all context, docs, links & PRs", "emerald", keep(merged)))
		} else {
			sections = append(sections, groupByType("off", "★ Official", "pinned / promoted", "emerald", keep(officialItems), ps, pages)...)
			sections = append(sections, groupByType("sug", "✦ Suggested", "ranked by reference count", "amber", keep(suggestedItems), ps, pages)...)
		}
	case TabTracked:
		add(mkSec("tracked", "Tracked Items", "curated project references", "amber", keep(trackedItems)))
	case TabRules:
		add(mkSec("rules", "Ignore Rules", "glob / regex / hash filters", "rose", filterItems(ruleItems, "", q)))
	case TabOverview:
		if filterKind == "" || filterKind == "dir" {
			add(mkSec("dirs_base", "Base Directories", "git repos & worktrees · preferred for agents", "emerald", keep(dirItems(s, baseDirs))))
			add(mkSec("dirs_sparse", "Sparse Directories", "sub-directories · deprioritized for agents", "amber", keep(dirItems(s, sparseDirs))))
		}
		if filterKind == "" || filterKind == "task" {
			add(mkSec("tasks_open", "Open Tasks", fmt.Sprintf("%d active", len(openTasks)), "cyan", keep(openTasks)))
			add(mkSec("tasks_done", "Done Tasks", fmt.Sprintf("%d completed", len(doneTasks)), "muted", keep(doneTasks)))
		}
		if groupMode == GroupOfficial {
			add(mkSec("ov_official", "★ Official Context", "promoted project context", "emerald", keep(officialItems)))
			add(mkSec("ov_suggested", "✦ Suggested Context", "ranked by frequency", "amber", keep(suggestedItems)))
		} else {
			allRel := append(append(slices.Clone(officialItems), suggestedItems...), extraRel...)
			if groupMode == GroupTimeline {
				sortByUpdated(allRel)
				add(mkSec("ov_recent", "Related Records — Newest to Oldest", "all linked nouns", "violet", keep(allRel)))
			} else {
				sections = append(sections, groupByType("rel", "Related", "linked records", "violet", keep(allRel), ps, pages)...)
			}
		}
		add(mkSec("dismissed", "Dismissed & Ignored", "hidden from suggestions", "rose", keep(dismissedItems)))
	}

	return Snapshot{
		project: proj, sections: sections, dots: dots,
		baseDirs: baseDirs, sparseDirs: sparseDirs, counts: counts, kinds: kinds, pageSize: ps,
	}
}

func groupByType(prefix, head, sub, tone string, items []Item, ps int, pages map[string]int) []Section {
	byKind := map[string][]Item{}
	var order []string
	for _, it := range items {
		k := it.Record().Kind
		if _, ok := byKind[k]; !ok {
			order = append(order, k)
		}
		byKind[k] = append(byKind[k], it)
	}
	out := make([]Section, 0, len(order))
	for _, k := range order {
		id := prefix + "_" + k
		out = append(out, Section{id: id, title: head + " · " + dirs.PluralKind(k), subtitle: sub, tone: tone, items: byKind[k], pageIdx: pages[id], pageSize: ps})
	}
	return out
}

func resolveProject(s page.Snapshot, projID string) domain.Record {
	if projID != "" {
		if proj, ok := s.Record(domain.Ref{Kind: "project", ID: projID}); ok && proj.ID != "" {
			return proj
		}
	}
	for p := range s.Records("project") {
		if !p.BoolProp("archived") {
			return p
		}
	}
	return domain.Record{}
}

func belongsToProject(s page.Snapshot, rec domain.Record, projID string) bool {
	return strings.TrimSpace(rec.StringProp("projectId")) == projID ||
		slices.ContainsFunc(s.Projects(rec.Ref()), func(p domain.Record) bool { return p.ID == projID })
}

func frequencyMap(s page.Snapshot) map[domain.Ref]int {
	freq := map[domain.Ref]int{}
	for _, rel := range s.Relations("") {
		freq[rel.From]++
		freq[rel.To]++
	}
	return freq
}

func buildProjectDots(s page.Snapshot, proj domain.Record, recs []domain.Record, filterKind string) []DotEntry {
	seen := map[domain.Ref]bool{proj.Ref(): true}
	var out []DotEntry
	for _, r := range recs {
		if r.ID == "" || seen[r.Ref()] || (filterKind != "" && r.Kind != filterKind) {
			continue
		}
		seen[r.Ref()] = true
		icon, color := s.Style(r.Kind)
		ts := r.UpdatedAt
		if ts.IsZero() {
			ts = r.CreatedAt
		}
		out = append(out, DotEntry{
			record: r, icon: cmp.Or(strings.TrimSpace(icon), "◆"), kindLabel: dirs.ShortKind(r.Kind),
			color: cmp.Or(strings.TrimSpace(color), "cyan"), title: cmp.Or(strings.TrimSpace(r.Title()), r.ID),
			status: cmp.Or(strings.TrimSpace(r.StringProp("status")), strings.TrimSpace(r.StringProp("runStatus"))), updatedAt: ts,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].before(out[j]) })
	return out
}

func availableKinds(recs []domain.Record, hasDirs bool) []string {
	have := map[string]bool{}
	for _, r := range recs {
		have[r.Kind] = true
	}
	if hasDirs {
		have["dir"] = true
	}
	var out []string
	for _, k := range []string{"task", "context", "document", "link", "pr", "dir", "code_file", "pane", "lane"} {
		if have[k] {
			out = append(out, k)
		}
	}
	return out
}

func filterItems(items []Item, filterKind, q string) []Item {
	if filterKind == "" && q == "" {
		return items
	}
	var out []Item
	for _, it := range items {
		if it.matches(filterKind, q) {
			out = append(out, it)
		}
	}
	return out
}

func dirItems(s page.Snapshot, list []dirs.Entry) []Item {
	out := make([]Item, 0, len(list))
	for _, d := range list {
		rec := d.Record()
		if !d.HasRecord() {
			rec = domain.Record{Kind: "dir", ID: d.Path(), Props: map[string]any{"title": d.Path(), "path": d.Path()}}
		}
		icon, color, badge := "◇", "amber", "SPARSE"
		if d.IsBase() {
			icon, color, badge = "⊞", "emerald", "BASE"
			if d.IsCWD() {
				badge = "★ CWD"
			}
		}
		out = append(out, Item{
			key: "dir:" + d.Path(), record: rec, icon: icon, kindLabel: "Dir", color: color, title: d.Label(),
			badge: badge, dirPath: d.Path(), starred: d.HasRecord() && s.Starred(d.Record()),
			isDir: true, isBaseDir: d.IsBase(), isCWD: d.IsCWD(),
		})
	}
	return out
}

func makeItem(s page.Snapshot, rec domain.Record, freq int, reviewable bool) Item {
	icon, color := s.Style(rec.Kind)
	var tags []string
	if rec.BoolProp("pinned") {
		tags = append(tags, "PIN")
	}
	if freq > 0 {
		tags = append(tags, fmt.Sprintf("×%d", freq))
	}
	return Item{
		key: rec.Ref().String(), record: rec, icon: cmp.Or(strings.TrimSpace(icon), "◆"), kindLabel: dirs.ShortKind(rec.Kind),
		color: cmp.Or(strings.TrimSpace(color), "cyan"), title: cmp.Or(strings.TrimSpace(rec.Title()), dirs.ShortKind(rec.Kind)),
		badge: strings.Join(tags, " "), freq: freq, starred: s.Starred(rec), pinned: rec.BoolProp("pinned"), reviewable: reviewable,
	}
}

func makeTaskItem(s page.Snapshot, rec domain.Record) Item {
	st := strings.ToLower(strings.TrimSpace(rec.StringProp("status")))
	done := IsTaskDone(st)
	glyph, color := taskStatusStyle(st)
	badge := strings.ToUpper(strings.TrimSpace(rec.StringProp("priority")))
	if st != "" && !done {
		badge = strings.TrimSpace(st + " " + badge)
	}
	return Item{
		key: rec.Ref().String(), record: rec, icon: glyph, kindLabel: "Task", color: color,
		title: cmp.Or(strings.TrimSpace(rec.Title()), "Task"), badge: badge, starred: s.Starred(rec), pinned: rec.BoolProp("pinned"), done: done,
	}
}

func makeRuleItem(s page.Snapshot, rec domain.Record) Item {
	mk := strings.ToUpper(cmp.Or(strings.TrimSpace(rec.StringProp("matchKind")), "glob"))
	state := "ON"
	if rec.Props["enabled"] != nil && !rec.BoolProp("enabled") {
		state = "OFF"
	}
	return Item{
		key: rec.Ref().String(), record: rec, icon: "⊘", kindLabel: mk, color: "rose",
		title: cmp.Or(strings.TrimSpace(rec.Title()), rec.StringProp("pattern")), badge: state, starred: s.Starred(rec), isRule: true,
	}
}

// IsTaskDone reports whether status represents a completed/closed task.
func IsTaskDone(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "completed", "closed", "cancelled", "canceled":
		return true
	}
	return false
}

func taskStatusStyle(st string) (string, string) {
	switch st {
	case "in_progress", "running", "working":
		return "●", "emerald"
	case "review":
		return "◎", "violet"
	case "blocked", "failed":
		return "⊘", "rose"
	case "done", "completed", "closed", "cancelled", "canceled":
		return "✓", "muted"
	default:
		return "○", "amber"
	}
}

func sortStandard(items []Item) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].standsBefore(items[j]) })
}

func sortByFreq(items []Item) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].usedMoreThan(items[j]) })
}

func sortOpenTasks(items []Item) {
	rank := map[string]int{"in_progress": 0, "running": 0, "working": 0, "review": 1, "blocked": 2}
	of := func(it Item) int {
		if r, ok := rank[strings.ToLower(strings.TrimSpace(it.Record().StringProp("status")))]; ok {
			return r
		}
		return 3
	}
	sort.SliceStable(items, func(i, j int) bool {
		if ri, rj := of(items[i]), of(items[j]); ri != rj {
			return ri < rj
		}
		return items[i].newerThan(items[j])
	})
}

func sortByUpdated(items []Item) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].newerThan(items[j]) })
}

func reviewStatus(rec domain.Record) string {
	return cmp.Or(strings.ToLower(strings.TrimSpace(rec.StringProp("reviewStatus"))), stUnreviewed)
}

func ShortKind(kind string) string { return dirs.ShortKind(kind) }
