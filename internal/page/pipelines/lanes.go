package pipelines

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

type laneRow struct {
	lane        domain.Record
	depth       int
	isLast      bool
	hasChildren bool
	expanded    bool
	segments    []string // ordered leaf lane statuses (or own status if leaf)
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
// Root lanes appear in EffectiveRank order (running/attention descendants bubble their root up);
// expanded nodes reveal their child sublanes immediately underneath.
func (p *Page) buildLaneRows(s page.Snapshot) []laneRow {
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
			lane:        l,
			depth:       depth,
			isLast:      isLast,
			hasChildren: len(children) > 0,
			expanded:    exp,
			segments:    segs,
			doneCount:   done,
			totalCount:  total,
			allMerged:   sub.AllMerged(),
			hasRunning:  sub.HasRunning(),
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

func laneStatusVisual(st string, pal render.Palette) (glyph string, label string, col vt.Color) {
	ls := domain.ParseLaneState(st)
	label = ls.String()
	if label == "needs_input" {
		label = "input"
	}
	return ls.Glyph(), label, pal.StatusColor(ls.String())
}

func laneSegmentColor(st string, pal render.Palette) (rune, vt.Color, vt.Attr) {
	ls := domain.ParseLaneState(st)
	switch {
	case ls.Merged():
		return '━', pal.StatusColor("merged"), vt.AttrBold
	case ls.WorkDone():
		return '━', pal.StatusColor("done"), vt.AttrBold
	case ls.Running():
		return '━', pal.StatusColor("running"), vt.AttrBold
	case ls.Attention():
		return '━', pal.StatusColor(ls.String()), vt.AttrBold
	case ls.String() == "parked":
		return '─', pal.StatusColor("parked"), 0
	case ls.Cancelled():
		return '┄', pal.StatusColor("cancelled"), 0
	default:
		// Planned / unstarted: quiet thin hairline track so it never looks like a solid wall.
		return '─', pal.Muted, 0
	}
}

// uniformSegmentUnit computes a single consistent cell width per sublane unit across all
// lanes in the accordion so bars left-align cleanly and end early rather than stretching.
func uniformSegmentUnit(maxSegs, width int) (unitW int, useGap bool) {
	return render.SegmentUnit(maxSegs, width)
}

// drawSegmentedBar renders left-aligned uniform-width horizontal sublane units across width cells.
// Shorter lanes end early so every sublane column lines up vertically across all rows. The
// drawing itself is render.DrawSegmentBar, which the Tasks list shares.
func drawSegmentedBar(scr *render.Screen, x, y, width, unitW int, useGap bool, segments []string, bg vt.Color, pal render.Palette) {
	segs := make([]render.Segment, len(segments))
	for i, st := range segments {
		ch, col, attr := laneSegmentColor(st, pal)
		segs[i] = render.Segment{Rune: ch, FG: col, Attr: attr}
	}
	scr.DrawSegmentBar(x, y, width, unitW, useGap, segs, bg)
}

// drawLanesAccordion renders the Lanes Accordion Tree as the primary workspace of [6] Pipelines.
// Returns the y coordinate immediately after the lanes section.
func (p *Page) drawLanesAccordion(c page.Canvas, startY, maxRows int, rows []laneRow, s page.Snapshot) int {
	r, pal := c.Area, c.Palette
	padX, contentW := r.X+3, r.W-6
	y := startY
	focused := c.Live && !p.stepsFocus && p.lanesFocusActive(s)

	c.Screen.AddHit(render.HitZone{
		Rect:  render.Rect{X: r.X, Y: y, W: r.W, H: max(2, maxRows+2)},
		Scope: "page", Kind: "region", ID: "lanes",
	})

	// Section header & uniform segment unit sizing across all root lanes
	rootCount, maxSegs := 0, 1
	for _, lr := range rows {
		if lr.depth == 0 {
			rootCount++
			if len(lr.segments) > maxSegs {
				maxSegs = len(lr.segments)
			}
		}
	}
	readyCount := len(domain.BuildLaneForest(activeScopedLanes(s)).ArchivableTrees(domain.StrictMergedPolicy()))
	if focused {
		hx := c.Screen.DrawBadge(padX, y, padX+contentW, "LANES · FOCUSED", pal.Bg, pal.Focus, true) + 1
		if readyCount > 0 {
			hx = c.Screen.DrawBadge(hx, y, padX+contentW, fmt.Sprintf("%d merged ready (A)", readyCount), pal.Bg, pal.StatusColor("merged"), true) + 1
		}
		c.Screen.DrawTruncated(hx, y, contentW-(hx-padX), fmt.Sprintf("WORKSTREAMS (%d) — space/enter expand · j/k navigate · {/} roots%s", rootCount, p.tabHint()), pal.Text, pal.Bg, vt.AttrBold)
	} else {
		hx := c.Screen.DrawTruncated(padX, y, contentW, fmt.Sprintf("∥ LANES & WORKSTREAMS (%d) — click or tab to focus", rootCount), pal.Cyan, pal.Bg, vt.AttrBold)
		if readyCount > 0 && hx+2 < padX+contentW {
			c.Screen.DrawBadge(hx+2, y, padX+contentW, fmt.Sprintf("%d merged ready (A)", readyCount), pal.Bg, pal.StatusColor("merged"), true)
		}
	}
	y++

	// 2-Column header: Column 1 = Description / Tree, Column 2 = Generous Segmented Progress Bar
	countColW := 7
	barColW := max(18, min(56, (contentW*45)/100))
	if contentW < 64 {
		barColW = max(12, contentW/3)
	}
	descColW := max(16, contentW-barColW-countColW-3)
	barX := padX + descColW + 2
	countX := barX + barColW + 1
	unitW, useGap := uniformSegmentUnit(maxSegs, barColW)

	c.Screen.FillRect(render.Rect{X: padX, Y: y, W: contentW, H: 1}, ' ', pal.Text, pal.Surface, 0)
	c.Screen.DrawText(padX+1+render.StarGutterWidth, y, descColW-1-render.StarGutterWidth, "LANE / DESCRIPTION", pal.Cyan, pal.Surface, vt.AttrBold)
	c.Screen.DrawText(barX, y, barColW, "PROGRESS (SEGMENTS BY SUBLANE STATUS)", pal.Blue, pal.Surface, vt.AttrBold)
	c.Screen.DrawText(countX, y, countColW, "DONE", pal.Emerald, pal.Surface, vt.AttrBold)
	y++

	cur := p.laneRows.At(len(rows))
	top := p.laneRows.Top()
	maxY := startY + 2 + maxRows
	rendered := 0
	for i := top; i < len(rows) && y < maxY; i++ {
		lr := rows[i]
		selected := focused && i == cur
		bg := pal.Bg
		if i%2 == 1 {
			bg = pal.Surface
		}
		if selected {
			bg = pal.FocusBg
		}
		c.Screen.FillRect(render.Rect{X: padX, Y: y, W: contentW, H: 1}, ' ', pal.Text, bg, 0)
		if selected {
			c.Screen.SetCell(padX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}

		starred := s.Starred(lr.lane)
		c.Screen.MarkRecord(lr.lane, render.Rect{X: padX, Y: y, W: contentW, H: 1})
		gx := c.Screen.DrawStarGutter(padX+1, y, starred, bg, pal)

		if lr.depth == 0 {
			// ROOT LANE ROW: Column 1 = Chevron + Description, Column 2 = Wide Segmented Progress Bar + Done Count
			chev, chevCol := "· ", pal.Slate
			if lr.hasChildren {
				if lr.expanded {
					chev, chevCol = "▾ ", pal.Cyan
				} else {
					chev, chevCol = "▸ ", pal.Accent
				}
			}
			cx := c.Screen.DrawText(gx, y, 2, chev, chevCol, bg, vt.AttrBold)
			lblFG, lblAttr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
			title := cmp.Or(lr.lane.Title(), lr.lane.ID)
			if feat := strings.TrimSpace(lr.lane.StringProp("feature")); feat != "" && descColW >= 34 {
				title += "  [" + feat + "]"
			}
			descEnd := page.DrawRightDots(c.Screen, cx+10, padX+descColW, y, lr.lane, bg, pal, s)
			c.Screen.DrawTruncated(cx, y, max(8, descEnd-cx), title, lblFG, bg, lblAttr)

			// Column 2: Left-Aligned Uniform-Unit Progress Bar
			drawSegmentedBar(c.Screen, barX, y, barColW, unitW, useGap, lr.segments, bg, pal)

			// Completion ratio
			ratio := fmt.Sprintf("%d/%d", lr.doneCount, lr.totalCount)
			ratioCol := pal.Cyan
			if lr.allMerged {
				ratioCol = pal.StatusColor("merged")
			} else if lr.totalCount > 0 && lr.doneCount == lr.totalCount {
				ratioCol = pal.Emerald
			} else if lr.hasRunning {
				ratioCol = pal.Amber
			} else if slices.ContainsFunc(lr.segments, func(st string) bool { return domain.ParseLaneState(st).Attention() }) {
				ratioCol = pal.Rose
			}
			c.Screen.DrawText(countX, y, countColW, ratio, ratioCol, bg, vt.AttrBold)
		} else {
			// EXPANDED CHILD SUBLANE ROW: Status on the LEFT, then Sublane / Worker Pane name!
			indent := strings.Repeat("  ", lr.depth-1)
			branchGlyph := "├─ "
			if lr.isLast {
				branchGlyph = "└─ "
			}
			cx := c.Screen.DrawText(gx, y, len(indent)+4, indent+branchGlyph, pal.Border, bg, 0)
			if lr.hasChildren {
				subChev := "▸ "
				if lr.expanded {
					subChev = "▾ "
				}
				cx = c.Screen.DrawText(cx, y, 2, subChev, pal.Cyan, bg, vt.AttrBold)
			}

			// Status on the LEFT (glyph + semantic colored status word)
			stGlyph, stLabel, stCol := laneStatusVisual(domain.LaneStatus(lr.lane), pal)
			cx = c.Screen.DrawText(cx, y, 2, stGlyph+" ", stCol, bg, vt.AttrBold)
			cx = c.Screen.DrawText(cx, y, 10, fmt.Sprintf("%-9s", stLabel), stCol, bg, vt.AttrBold)
			cx++

			// Then the sublane / worker pane name
			lblFG, lblAttr := render.StarredText(starred, pal.Text, 0, pal)
			name := cmp.Or(lr.lane.Title(), lr.lane.ID)
			paneTitle := ""
			if pid := strings.TrimSpace(lr.lane.StringProp("paneId")); pid != "" {
				paneTitle = strings.TrimSpace(s.PaneTitle(pid))
			}
			rowEnd := page.DrawRightDots(c.Screen, cx+12, padX+contentW, y, lr.lane, bg, pal, s)
			remW := max(8, rowEnd-cx)
			if paneTitle != "" && remW >= 26 {
				nameW := max(12, remW-24)
				cx = c.Screen.DrawTruncated(cx, y, nameW, name, lblFG, bg, lblAttr) + 2
				c.Screen.DrawTruncated(cx, y, max(0, rowEnd-cx), "▸ "+paneTitle, pal.Violet, bg, 0)
			} else {
				c.Screen.DrawTruncated(cx, y, remW, name, lblFG, bg, lblAttr)
			}
		}

		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: padX, Y: y, W: contentW, H: 1},
			Scope: "page", Kind: "row", ID: "lane", Index: i,
		})
		if lr.hasChildren {
			toggleX := gx
			if lr.depth > 0 {
				toggleX = gx + (lr.depth-1)*2 + 3
			}
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: toggleX, Y: y, W: 2, H: 1},
				Scope: "page", Kind: "lane_toggle", ID: lr.lane.ID, Index: i,
			})
		}
		rendered++
		y++

		// Concise 1-line inline dossier preview when expanded or focused and a dossier/summary exists.
		if (lr.expanded || selected) && y < maxY {
			if label, body, ok := laneDossierPreview(lr, s); ok {
				previewBG := pal.Surface
				if selected {
					previewBG = pal.FocusBg
				}
				c.Screen.FillRect(render.Rect{X: padX, Y: y, W: contentW, H: 1}, ' ', pal.TextDim, previewBG, 0)
				if selected {
					c.Screen.SetCell(padX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: previewBG, Width: 1})
				}
				px := gx + 2 + lr.depth*2
				if px > padX+contentW-12 {
					px = gx + 2
				}
				px = c.Screen.DrawTruncated(px, y, max(10, min(32, padX+contentW-px)), label, pal.Emerald, previewBG, vt.AttrBold)
				if body != "" && px+3 < padX+contentW {
					px = c.Screen.DrawText(px, y, 3, " · ", pal.Muted, previewBG, 0)
					c.Screen.DrawTruncated(px, y, max(0, padX+contentW-px), body, pal.TextDim, previewBG, vt.AttrItalic)
				}
				c.Screen.AddHit(render.HitZone{
					Rect:  render.Rect{X: padX, Y: y, W: contentW, H: 1},
					Scope: "page", Kind: "row", ID: "lane", Index: i,
				})
				y++
			}
		}
	}
	c.Screen.DrawScrollBadge(padX+contentW, startY, top, rendered, len(rows), pal, pal.Bg)
	return y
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
		if doc.BoolProp("archived") {
			continue
		}
		if strings.TrimSpace(doc.StringProp("laneId")) == lr.lane.ID {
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
		cleaned := strings.TrimSpace(line)
		cleaned = strings.TrimLeft(cleaned, "#>*-• \t")
		cleaned = collapseSingleLine(cleaned)
		if cleaned != "" {
			return cleaned
		}
	}
	return ""
}

// revealLane selects a lane in the lanes, and opens the lanes above it.
func (p *Page) revealLane(rec domain.Record, s page.Snapshot) {
	if !p.lanesFirstEnabled(s) {
		return
	}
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
	rows := p.buildLaneRows(s)
	if at := slices.IndexFunc(rows, func(r laneRow) bool { return r.lane.ID == rec.ID }); at >= 0 {
		p.lane, p.stepsFocus, p.runsFocus = at, false, false
	}
}
