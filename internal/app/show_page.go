package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/show"
	"ofam.dev/mabuchii/internal/review"
	"ofam.dev/mabuchii/internal/store"
)

// openRecordShow navigates to the Focus-style dynamic Show page for any record,
// resolving active view overrides -> noun schema default (`showView`/`views["show"]`) -> generic fallback.
func (a *App) openRecordShow(ref domain.Ref) {
	a.openRecordShowWithView(ref, "")
}

// openRecordShowWithView opens ref on Show with an optional explicit active-view override.
func (a *App) openRecordShowWithView(ref domain.Ref, viewOverride string) {
	if ref.Kind == "" || ref.ID == "" {
		return
	}
	if strings.TrimSpace(viewOverride) == "" && !a.ui.onPage(pageProject) && a.ui.settingBool(review.SettingProjectReviewPage, true) {
		if noun, ok := a.lib.storedRecord(domain.Ref{Kind: "noun", ID: ref.Kind}); ok && slices.Contains(strings.Fields(noun.ShowPage()), string(pageProject)) {
			a.openProjectReview(ref.ID)
			return
		}
	}
	from := ""
	if !a.ui.onPage(pageShow) {
		from = string(a.ui.currentPage())
		if from == "" {
			from = string(pageFocus)
		}
	}
	a.closeInlineModal()

	ov := strings.TrimSpace(viewOverride)
	if nounShowView := a.lib.nounShowView(ref.Kind); nounShowView != "" || a.store != nil {
		a.tell(pageShow, show.SetNounShowView(ref.Kind, nounShowView))
	}
	if from != "" {
		origin, originOverrides := a.activeShowOrigin(from)
		a.tell(pageShow, show.SetOriginView(origin))
		a.tell(pageShow, show.SetOriginOverrides(originOverrides))
		a.tell(pageShow, show.SetViewOverride(ov))
		a.openHostedPage(pageShow, page.OpenRecord{Ref: ref, From: from})
		return
	}
	a.openHostedPage(pageShow, page.OpenRecord{Ref: ref, From: ""})
	if ov != "" {
		a.tell(pageShow, show.SetViewOverride(ov))
	}
}

// activeShowOrigin captures the originating view token and any per-noun Show view
// overrides declared on the active view (such as a custom page's `showViews` or `showView`).
func (a *App) activeShowOrigin(from string) (string, map[string]string) {
	switch from {
	case string(pageCustom), string(pageExtension):
		cid := a.activeCustomPageID()
		if cid == "" {
			return from, nil
		}
		origin := "page:" + cid
		if a.store == nil {
			return origin, nil
		}
		rec, ok := a.lib.storedRecord(domain.Ref{Kind: "page", ID: cid})
		if !ok {
			return origin, nil
		}
		return origin, pageShowViewOverrides(rec)
	case string(pageData):
		if f, ok := a.factsOf(pageData); ok && f.Extra["view"] != "" {
			return "data:" + f.Extra["view"], nil
		}
	}
	return from, nil
}

func pageShowViewOverrides(rec domain.Record) map[string]string {
	var out map[string]string
	if raw, ok := rec.Props["showViews"].(map[string]any); ok {
		for k, v := range raw {
			k = strings.TrimSpace(k)
			sv := strings.TrimSpace(domain.FormatValue(v))
			if k != "" && sv != "" {
				if out == nil {
					out = map[string]string{}
				}
				out[k] = sv
			}
		}
	}
	if sv := strings.TrimSpace(rec.StringProp("showView")); sv != "" {
		if out == nil {
			out = map[string]string{}
		}
		if out["*"] == "" {
			out["*"] = sv
		}
	}
	return out
}

func (l *library) nounShowView(kind string) string {
	if l.store == nil || kind == "" {
		return ""
	}
	rec, ok := l.storedRecord(domain.Ref{Kind: "noun", ID: kind})
	if !ok {
		return ""
	}
	return strings.TrimSpace(rec.StringProp("showView"))
}

