// Package lanes is the standalone Lanes page. How it looks is in view.json.
package lanes

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"github.com/mattn/go-runewidth"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const chromeRows = 4

// Page holds the declarative host and expand state for the standalone Lanes page.
type Page struct {
	host      *declarative.Host
	expanded  map[string]bool
	lastW     int
	lastH     int
	scrolloff int
}

type laneRow struct {
	lane        domain.Record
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

// Spec registers the standalone Lanes page.
func Spec() page.Spec {
	return page.Spec{New: func() page.Page { return newPage() }}
}

func newPage() *Page {
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p := &Page{expanded: map[string]bool{}}
	p.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList, MinW: 30, MinH: 10, Chrome: chromeRows, Margin: true,
		Read: p.readLanes, Do: noop,
		Painters: map[string]declarative.Painter{"subagents": func(at declarative.Place) {
			if pid := strings.TrimSpace(p.host.Record(at.Line).StringProp("paneId")); pid != "" {
				dotstrip.DrawSubagents(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, page.PaneRef(pid), at.Back, at.Canvas.Palette, at.Snapshot)
			}
		}, "lane_dots": func(at declarative.Place) {
			rec := p.host.Record(at.Line)
			page.DrawRightDots(at.Canvas.Screen, at.Rect.X+12, at.Rect.X+at.Rect.W, at.Rect.Y, rec, at.Back, at.Canvas.Palette, at.Snapshot)
		}},
	})
	return p
}

func fits(w, h int) bool { return w >= 30 && h >= 10 }
func at(i, n int) int    { return max(0, min(i, n-1)) }

func (p *Page) currentIdx(n int) int {
	if p.host != nil {
		if i, ok := p.host.Current(); ok {
			return at(i, n)
		}
	}
	return 0
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rows := p.buildRows(s)
	f := p.host.Facts(s)
	f.NewKind = "lane"
	f.ModeFor = "*"
	f.Extra = map[string]string{"focus": "lanes"}
	f.Cursor.Chrome = chromeRows
	if len(rows) == 0 {
		return f
	}
	idx := at(f.Cursor.At, len(rows))
	f.Cursor.At = idx
	f.Focused, f.HasFocused = rows[idx].lane, true
	if rows[idx].hasChildren {
		f.Extra["laneHasChildren"] = "true"
		if f.Guards == nil {
			f.Guards = map[string]string{}
		}
		f.Guards["laneHasChildren"] = "true" // the binding of enter reads it
	}
	return f
}

func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	var found []int
	for i, r := range p.buildRows(s) {
		if _, ok := match.MatchRecord(r.lane, "title"); ok {
			found = append(found, i)
		}
	}
	return found, true
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		switch in.Name {
		case "toggle_lane":
			if rows := p.buildRows(s); len(rows) > 0 {
				p.toggleAt(rows, p.currentIdx(len(rows)))
				p.resettle(s)
			}
		case "tree_fold":
			p.treeFold(in.Arg, s)
		}
	case page.Select:
		p.host.Do(in, s)
		p.resettle(s)
	case page.JumpRoot:
		if rows := p.buildRows(s); len(rows) > 0 {
			next := jumpRoot(p.currentIdx(len(rows)), len(rows), in.Delta, func(i int) bool { return rows[i].depth == 0 })
			p.host.Do(page.Select{Index: next}, s)
			p.resettle(s)
		}
	case page.Column:
		p.fold(in.Step > 0, s)
	case page.Click:
		return p.click(in, s)
	case page.Reveal:
		if in.Record.Kind == "lane" {
			p.reveal(in.Record, s)
		}
	case page.Settle:
		p.lastW, p.lastH, p.scrolloff = in.W, in.H, in.Scrolloff
		p.host.Do(in, s)
	}
	return nil
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.lastW, p.lastH = c.Area.W, c.Area.H
	p.host.Draw(c, s)
}

func (p *Page) Keep(s page.Snapshot) any {
	var exp []value.Field
	for k, v := range p.expanded {
		if v {
			exp = append(exp, declarative.Flag(k, true))
		}
	}
	return p.host.Keep(s, value.Field{Name: "expanded", Value: value.ObjectOf(exp...)})
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Expanded map[string]bool `json:"expanded"`
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	maps.Copy(p.expanded, k.Expanded)
	p.host.Resume(raw, s)
}

