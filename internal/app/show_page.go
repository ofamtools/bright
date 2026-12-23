package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/store"
	"bright/internal/vt"
)

type showItemKind int

const (
	showItemProp showItemKind = iota
	showItemDirect
	showItemIndirect
	showItemChangeSet
)

type showItem struct {
	section     string
	sectionKind string // noun kind for icon/color, or "" for meta sections
	itemKind    showItemKind
	propName    string
	propValue   string
	jumpTarget  domain.Ref
	node        store.ConnectedNode
	changeSet   *domain.ChangeSet
}

type showHistoryCache struct {
	ref     domain.Ref
	epoch   int64
	entries []domain.ChangeSet
}

var (
	showHistoryMu sync.RWMutex
	showHistories = map[*App]*showHistoryCache{}
)

func (a *App) setShowHistory(ref domain.Ref, epoch int64, entries []domain.ChangeSet) {
	cp := append([]domain.ChangeSet(nil), entries...)
	showHistoryMu.Lock()
	showHistories[a] = &showHistoryCache{ref: ref, epoch: epoch, entries: cp}
	showHistoryMu.Unlock()
}

func (a *App) showHistory() []domain.ChangeSet {
	showHistoryMu.RLock()
	hc := showHistories[a]
	showHistoryMu.RUnlock()
	return hc.entriesFor(a.ui.showRef)
}

func (hc *showHistoryCache) entriesFor(ref domain.Ref) []domain.ChangeSet {
	if hc == nil || hc.ref != ref {
		return nil
	}
	return hc.entries
}

func (a *App) show2HopEnabled() bool {
	for _, s := range a.ui.cache.settings {
		if s.ID == "ui.show_2hop" {
			return s.BoolProp("value")
		}
	}
	return true
}

// openRecordShow navigates to the Focus-style dynamic Show page for any record.
func (a *App) openRecordShow(ref domain.Ref) {
	if ref.Kind == "" || ref.ID == "" {
		return
	}
	if a.ui.page != pageShow {
		a.ui.showPrevPage = a.ui.page
		a.ui.showStack = nil
	} else if a.ui.showRef.Kind != "" && a.ui.showRef != ref {
		a.ui.showStack = append(a.ui.showStack, a.ui.showRef)
		if len(a.ui.showStack) > 32 {
			a.ui.showStack = a.ui.showStack[len(a.ui.showStack)-32:]
		}
	}
	a.ui.page = pageShow
	a.ui.showRef = ref
	a.ui.showIdx = 0
	if a.tasksModalOpen() {
		a.closeTasksModal()
	}
	a.ui.cache.showLoaded = false
	a.refreshShowGraph()
	lbl := a.ui.cache.showGraph.Root.Title()
	if lbl == "" {
		lbl = ref.String()
	}
	a.setStatus(fmt.Sprintf("Show %s: %s (%d direct · %d 2-hop)", ref.Kind, lbl, len(a.ui.cache.showGraph.Direct), len(a.ui.cache.showGraph.Indirect)), false)
}

// popRecordShow walks backward through the Show breadcrumb history stack.
func (a *App) popRecordShow() {
	if a.ui.page != pageShow {
		return
	}
	if len(a.ui.showStack) > 0 {
		prev := a.ui.showStack[len(a.ui.showStack)-1]
		a.ui.showStack = a.ui.showStack[:len(a.ui.showStack)-1]
		a.ui.showRef = prev
		a.ui.showIdx = 0
		a.ui.cache.showLoaded = false
		a.refreshShowGraph()
		a.setStatus("Back -> "+a.ui.cache.showGraph.Root.Title(), false)
		return
	}
	back := a.ui.showPrevPage
	if back == "" || back == pageShow {
		back = pageFocus
	}
	a.ui.page = back
	a.setStatus("Returned to "+string(back), false)
}

