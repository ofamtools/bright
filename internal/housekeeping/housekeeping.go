// Package housekeeping scans the Store for data inconsistencies (unread records
// on archived/ended panes, auto-generated release/session pages, stuck working
// turns, orphan relations, and stale workflow state) and applies user-selected
// fixes strictly through Store public methods.
package housekeeping

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// Backing setting keys and fallback defaults (3-Bucket Rule).
const (
	SettingDefaultSelectSafe = "housekeeping.default_select_safe"
	SettingSampleLimit       = "housekeeping.sample_limit"
	DefaultSelectSafe        = true
	DefaultSampleLimit       = 8
)

// Canonical check IDs in display order.
const (
	CheckUnreadEndedPaneTurns          = "unread_ended_pane_turns"
	CheckUnreadEndedPaneAgentTasks     = "unread_ended_pane_agent_tasks"
	CheckUnreadEndedPaneSummaries      = "unread_ended_pane_summaries"
	CheckAutoEndedPanePages            = "auto_ended_pane_pages"
	CheckUnreadArchivedRecords         = "unread_archived_records"
	CheckUnreadDoneTaskComments        = "unread_done_task_comments"
	CheckWorkingEndedPaneTurns         = "working_ended_pane_turns"
	CheckOrphanRelations               = "orphan_relations"
	CheckUnreadRequestedEndedPanePages = "unread_requested_ended_pane_pages"
	CheckOpenEndedPaneAsks             = "open_ended_pane_asks"
	CheckUnreviewedEndedPaneArts       = "unreviewed_ended_pane_artifacts"
	CheckStaleEndedPaneLanes           = "stale_ended_pane_lanes"
)

// Sample is a human-readable preview of one affected record or relation edge.
type Sample struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Title string `json:"title"`
	Note  string `json:"note,omitempty"`
}

// Finding summarizes one detected inconsistency category.
type Finding struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Category    string   `json:"category"`
	Count       int      `json:"count"`
	SafeDefault bool     `json:"safeDefault"`
	FixSummary  string   `json:"fixSummary"`
	Samples     []Sample `json:"samples,omitempty"`
}

// Report is the read-only result of Scan.
type Report struct {
	TotalItems int       `json:"totalItems"`
	Findings   []Finding `json:"findings"`
}

// Find returns the Finding with the given check ID, if non-zero in this report.
func (r Report) Find(id string) (Finding, bool) {
	for _, f := range r.Findings {
		if f.ID == id {
			return f, true
		}
	}
	return Finding{}, false
}

// CountOf returns the finding count for check ID, or 0 if clean.
func (r Report) CountOf(id string) int { f, _ := r.Find(id); return f.Count }

// FixOptions controls which inconsistency checks Fix applies.
type FixOptions struct {
	Checks                []string
	All, SafeOnly, DryRun bool
}

// CheckResult reports how many items one check fixed (or would fix in DryRun).
type CheckResult struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Fixed      int    `json:"fixed"`
	FixSummary string `json:"fixSummary"`
}

// FixResult is the structured result of Fix.
type FixResult struct {
	DryRun     bool          `json:"dryRun,omitempty"`
	TotalFixed int           `json:"totalFixed"`
	ChecksRun  int           `json:"checksRun"`
	Results    []CheckResult `json:"results"`
}

type (
	applyFunc func(context.Context, *store.Store, time.Time, targetItem) error
	checkSpec struct {
		id, title, category, fixSummary string
		safeDefault                     bool
		collect                         func(*scanIndex) []targetItem
		apply                           applyFunc
	}
	targetItem struct {
		ref    domain.Ref
		rel    *domain.Relation
		sample Sample
	}
	scanIndex struct {
		allRecords           []domain.Record
		byKind               map[string][]domain.Record
		byRef                map[domain.Ref]domain.Record
		panesByID, tasksByID map[string]domain.Record
		relations            []domain.Relation
		liveByID             map[string]mux.PaneInfo
	}
)

