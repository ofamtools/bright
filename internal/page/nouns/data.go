package nouns

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
)

const (
	groupHasHome = iota
	groupShowFallback
)

// Binding sort modes.
const (
	sortWithKeysFirst    = "with_keys"
	sortWithoutKeysFirst = "without_keys"
)

// Binding mode filters.
const (
	modeAll    = "all"
	modeNormal = "normal"
	modeInsert = "insert"
	modeFilter = "filter"
	modeOwn    = "own"
)

var modeFilterOrder = []string{modeAll, modeNormal, modeInsert, modeFilter, modeOwn}

// nounRow is one row in the left-hand noun list.
type nounRow struct {
	schema       domain.NounSchema
	rec          domain.Record
	kind         string
	plural       string
	icon         string
	colorName    string
	opensOn      string
	minorMode    string
	count        int
	group        int
	openWishes   int
	tailorStatus string
}

// pageBadge is one page where the chosen noun opens or shows up.
type pageBadge struct {
	id     string
	label  string
	icon   string
	color  string
	isHome bool
	custom bool
}

// actionEntry is one row in the Actions & Bindings section.
type actionEntry struct {
	actionID    string
	title       string
	description string
	tier        string
	binding     domain.Record
	hasBinding  bool
	key         string
	mode        string
	when        string
	enabled     bool
	bucket      string // normal, insert, filter, own, other
	shared      bool   // true for global insert/filter bindings shown when noun has none of its own
}

// missingEntry is one wished-for missing action task under this noun.
type missingEntry struct {
	rec    domain.Record
	title  string
	status string
}

// detail holds everything shown on the right side for the chosen noun.
type detail struct {
	row           nounRow
	found         bool
	modeRec       domain.Record
	hasMode       bool
	tailorTask    domain.Record
	hasTailorTask bool
	tailorLane    domain.Record
	hasTailorLane bool
	pages         []pageBadge
	entries       []actionEntry
	sharedInsert  []actionEntry
	sharedFilter  []actionEntry
	missing       []missingEntry
}

// snapshotData holds all noun-page data indexed once per snapshot refresh.
type snapshotData struct {
	rows          []nounRow
	byKind        map[string]nounRow
	bindings      []domain.Record
	modes         map[string]domain.Record
	actions       []page.Action
	actionByID    map[string]page.Action
	pages         []page.PageTarget
	customPages   []domain.Record
	tailorRootID  string
	tailorLaneID  string
	tailorTasks   map[string]domain.Record
	tailorLanes   map[string]domain.Record
	missingByKind map[string][]missingEntry
	sharedInsert  []actionEntry
	sharedFilter  []actionEntry
}