// resolveRecordShowView resolves which Show view ID draws ref from origin with optional
// explicit override, honoring ui.noun_default_show_view.
func (l *library) resolveRecordShowView(ref domain.Ref, origin, viewOverride string) (viewID, source string) {
	var sc domain.NounSchema
	for _, item := range l.ui.nounSchemas() {
		if item.Kind == ref.Kind {
			sc = item
			break
		}
	}
	var origins []string
	if o := strings.TrimSpace(origin); o != "" {
		origins = append(origins, o)
		if head, _, ok := strings.Cut(o, ":"); ok && head != "page" {
			origins = append(origins, head)
		}
	}
	var originOverrides map[string]string
	if cid, ok := strings.CutPrefix(strings.TrimSpace(origin), "page:"); ok && cid != "" && l.store != nil {
		if rec, found := l.storedRecord(domain.Ref{Kind: "page", ID: cid}); found {
			originOverrides = pageShowViewOverrides(rec)
		}
	}
	return show.ResolveView(
		ref.Kind,
		sc,
		l.nounShowView(ref.Kind),
		origins,
		viewOverride,
		originOverrides,
		l.ui.settingBool(show.SettingNounDefaultShowView, true),
	)
}

func (a *App) showGraphFor(ref domain.Ref, depth int) page.Graph {
	if ref.Kind == "" || ref.ID == "" || a.store == nil {
		return page.Graph{}
	}
	if a.reads != nil {
		a.reads.syncPanes(a.livePanesSig())
		if cached, ok := a.reads.graph(ref, depth); ok {
			return cached
		}
	}
	ctx := context.Background()
	g, err := a.reads.shown().ConnectedGraph(ctx, ref, depth)
	if err != nil {
		// Fallback for ephemeral live mux panes or in-memory file/dir records not yet persisted in SQLite.
		if ref.Kind == "pane" {
			if p, ok := a.livePane(ref.ID); ok {
				g = store.ConnectedGraph{Root: paneToRecord(p)}
				if p.TaskID != "" {
					if tk, ok := a.reads.record(domain.Ref{Kind: "task", ID: p.TaskID}); ok {
						g.Direct = append(g.Direct, store.ConnectedNode{
							Record: tk, Direction: "out", Edge: "taskId", Auto: true, Depth: 1,
						})
					}
				}
			}
		} else if vrec, ok := a.virtualFSRecord(ref); ok {
			g = store.ConnectedGraph{Root: vrec}
		}
	}

	// Merge any live mux panes referencing this record (e.g., taskId == root.ID) if not already linked.
	if a.mux != nil && g.Root.Kind == "task" {
		seenPane := map[string]bool{}
		for _, n := range g.Direct {
			if n.Record.Kind == "pane" {
				seenPane[n.Record.ID] = true
			}
		}
		for _, p := range a.mux.List() {
			if p.TaskID == g.Root.ID && !seenPane[p.ID] {
				g.Direct = append(g.Direct, store.ConnectedNode{
					Record: paneToRecord(p), Direction: "in", Edge: "taskId", Auto: true, Depth: 1,
				})
			}
		}
	}

	g.Root = enrichFSShowRoot(g.Root, a.ui.settingString("ui.file_reader", "rich") == "plain", a.actionKey("record.read_file", defaultReadFileKey))

	hist, _ := a.reads.shown().RecordHistory(ctx, ref, 30)
	out := page.Graph{
		Root:     g.Root,
		Direct:   toPageNeighbors(g.Direct),
		Indirect: toPageNeighbors(g.Indirect),
		History:  hist,
	}
	if a.reads != nil {
		a.reads.setGraph(ref, depth, out)
	}
	return out
}

func toPageNeighbors(nodes []store.ConnectedNode) []page.Neighbor {
	if len(nodes) == 0 {
		return nil
	}
	out := make([]page.Neighbor, len(nodes))
	for i, n := range nodes {
		out[i] = page.Neighbor{
			Record:    n.Record,
			Direction: n.Direction,
			Edge:      n.Edge,
			ViaRef:    n.ViaRef,
			ViaLabel:  n.ViaLabel,
		}
	}
	return out
}

func (a *App) labelForRef(ref domain.Ref) string {
	if lbl, ok := a.ui.label(ref); ok && lbl != "" {
		return lbl
	}
	if rec, ok := a.reads.record(ref); ok {
		lbl := rec.Title()
		a.ui.setLabel(ref, lbl)
		return lbl
	}
	if vrec, ok := a.virtualFSRecord(ref); ok {
		return vrec.Title()
	}
	return ref.ID
}

func showRecordSummary(rec domain.Record) string {
	for _, k := range []string{"status", "runStatus", "priority", "key", "harness", "category"} {
		if v := strings.TrimSpace(rec.StringProp(k)); v != "" {
			return v
		}
	}
	return rec.Kind
}