var (
	endedPaneStatuses = []string{"exited", "closed", "dead", "stopped", "done", "ended", "archived", "failed"}
	doneTaskStatuses  = []string{"done", "completed", "cancelled", "canceled", "archived"}
	autoPageTags      = []string{"auto", "automated", "release", "repair"}
	autoTitleMarkers  = []string{"went out", "is installed", "repair", "limit", "release", "failure", "failed"}
)

var allChecks = []checkSpec{
	{CheckUnreadEndedPaneTurns, "Unread turns on archived/ended panes", "Read State", "Mark turns read", true, paneCheck([]string{"turn"}, false, isUnread), patchStatic(map[string]any{"unread": false})},
	{CheckUnreadEndedPaneAgentTasks, "Unread agent tasks on archived/ended panes", "Read State", "Mark agent tasks read", true, paneCheck([]string{"agent_task"}, false, isUnread), patchStatic(map[string]any{"unread": false})},
	{CheckUnreadEndedPaneSummaries, "Unread summaries on archived/ended panes", "Read State", "Mark summary reports read", true, (*scanIndex).collectUnreadEndedPaneSummaries, patchWithTime(summaryReadPatch)},
	{CheckAutoEndedPanePages, "Auto-generated pages from archived/ended panes", "Auto Pages", "Archive and mark read", true, (*scanIndex).collectAutoEndedPanePages, patchWithTime(archiveAutoPagePatch)},
	{CheckUnreadArchivedRecords, "Archived records still marked unread", "Read State", "Clear unread flag on archived records", true, (*scanIndex).collectUnreadArchivedRecords, patchStatic(map[string]any{"unread": false})},
	{CheckUnreadDoneTaskComments, "Unread comments on done/archived tasks", "Read State", "Mark task comments read", true, (*scanIndex).collectUnreadDoneTaskComments, patchStatic(map[string]any{"unread": false})},
	{CheckWorkingEndedPaneTurns, "Turns stuck working on archived/ended panes", "Stale Status", "Set turn status to done and mark read", true, paneCheck([]string{"turn"}, false, isWorkingTurn), patchStatic(map[string]any{"status": "done", "unread": false})},
	{CheckOrphanRelations, "Orphan relation edges to missing records", "Graph Integrity", "Remove dangling relation edges", true, (*scanIndex).collectOrphanRelations, applyUnrelate},
	{CheckUnreadRequestedEndedPanePages, "Owner-requested pages from archived/ended panes", "Workflow State", "Mark read only (never archives owner-requested pages)", false, paneCheck([]string{"page"}, false, isUnreadRequestedPage), patchWithTime(domain.PageSeen)},
	{CheckOpenEndedPaneAsks, "Open questions & decisions on archived/ended panes", "Workflow State", "Dismiss open asks and mark read", false, paneCheck([]string{"question", "decision"}, true, isOpenAsk), patchStatic(map[string]any{"status": "dismissed", "unread": false})},
	{CheckUnreviewedEndedPaneArts, "Unreviewed artifacts on archived/ended panes", "Workflow State", "Dismiss unreviewed artifacts", false, paneCheck([]string{"context", "document", "snippet", "link", "code_file"}, true, isUnreviewed), patchStatic(map[string]any{"reviewStatus": "dismissed"})},
	{CheckStaleEndedPaneLanes, "Lanes stuck running/planned on archived/ended panes", "Workflow State", "Park stale lanes", false, paneCheck([]string{"lane"}, false, isStaleLane), patchStatic(map[string]any{"laneStatus": "parked"})},
}

// KnownCheckIDs returns all canonical housekeeping check IDs in display order.
func KnownCheckIDs() []string {
	ids := make([]string, len(allChecks))
	for i, c := range allChecks {
		ids[i] = c.id
	}
	return ids
}