func load(s page.Snapshot, search string) snapshotData {
	d := snapshotData{
		byKind:        map[string]nounRow{},
		modes:         map[string]domain.Record{},
		actionByID:    map[string]page.Action{},
		tailorTasks:   map[string]domain.Record{},
		tailorLanes:   map[string]domain.Record{},
		missingByKind: map[string][]missingEntry{},
	}
	if s == nil {
		return d
	}

	if cat, ok := s.(page.ActionCatalog); ok {
		d.actions = cat.Actions()
		for _, a := range d.actions {
			d.actionByID[a.ID] = a
		}
	}
	if dir, ok := s.(page.PageDirectory); ok {
		d.pages = dir.PageTargets()
	}
	d.customPages = s.Latest("page", 200)
	d.bindings = slices.Collect(s.Records("binding"))
	for m := range s.Records("mode") {
		d.modes[m.ID] = m
	}

	// Find Tailor every noun root task and lane, plus each noun's tailor task/lane.
	tasks := slices.Collect(s.Records("task"))
	for _, t := range tasks {
		if domain.IsTailorRoot(t) {
			d.tailorRootID = t.ID
			break
		}
	}
	for _, t := range tasks {
		if d.tailorRootID != "" && t.StringProp("parentId") == d.tailorRootID {
			if nk := strings.TrimSpace(t.StringProp(domain.TailorNounKindProp)); nk != "" {
				d.tailorTasks[nk] = t
			}
		}
	}
	lanes := slices.Collect(s.Records("lane"))
	for _, l := range lanes {
		if domain.IsTailorRoot(l) {
			d.tailorLaneID = l.ID
			break
		}
	}
	for _, l := range lanes {
		if d.tailorLaneID != "" && l.StringProp("parentId") == d.tailorLaneID {
			if nk := strings.TrimSpace(l.StringProp(domain.TailorNounKindProp)); nk != "" {
				d.tailorLanes[nk] = l
			}
		}
	}

	// Build noun rows from schemas + full noun records.
	schemas := s.Schemas()
	for _, sc := range schemas {
		rec, hasRec := s.Record(domain.Ref{Kind: "noun", ID: sc.Kind})
		if !hasRec {
			rec = domain.Record{Kind: "noun", ID: sc.Kind, Props: map[string]any{"plural": sc.Plural, "icon": sc.Icon, "color": sc.Color}}
		}
		opensOn := rec.OpensOn()
		grp := groupHasHome
		if opensOn == domain.HomeShow {
			grp = groupShowFallback
		}
		plural := cmp.Or(strings.TrimSpace(sc.Plural), sc.Kind)
		icon := cmp.Or(strings.TrimSpace(sc.Icon), "◆")
		col := cmp.Or(strings.TrimSpace(sc.Color), "cyan")
		minor := strings.TrimSpace(sc.MinorMode)
		if minor == "" {
			if _, ok := d.modes["minor."+sc.Kind]; ok {
				minor = "minor." + sc.Kind
			}
		}
		tt := d.tailorTasks[sc.Kind]
		var wishes []missingEntry
		openWishes := 0
		for _, t := range tasks {
			if domain.IsMissingActionTask(t, sc.Kind, tt.ID) {
				st := cmp.Or(strings.TrimSpace(t.StringProp("status")), "todo")
				if st != "done" && st != "cancelled" {
					openWishes++
				}
				wishes = append(wishes, missingEntry{rec: t, title: cmp.Or(t.Title(), t.ID), status: st})
			}
		}
		slices.SortStableFunc(wishes, func(a, b missingEntry) int {
			doneA, doneB := a.status == "done", b.status == "done"
			if doneA != doneB {
				if doneA {
					return 1
				}
				return -1
			}
			return cmp.Or(b.rec.UpdatedAt.Compare(a.rec.UpdatedAt), cmp.Compare(a.rec.ID, b.rec.ID))
		})
		d.missingByKind[sc.Kind] = wishes

		row := nounRow{
			schema:       sc,
			rec:          rec,
			kind:         sc.Kind,
			plural:       plural,
			icon:         icon,
			colorName:    col,
			opensOn:      opensOn,
			minorMode:    minor,
			count:        s.Count(sc.Kind),
			group:        grp,
			openWishes:   openWishes,
			tailorStatus: strings.TrimSpace(tt.StringProp("status")),
		}
		d.byKind[sc.Kind] = row
		if matchesNounSearch(row, search) {
			d.rows = append(d.rows, row)
		}
	}

	slices.SortStableFunc(d.rows, func(a, b nounRow) int {
		return cmp.Or(
			cmp.Compare(a.group, b.group),
			cmp.Compare(strings.ToLower(a.plural), strings.ToLower(b.plural)),
			cmp.Compare(a.kind, b.kind),
		)
	})

	// Index shared insert & filter (picker) bindings once for the mode views.
	for _, b := range d.bindings {
		m := strings.ToLower(strings.TrimSpace(b.StringProp("mode")))
		switch m {
		case "insert":
			d.sharedInsert = append(d.sharedInsert, d.bindingToEntry(b, modeInsert, true))
		case "picker", "filter":
			d.sharedFilter = append(d.sharedFilter, d.bindingToEntry(b, modeFilter, true))
		}
	}
	return d
}

func matchesNounSearch(row nounRow, q string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return true
	}
	hay := strings.ToLower(row.kind + " " + row.plural + " " + row.opensOn + " " + row.minorMode + " " + row.schema.Description)
	return strings.Contains(hay, q)
}