func (p *Page) resettle(s page.Snapshot) {
	if fits(p.lastW, p.lastH) {
		p.host.Do(page.Settle{W: p.lastW, H: p.lastH, Scrolloff: p.scrolloff}, s)
	}
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	if in.Kind == "action" && in.ID == "archive_merged" {
		return []page.Effect{page.Run{Action: "lane.archive_finished"}}
	}
	rows := p.buildRows(s)
	if len(rows) == 0 {
		return nil
	}
	switch in.Kind {
	case "lane_toggle":
		idx := findLaneIdx(rows, in.ID, in.Index)
		p.host.Do(page.Select{Index: idx}, s)
		p.toggleAt(rows, idx)
	case "row":
		idx := findLaneIdx(rows, in.ID, in.Index)
		p.host.Do(page.Select{Index: idx}, s)
		if in.Double {
			p.toggleAt(rows, idx)
		}
	}
	p.resettle(s)
	return nil
}

func (p *Page) fold(open bool, s page.Snapshot) {
	rows := p.buildRows(s)
	if len(rows) == 0 {
		return
	}
	if i := p.currentIdx(len(rows)); rows[i].hasChildren && rows[i].expanded != open {
		p.toggleAt(rows, i)
		p.resettle(s)
	}
}

func (p *Page) treeFold(state string, s page.Snapshot) {
	switch state {
	case "expand":
		p.fold(true, s)
	case "collapse":
		p.fold(false, s)
	case "collapse_all":
		if p.expanded != nil {
			clear(p.expanded)
		}
		p.resettle(s)
	case "expand_all":
		if p.expanded == nil {
			p.expanded = map[string]bool{}
		}
		for _, l := range activeScopedLanes(s) {
			if pid := l.StringProp("parentId"); pid != "" {
				p.expanded[pid] = true
			}
		}
		p.resettle(s)
	default: // "toggle"
		if rows := p.buildRows(s); len(rows) > 0 {
			p.toggleAt(rows, p.currentIdx(len(rows)))
			p.resettle(s)
		}
	}
}

func (p *Page) toggleAt(rows []laneRow, idx int) {
	if idx < 0 || idx >= len(rows) || !rows[idx].hasChildren {
		return
	}
	if p.expanded == nil {
		p.expanded = map[string]bool{}
	}
	p.expanded[rows[idx].lane.ID] = !p.expanded[rows[idx].lane.ID]
}

func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	for id, seen := rec.StringProp("parentId"), 0; id != "" && seen < 32; seen++ {
		if p.expanded == nil {
			p.expanded = map[string]bool{}
		}
		p.expanded[id] = true
		parent, ok := s.Record(domain.Ref{Kind: "lane", ID: id})
		if !ok {
			break
		}
		id = parent.StringProp("parentId")
	}
	p.host.Refresh(s)
	p.host.Focus(rec.ID)
}

func findLaneIdx(rows []laneRow, id string, index int) int {
	if id != "" && id != "lane" {
		if found := slices.IndexFunc(rows, func(r laneRow) bool { return r.lane.ID == id }); found >= 0 {
			return found
		}
	}
	return at(index, len(rows))
}