// IsPaneEnded reports whether a pane record is archived or its process has ended.
func IsPaneEnded(rec domain.Record, m mux.Backend) bool {
	var live map[string]mux.PaneInfo
	if m != nil {
		if info, ok := m.Get(rec.ID); ok {
			live = map[string]mux.PaneInfo{rec.ID: info}
		}
	}
	return isPaneEndedWithMap(rec, live)
}

// IsAutoGeneratedPage reports whether a page was auto-generated by Mabuchii
// (versioned release/repair/limit reports or daily session digests) rather than
// created in response to an owner request.
func IsAutoGeneratedPage(rec domain.Record) bool {
	if rec.Kind != "page" {
		return false
	}
	switch normLower(rec.StringProp("origin")) {
	case "auto":
		return true
	case "requested":
		return false
	}
	if normLower(rec.StringProp("pageKind")) == "extension" {
		return false
	}
	if slices.ContainsFunc(rec.Tags(), func(t string) bool { return slices.Contains(autoPageTags, normLower(t)) }) {
		return true
	}
	slug, title := normLower(cmp.Or(rec.StringProp("slug"), rec.ID)), normLower(rec.StringProp("title"))
	if strings.HasPrefix(slug, "release-report-") || strings.HasPrefix(slug, "daily-sessions-") ||
		strings.HasPrefix(slug, "daily-session-") || slug == "newest-version" ||
		strings.Contains(title, "went out with") || strings.HasPrefix(title, "daily sessions (") {
		return true
	}
	if len(title) >= 4 && title[0] == 'v' && title[1] >= '0' && title[1] <= '9' {
		if dot := strings.IndexByte(title, '.'); dot >= 2 && dot <= 5 {
			return slices.ContainsFunc(autoTitleMarkers, func(m string) bool { return strings.Contains(title, m) })
		}
	}
	return false
}

func isPaneEndedWithMap(rec domain.Record, liveByID map[string]mux.PaneInfo) bool {
	if rec.BoolProp("archived") {
		return true
	}
	if live, ok := liveByID[rec.ID]; ok {
		return !live.Alive
	}
	return slices.Contains(endedPaneStatuses, normLower(rec.StringProp("runStatus"))) ||
		slices.Contains(endedPaneStatuses, normLower(rec.StringProp("termStatus")))
}

// Scan inspects the store without mutating anything and returns all non-zero findings.
func Scan(ctx context.Context, st *store.Store, liveMux mux.Backend) (Report, error) {
	if st == nil {
		return Report{}, errors.New("housekeeping: store is required")
	}
	idx, err := buildScanIndex(ctx, st, liveMux)
	if err != nil {
		return Report{}, err
	}
	sampleLimit := readSampleLimit(ctx, st)
	report := Report{Findings: make([]Finding, 0, len(allChecks))}
	for _, spec := range allChecks {
		targets := spec.collect(idx)
		if len(targets) == 0 {
			continue
		}
		samples := make([]Sample, min(sampleLimit, len(targets)))
		for i := range samples {
			samples[i] = targets[i].sample
		}
		report.Findings = append(report.Findings, Finding{
			ID: spec.id, Title: spec.title, Category: spec.category, Count: len(targets),
			SafeDefault: spec.safeDefault, FixSummary: spec.fixSummary, Samples: samples,
		})
		report.TotalItems += len(targets)
	}
	return report, nil
}