func (d snapshotData) nouns() []nounRow              { return d.rows }
func (d snapshotData) catalogActions() []page.Action { return d.actions }
func (d snapshotData) actionSpec(id string) (page.Action, bool) {
	a, ok := d.actionByID[id]
	return a, ok
}
func (d snapshotData) pageTargets() []page.PageTarget  { return d.pages }
func (d snapshotData) customPageList() []domain.Record { return d.customPages }

// keyUse is what else uses a key in a mode: blocker has the same guard, so both would fire
// together; sharer has another guard, which Bright does on purpose (m on Feed and on Tasks).
type keyUse struct {
	blocker, sharer       domain.Record
	hasBlocker, hasSharer bool
}

// refusal is the status line that refuses the key, when a binding with the same guard has it.
func (u keyUse) refusal(key, mode string) ([]page.Effect, bool) {
	if !u.hasBlocker {
		return nil, false
	}
	text := fmt.Sprintf("Key %q is already bound to %s in %s", key, bindingName(u.blocker), mode)
	if when := strings.TrimSpace(u.blocker.StringProp("when")); when != "" {
		text += " when " + when
	}
	return []page.Effect{page.Status{Text: text + " — unbind it first or pick another key", IsErr: true}}, true
}

// note names the binding that shares the key under another guard, for the status line.
func (u keyUse) note() string {
	if !u.hasSharer {
		return ""
	}
	note := " · also used by " + bindingName(u.sharer)
	if when := strings.TrimSpace(u.sharer.StringProp("when")); when != "" {
		note += " when " + when
	}
	return note
}

// see notes another binding of the key: the first with the same guard, the first with another.
func (u *keyUse) see(b domain.Record, sameGuard bool) {
	switch {
	case sameGuard && !u.hasBlocker:
		u.blocker, u.hasBlocker = b, true
	case !sameGuard && !u.hasSharer:
		u.sharer, u.hasSharer = b, true
	}
}

func bindingName(b domain.Record) string { return cmp.Or(b.StringProp("action"), b.ID) }

// guardOf is the guard of a binding. A minor mode is on only for its noun, so no guard
// there is the same as the guard that this page writes for it.
func guardOf(mode, when string) string {
	when = strings.TrimSpace(when)
	if kind, minor := strings.CutPrefix(mode, "minor."); minor && when == "" {
		return "focusedKind==" + kind
	}
	return when
}

// keyUseOf finds the other enabled bindings of key in mode, apart from the one excluded.
func (d snapshotData) keyUseOf(mode, key, when, excludeID string) keyUse {
	var use keyUse
	wantMode := strings.ToLower(strings.TrimSpace(mode))
	wantKey, wantWhen := strings.TrimSpace(key), guardOf(wantMode, when)
	if wantKey == "" {
		return use
	}
	for _, b := range d.bindings {
		if excludeID != "" && b.ID == excludeID {
			continue
		}
		if raw, has := b.Prop("enabled"); has {
			if v, ok := raw.(bool); ok && !v {
				continue
			}
		}
		if strings.ToLower(strings.TrimSpace(b.StringProp("mode"))) != wantMode || strings.TrimSpace(b.StringProp("key")) != wantKey {
			continue
		}
		use.see(b, guardOf(wantMode, b.StringProp("when")) == wantWhen)
	}
	return use
}

func (d snapshotData) bindingToEntry(b domain.Record, bucket string, shared bool) actionEntry {
	actID := strings.TrimSpace(b.StringProp("action"))
	spec := d.actionByID[actID]
	title := cmp.Or(strings.TrimSpace(b.StringProp("label")), spec.Title, actID)
	enabled := true
	if raw, has := b.Prop("enabled"); has {
		if v, ok := raw.(bool); ok {
			enabled = v
		}
	}
	return actionEntry{
		actionID:    actID,
		title:       title,
		description: spec.Description,
		tier:        cmp.Or(spec.Tier, "atomic"),
		binding:     b,
		hasBinding:  true,
		key:         strings.TrimSpace(b.StringProp("key")),
		mode:        strings.TrimSpace(b.StringProp("mode")),
		when:        strings.TrimSpace(b.StringProp("when")),
		enabled:     enabled,
		bucket:      bucket,
		shared:      shared,
	}
}