func jumpRoot(cur, n, delta int, isRoot func(int) bool) int {
	step := 1
	if delta < 0 {
		step, delta = -1, -delta
	}
	for i := cur + step; i >= 0 && i < n && delta > 0; i += step {
		if isRoot(i) {
			cur = i
			delta--
		}
	}
	return cur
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

func (p *Page) buildRows(s page.Snapshot) []laneRow {
	all := activeScopedLanes(s)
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
		exp := p.expanded != nil && p.expanded[l.ID]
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

func laneSegmentStyle(st string, slanted bool) (string, string, bool) {
	ls := domain.ParseLaneState(st)
	filled, empty, cancelled := "━", "─", "┄"
	if slanted {
		filled, empty, cancelled = "▰", "▱", "▱"
	}
	switch {
	case ls.Merged():
		return filled, "merged", true
	case ls.WorkDone():
		return filled, "done", true
	case ls.Running():
		return filled, "running", true
	case ls.Attention():
		return filled, ls.String(), true
	case ls.String() == "parked":
		return empty, "parked", false
	case ls.Cancelled():
		return cancelled, "cancelled", false
	default:
		return empty, "muted", false
	}
}

func segmentBarWords(segments []string, width, unitW int, useGap, slanted bool) []declarative.Word {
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
		ch, tone, bold := laneSegmentStyle(st, slanted)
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
	rows := p.buildRows(s)
	w, _ := p.host.Size()
	if w <= 0 {
		w = p.lastW
	}
	contentW := max(20, w-6)
	barColW := laneBarWidth(contentW)
	descColW := max(16, contentW-barColW-7-3)
	rootCount, maxSegs := 0, 1
	for _, lr := range rows {
		if lr.depth == 0 {
			rootCount++
			maxSegs = max(maxSegs, len(lr.segments))
		}
	}
	unitW, useGap := render.SegmentUnit(maxSegs, barColW)
	slanted := s.Flag(domain.SlantedProgressBarsSetting, true)
	readyCount := len(domain.BuildLaneForest(activeScopedLanes(s)).ArchivableTrees(domain.StrictMergedPolicy()))
	cur, hasCur := p.host.Current()
	if !hasCur {
		cur = 0
	}

	emptyText := "No lane is open. An agent makes one when it starts to work, and n makes one too."
	if s.Search() != "" {
		emptyText = "No lane has “" + s.Search() + "” in it."
	}
	headText := fmt.Sprintf("WORKSTREAMS (%d) — ", rootCount) + page.JoinHints(
		page.Hint("expand", page.CommandKey(s, "lanes", "toggle_lane", 0, "space"), page.OtherCommandKey(s, "lanes", "toggle_lane", 0, "enter")),
		page.Hint("navigate", page.MotionKey(s, "line", 1, "j"), page.MotionKey(s, "line", -1, "k")),
		page.Hint("roots", "{", "}"),
	)
	archiveKey := cmp.Or(page.KeyForMode(s, "lane.archive_finished", "minor.lane"), "A")
	values := func() []value.Field {
		return []value.Field{
			declarative.Text("emptyText", emptyText),
			declarative.Flag("lanesFocused", true),
			declarative.Flag("hasReady", readyCount > 0),
			declarative.Text("readyBadge", fmt.Sprintf(" %d merged ready (%s) ", readyCount, archiveKey)),
			declarative.Text("headText", headText),
			{Name: "barW", Value: value.IntOf(barColW)},
		}
	}

	lines := make([]declarative.Line, len(rows))
	for i, lr := range rows {
		selected := i == cur
		dossierLabel, dossierBody, hasDoc := "", "", false
		if lr.expanded || selected {
			dossierLabel, dossierBody, hasDoc = laneDossierPreview(lr, s)
		}
		height := 1
		if hasDoc {
			height = 2
		}
		sub := 0
		if pid := strings.TrimSpace(lr.lane.StringProp("paneId")); pid != "" {
			sub = dotstrip.SubagentRows(page.PaneRef(pid), s)
		}
		height += sub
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
					declarative.Flag("hasSubagents", sub > 0),
					declarative.Flag("hasDossierBody", dossierBody != ""),
					{Name: "dossierIndent", Value: value.IntOf(indent)},
					declarative.Text("dossierLabel", dossierLabel),
					declarative.Text("dossierBody", dossierBody),
				}
				if row.depth == 0 {
					out = append(out, value.Field{Name: "nameX", Value: value.IntOf(4)}) // behind the chevron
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
						declarative.Words("bar", segmentBarWords(row.segments, barColW, unitW, useGap, slanted)...),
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
				nameX := runewidth.StringWidth(branch) + 2 + 10 // behind the branch, the glyph and the state
				if row.hasChildren {
					nameX += 2
				}
				out = append(out, value.Field{Name: "nameX", Value: value.IntOf(2 + nameX)})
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
	return declarative.Reading{Values: values, Lines: lines}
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