func (a *App) refreshShowGraph() {
	if a.ui.page != pageShow || a.ui.showRef.Kind == "" || a.ui.showRef.ID == "" {
		return
	}
	ep := a.store.Epoch()
	depth := 1
	if a.show2HopEnabled() {
		depth = 2
	}
	if a.ui.cache.showLoaded && a.ui.cache.showRef == a.ui.showRef && a.ui.cache.showEpoch == ep && a.ui.cache.showDepth == depth {
		return
	}
	ctx := context.Background()
	g, err := a.store.ConnectedGraph(ctx, a.ui.showRef, depth)
	if err != nil {
		// Fallback for ephemeral live mux panes not yet persisted in SQLite.
		if a.ui.showRef.Kind == "pane" && a.mux != nil {
			if p, ok := a.mux.Get(a.ui.showRef.ID); ok {
				g = store.ConnectedGraph{Root: paneToRecord(p)}
				if p.TaskID != "" {
					if tk, err := a.store.Get(ctx, domain.Ref{Kind: "task", ID: p.TaskID}); err == nil {
						g.Direct = append(g.Direct, store.ConnectedNode{
							Record: tk, Direction: "out", Edge: "taskId", Auto: true, Depth: 1,
						})
					}
				}
			}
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

	hist, _ := a.store.RecordHistory(ctx, a.ui.showRef, 30)
	a.setShowHistory(a.ui.showRef, ep, hist)

	a.ui.cache.showGraph = g
	a.ui.cache.showRef = a.ui.showRef
	a.ui.cache.showEpoch = ep
	a.ui.cache.showDepth = depth
	a.ui.cache.showLoaded = true
}

func (a *App) showPageItems() []showItem {
	a.refreshShowGraph()
	g := a.ui.cache.showGraph
	root := g.Root
	if root.Kind == "" || root.ID == "" {
		return nil
	}

	var items []showItem

	// 1. PROPERTIES section (all properties visible — zero hidden fields!)
	schemaByKind := map[string]domain.NounSchema{}
	for _, sc := range a.ui.cache.schemas {
		schemaByKind[sc.Kind] = sc
	}
	sc := schemaByKind[root.Kind]
	refTargets := map[string]string{
		"parentId":          root.Kind,
		"taskId":            "task",
		"paneId":            "pane",
		"activePaneId":      "pane",
		"pipelineId":        "pipeline",
		"defaultPipelineId": "pipeline",
		"runId":             "run",
		"turnId":            "turn",
		"harness":           "harness",
		"profileId":         "profile",
	}
	for _, ps := range sc.Properties {
		if ps.Type == domain.PropRef && ps.TargetKind != "" {
			refTargets[ps.Name] = ps.TargetKind
		}
	}

	seenProp := map[string]bool{}
	addProp := func(name string, raw any) {
		if seenProp[name] {
			return
		}
		seenProp[name] = true
		val := domain.FormatValue(raw)
		if val == "" {
			val = "—"
		}
		var jump domain.Ref
		if tk := refTargets[name]; tk != "" {
			if idStr, ok := raw.(string); ok && strings.TrimSpace(idStr) != "" {
				cand := domain.Ref{Kind: tk, ID: strings.TrimSpace(idStr)}
				if cand != root.Ref() {
					jump = cand
					val = "↗ " + a.labelForRef(cand)
				}
			}
		}
		items = append(items, showItem{
			section:    "PROPERTIES",
			itemKind:   showItemProp,
			propName:   name,
			propValue:  val,
			jumpTarget: jump,
		})
	}

	for _, ps := range sc.Properties {
		if raw, ok := root.Props[ps.Name]; ok {
			addProp(ps.Name, raw)
		}
	}
	extraKeys := make([]string, 0, len(root.Props))
	for k := range root.Props {
		if !seenProp[k] {
			extraKeys = append(extraKeys, k)
		}
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		addProp(k, root.Props[k])
	}
	addProp("id", root.ID)
	addProp("kind", root.Kind)

	// 2. Dynamic 1-Hop Relation Sections grouped by connected noun kind (zero hardcoding!)
	if len(g.Direct) > 0 {
		byKind := map[string][]store.ConnectedNode{}
		var kindOrder []string
		for _, node := range g.Direct {
			k := node.Record.Kind
			if _, ok := byKind[k]; !ok {
				kindOrder = append(kindOrder, k)
			}
			byKind[k] = append(byKind[k], node)
		}
		sort.Strings(kindOrder)
		for _, k := range kindOrder {
			nodes := byKind[k]
			secTitle := strings.ToUpper(k) + "S"
			if nsc, ok := schemaByKind[k]; ok && nsc.Plural != "" {
				secTitle = strings.ToUpper(nsc.Plural)
			}
			secHeader := fmt.Sprintf("%s (%d)", secTitle, len(nodes))
			for _, node := range nodes {
				items = append(items, showItem{
					section:     secHeader,
					sectionKind: k,
					itemKind:    showItemDirect,
					jumpTarget:  node.Record.Ref(),
					node:        node,
				})
			}
		}
	}

	// 3. Dynamic 2-Hop Deep Graph Section (opt-out via setting `ui.show_2hop`)
	if len(g.Indirect) > 0 {
		secHeader := fmt.Sprintf("CONNECTED VIA NEIGHBORS (%d)", len(g.Indirect))
		for _, node := range g.Indirect {
			items = append(items, showItem{
				section:    secHeader,
				itemKind:   showItemIndirect,
				jumpTarget: node.Record.Ref(),
				node:       node,
			})
		}
	}

	// 4. Per-Record Change History / Undo Sets Section
	if hist := a.showHistory(); len(hist) > 0 {
		secHeader := fmt.Sprintf("CHANGE HISTORY / UNDO SETS (%d)", len(hist))
		for i := range hist {
			cs := hist[i]
			items = append(items, showItem{
				section:   secHeader,
				itemKind:  showItemChangeSet,
				changeSet: &cs,
			})
		}
	}

	return items
}

func (a *App) labelForRef(ref domain.Ref) string {
	if lbl, ok := a.ui.cache.labels[ref]; ok && lbl != "" {
		return lbl
	}
	if rec, err := a.store.Get(context.Background(), ref); err == nil {
		lbl := rec.Title()
		if a.ui.cache.labels != nil {
			a.ui.cache.labels[ref] = lbl
		}
		return lbl
	}
	return ref.ID
}

func (a *App) showFocusedRecord() (domain.Record, bool) {
	items := a.showPageItems()
	if len(items) == 0 {
		if a.ui.cache.showGraph.Root.ID != "" {
			return a.ui.cache.showGraph.Root, true
		}
		return domain.Record{}, false
	}
	it := items[clampIdx(a.ui.showIdx, len(items))]
	if it.itemKind == showItemDirect || it.itemKind == showItemIndirect {
		return it.node.Record, true
	}
	return a.ui.cache.showGraph.Root, true
}

func (a *App) activateShowRow() {
	items := a.showPageItems()
	if len(items) == 0 {
		return
	}
	it := items[clampIdx(a.ui.showIdx, len(items))]
	if it.itemKind == showItemChangeSet && it.changeSet != nil {
		a.openDiffPage(*it.changeSet)
		return
	}
	if it.jumpTarget.Kind != "" && it.jumpTarget.ID != "" {
		a.openRecordShow(it.jumpTarget)
		return
	}
	if a.ui.cache.showGraph.Root.ID != "" {
		a.openRecordForm(a.ui.cache.showGraph.Root)
	}
}

// drawShowPage renders the Focus-style universal Record Show page with dynamic relation sections.
func (a *App) drawShowPage(r render.Rect, pal render.Palette) {
	if r.W < 24 || r.H < 10 {
		return
	}
	a.refreshShowGraph()
	g := a.ui.cache.showGraph
	root := g.Root

	padX := r.X + 4
	contentW := r.W - 8
	if contentW > 104 {
		padX = r.X + (r.W-104)/2
		contentW = 104
	}
	y := r.Y + 1

	// Breadcrumb trail
	trail := []string{string(a.ui.showPrevPage)}
	if trail[0] == "" || trail[0] == string(pageShow) {
		trail[0] = "focus"
	}
	for _, ref := range a.ui.showStack {
		trail = append(trail, a.labelForRef(ref))
	}
	trail = append(trail, root.Title())
	crumb := "← backspace back  ·  " + strings.Join(trail, " › ")
	a.screen.DrawTruncated(padX, y, contentW, crumb, pal.Muted, pal.Bg, vt.AttrItalic)
	y++

	// Hero Header: Icon + Kind Badge + Record Title + Status + Tag Chips
	nIcon, nCol, _ := a.nounStyle(root.Kind, pal)
	if customIcon := strings.TrimSpace(root.StringProp("icon")); customIcon != "" {
		nIcon = customIcon
	}
	if customCol := strings.TrimSpace(root.StringProp("color")); customCol != "" {
		nCol = pal.SemanticColor(customCol)
	}
	hx := a.screen.DrawBadge(padX, y, padX+contentW, nIcon+" "+strings.ToUpper(root.Kind), pal.Bg, nCol, true) + 2
	titleStr := root.Title()
	if titleStr == "" {
		titleStr = root.ID
	}
	hx = a.screen.DrawTruncated(hx, y, max(12, padX+contentW-hx-18), titleStr, pal.Text, pal.Bg, vt.AttrBold) + 2
	if st := root.StringProp("status"); st != "" {
		hx = a.screen.DrawBadge(hx, y, padX+contentW, st, pal.Bg, pal.SemanticColor(st), true) + 1
	} else if rst := root.StringProp("runStatus"); rst != "" {
		hx = a.screen.DrawBadge(hx, y, padX+contentW, rst, pal.Bg, pal.SemanticColor(rst), true) + 1
	}
	y++

	// Subtitle: connection counts + project & tag chips + action hints
	sub := fmt.Sprintf("%d direct · %d 2-hop  │  e edit · @ projects · g c context · # tags · g r relate",
		len(g.Direct), len(g.Indirect))
	sx := a.screen.DrawTruncated(padX, y, contentW, sub, pal.Muted, pal.Bg, 0) + 2
	sx = a.drawProjectChips(sx, y, padX+contentW, root.Ref(), pal)
	for _, tg := range root.Tags() {
		if sx >= padX+contentW-4 {
			break
		}
		tc, _ := a.tagColor(tg, pal)
		sx = a.screen.DrawBadge(sx, y, padX+contentW, "#"+tg, pal.Bg, tc, false) + 1
	}
	y++
	rows := a.inlineDotRows(root)
	a.drawInlineDots(padX, y, contentW, rows, root, pal.Bg, pal)
	y += rows
	inset := a.replyInset(string(pageShow), pal)
	y += inset.Draw(root.Ref(), render.Rect{X: padX, Y: y, W: contentW, H: r.Y + r.H - y - 6}) + 1

	items := a.showPageItems()
	if len(items) == 0 {
		a.screen.DrawText(padX, y, contentW, "Record not found — press backspace to go back.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	curIdx := clampIdx(a.ui.showIdx, len(items))
	avail := max(1, (r.Y+r.H-2)-y)
	start := a.computeVariableScrollWindow("show_"+root.Kind+"_"+root.ID, curIdx, len(items), avail, func(i, st int) int {
		h := 1
		if i == curIdx {
			h += inset.Height(items[i].node.Record.Ref(), contentW, avail-3)
		}
		if i == st {
			return h + 2
		}
		if items[i].section != items[i-1].section {
			return h + 3
		}
		return h
	})

	lastSection := ""
	rendered := 0
	for i := start; i < len(items); i++ {
		it := items[i]
		if y >= r.Y+r.H-1 {
			break
		}
		if it.section != lastSection {
			if lastSection != "" {
				y++
			}
			if y+2 >= r.Y+r.H-1 {
				break
			}
			hdrCol := pal.Blue
			hdrPrefix := ""
			if it.sectionKind != "" {
				sIcon, sCol, _ := a.nounStyle(it.sectionKind, pal)
				hdrPrefix = sIcon + " "
				hdrCol = sCol
			} else if strings.HasPrefix(it.section, "CONNECTED VIA") {
				hdrCol = pal.Violet
			} else if strings.HasPrefix(it.section, "CHANGE HISTORY") {
				hdrPrefix = "↺ "
				hdrCol = pal.Amber
			}
			a.screen.DrawText(padX, y, contentW, hdrPrefix+it.section, hdrCol, pal.Bg, vt.AttrBold)
			y++
			a.screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
			y++
			lastSection = it.section
		}
		rendered++

		selected := !a.tasksModalOpen() && i == curIdx
		rowBG := pal.Bg
		if selected {
			rowBG = pal.FocusBg
			a.screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, rowBG, 0)
			a.screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
		}

		switch it.itemKind {
		case showItemProp:
			a.screen.DrawTruncated(padX+1, y, 20, it.propName, pal.Muted, rowBG, vt.AttrBold)
			valFG := pal.Text
			if it.jumpTarget.Kind != "" {
				valFG = pal.Cyan
			} else if it.propName == "status" || it.propName == "runStatus" || it.propName == "priority" {
				valFG = pal.SemanticColor(it.propValue)
			}
			a.screen.DrawTruncated(padX+22, y, contentW-23, it.propValue, valFG, rowBG, 0)

		case showItemDirect:
			rec := it.node.Record
			cIcon, cCol, _ := a.nounStyle(rec.Kind, pal)
			arrow := "→"
			if it.node.Direction == "in" {
				arrow = "←"
			}
			edgeLbl := arrow + " " + it.node.Edge
			a.screen.DrawText(padX+1, y, 2, cIcon, cCol, rowBG, vt.AttrBold)
			a.screen.DrawTruncated(padX+3, y, 16, edgeLbl, pal.Muted, rowBG, 0)
			a.screen.DrawTruncated(padX+20, y, contentW-36, rec.Title(), pal.Text, rowBG, vt.AttrBold)
			detail := showRecordSummary(rec)
			a.screen.DrawTruncated(padX+contentW-15, y, 15, detail, pal.SemanticColor(detail), rowBG, 0)

		case showItemIndirect:
			rec := it.node.Record
			cIcon, cCol, _ := a.nounStyle(rec.Kind, pal)
			viaIcon, _, _ := a.nounStyle(it.node.ViaRef.Kind, pal)
			a.screen.DrawText(padX+1, y, 2, cIcon, cCol, rowBG, vt.AttrBold)
			a.screen.DrawTruncated(padX+3, y, 12, rec.Kind, cCol, rowBG, 0)
			a.screen.DrawTruncated(padX+16, y, contentW-44, rec.Title(), pal.Text, rowBG, 0)
			viaTxt := fmt.Sprintf("via %s %s", viaIcon, it.node.ViaLabel)
			a.screen.DrawTruncated(padX+contentW-27, y, 27, viaTxt, pal.Muted, rowBG, vt.AttrItalic)

		case showItemChangeSet:
			if cs := it.changeSet; cs != nil {
				fieldNames := make([]string, 0, len(cs.Changes))
				for _, fc := range cs.Changes {
					fieldNames = append(fieldNames, fc.Field)
				}
				fieldsTxt := strings.Join(fieldNames, ", ")
				if fieldsTxt == "" {
					fieldsTxt = cs.Summary
				}
				undoneTag := ""
				if cs.Undone {
					undoneTag = " [UNDONE]"
				}
				kindCol := pal.Amber
				if cs.EventKind == "record.created" {
					kindCol = pal.Emerald
				} else if cs.EventKind == "record.deleted" {
					kindCol = pal.Rose
				}
				line := fmt.Sprintf("#%d · %s · %s · %s%s", cs.Seq, render.Clock(cs.Timestamp), cs.EventKind, fieldsTxt, undoneTag)
				fg := pal.Text
				if cs.Undone {
					fg = pal.Muted
				}
				a.screen.DrawText(padX+1, y, 2, "↺", kindCol, rowBG, vt.AttrBold)
				a.screen.DrawTruncated(padX+3, y, contentW-4, line, fg, rowBG, 0)
			}
		}
		y++
		if i == curIdx {
			y += inset.Draw(it.node.Record.Ref(), render.Rect{X: padX, Y: y, W: contentW, H: avail - 3})
		}
	}
	a.drawScrollBadge(padX+contentW, r.Y+1, start, rendered, len(items), pal, pal.Bg)
}

func showRecordSummary(rec domain.Record) string {
	for _, k := range []string{"status", "runStatus", "priority", "key", "harness", "category"} {
		if v := strings.TrimSpace(rec.StringProp(k)); v != "" {
			return v
		}
	}
	return rec.Kind
}

func (a *App) relateTopNouns() []string {
	raw := "task,project,pane,lane,document,pr,question,command"
	for _, s := range a.ui.cache.settings {
		if s.ID == "ui.relate_top_nouns" {
			if v := strings.TrimSpace(s.StringProp("value")); v != "" {
				raw = v
			}
			break
		}
	}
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
			r := a.livePaneRecord(p)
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
	topKinds := a.relateTopNouns()
	topRank := make(map[string]int, len(topKinds))
	for i, k := range topKinds {
		topRank[k] = i
	}

	schemaByKind := make(map[string]domain.NounSchema, len(a.ui.cache.schemas))
	for _, sc := range a.ui.cache.schemas {
		schemaByKind[sc.Kind] = sc
	}

	countFor := func(kind string) int {
		if kind == "pane" && a.mux != nil {
			return len(a.relateRecordsForKind("pane", from.Ref()))
		}
		return a.ui.cache.counts[kind]
	}

	makeNounItem := func(sc domain.NounSchema, isTop bool) pickerItem {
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
		return pickerItem{
			id:     sc.Kind,
			label:  icon + " " + plural,
			badge:  badge,
			detail: sc.Description,
			color:  sc.Color,
		}
	}

	var items []pickerItem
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
	for _, sc := range a.ui.cache.schemas {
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
	items = append(items, pickerItem{
		id:     "__edit_top__",
		label:  "✎ Edit top nouns…",
		badge:  "cfg",
		detail: "Customize setting:ui.relate_top_nouns (" + strings.Join(topKinds, ", ") + ")",
		color:  "amber",
	})

	a.openDrillPicker("Relate "+from.Title()+" to…", "Choose noun (Enter / l open records · top nouns from ui.relate_top_nouns)", items, func(nounItem pickerItem) {
		if nounItem.id == "__edit_top__" {
			a.closePicker()
			if sRec, err := a.store.Get(context.Background(), domain.Ref{Kind: "setting", ID: "ui.relate_top_nouns"}); err == nil {
				a.openRecordForm(sRec)
			}
			return
		}
		toKind := nounItem.id
		recs := a.relateRecordsForKind(toKind, from.Ref())
		recItems := make([]pickerItem, 0, len(recs))
		for _, r := range recs {
			badge := r.StringProp("status")
			if badge == "" {
				badge = r.StringProp("runStatus")
			}
			if badge == "" {
				badge = r.Kind
			}
			recItems = append(recItems, pickerItem{
				id:     r.ID,
				label:  r.Title(),
				badge:  badge,
				detail: showRecordSummary(r),
				color:  a.nounColorName(r.Kind),
			})
		}
		hint := "Pick target record or type new title to create & relate (Enter / l edge · h nouns)"
		if len(recItems) == 0 {
			hint = "No " + nounItem.label + " yet · pick + New " + toKind + "… or type title (h back to nouns)"
		}
		a.pushPicker("Relate "+from.Title()+" -> "+nounItem.label, hint, recItems, true, a.ui.overlayInsert, func(chosen pickerItem) {
			toID := chosen.id
			edgeChoices := []pickerItem{
				{id: "relates_to", label: "relates_to", badge: "edge", detail: "General bidirectional link", color: "cyan"},
				{id: "blocks", label: "blocks", badge: "edge", detail: "This record blocks the target", color: "rose"},
				{id: "depends_on", label: "depends_on", badge: "edge", detail: "This record depends on the target", color: "amber"},
				{id: "implements", label: "implements", badge: "edge", detail: "Implements or fulfills the target", color: "emerald"},
				{id: "references", label: "references", badge: "edge", detail: "Cites or references the target", color: "blue"},
				{id: "derived_from", label: "derived_from", badge: "edge", detail: "Produced or derived from target", color: "violet"},
				{id: "tracks", label: "tracks", badge: "edge", detail: "Tracks work or context for target", color: "pink"},
			}
			a.pushPicker("Choose Relation Edge -> "+chosen.label, "Pick edge label (Enter confirm · h back to records)", edgeChoices, false, a.ui.overlayInsert, func(edgeIt pickerItem) {
				a.runAction("relation.add", map[string]any{
					"fromKind": from.Kind,
					"fromId":   from.ID,
					"edge":     edgeIt.id,
					"toKind":   toKind,
					"toId":     toID,
				})
			})
		})
		a.enablePickerCreate(toKind)
	})
}

func (a *App) nounColorName(kind string) string {
	for _, sc := range a.ui.cache.schemas {
		if sc.Kind == kind && sc.Color != "" {
			return sc.Color
		}
	}
	return "cyan"
}
