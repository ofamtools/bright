package nouns

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/keybind"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-tui/value"
)

const (
	groupHasHome, groupShowFallback                      = 0, 1
	sortWithKeysFirst, sortWithoutKeysFirst              = "with_keys", "without_keys"
	modeAll, modeNormal, modeInsert, modeFilter, modeOwn = "all", "normal", "insert", "filter", "own"
)

var (
	text, toned, flag = declarative.Text, declarative.Toned, declarative.Flag
	modeFilterOrder   = []string{modeAll, modeNormal, modeInsert, modeFilter, modeOwn}
	semanticColorList = []string{
		"cyan", "sky", "blue", "indigo", "violet", "plum", "magenta", "orchid", "pink",
		"rose", "crimson", "orange", "amber", "gold", "lime", "emerald", "jade", "teal",
		"slate", "zinc", "muted",
	}
)

type nounRow struct {
	schema                                 domain.NounSchema
	rec                                    domain.Record
	kind, plural, icon, colorName, opensOn string
	minorMode, tailorStatus                string
	count, group, openWishes               int
}

type pageBadge struct {
	id, label, color string
	isHome           bool
}

type actionEntry struct {
	actionID, title, key, mode, when, bucket, marks string
	binding                                         domain.Record
	hasBinding, enabled, shared                     bool
}

type missingEntry struct {
	rec           domain.Record
	title, status string
}

type detail struct {
	row                                 nounRow
	found                               bool
	opensLabel                          string
	modeRec, tailorTask, tailorLane     domain.Record
	pages                               []pageBadge
	entries, sharedInsert, sharedFilter []actionEntry
	missing                             []missingEntry
}

type snapshotData struct {
	rows                       []nounRow
	byKind                     map[string]nounRow
	bindings, customPages      []domain.Record
	modes, tailorTasks, lanes  map[string]domain.Record
	actions                    []page.Action
	actionByID                 map[string]page.Action
	pages                      []page.PageTarget
	missingByKind              map[string][]missingEntry
	sharedInsert, sharedFilter []actionEntry
}

func pick[T any](cond bool, a, b T) T {
	if cond {
		return a
	}
	return b
}