func (u *uiState) relateTopNouns() []string {
	raw := u.settingString("ui.relate_top_nouns", "task,project,pane,lane,document,pr,question,command")
	var out []string
	seen := map[string]bool{}
	for _, tok := range strings.Split(raw, ",") {
		k := strings.ToLower(strings.TrimSpace(tok))
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

func (a *App) relateRecordsForKind(kind string, exclude domain.Ref) []domain.Record {
	ctx := context.Background()
	var recs []domain.Record
	seen := map[string]bool{}
	if kind == "pane" && a.mux != nil {
		for _, p := range a.mux.List() {
			r := a.mail.livePaneRecord(p)
			if r.Ref() == exclude || r.BoolProp("archived") {
				continue
			}
			seen[r.ID] = true
			recs = append(recs, r)
		}
	}
	stored, _ := a.store.List(ctx, domain.Query{Kind: kind, Limit: 500})
	for _, r := range stored {
		if seen[r.ID] || r.Ref() == exclude || r.BoolProp("archived") {
			continue
		}
		recs = append(recs, r)
	}
	return recs
}

// openRelatePicker opens a 3-level nested picker (Noun -> Record -> Relation Edge)
// starting with the editable top 8 nouns (`setting:ui.relate_top_nouns`) at the top.
// Supports standard Normal-mode nested picker navigation (`l`/Enter drills in, `h` goes back).
func (a *App) openRelatePicker(from domain.Record) {
	topKinds := a.ui.relateTopNouns()
	topRank := make(map[string]int, len(topKinds))
	for i, k := range topKinds {
		topRank[k] = i
	}

	schemaByKind := make(map[string]domain.NounSchema, len(a.ui.cachedSchemas()))
	for _, sc := range a.ui.cachedSchemas() {
		schemaByKind[sc.Kind] = sc
	}

	countFor := func(kind string) int {
		if kind == "pane" && a.mux != nil {
			return len(a.relateRecordsForKind("pane", from.Ref()))
		}
		return a.ui.countOf(kind)
	}

	makeNounItem := func(sc domain.NounSchema, isTop bool) picker.Item {
		cnt := countFor(sc.Kind)
		badge := fmt.Sprintf("%d", cnt)
		if isTop {
			badge = fmt.Sprintf("★ %d", cnt)
		}
		plural := sc.Plural
		if plural == "" {
			plural = sc.Kind
		}
		icon := sc.Icon
		if icon == "" {
			icon = "◆"
		}
		return picker.Item{
			ID:     sc.Kind,
			Label:  icon + " " + plural,
			Badge:  badge,
			Detail: sc.Description,
			Color:  sc.Color,
		}
	}

	var items []picker.Item
	emitted := map[string]bool{}
	// 1. Top configured nouns first (default top 8, editable via setting:ui.relate_top_nouns).
	for _, k := range topKinds {
		if sc, ok := schemaByKind[k]; ok {
			items = append(items, makeNounItem(sc, true))
			emitted[k] = true
		}
	}
	// 2. Remaining nouns sorted by record count descending, then alphabetically.
	var rest []domain.NounSchema
	for _, sc := range a.ui.cachedSchemas() {
		if emitted[sc.Kind] {
			continue
		}
		rest = append(rest, sc)
	}
	sort.SliceStable(rest, func(i, j int) bool {
		ci, cj := countFor(rest[i].Kind), countFor(rest[j].Kind)
		if ci != cj {
			return ci > cj
		}
		return rest[i].Kind < rest[j].Kind
	})
	for _, sc := range rest {
		items = append(items, makeNounItem(sc, false))
	}
	// 3. Quick inline shortcut to edit the top nouns list (`setting:ui.relate_top_nouns`).
	items = append(items, picker.Item{
		ID:     "__edit_top__",
		Label:  "✎ Edit top nouns…",
		Badge:  "cfg",
		Detail: "Customize setting:ui.relate_top_nouns (" + strings.Join(topKinds, ", ") + ")",
		Color:  "amber",
	})

	a.openDrillPicker("Relate "+from.Title()+" to…", "Choose noun (Enter / l open records · top nouns from ui.relate_top_nouns)", items, func(nounItem picker.Item) {
		if nounItem.ID == "__edit_top__" {
			a.closePicker()
			if sRec, err := a.stored(context.Background(), domain.Ref{Kind: "setting", ID: "ui.relate_top_nouns"}); err == nil {
				a.openRecordForm(sRec)
			}
			return
		}
		toKind := nounItem.ID
		recs := a.relateRecordsForKind(toKind, from.Ref())
		recItems := make([]picker.Item, 0, len(recs))
		for _, r := range recs {
			recItems = append(recItems, picker.Item{
				ID:     r.ID,
				Label:  r.Title(),
				Badge:  cmp.Or(r.StringProp("status"), r.StringProp("runStatus"), r.Kind),
				Detail: showRecordSummary(r),
				Color:  a.ui.nounColorName(r.Kind),
				Pane:   page.PickerPane(r),
			})
		}
		hint := "Pick target record or type new title to create & relate (" + page.JoinHints(
			page.HintWith(" / ", "edge", "Enter", "l"),
			page.Hint("nouns", "h"),
		) + ")"
		if len(recItems) == 0 {
			hint = "No " + nounItem.Label + " yet · pick + New " + toKind + "… or type title (h back to nouns)"
		}
		a.pushPicker("Relate "+from.Title()+" -> "+nounItem.Label, hint, recItems, true, a.ui.isOverlayInsert(), func(chosen picker.Item) {
			toID := chosen.ID
			edgeChoices := []picker.Item{
				{ID: "relates_to", Label: "relates_to", Badge: "edge", Detail: "General bidirectional link", Color: "cyan"},
				{ID: "blocks", Label: "blocks", Badge: "edge", Detail: "This record blocks the target", Color: "rose"},
				{ID: "depends_on", Label: "depends_on", Badge: "edge", Detail: "This record depends on the target", Color: "amber"},
				{ID: "implements", Label: "implements", Badge: "edge", Detail: "Implements or fulfills the target", Color: "emerald"},
				{ID: "references", Label: "references", Badge: "edge", Detail: "Cites or references the target", Color: "blue"},
				{ID: "derived_from", Label: "derived_from", Badge: "edge", Detail: "Produced or derived from target", Color: "violet"},
				{ID: "tracks", Label: "tracks", Badge: "edge", Detail: "Tracks work or context for target", Color: "pink"},
				{ID: "works_on", Label: "works_on", Badge: "edge", Detail: "Pane works on target lane or task", Color: "emerald"},
				{ID: "orchestrates", Label: "orchestrates", Badge: "edge", Detail: "Orchestrator pane coordinates target lane", Color: "violet"},
				{ID: "child_of", Label: "child_of", Badge: "edge", Detail: "Sub-pane or child item under parent", Color: "blue"},
			}
			a.pushPicker("Choose Relation Edge -> "+chosen.Label, "Pick edge label ("+page.JoinHints(page.Hint("confirm", "Enter"), page.Hint("back to records", "h"))+")", edgeChoices, false, a.ui.isOverlayInsert(), func(edgeIt picker.Item) {
				a.runAction("relation.add", map[string]any{
					"fromKind": from.Kind,
					"fromId":   from.ID,
					"edge":     edgeIt.ID,
					"toKind":   toKind,
					"toId":     toID,
				})
			})
		})
		a.enablePickerCreate(toKind)
	})
}

func (u *uiState) nounColorName(kind string) string {
	for _, sc := range u.cachedSchemas() {
		if sc.Kind == kind && sc.Color != "" {
			return sc.Color
		}
	}
	return "cyan"
}

func (a *App) showRef() domain.Ref {
	f, _ := a.factsOf(pageShow)
	return domain.Ref{Kind: f.Extra["refKind"], ID: f.Extra["refId"]}
}

func (a *App) showHasStack() bool {
	f, ok := a.factsOf(pageShow)
	return ok && f.Extra["stack"] != "" && f.Extra["stack"] != "0"
}

const pageProject pageID = "project_review"

func (a *App) shownProject() domain.Ref {
	f, _ := a.factsOf(pageProject)
	return domain.Ref{Kind: "project", ID: f.Extra["shown"]}
}

func (a *App) openProjectReview(id string) dispatch.Result {
	pid := strings.TrimSpace(id)
	if rec, ok := a.focusedRecord(); pid == "" && ok && rec.Kind == "project" {
		pid = rec.ID
	}
	if pid = cmp.Or(pid, a.ui.activeProjectID()); pid == "" {
		a.openProjectFilterPicker()
		return dispatch.Result{Message: "Select a project to review"}
	}
	ref := domain.Ref{Kind: "project", ID: pid}
	if !a.ui.settingBool(review.SettingProjectReviewPage, true) {
		a.openRecordShow(ref)
		return dispatch.Result{Message: "Opened project record"}
	}
	a.closeInlineModal()
	a.pushNavHistory()
	a.openHostedPage(pageProject, page.OpenRecord{Ref: ref, From: string(a.ui.currentPage())})
	return dispatch.Result{Message: "Page -> Project Review"}
}