func (d snapshotData) detail(row nounRow) detail {
	var modeRec domain.Record
	var hasMode bool
	if row.minorMode != "" {
		modeRec, hasMode = d.modes[row.minorMode]
	}
	tailorTask, hasTailorTask := d.tailorTasks[row.kind]
	tailorLane, hasTailorLane := d.tailorLanes[row.kind]
	return detail{
		row:           row,
		found:         true,
		modeRec:       modeRec,
		hasMode:       hasMode,
		tailorTask:    tailorTask,
		hasTailorTask: hasTailorTask,
		tailorLane:    tailorLane,
		hasTailorLane: hasTailorLane,
		pages:         d.pagesFor(row),
		entries:       d.entriesFor(row),
		sharedInsert:  d.sharedInsert,
		sharedFilter:  d.sharedFilter,
		missing:       d.missingByKind[row.kind],
	}
}

func (d snapshotData) pagesFor(row nounRow) []pageBadge {
	var out []pageBadge
	seen := map[string]bool{}
	add := func(b pageBadge) {
		if b.id == "" || seen[b.id] {
			return
		}
		seen[b.id] = true
		out = append(out, b)
	}

	// 1. The noun's opensOn home page(s) come first (space-separated list).
	for _, home := range strings.Fields(row.opensOn) {
		if cid, ok := strings.CutPrefix(home, domain.HomeCustomPrefix); ok && cid != "" {
			label := cid
			for _, cp := range d.customPages {
				if cp.ID == cid {
					label = cmp.Or(cp.Title(), cid)
					break
				}
			}
			add(pageBadge{id: home, label: "★ " + label, icon: "▤", color: "violet", isHome: true, custom: true})
		} else if home != domain.HomeShow && home != domain.HomeSelf && home != domain.HomeSource {
			for _, pt := range d.pages {
				if pt.ID == home {
					add(pageBadge{id: pt.ID, label: "★ " + pt.Label, icon: pt.Icon, color: pt.Color, isHome: true})
					break
				}
			}
		}
	}

	// 2. Built-in pages that list or display this noun.
	for _, pt := range d.pages {
		if slices.Contains(pt.Kinds, row.kind) {
			add(pageBadge{id: pt.ID, label: pt.Label, icon: pt.Icon, color: pt.Color})
		}
	}

	// 3. Custom blocks pages with a records block targeting this noun.
	for _, cp := range d.customPages {
		if customPageShowsKind(cp, row.kind) {
			add(pageBadge{
				id:     domain.HomeCustomPrefix + cp.ID,
				label:  cmp.Or(cp.Title(), cp.ID),
				icon:   "▤",
				color:  "violet",
				custom: true,
			})
		}
	}

	// 4. Every noun is always inspectable on Data.
	add(pageBadge{id: "data", label: "Data", icon: "▤", color: "slate"})
	return out
}