func load(s page.Snapshot, search string, match domain.FilterMatcher) snapshotData {
	d := snapshotData{
		byKind: map[string]nounRow{}, modes: map[string]domain.Record{}, actionByID: map[string]page.Action{},
		tailorTasks: map[string]domain.Record{}, lanes: map[string]domain.Record{}, missingByKind: map[string][]missingEntry{},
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
	d.customPages, d.bindings = s.Latest("page", 200), slices.Collect(s.Records("binding"))
	for m := range s.Records("mode") {
		d.modes[m.ID] = m
	}
	tasks := slices.Collect(s.Records("task"))
	indexTailors(tasks, d.tailorTasks)
	indexTailors(slices.Collect(s.Records("lane")), d.lanes)
	for _, sc := range s.Schemas() {
		rec, ok := s.Record(domain.Ref{Kind: "noun", ID: sc.Kind})
		if !ok {
			rec = domain.Record{Kind: "noun", ID: sc.Kind, Props: map[string]any{"plural": sc.Plural, "icon": sc.Icon, "color": sc.Color}}
		}
		opensOn := rec.OpensOn()
		minor := strings.TrimSpace(sc.MinorMode)
		if minor == "" && !d.modes["minor."+sc.Kind].Ref().IsZero() {
			minor = "minor." + sc.Kind
		}
		tt := d.tailorTasks[sc.Kind]
		wishes, openWishes := collectWishes(tasks, sc.Kind, tt.ID)
		d.missingByKind[sc.Kind] = wishes
		row := nounRow{
			schema: sc, rec: rec, kind: sc.Kind, plural: cmp.Or(strings.TrimSpace(sc.Plural), sc.Kind),
			icon: cmp.Or(strings.TrimSpace(sc.Icon), "◆"), colorName: cmp.Or(strings.TrimSpace(sc.Color), "cyan"),
			opensOn: opensOn, minorMode: minor, count: s.Count(sc.Kind),
			group:      pick(opensOn == domain.HomeShow, groupShowFallback, groupHasHome),
			openWishes: openWishes, tailorStatus: strings.TrimSpace(tt.StringProp("status")),
		}
		d.byKind[sc.Kind] = row
		if matchesNounSearch(row, search, match) {
			d.rows = append(d.rows, row)
		}
	}
	slices.SortStableFunc(d.rows, func(a, b nounRow) int {
		return cmp.Or(cmp.Compare(a.group, b.group), cmp.Compare(strings.ToLower(a.plural), strings.ToLower(b.plural)), cmp.Compare(a.kind, b.kind))
	})
	for _, b := range d.bindings {
		switch strings.ToLower(strings.TrimSpace(b.StringProp("mode"))) {
		case "insert":
			d.sharedInsert = append(d.sharedInsert, d.bindingToEntry(b, modeInsert, true))
		case "picker", "filter":
			d.sharedFilter = append(d.sharedFilter, d.bindingToEntry(b, modeFilter, true))
		}
	}
	return d
}

func indexTailors(recs []domain.Record, dst map[string]domain.Record) {
	if i := slices.IndexFunc(recs, domain.IsTailorRoot); i >= 0 {
		for _, r := range recs {
			if nk := strings.TrimSpace(r.StringProp(domain.TailorNounKindProp)); nk != "" && r.StringProp("parentId") == recs[i].ID {
				dst[nk] = r
			}
		}
	}
}

func collectWishes(tasks []domain.Record, kind, tailorID string) (wishes []missingEntry, open int) {
	for _, t := range tasks {
		if !domain.IsMissingActionTask(t, kind, tailorID) {
			continue
		}
		st := cmp.Or(strings.TrimSpace(t.StringProp("status")), "todo")
		if st != "done" && st != "cancelled" {
			open++
		}
		wishes = append(wishes, missingEntry{rec: t, title: cmp.Or(t.Title(), t.ID), status: st})
	}
	slices.SortStableFunc(wishes, func(a, b missingEntry) int {
		if (a.status == "done") != (b.status == "done") {
			return pick(a.status == "done", 1, -1)
		}
		return cmp.Or(b.rec.UpdatedAt.Compare(a.rec.UpdatedAt), cmp.Compare(a.rec.ID, b.rec.ID))
	})
	return wishes, open
}

func matchesNounSearch(r nounRow, search string, match domain.FilterMatcher) bool {
	return searchbox.Matches(match, search, r.plural, r.kind, r.opensOn, r.minorMode, r.schema.Description)
}

func (d snapshotData) nouns() []nounRow             { return d.rows }
func (d snapshotData) allBindings() []domain.Record { return d.bindings }
func (d snapshotData) actionLabel(id string) string {
	if s, ok := d.actionByID[id]; ok {
		return cmp.Or(s.ShortLabel, s.Title, id)
	}
	return id
}

func (d snapshotData) pageInfo(id string) (label, color string, custom, ok bool) {
	if cid, cut := strings.CutPrefix(id, domain.HomeCustomPrefix); cut && cid != "" {
		label = cid
		if i := slices.IndexFunc(d.customPages, func(cp domain.Record) bool { return cp.ID == cid }); i >= 0 {
			label = cmp.Or(d.customPages[i].Title(), cid)
		}
		return label, "violet", true, true
	}
	if i := slices.IndexFunc(d.pages, func(pt page.PageTarget) bool { return pt.ID == id }); i >= 0 {
		return d.pages[i].Label, d.pages[i].Color, false, true
	}
	return "", "", false, false
}

func (d snapshotData) pageRecord(s page.Snapshot, pb pageBadge, ownerKind string) (domain.Record, bool) {
	if pb.id == "" {
		return domain.Record{}, false
	}
	if cid, cut := strings.CutPrefix(pb.id, domain.HomeCustomPrefix); cut && cid != "" {
		if s != nil {
			if rec, ok := s.Record(domain.Ref{Kind: "page", ID: cid}); ok {
				return rec, true
			}
		}
		if i := slices.IndexFunc(d.customPages, func(cp domain.Record) bool { return cp.ID == cid }); i >= 0 {
			return d.customPages[i], true
		}
	}
	if s != nil {
		if rec, ok := s.Record(domain.Ref{Kind: "page", ID: pb.id}); ok {
			return rec, true
		}
	}
	title := strings.TrimSpace(strings.TrimPrefix(pb.label, "★ "))
	var pt page.PageTarget
	if i := slices.IndexFunc(d.pages, func(t page.PageTarget) bool { return t.ID == pb.id }); i >= 0 {
		pt = d.pages[i]
		title = cmp.Or(pt.Label, title)
	}
	props := map[string]any{
		"title":    cmp.Or(title, pb.id),
		"slug":     pb.id,
		"pageKind": "builtin",
		"isHome":   pb.isHome,
	}
	if col := cmp.Or(pb.color, pt.Color); col != "" {
		props["color"] = col
	}
	if pt.Icon != "" {
		props["icon"] = pt.Icon
	}
	if ownerKind != "" {
		props["noun"] = ownerKind
	}
	if len(pt.Kinds) > 0 {
		props["kinds"] = strings.Join(pt.Kinds, ", ")
	}
	return domain.Record{Kind: "page", ID: pb.id, Props: props}, true
}

func (d snapshotData) actionRecord(s page.Snapshot, entry actionEntry, ownerKind string) (domain.Record, bool) {
	if entry.actionID == "" {
		return domain.Record{}, false
	}
	if s != nil {
		if rec, ok := s.Record(domain.Ref{Kind: "verb", ID: entry.actionID}); ok {
			return rec, true
		}
		for rec := range s.Records("verb") {
			if rec.StringProp("actionId") == entry.actionID {
				return rec, true
			}
		}
	}
	spec := d.actionByID[entry.actionID]
	props := map[string]any{
		"title":    cmp.Or(entry.title, spec.Title, entry.actionID),
		"actionId": entry.actionID,
		"noun":     cmp.Or(spec.Noun, ownerKind),
		"bound":    false,
	}
	if ownerKind != "" {
		props["ownerNoun"] = ownerKind
	}
	if spec.Verb != "" {
		props["verb"] = spec.Verb
	}
	if spec.Description != "" {
		props["description"] = spec.Description
	}
	if spec.Tier != "" {
		props["tier"] = spec.Tier
	}
	if mode := cmp.Or(entry.mode, spec.Mode); mode != "" {
		props["mode"] = mode
	}
	if when := cmp.Or(entry.when, spec.When); when != "" {
		props["when"] = when
	}
	if spec.DefaultKey != "" {
		props["defaultKey"] = spec.DefaultKey
	}
	return domain.Record{Kind: "verb", ID: entry.actionID, Props: props}, true
}

func (d snapshotData) bindChoices(kind string) []page.Choice {
	out := make([]page.Choice, 0, len(d.actions))
	for _, a := range d.actions {
		col := pick(a.Noun == kind, "emerald", "cyan")
		out = append(out, page.Choice{ID: a.ID, Label: cmp.Or(a.Title, a.ID), Detail: a.ID + " · " + a.Description, Badge: a.Mode, Color: col})
	}
	return out
}

func (d snapshotData) opensOnChoices(row nounRow) []page.Choice {
	current := strings.Fields(row.opensOn)
	var out []page.Choice
	add := func(id, label, detail, color string) {
		badge := pick(slices.Contains(current, id), "current", id)
		out = append(out, page.Choice{ID: id, Label: label, Detail: detail, Badge: badge, Color: color})
	}
	for _, pt := range d.pages {
		add(pt.ID, cmp.Or(pt.Icon, "◈")+" "+pt.Label, "Open "+row.plural+" focused on "+pt.Label, cmp.Or(pt.Color, "cyan"))
	}
	for _, cp := range d.customPages {
		add(domain.HomeCustomPrefix+cp.ID, "▤ "+cmp.Or(cp.Title(), cp.ID), "Open on custom page "+cp.ID, "violet")
	}
	add(domain.HomeSelf, "▤ Self", "Record is a page — open it directly", "violet")
	add(domain.HomeSource, "↗ Source record", "Follow the record this one summarizes", "sky")
	add(domain.HomeShow, "◇ Show page (last resort)", "Fall back to the generic record page", "amber")
	return out
}

func (d snapshotData) bindingToEntry(b domain.Record, bucket string, shared bool) actionEntry {
	actID := strings.TrimSpace(b.StringProp("action"))
	spec := d.actionByID[actID]
	return actionEntry{
		actionID: actID, title: cmp.Or(strings.TrimSpace(b.StringProp("label")), spec.Title, actID),
		marks: marksOf(spec.Single, spec.Sends), binding: b, hasBinding: true,
		key: strings.TrimSpace(b.StringProp("key")), mode: strings.TrimSpace(b.StringProp("mode")),
		when: strings.TrimSpace(b.StringProp("when")), enabled: keybind.On(b), bucket: bucket, shared: shared,
	}
}

func (d snapshotData) detail(row nounRow) detail {
	return detail{
		row: row, found: true, opensLabel: d.opensOnLabel(row.opensOn),
		modeRec: d.modes[row.minorMode], tailorTask: d.tailorTasks[row.kind], tailorLane: d.lanes[row.kind],
		pages: d.pagesFor(row), entries: d.entriesFor(row),
		sharedInsert: d.sharedInsert, sharedFilter: d.sharedFilter, missing: d.missingByKind[row.kind],
	}
}

func (d snapshotData) opensOnLabel(opensOn string) string {
	homes := strings.Fields(opensOn)
	if len(homes) == 0 {
		return "Show page (last resort)"
	}
	special := map[string]string{
		"": "Show page (last resort)", domain.HomeShow: "Show page (last resort)",
		domain.HomeSelf: "Self (opens as a custom page)", domain.HomeSource: "Source record (follows what it summarizes)",
	}
	parts := make([]string, len(homes))
	for i, v := range homes {
		if s, ok := special[v]; ok {
			parts[i] = s
		} else if lbl, _, custom, ok := d.pageInfo(v); ok && custom {
			parts[i] = lbl + " (custom page)"
		} else if ok {
			parts[i] = fmt.Sprintf("%s (%s)", lbl, v)
		} else {
			parts[i] = v
		}
	}
	return strings.Join(parts, " → ")
}

func (d snapshotData) pagesFor(row nounRow) []pageBadge {
	var out []pageBadge
	seen := map[string]bool{}
	add := func(b pageBadge) {
		if b.id != "" && !seen[b.id] {
			seen[b.id] = true
			out = append(out, b)
		}
	}
	for _, home := range strings.Fields(row.opensOn) {
		if home != domain.HomeShow && home != domain.HomeSelf && home != domain.HomeSource {
			if lbl, col, _, ok := d.pageInfo(home); ok {
				add(pageBadge{id: home, label: "★ " + lbl, color: col, isHome: true})
			}
		}
	}
	for _, pt := range d.pages {
		if slices.Contains(pt.Kinds, row.kind) {
			add(pageBadge{id: pt.ID, label: pt.Label, color: pt.Color})
		}
	}
	for _, cp := range d.customPages {
		if raw, ok := cp.Prop("blocks"); cp.StringProp("pageKind") == "blocks" && ok && raw != nil {
			var blocks []struct{ Type, Kind string }
			if b, err := json.Marshal(raw); err == nil && json.Unmarshal(b, &blocks) == nil &&
				slices.ContainsFunc(blocks, func(blk struct{ Type, Kind string }) bool { return blk.Type == "records" && blk.Kind == row.kind }) {
				add(pageBadge{id: domain.HomeCustomPrefix + cp.ID, label: cmp.Or(cp.Title(), cp.ID), color: "violet"})
			}
		}
	}
	add(pageBadge{id: "data", label: "Data", color: "slate"})
	return out
}

func isOwnMode(mode, kind, ownMode string) bool {
	m, pre := strings.ToLower(strings.TrimSpace(mode)), "minor."+kind
	if kind == "page" && strings.HasPrefix(m, "minor.page.") {
		return false
	}
	return (ownMode != "" && m == strings.ToLower(ownMode)) || m == pre || strings.HasPrefix(m, pre+".")
}

func (d snapshotData) entriesFor(row nounRow) []actionEntry {
	seenKind, composed := map[string]bool{row.kind: true}, []nounRow{row}
	for i := 0; i < len(composed); i++ {
		for _, also := range composed[i].schema.Also {
			if also = strings.TrimSpace(also); also != "" && !seenKind[also] {
				seenKind[also] = true
				sub, ok := d.byKind[also]
				if !ok {
					sub = nounRow{kind: also, minorMode: "minor." + also}
				}
				composed = append(composed, sub)
			}
		}
	}
	nounActionIDs := map[string]bool{}
	var nounActions []page.Action
	for _, a := range d.actions {
		if !nounActionIDs[a.ID] && slices.ContainsFunc(composed, func(cr nounRow) bool {
			return a.Noun == cr.kind || strings.HasPrefix(a.ID, cr.kind+".") || strings.HasPrefix(a.ID, "ui."+cr.kind+".") ||
				isOwnMode(a.Mode, cr.kind, cr.minorMode) || (a.Noun == "ui" && slices.Contains(a.TargetKinds, cr.kind))
		}) {
			nounActionIDs[a.ID] = true
			nounActions = append(nounActions, a)
		}
	}
	boundActions := map[string]bool{}
	var out []actionEntry
	for _, b := range d.bindings {
		actID, m, when := strings.TrimSpace(b.StringProp("action")), strings.TrimSpace(b.StringProp("mode")), strings.TrimSpace(b.StringProp("when"))
		matched, bucket := false, ""
		for _, cr := range composed {
			if nounActionIDs[actID] || isOwnMode(m, cr.kind, cr.minorMode) || matchesFocusedKind(when, cr.kind) {
				matched, bucket = true, classifyModeBucket(m, cr.kind, cr.minorMode)
				if bucket == modeOwn {
					break
				}
			}
		}
		if matched {
			boundActions[actID] = true
			out = append(out, d.bindingToEntry(b, bucket, false))
		}
	}
	for _, a := range nounActions {
		if boundActions[a.ID] {
			continue
		}
		bucket := classifyModeBucket(a.Mode, row.kind, row.minorMode)
		if slices.ContainsFunc(composed[1:], func(cr nounRow) bool { return isOwnMode(a.Mode, cr.kind, cr.minorMode) }) {
			bucket = modeOwn
		}
		out = append(out, actionEntry{actionID: a.ID, title: cmp.Or(a.Title, a.ID), marks: marksOf(a.Single, a.Sends), mode: a.Mode, when: a.When, bucket: bucket})
	}
	return out
}

func matchesFocusedKind(when, kind string) bool {
	if idx := strings.Index(when, "focusedKind=="+kind); idx >= 0 {
		end := idx + len("focusedKind=="+kind)
		return end == len(when) || strings.ContainsRune(" &|)", rune(when[end]))
	}
	return false
}

func classifyModeBucket(mode, kind, ownMode string) string {
	if isOwnMode(mode, kind, ownMode) {
		return modeOwn
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "insert":
		return modeInsert
	case "picker", "filter":
		return modeFilter
	case "normal", "":
		return modeNormal
	}
	return "other"
}

func (d detail) filteredActions(wantMode, sortMode string) []actionEntry {
	var out []actionEntry
	for _, e := range d.entries {
		if wantMode == modeAll || e.bucket == wantMode {
			out = append(out, e)
		}
	}
	if len(out) == 0 && wantMode == modeInsert {
		out = append(out, d.sharedInsert...)
	} else if len(out) == 0 && wantMode == modeFilter {
		out = append(out, d.sharedFilter...)
	}
	rank := func(e actionEntry) int {
		r := 2
		if e.hasBinding && e.key != "" {
			r = pick(e.enabled, 0, 1)
		}
		return pick(sortMode == sortWithoutKeysFirst, -r, r)
	}
	slices.SortStableFunc(out, func(a, b actionEntry) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(strings.ToLower(a.mode), strings.ToLower(b.mode)), cmp.Compare(strings.ToLower(a.key), strings.ToLower(b.key)), cmp.Compare(a.actionID, b.actionID))
	})
	return out
}

