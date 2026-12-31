package pipelines

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

const lanesAround = 4

type laneRow struct {
	lane        domain.Record
	label, body string
	hasDoc      bool
	depth       int
	isLast      bool
	hasChildren bool
	expanded    bool
	segments    []string
	doneCount   int
	totalCount  int
	allMerged   bool
	hasRunning  bool
}

func (p *Page) lanesFirstEnabled(s page.Snapshot) bool {
	return p.lanesOnly || s.Flag("ui.pipelines_lanes_first", true)
}

func activeScopedLanes(s page.Snapshot) []domain.Record {
	var all []domain.Record
	for l := range s.Records("lane") {
		if l.Kind != "lane" || l.BoolProp("archived") {
			continue
		}
		if _, hasScope := page.ActiveScope(s); hasScope && !page.ScopeMatches(s, l) {
			continue
		}
		all = append(all, l)
	}
	return all
}

// buildLaneRows flattens active lanes into an expandable accordion tree.
func (p *Page) buildLaneRows(s page.Snapshot) []laneRow {
	if p.shown != nil {
		return p.shown.lanes()
	}
	return laneRows(s, activeScopedLanes(s), p.expanded)
}

func laneRows(s page.Snapshot, all []domain.Record, expanded map[string]bool) []laneRow {
	if len(all) == 0 {
		return nil
	}
	search := domain.CompileFilterMode(s.FilterMode("*"), s.Search())
	forest := domain.BuildLaneForest(all)
	trees := forest.Trees()
	slices.SortStableFunc(trees, func(a, b domain.LaneTree) int {
		return cmp.Compare(a.EffectiveRank(), b.EffectiveRank())
	})

	var rows []laneRow
	var walk func(l domain.Record, sub domain.LaneTree, depth int, isLast bool)
	walk = func(l domain.Record, sub domain.LaneTree, depth int, isLast bool) {
		children := forest.Children(l.ID)
		segs, done, total := laneProgressSegments(sub)
		exp := expanded[l.ID]
		rows = append(rows, laneRow{
			lane: l, depth: depth, isLast: isLast, hasChildren: len(children) > 0, expanded: exp,
			segments: segs, doneCount: done, totalCount: total, allMerged: sub.AllMerged(), hasRunning: sub.HasRunning(),
		})
		if exp {
			for i, ch := range children {
				childSub, _ := sub.SubtreeOf(ch.ID)
				walk(ch, childSub, depth+1, i == len(children)-1)
			}
		}
	}

	for i, tree := range trees {
		if !search.IsEmpty() {
			hit := false
			for _, node := range tree.Nodes() {
				if _, ok := search.MatchRecord(node, "title"); ok {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
		}
		walk(tree.Root(), tree, 0, i == len(trees)-1)
	}
	return rows
}

func laneProgressSegments(tree domain.LaneTree) (statuses []string, done, total int) {
	leaves := tree.Leaves()
	segs := make([]string, 0, len(leaves))
	for _, leaf := range leaves {
		st := domain.LaneStateOf(leaf)
		if st.WorkDone() {
			done++
		}
		segs = append(segs, st.String())
	}
	return segs, done, len(segs)
}

func laneSegmentStyle(st string) (string, string, bool) {
	ls := domain.ParseLaneState(st)
	switch {
	case ls.Merged():
		return "━", "merged", true
	case ls.WorkDone():
		return "━", "done", true
	case ls.Running():
		return "━", "running", true
	case ls.Attention():
		return "━", ls.String(), true
	case ls.String() == "parked":
		return "─", "parked", false
	case ls.Cancelled():
		return "┄", "cancelled", false
	default:
		return "─", "muted", false
	}
}

func segmentBarWords(segments []string, width, unitW int, useGap bool) []declarative.Word {
	if width <= 0 || len(segments) == 0 {
		return nil
	}
	if unitW <= 0 {
		unitW, useGap = render.SegmentUnit(len(segments), width)
	}
	var out []declarative.Word
	cx := 0
	for i, st := range segments {
		if cx >= width {
			break
		}
		ch, tone, bold := laneSegmentStyle(st)
		segW := min(unitW, width-cx)
		out = append(out, declarative.Word{Text: strings.Repeat(ch, segW), Tone: tone, Bold: bold, Cut: true})
		cx += segW
		if useGap && i < len(segments)-1 && cx < width {
			out = append(out, declarative.Word{Text: " ", Cut: true})
			cx++
		}
	}
	return out
}

func laneBarWidth(contentW int) int {
	if contentW < 64 {
		return max(12, contentW/3)
	}
	return max(18, min(56, (contentW*45)/100))
}

func (p *Page) readLanes(s page.Snapshot) declarative.Reading {
	rows := p.buildLaneRows(s)
	w, _ := p.lanesHost.Size()
	if w <= 0 {
		w = p.lastW
	}
	contentW := max(20, w-6)
	barColW := laneBarWidth(contentW)
	var rootCount, readyCount int
	if p.shown != nil {
		rootCount, readyCount = p.shown.counts()
	} else {
		rootCount, _ = laneCounts(rows)
		readyCount = len(domain.BuildLaneForest(activeScopedLanes(s)).ArchivableTrees(domain.StrictMergedPolicy()))
	}
	focused := p.lanesOnly || (!p.stepsFocus && p.lanesFocusActive(s))
	cur, hasCur := p.lanesHost.Current()
	if !hasCur {
		cur = 0
	}

	emptyText := "No lane is open. An agent makes one when it starts to work, and n makes one too."
	if s.Search() != "" {
		emptyText = "No lane has “" + s.Search() + "” in it."
	}
	tabHint := " · tab steps"
	if p.lanesOnly {
		tabHint = ""
	}
	headText := fmt.Sprintf("∥ LANES & WORKSTREAMS (%d) — click or tab to focus", rootCount)
	if focused {
		headText = fmt.Sprintf("WORKSTREAMS (%d) — space/enter expand · j/k navigate · {/} roots%s", rootCount, tabHint)
	}
	archiveKey := cmp.Or(page.KeyForMode(s, "lane.archive_finished", "minor.lane"), "A")
	values := func() []value.Field {
		return []value.Field{
			declarative.Text("emptyText", emptyText),
			declarative.Flag("lanesFocused", focused),
			declarative.Flag("hasReady", readyCount > 0),
			declarative.Text("readyBadge", fmt.Sprintf(" %d merged ready (%s) ", readyCount, archiveKey)),
			declarative.Text("headText", headText),
			{Name: "barW", Value: value.IntOf(barColW)},
		}
	}

	if p.shown != nil {
		return declarative.Reading{Values: values, Lines: p.shown.laneLines(cur, focused)}
	}
	if !focused {
		cur = -1
	}
	return declarative.Reading{Values: values, Lines: laneLines(s, rows, w, cur, false, false)}
}

func laneCounts(rows []laneRow) (roots, maxSegs int) {
	maxSegs = 1
	for _, lr := range rows {
		if lr.depth == 0 {
			roots++
			maxSegs = max(maxSegs, len(lr.segments))
		}
	}
	return
}

func laneLines(s page.Snapshot, rows []laneRow, w, cur int, projected, allSelected bool) []declarative.Line {
	contentW := max(20, w-6)
	barColW := laneBarWidth(contentW)
	descColW := max(16, contentW-barColW-7-3)
	_, maxSegs := laneCounts(rows)
	unitW, useGap := render.SegmentUnit(maxSegs, barColW)
	lines := make([]declarative.Line, len(rows))
	for i, lr := range rows {
		selected := i == cur || allSelected
		dossierLabel, dossierBody, hasDoc := "", "", false
		if lr.expanded || selected {
			if projected {
				dossierLabel, dossierBody, hasDoc = lr.label, lr.body, lr.hasDoc
			} else {
				dossierLabel, dossierBody, hasDoc = laneDossierPreview(lr, s)
			}
		}
		height := 1
		if hasDoc {
			height = 2
		}
		rowIdx, row := i, lr
		lines[i] = declarative.Line{
			Key: row.lane.ID, Height: height, Record: row.lane,
			Values: func() []value.Field {
				starred := s.Starred(row.lane)
				indent := min(max(2, 4+row.depth*2), max(2, contentW-12))
				out := []value.Field{
					declarative.Flag("odd", rowIdx%2 == 1),
					declarative.Flag("root", row.depth == 0),
					declarative.Flag("starred", starred),
					declarative.Flag("hasChildren", row.hasChildren),
					declarative.Flag("hasDossier", hasDoc),
					declarative.Flag("hasDossierBody", dossierBody != ""),
					{Name: "dossierIndent", Value: value.IntOf(indent)},
					declarative.Text("dossierLabel", dossierLabel),
					declarative.Text("dossierBody", dossierBody),
				}
				if row.depth == 0 {
					chev, chevTone := "· ", "slate"
					if row.hasChildren {
						if row.expanded {
							chev, chevTone = "▾ ", "cyan"
						} else {
							chev, chevTone = "▸ ", "accent"
						}
					}
					title := cmp.Or(row.lane.Title(), row.lane.ID)
					if feat := strings.TrimSpace(row.lane.StringProp("feature")); feat != "" && descColW >= 34 {
						title += "  [" + feat + "]"
					}
					ratioTone := "cyan"
					switch {
					case row.allMerged:
						ratioTone = "merged"
					case row.totalCount > 0 && row.doneCount == row.totalCount:
						ratioTone = "emerald"
					case row.hasRunning:
						ratioTone = "amber"
					case slices.ContainsFunc(row.segments, func(st string) bool { return domain.ParseLaneState(st).Attention() }):
						ratioTone = "rose"
					}
					return append(out,
						declarative.Toned("chev", chev, chevTone),
						declarative.Text("title", title),
						declarative.Words("bar", segmentBarWords(row.segments, barColW, unitW, useGap)...),
						declarative.Toned("ratio", fmt.Sprintf("%d/%d", row.doneCount, row.totalCount), ratioTone),
					)
				}
				branch := strings.Repeat("  ", row.depth-1) + "├─ "
				if row.isLast {
					branch = strings.Repeat("  ", row.depth-1) + "└─ "
				}
				subChev := "▸ "
				if row.expanded {
					subChev = "▾ "
				}
				ls := domain.ParseLaneState(domain.LaneStatus(row.lane))
				stLabel := ls.String()
				if stLabel == "needs_input" {
					stLabel = "input"
				}
				paneTitle := ""
				if pid := strings.TrimSpace(row.lane.StringProp("paneId")); pid != "" {
					paneTitle = strings.TrimSpace(s.PaneTitle(pid))
				}
				return append(out,
					declarative.Text("branch", branch),
					declarative.Text("chev", subChev),
					declarative.Toned("statusGlyph", ls.Glyph()+" ", ls.String()),
					declarative.Toned("statusLabel", fmt.Sprintf("%-9s ", stLabel), ls.String()),
					declarative.Text("name", cmp.Or(row.lane.Title(), row.lane.ID)),
					declarative.Flag("hasPane", paneTitle != ""),
					declarative.Text("pane", "  ▸ "+paneTitle),
				)
			},
		}
	}
	return lines
}

func (p *Page) laneFacts(s page.Snapshot) page.Facts {
	lanes := p.buildLaneRows(s)
	f := p.lanesHost.Facts(s)
	f.NewKind = "lane"
	f.Extra = map[string]string{"focus": "lanes"}
	f.Cursor.Chrome = lanesAround
	if len(lanes) == 0 {
		return f
	}
	idx := at(f.Cursor.At, len(lanes))
	f.Cursor.At = idx
	f.Focused, f.HasFocused = lanes[idx].lane, true
	if lanes[idx].hasChildren {
		f.Extra["laneHasChildren"] = "true"
		f.Guards = map[string]string{"laneHasChildren": "true"}
	}
	return f
}

func (p *Page) foldLane(open bool, s page.Snapshot) {
	lanes := p.buildLaneRows(s)
	if len(lanes) == 0 {
		return
	}
	if i := hostIdx(p.lanesHost, len(lanes)); lanes[i].hasChildren && lanes[i].expanded != open {
		p.toggleLaneAt(lanes, i)
	}
}

func (p *Page) revealLane(rec domain.Record, s page.Snapshot) {
	if !p.lanesFirstEnabled(s) {
		return
	}
	before := p.expansion
	p.expandParents(rec, s)
	if p.shown != nil && p.expansion != before {
		p.revealAfter = page.Reveal{Record: rec}
		return
	}
	p.focusLane(rec, s)
}

func (p *Page) expandParents(rec domain.Record, s page.Snapshot) {
	for id, seen := rec.StringProp("parentId"), 0; id != "" && seen < 32; seen++ {
		if p.expanded == nil {
			p.expanded = map[string]bool{}
		}
		if !p.expanded[id] {
			p.expansion++
			p.expanded[id] = true
		}
		parent, ok := s.Record(domain.Ref{Kind: "lane", ID: id})
		if !ok {
			break
		}
		id = parent.StringProp("parentId")
	}
}

func (p *Page) focusLane(rec domain.Record, s page.Snapshot) {
	p.lanesHost.Refresh(s)
	if p.lanesHost.Focus(rec.ID) {
		p.stepsFocus, p.runsFocus = false, false
	}
}

func safeLaneGraph(s page.Snapshot, ref domain.Ref) (g page.Graph, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return s.Graph(ref, 1), true
}

func laneDossierDoc(lr laneRow, s page.Snapshot) (domain.Record, bool) {
	if g, ok := safeLaneGraph(s, lr.lane.Ref()); ok {
		var fallback domain.Record
		hasFallback := false
		for _, n := range g.Direct {
			if n.Record.Kind != "document" || n.Record.BoolProp("archived") {
				continue
			}
			edge := strings.ToLower(strings.TrimSpace(n.Edge))
			if edge == "plan" || edge == "dossier" {
				return n.Record, true
			}
			if !hasFallback {
				fallback = n.Record
				hasFallback = true
			}
		}
		if hasFallback {
			return fallback, true
		}
	}
	for _, prop := range []string{"dossierDocId", "docId"} {
		if id := strings.TrimSpace(lr.lane.StringProp(prop)); id != "" {
			if doc, ok := s.Record(domain.Ref{Kind: "document", ID: id}); ok && !doc.BoolProp("archived") {
				return doc, true
			}
		}
	}
	for doc := range s.Records("document") {
		if !doc.BoolProp("archived") && strings.TrimSpace(doc.StringProp("laneId")) == lr.lane.ID {
			return doc, true
		}
	}
	return domain.Record{}, false
}

func laneDossierPreview(lr laneRow, s page.Snapshot) (label, body string, ok bool) {
	summary := collapseSingleLine(lr.lane.StringProp("summary"))
	if doc, hasDoc := laneDossierDoc(lr, s); hasDoc {
		label = "▤ " + cmp.Or(strings.TrimSpace(doc.Title()), doc.ID)
		body = cmp.Or(summary, firstSummaryLine(doc.StringProp("body")), strings.TrimSpace(doc.StringProp("path")))
		return label, body, true
	}
	if summary != "" {
		return "▤ dossier", summary, true
	}
	return "", "", false
}

func collapseSingleLine(raw string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
}

func firstSummaryLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		cleaned := collapseSingleLine(strings.TrimLeft(strings.TrimSpace(line), "#>*-• \t"))
		if cleaned != "" {
			return cleaned
		}
	}
	return ""
}