// Fix applies only the checks selected by opts, using Store public methods only.
func Fix(ctx context.Context, st *store.Store, liveMux mux.Backend, opts FixOptions) (FixResult, error) {
	if st == nil {
		return FixResult{}, errors.New("housekeeping: store is required")
	}
	selected, err := resolveSelectedChecks(opts)
	if err != nil {
		return FixResult{}, err
	}
	idx, err := buildScanIndex(ctx, st, liveMux)
	if err != nil {
		return FixResult{}, err
	}
	now := time.Now().UTC()
	out := FixResult{DryRun: opts.DryRun, ChecksRun: len(selected), Results: make([]CheckResult, 0, len(selected))}
	for _, spec := range selected {
		targets := spec.collect(idx)
		fixed := len(targets)
		if !opts.DryRun {
			fixed = 0
			for _, t := range targets {
				if err := ctx.Err(); err != nil {
					return out, err
				}
				if err := spec.apply(ctx, st, now, t); err != nil && !errors.Is(err, store.ErrNotFound) {
					return out, fmt.Errorf("housekeeping %s: %w", spec.id, err)
				} else if err == nil {
					fixed++
				}
			}
		}
		out.TotalFixed += fixed
		out.Results = append(out.Results, CheckResult{ID: spec.id, Title: spec.title, Fixed: fixed, FixSummary: spec.fixSummary})
	}
	return out, nil
}

func resolveSelectedChecks(opts FixOptions) ([]checkSpec, error) {
	if len(opts.Checks) > 0 {
		wanted, known := make(map[string]bool, len(opts.Checks)), make(map[string]bool, len(allChecks))
		for _, c := range allChecks {
			known[c.id] = true
		}
		for _, raw := range opts.Checks {
			if id := strings.TrimSpace(raw); id != "" {
				if !known[id] {
					return nil, fmt.Errorf("unknown housekeeping check %q (valid: %s)", id, strings.Join(KnownCheckIDs(), ", "))
				}
				wanted[id] = true
			}
		}
		if len(wanted) == 0 {
			return nil, errors.New("housekeeping fix requires at least one check id, all=true, or safeOnly=true")
		}
		return filterChecks(func(c checkSpec) bool { return wanted[c.id] }), nil
	}
	if opts.All {
		return slices.Clone(allChecks), nil
	}
	if opts.SafeOnly {
		return filterChecks(func(c checkSpec) bool { return c.safeDefault }), nil
	}
	return nil, errors.New("housekeeping fix requires checks, all=true, or safeOnly=true")
}

func filterChecks(keep func(checkSpec) bool) []checkSpec {
	var out []checkSpec
	for _, c := range allChecks {
		if keep(c) {
			out = append(out, c)
		}
	}
	return out
}

func buildScanIndex(ctx context.Context, st *store.Store, liveMux mux.Backend) (*scanIndex, error) {
	all, err := st.List(ctx, domain.Query{IncludeArchived: true})
	if err != nil {
		return nil, err
	}
	rels, err := st.AllRelations(ctx)
	if err != nil {
		return nil, err
	}
	idx := &scanIndex{
		allRecords: all, byKind: make(map[string][]domain.Record), byRef: make(map[domain.Ref]domain.Record, len(all)),
		panesByID: make(map[string]domain.Record), tasksByID: make(map[string]domain.Record),
		relations: rels, liveByID: make(map[string]mux.PaneInfo),
	}
	for _, rec := range all {
		idx.byKind[rec.Kind] = append(idx.byKind[rec.Kind], rec)
		idx.byRef[rec.Ref()] = rec
		if rec.Kind == "pane" {
			idx.panesByID[rec.ID] = rec
		} else if rec.Kind == "task" {
			idx.tasksByID[rec.ID] = rec
		}
	}
	if liveMux != nil {
		for _, info := range liveMux.List() {
			idx.liveByID[info.ID] = info
		}
	}
	return idx, nil
}

func readSampleLimit(ctx context.Context, st *store.Store) int {
	if rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: SettingSampleLimit}); err == nil && rec.IntProp("value") > 0 {
		return rec.IntProp("value")
	}
	return DefaultSampleLimit
}

func (idx *scanIndex) endedPane(rawPaneID string) (domain.Record, bool) {
	id := normalizeRefID(rawPaneID, "pane")
	pane, ok := idx.panesByID[id]
	return pane, id != "" && ok && isPaneEndedWithMap(pane, idx.liveByID)
}

func normalizeRefID(raw, kind string) string {
	s, prefix := strings.TrimSpace(raw), kind+":"
	if len(s) > len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return strings.TrimSpace(s[len(prefix):])
	}
	return s
}