func customPageShowsKind(cp domain.Record, kind string) bool {
	if cp.StringProp("pageKind") != "blocks" {
		return false
	}
	raw, ok := cp.Prop("blocks")
	if !ok || raw == nil {
		return false
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return false
	}
	var blocks []struct {
		Type string `json:"type"`
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(b, &blocks); err != nil {
		return false
	}
	for _, blk := range blocks {
		if blk.Type == "records" && blk.Kind == kind {
			return true
		}
	}
	return false
}

func (d snapshotData) entriesFor(row nounRow) []actionEntry {
	kind := row.kind
	ownMode := row.minorMode
	ownPrefix := "minor." + kind

	nounActionIDs := map[string]bool{}
	var nounActions []page.Action
	for _, a := range d.actions {
		if actionBelongsToNoun(a, kind, ownMode, ownPrefix) {
			nounActionIDs[a.ID] = true
			nounActions = append(nounActions, a)
		}
	}

	boundActions := map[string]bool{}
	var out []actionEntry
	for _, b := range d.bindings {
		actID := strings.TrimSpace(b.StringProp("action"))
		m := strings.TrimSpace(b.StringProp("mode"))
		when := strings.TrimSpace(b.StringProp("when"))
		if !bindingBelongsToNoun(actID, m, when, kind, ownMode, ownPrefix, nounActionIDs) {
			continue
		}
		boundActions[actID] = true
		bucket := classifyModeBucket(m, kind, ownMode, ownPrefix)
		out = append(out, d.bindingToEntry(b, bucket, false))
	}

	// Include every catalog action for this noun that has no binding record yet.
	for _, a := range nounActions {
		if boundActions[a.ID] {
			continue
		}
		bucket := classifyModeBucket(a.Mode, kind, ownMode, ownPrefix)
		out = append(out, actionEntry{
			actionID:    a.ID,
			title:       cmp.Or(a.Title, a.ID),
			description: a.Description,
			tier:        cmp.Or(a.Tier, "atomic"),
			mode:        a.Mode,
			when:        a.When,
			bucket:      bucket,
		})
	}
	return out
}

func actionBelongsToNoun(a page.Action, kind, ownMode, ownPrefix string) bool {
	if a.Noun == kind || strings.HasPrefix(a.ID, kind+".") || strings.HasPrefix(a.ID, "ui."+kind+".") {
		return true
	}
	if ownMode != "" && a.Mode == ownMode {
		return true
	}
	if a.Mode == ownPrefix || strings.HasPrefix(a.Mode, ownPrefix+".") {
		return true
	}
	if a.Noun == "ui" && slices.Contains(a.TargetKinds, kind) {
		return true
	}
	return false
}

func bindingBelongsToNoun(actID, mode, when, kind, ownMode, ownPrefix string, nounActionIDs map[string]bool) bool {
	if nounActionIDs[actID] {
		return true
	}
	if ownMode != "" && mode == ownMode {
		return true
	}
	if mode == ownPrefix || strings.HasPrefix(mode, ownPrefix+".") {
		return true
	}
	if strings.Contains(when, "focusedKind=="+kind) {
		// Avoid partial prefix matches like focusedKind==task matching task_item.
		idx := strings.Index(when, "focusedKind=="+kind)
		end := idx + len("focusedKind=="+kind)
		if end == len(when) || when[end] == ' ' || when[end] == '&' || when[end] == '|' || when[end] == ')' {
			return true
		}
	}
	return false
}

func classifyModeBucket(mode, kind, ownMode, ownPrefix string) string {
	m := strings.ToLower(strings.TrimSpace(mode))
	switch {
	case (ownMode != "" && m == strings.ToLower(ownMode)) || m == ownPrefix || strings.HasPrefix(m, ownPrefix+"."):
		return modeOwn
	case m == "insert":
		return modeInsert
	case m == "picker" || m == "filter":
		return modeFilter
	case m == "normal" || m == "":
		return modeNormal
	default:
		return "other"
	}
}

// filteredActions returns the Actions & Bindings rows for the active mode filter and sort order.
func (d detail) filteredActions(wantMode, sortMode string) []actionEntry {
	var out []actionEntry
	for _, e := range d.entries {
		if wantMode == modeAll || e.bucket == wantMode {
			out = append(out, e)
		}
	}
	// When viewing insert or filter mode and this noun has no noun-specific bindings there,
	// show the shared insert/filter bindings so the view stays concrete and inspectable.
	if len(out) == 0 && wantMode == modeInsert {
		out = append(out, d.sharedInsert...)
	} else if len(out) == 0 && wantMode == modeFilter {
		out = append(out, d.sharedFilter...)
	}

	slices.SortStableFunc(out, func(a, b actionEntry) int {
		rankA, rankB := entrySortRank(a, sortMode), entrySortRank(b, sortMode)
		if rankA != rankB {
			return cmp.Compare(rankA, rankB)
		}
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.mode), strings.ToLower(b.mode)),
			cmp.Compare(strings.ToLower(a.key), strings.ToLower(b.key)),
			cmp.Compare(a.actionID, b.actionID),
		)
	})
	return out
}

func entrySortRank(e actionEntry, sortMode string) int {
	hasActiveKey := e.hasBinding && e.key != "" && e.enabled
	hasDisabledKey := e.hasBinding && e.key != "" && !e.enabled
	if sortMode == sortWithoutKeysFirst {
		switch {
		case !hasActiveKey && !hasDisabledKey:
			return 0
		case hasDisabledKey:
			return 1
		default:
			return 2
		}
	}
	switch {
	case hasActiveKey:
		return 0
	case hasDisabledKey:
		return 1
	default:
		return 2
	}
}