func (d detail) modeLabel(s page.Snapshot) string {
	has := !d.modeRec.Ref().IsZero()
	if d.row.minorMode == "" && !has {
		return page.JoinHints("none", page.Hint("adds minor."+d.row.kind, nounsKey(s, "open", 0, "enter")))
	}
	name := cmp.Or(d.row.minorMode, d.modeRec.ID)
	if !has {
		return name + " · not created yet"
	}
	return name + pick(d.modeRec.BoolProp("enabled"), " · on", " · off")
}

func (d detail) tailorLabel() string {
	if d.tailorTask.Ref().IsZero() {
		return "not in Tailor every noun yet"
	}
	st := cmp.Or(d.tailorTask.StringProp("status"), "todo")
	if !d.tailorLane.Ref().IsZero() {
		return fmt.Sprintf("%s · task %s · lane %s", d.tailorTask.Title(), st, cmp.Or(d.tailorLane.StringProp("laneStatus"), "planned"))
	}
	return fmt.Sprintf("%s · %s", d.tailorTask.Title(), st)
}

func (d detail) known() bool                   { return d.found }
func (d detail) noun() nounRow                 { return d.row }
func (d detail) opensOn() string               { return d.opensLabel }
func (d detail) mode() (domain.Record, bool)   { return d.modeRec, !d.modeRec.Ref().IsZero() }
func (d detail) tailor() (domain.Record, bool) { return d.tailorTask, !d.tailorTask.Ref().IsZero() }
func (d detail) pageList() []pageBadge         { return d.pages }
func (d detail) missingList() []missingEntry   { return d.missing }