func normLower(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func paneCheck(kinds []string, prefixKind bool, match func(domain.Record) bool) func(*scanIndex) []targetItem {
	return func(idx *scanIndex) []targetItem { return idx.collectEndedPane(kinds, prefixKind, match) }
}

func (idx *scanIndex) collectEndedPane(kinds []string, prefixKind bool, match func(domain.Record) bool) []targetItem {
	var out []targetItem
	for _, kind := range kinds {
		for _, rec := range idx.byKind[kind] {
			if rec.BoolProp("archived") || !match(rec) {
				continue
			}
			if pane, ended := idx.endedPane(rec.StringProp("paneId")); ended {
				note := "pane: " + humanTitle(pane)
				if prefixKind {
					note = humanKind(kind) + " · " + note
				}
				out = append(out, recordTarget(rec, note))
			}
		}
	}
	return out
}

func isUnread(r domain.Record) bool { return r.BoolProp("unread") }
func isUnreadRequestedPage(r domain.Record) bool {
	return r.BoolProp("unread") && !IsAutoGeneratedPage(r)
}
func isUnreviewed(r domain.Record) bool {
	return normLower(r.StringProp("reviewStatus")) == "unreviewed"
}
func isWorkingTurn(r domain.Record) bool {
	s := normLower(r.StringProp("status"))
	return s == "working" || s == "running"
}
func isStaleLane(r domain.Record) bool {
	s := normLower(r.StringProp("laneStatus"))
	return s == "running" || s == "planned"
}
func isOpenAsk(r domain.Record) bool {
	s := normLower(r.StringProp("status"))
	return s == "open" || s == "pending" || s == "waiting" || (s == "" && strings.TrimSpace(r.StringProp("answer")) == "")
}

func (idx *scanIndex) collectAutoEndedPanePages() []targetItem {
	var out []targetItem
	for _, rec := range idx.byKind["page"] {
		if rec.BoolProp("archived") || rec.BoolProp("pinned") || !IsAutoGeneratedPage(rec) {
			continue
		}
		pid := normalizeRefID(rec.StringProp("paneId"), "pane")
		if pid == "" {
			out = append(out, recordTarget(rec, "auto-generated · no live pane"))
			continue
		}
		if live, ok := idx.liveByID[pid]; ok && live.Alive {
			if pane, has := idx.panesByID[pid]; !has || !pane.BoolProp("archived") {
				continue
			}
		}
		if pane, has := idx.panesByID[pid]; has {
			if isPaneEndedWithMap(pane, idx.liveByID) {
				out = append(out, recordTarget(rec, "auto-generated · pane: "+humanTitle(pane)))
			}
			continue
		}
		out = append(out, recordTarget(rec, "auto-generated · ended pane"))
	}
	return out
}

func (idx *scanIndex) collectUnreadEndedPaneSummaries() []targetItem {
	var out []targetItem
	for _, rec := range idx.byKind["summary_report"] {
		if rec.BoolProp("archived") || rec.BoolProp("read") {
			continue
		}
		paneID := normalizeRefID(rec.StringProp("paneId"), "pane")
		if paneID == "" {
			srcID, srcKind := strings.TrimSpace(rec.StringProp("sourceId")), normLower(rec.StringProp("sourceKind"))
			if srcID != "" && (srcKind == "" || srcKind == "pane" || strings.HasPrefix(strings.ToLower(srcID), "pane:")) {
				paneID = normalizeRefID(srcID, "pane")
			}
		}
		if pane, ended := idx.endedPane(paneID); ended {
			out = append(out, recordTarget(rec, "pane: "+humanTitle(pane)))
		}
	}
	return out
}

func (idx *scanIndex) collectUnreadArchivedRecords() []targetItem {
	var out []targetItem
	for _, rec := range idx.allRecords {
		if rec.BoolProp("archived") && rec.BoolProp("unread") {
			out = append(out, recordTarget(rec, "archived "+humanKind(rec.Kind)))
		}
	}
	return out
}

func (idx *scanIndex) collectUnreadDoneTaskComments() []targetItem {
	var out []targetItem
	for _, rec := range idx.byKind["comment"] {
		if rec.BoolProp("archived") || !rec.BoolProp("unread") {
			continue
		}
		taskID := normalizeRefID(rec.StringProp("taskId"), "task")
		if taskID == "" && normLower(rec.StringProp("targetKind")) == "task" {
			taskID = normalizeRefID(rec.StringProp("targetId"), "task")
		}
		if task, ok := idx.tasksByID[taskID]; ok && (task.BoolProp("archived") || slices.Contains(doneTaskStatuses, normLower(task.StringProp("status")))) {
			out = append(out, recordTarget(rec, "task: "+humanTitle(task)))
		}
	}
	return out
}

func (idx *scanIndex) collectOrphanRelations() []targetItem {
	var out []targetItem
	for _, rel := range idx.relations {
		fromRec, hasFrom := idx.byRef[rel.From]
		toRec, hasTo := idx.byRef[rel.To]
		if hasFrom && hasTo {
			continue
		}
		r, fromLabel, toLabel := rel, "missing "+humanKind(rel.From.Kind), "missing "+humanKind(rel.To.Kind)
		if hasFrom {
			fromLabel = humanTitle(fromRec)
		}
		if hasTo {
			toLabel = humanTitle(toRec)
		}
		out = append(out, targetItem{rel: &r, sample: Sample{
			Kind: "relation", ID: rel.From.String() + ":" + rel.Edge + ":" + rel.To.String(),
			Title: fmt.Sprintf("%s (%s) %s", fromLabel, rel.Edge, toLabel),
			Note:  humanKind(rel.From.Kind) + " to " + humanKind(rel.To.Kind),
		}})
	}
	return out
}

func summaryReadPatch(now time.Time) map[string]any {
	return map[string]any{"read": true, "readAt": now.UTC().Format(time.RFC3339)}
}
func archiveAutoPagePatch(now time.Time) map[string]any {
	p := domain.PageSeen(now)
	p["archived"], p["archivedAt"] = true, now.UTC().Format(time.RFC3339)
	return p
}
func patchStatic(props map[string]any) applyFunc {
	return func(ctx context.Context, st *store.Store, _ time.Time, t targetItem) error {
		_, err := st.Patch(ctx, t.ref, props)
		return err
	}
}
func patchWithTime(fn func(time.Time) map[string]any) applyFunc {
	return func(ctx context.Context, st *store.Store, now time.Time, t targetItem) error {
		_, err := st.Patch(ctx, t.ref, fn(now))
		return err
	}
}
func applyUnrelate(ctx context.Context, st *store.Store, _ time.Time, t targetItem) error {
	if t.rel == nil {
		return nil
	}
	return st.Unrelate(ctx, t.rel.From, t.rel.Edge, t.rel.To)
}
func recordTarget(rec domain.Record, note string) targetItem {
	return targetItem{ref: rec.Ref(), sample: Sample{Kind: rec.Kind, ID: rec.ID, Title: humanTitle(rec), Note: note}}
}
func humanKind(kind string) string {
	return cmp.Or(strings.TrimSpace(strings.ReplaceAll(kind, "_", " ")), "record")
}

func humanTitle(rec domain.Record) string {
	for _, prop := range []string{"title", "headline", "name", "summary", "prompt", "body"} {
		if cand := strings.TrimSpace(rec.StringProp(prop)); cand != "" && cand != rec.ID {
			if flat := strings.Join(strings.Fields(cand), " "); flat != "" {
				if r := []rune(flat); len(r) > 72 {
					return string(r[:71]) + "…"
				}
				return flat
			}
		}
	}
	return "Untitled " + humanKind(rec.Kind)
}