func (d detail) opensOnLabel(pages []page.PageTarget, customPages []domain.Record) string {
	homes := strings.Fields(d.row.opensOn)
	if len(homes) == 0 {
		return "Show page (last resort)"
	}
	parts := make([]string, 0, len(homes))
	for _, v := range homes {
		parts = append(parts, formatSingleHome(v, pages, customPages))
	}
	return strings.Join(parts, " → ")
}

func formatSingleHome(v string, pages []page.PageTarget, customPages []domain.Record) string {
	switch v {
	case "", domain.HomeShow:
		return "Show page (last resort)"
	case domain.HomeSelf:
		return "Self (opens as a custom page)"
	case domain.HomeSource:
		return "Source record (follows what it summarizes)"
	}
	if cid, ok := strings.CutPrefix(v, domain.HomeCustomPrefix); ok {
		for _, cp := range customPages {
			if cp.ID == cid {
				return fmt.Sprintf("%s (custom page)", cmp.Or(cp.Title(), cid))
			}
		}
		return cid + " (custom page)"
	}
	for _, pt := range pages {
		if pt.ID == v {
			return fmt.Sprintf("%s (%s)", pt.Label, pt.ID)
		}
	}
	return v
}

func (d detail) modeLabel() string {
	if d.row.minorMode == "" && !d.hasMode {
		return "none · enter adds minor." + d.row.kind
	}
	name := cmp.Or(d.row.minorMode, d.modeRec.ID)
	if !d.hasMode {
		return name + " · not created yet"
	}
	if d.modeRec.BoolProp("enabled") {
		return name + " · on"
	}
	return name + " · off"
}

func (d detail) tailorLabel() string {
	if !d.hasTailorTask {
		return "not in Tailor every noun yet"
	}
	st := cmp.Or(d.tailorTask.StringProp("status"), "todo")
	if d.hasTailorLane {
		lst := cmp.Or(d.tailorLane.StringProp("laneStatus"), "planned")
		return fmt.Sprintf("%s · task %s · lane %s", d.tailorTask.Title(), st, lst)
	}
	return fmt.Sprintf("%s · %s", d.tailorTask.Title(), st)
}

func (d detail) known() bool                   { return d.found }
func (d detail) noun() nounRow                 { return d.row }
func (d detail) mode() (domain.Record, bool)   { return d.modeRec, d.hasMode }
func (d detail) tailor() (domain.Record, bool) { return d.tailorTask, d.hasTailorTask }
func (d detail) pageList() []pageBadge         { return d.pages }
func (d detail) missingList() []missingEntry   { return d.missing }

// sections returns the ordered right-side section IDs for this noun from its data
// (the "sections" property on the noun record), falling back to the full default set.
func (d detail) sections() []string {
	defaults := []string{stopProps, stopPages, stopActions, stopMissing}
	raw, ok := d.row.rec.Prop("sections")
	if !ok || raw == nil {
		return defaults
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return defaults
	}
	var custom []string
	if err := json.Unmarshal(b, &custom); err != nil || len(custom) == 0 {
		return defaults
	}
	valid := map[string]bool{stopProps: true, stopPages: true, stopActions: true, stopMissing: true}
	var out []string
	for _, s := range custom {
		s = strings.TrimSpace(strings.ToLower(s))
		if valid[s] && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return defaults
	}
	return out
}

// semanticColors lists the semantic color tokens offered by the in-place color picker.
func semanticColors() []string {
	return []string{
		"cyan", "sky", "blue", "indigo", "violet", "plum", "magenta", "orchid", "pink",
		"rose", "crimson", "orange", "amber", "gold", "lime", "emerald", "jade", "teal",
		"slate", "zinc", "muted",
	}
}

func pluralWord(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if strings.HasSuffix(word, "sh") || strings.HasSuffix(word, "ch") || strings.HasSuffix(word, "s") {
		return fmt.Sprintf("%d %ses", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}