func (d detail) sections() []string {
	defaults := []string{stopProps, stopPages, stopActions, stopMissing}
	var custom, out []string
	if raw, ok := d.row.rec.Prop("sections"); ok && raw != nil {
		if b, err := json.Marshal(raw); err == nil && json.Unmarshal(b, &custom) == nil {
			for _, s := range custom {
				if s = strings.TrimSpace(strings.ToLower(s)); slices.Contains(defaults, s) && !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
		}
	}
	if len(out) == 0 {
		return defaults
	}
	return out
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

func marksOf(single, sends bool) string {
	return pick(single, " · one at a time", "") + pick(sends, " · sends", "")
}

func groupTitle(group int) string {
	return pick(group == groupHasHome, "HAS HOME PAGE", "FALLS BACK TO SHOW")
}

func (p *Page) readNouns(s page.Snapshot) declarative.Reading {
	p.dataGen++
	p.data = load(s, p.search.Text(), p.search.Matcher(s, "*"))
	rows := p.data.nouns()
	lines := make([]declarative.Line, len(rows))
	for i, r := range rows {
		lines[i] = declarative.Line{
			Key: r.kind, Section: groupTitle(r.group), Heading: true, Record: r.rec,
			Values: func() []value.Field {
				wishes := pick(r.openWishes > 0, pluralWord(r.openWishes, "wish"), "")
				return []value.Field{
					text("groupTitle", groupTitle(r.group)), flag("hasHome", r.group == groupHasHome),
					toned("bar", "▎", r.colorName), toned("icon", r.icon, r.colorName),
					text("plural", r.plural), text("wishes", wishes), text("count", fmt.Sprintf("%5d", r.count)),
				}
			},
		}
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field { return p.pageValues(s) }}
}

func (p *Page) pageValues(s page.Snapshot) []value.Field {
	w, _ := p.host.Size()
	q := strings.TrimSpace(p.search.Text())
	emptyText := pick(q != "", "No nouns match your filter.", "No nouns found.")
	meta := pluralWord(len(p.data.nouns()), "noun") + pick(q != "", " · /"+q, "")
	out := []value.Field{flag("single", w > 0 && w < 60), text("side", p.side), text("emptyText", emptyText), text("listMeta", meta), text("hint", p.hint(s))}
	if !p.det.known() {
		return out
	}
	row := p.det.noun()
	hasTailor := row.tailorStatus != ""
	rmeta := fmt.Sprintf("%s · %s", row.kind, pluralWord(row.count, "record"))
	if len(row.schema.Also) > 0 {
		rmeta += " · also: " + strings.Join(row.schema.Also, ", ")
	}
	rightW := p.rightWidth()
	words := []declarative.Word{{Text: row.icon, Tone: row.colorName, Bold: true, Cut: true}, {Text: " "}, {Text: row.plural, Tone: "text", Bold: true}}
	if rightW <= 0 || rightW-min(2, runewidth.StringWidth(row.icon))-1-runewidth.StringWidth(row.plural)-3-pick(hasTailor, runewidth.StringWidth("tailor: "+row.tailorStatus)+2, 0) >= 8 {
		words = append(words, declarative.Word{Text: "   " + rmeta, Tone: "muted"})
	}
	return append(out, flag("hasTailor", hasTailor), declarative.Words("rightHead", words...), toned("tailorBadge", "tailor: "+row.tailorStatus, row.tailorStatus))
}

func (p *Page) readProps(s page.Snapshot) declarative.Reading {
	if !p.det.known() {
		return declarative.Reading{}
	}
	row, onProps := p.det.noun(), p.side == sideContent && p.stop == stopProps
	m, hasM := p.det.mode()
	open := nounsKey(s, "open", 0, "enter")
	specs := [propCount][4]string{
		{"Icon", row.icon, page.Hint("change", nounsKey(s, "edit_icon", 0, "i")), row.colorName},
		{"Color", "● " + row.colorName, page.Hint("pick", nounsKey(s, "edit_color", 0, "c")), row.colorName},
		{"Opens on", p.det.opensOn(), page.Hint("pick", nounsKey(s, "edit_opens_on", 0, "o")), pick(row.opensOn == domain.HomeShow, "amber", "emerald")},
		{"Mode", p.det.modeLabel(s), page.JoinHints(page.Hint("toggle", open), page.Hint("edit", page.ActionKey(s, "record.set", "e"))), pick(hasM && m.BoolProp("enabled"), "emerald", "muted")},
		{"Tailor", p.det.tailorLabel(), page.Hint("open task", open), cmp.Or(row.tailorStatus, "dim")},
	}
	lines := make([]declarative.Line, propCount)
	for i, sp := range specs {
		lines[i] = declarative.Line{Key: strconv.Itoa(i), Values: func() []value.Field {
			rightW := p.rightWidth()
			return []value.Field{text("label", sp[0]), toned("val", sp[1], sp[3]), text("hint", sp[2]), flag("hasHint", rightW <= 0 || rightW-11 > runewidth.StringWidth(sp[2])+6), flag("sel", onProps && i == p.propIdx)}
		}}
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field { return []value.Field{flag("active", onProps), text("stop", stopProps)} }}
}

func (p *Page) readPages(_ page.Snapshot) declarative.Reading {
	if !p.det.known() {
		return declarative.Reading{}
	}
	pages, onPages := p.det.pageList(), p.side == sideContent && p.stop == stopPages
	lines := make([]declarative.Line, len(pages))
	for i, pg := range pages {
		lines[i] = declarative.Line{Key: pg.id, Values: func() []value.Field {
			return []value.Field{text("label", " "+pg.label+" "), flag("isHome", pg.isHome), text("bg", strings.ToLower(strings.TrimSpace(pg.color))), flag("sel", onPages && i == p.pageIdx)}
		}}
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field { return []value.Field{flag("active", onPages), text("stop", stopPages)} }}
}

func (p *Page) readActions(_ page.Snapshot) declarative.Reading {
	acts := p.shownActions()
	lines := make([]declarative.Line, len(acts))
	for i, e := range acts {
		lines[i] = declarative.Line{Key: e.actionID + "\x00" + e.binding.ID, Record: e.binding, Values: func() []value.Field {
			keyStr, keyTone := "—", "muted"
			if e.hasBinding && e.key != "" {
				keyStr, keyTone = pick(e.enabled, e.key, e.key+" (off)"), pick(e.enabled, "gold", "muted")
			}
			modeStr, title := cmp.Or(e.mode, "normal")+pick(e.shared, " · shared", ""), e.title
			if e.actionID != "" && !strings.EqualFold(e.title, e.actionID) {
				title += "  " + e.actionID
			}
			return []value.Field{toned("key", keyStr, keyTone), text("mode", modeStr), text("title", title+e.marks), flag("disabled", e.hasBinding && !e.enabled)}
		}}
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field {
		sortLabel := pick(p.sortMode == sortWithoutKeysFirst, "without keys first", "with keys first")
		countStr, rightW := strconv.Itoa(len(acts)), p.rightWidth()
		out := []value.Field{
			flag("active", p.side == sideContent && p.stop == stopActions), text("stop", stopActions),
			text("actCount", countStr), text("sortPill", " "+sortLabel+" "),
			flag("showSort", rightW <= 0 || 24+len(countStr)+runewidth.StringWidth(sortLabel) < rightW),
		}
		for i, tx := 0, 0; i < len(modeFilterOrder); i++ {
			pill := " " + p.modeTabLabel(modeFilterOrder[i]) + " "
			pw := runewidth.StringWidth(pill)
			if rightW > 0 && tx+pw > rightW {
				break
			}
			out = append(out, text(fmt.Sprintf("m%d", i), pill), flag(fmt.Sprintf("m%don", i), modeFilterOrder[i] == p.modeFilter))
			if tx += pw + 1; rightW > 0 && tx >= rightW-2 {
				break
			}
		}
		return out
	}}
}

func (p *Page) readMissing(s page.Snapshot) declarative.Reading {
	if !p.det.known() {
		return declarative.Reading{}
	}
	row, missing := p.det.noun(), p.det.missingList()
	lines := make([]declarative.Line, len(missing)+1)
	for i, m := range missing {
		lines[i] = declarative.Line{Key: m.rec.ID, Record: m.rec, Values: func() []value.Field {
			glyph := cmp.Or(map[string]string{"done": "✓", "in_progress": "●"}[m.status], "○")
			gtone := cmp.Or(map[string]string{"done": "emerald", "in_progress": "blue"}[m.status], "orange")
			return []value.Field{flag("add", false), toned("glyph", glyph, gtone), text("title", m.title), flag("done", m.status == "done"), text("age", domain.AgeSince(m.rec.UpdatedAt, p.now))}
		}}
	}
	lines[len(missing)] = declarative.Line{Key: "+add", Values: func() []value.Field {
		return []value.Field{flag("add", true), text("title", "+ Write down a missing action for "+row.plural+"…")}
	}}
	return declarative.Reading{Lines: lines, Values: func() []value.Field {
		note := page.JoinHints(pluralWord(len(missing), "wish"), page.Hint("add", nounsKey(s, "add_wish", 0, "w"))) + pick(row.tailorStatus == "done", " (open even when done)", "")
		return []value.Field{flag("active", p.side == sideContent && p.stop == stopMissing), text("stop", stopMissing), text("missNote", note)}
	}}
}
