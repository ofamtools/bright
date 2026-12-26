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
	segments    []string // ordered child lane statuses (or own status if leaf)
	doneCount   int
	totalCount  int
}

func (p *Page) lanesFirstEnabled(s page.Snapshot) bool {
	return p.lanesOnly || s.Flag("ui.pipelines_lanes_first", true)
}

// buildLaneRows flattens active lanes into an expandable accordion tree.
// Root lanes appear in priority/active-first order; expanded nodes reveal their
// child sublanes immediately underneath.
func (p *Page) buildLaneRows(s page.Snapshot) []laneRow {
	var all []domain.Record
	search := strings.ToLower(strings.TrimSpace(s.Search()))
	for l := range s.Records("lane") {
		if l.Kind != "lane" || l.BoolProp("archived") {
			continue
		}
		if _, hasScope := page.ActiveScope(s); hasScope && !page.ScopeMatches(s, l) {
			continue
		}
		all = append(all, l)
	}
	if len(all) == 0 {
		return nil
	}

	forest := domain.BuildLaneForest(all)
	roots := slices.Clone(forest.Roots())
	// Surface active/running/review root lanes ahead of planned/done roots while keeping stable order.
	rootRank := func(l domain.Record) int {
		st := strings.ToLower(strings.TrimSpace(domain.LaneStatus(l)))
		switch st {
		case "running", "working", "active":
			return 0
		case "review", "blocked", "needs_input":
			return 1
		case "planned":
			return 2
		case "parked":
			return 3
		case "done", "merged", "passed":
			return 4
		default:
			return 5
		}
	}
	slices.SortStableFunc(roots, func(a, b domain.Record) int {
		return cmp.Compare(rootRank(a), rootRank(b))
	})

	matchesSearch := func(l domain.Record) bool {
		if search == "" {
			return true
		}
		hay := strings.ToLower(l.Title() + " " + l.StringProp("summary") + " " + l.StringProp("branch") + " " + domain.LaneStatus(l))
		return strings.Contains(hay, search)
	}

	var rows []laneRow
	var walk func(l domain.Record, depth int, isLast bool)
	walk = func(l domain.Record, depth int, isLast bool) {
		children := forest.Children(l.ID)
		segs, done, total := laneProgressSegments(l, forest)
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
		})
		if exp {
			for i, ch := range children {
				walk(ch, depth+1, i == len(children)-1)
			}
		}
	}

	for i, r := range roots {
		if search != "" {
			tree := forest.Tree(r.ID)
			hit := false
			for _, node := range tree {
				if matchesSearch(node) {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
		}
		walk(r, 0, i == len(roots)-1)
	}
	return rows
}

func laneProgressSegments(l domain.Record, forest domain.LaneForest) (statuses []string, done, total int) {
	children := forest.Children(l.ID)
	if len(children) == 0 {
		st := strings.ToLower(strings.TrimSpace(domain.LaneStatus(l)))
		if st == "" {
			st = "planned"
		}
		if isCompleteLaneStatus(st) {
			done = 1
		}
		return []string{st}, done, 1
	}
	// Flatten direct + nested descendants in tree order so every sublane contributes a segment.
	tree := forest.Tree(l.ID)
	segs := make([]string, 0, max(len(children), len(tree)-1))
	for _, node := range tree {
		if node.ID == l.ID {
			continue
		}
		// Leaf sublanes (or direct children if all are leaves) represent actionable segments.
		if len(forest.Children(node.ID)) > 0 {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(domain.LaneStatus(node)))
		if st == "" {
			st = "planned"
		}
		if isCompleteLaneStatus(st) {
			done++
		}
		segs = append(segs, st)
	}
	if len(segs) == 0 {
		for _, ch := range children {
			st := strings.ToLower(strings.TrimSpace(domain.LaneStatus(ch)))
			if st == "" {
				st = "planned"
			}
			if isCompleteLaneStatus(st) {
				done++
			}
			segs = append(segs, st)
		}
	}
	return segs, done, len(segs)
}

func isCompleteLaneStatus(st string) bool {
	switch st {
	case "done", "merged", "passed":
		return true
	default:
		return false
	}
}

func laneStatusVisual(st string, pal render.Palette) (glyph string, label string, col vt.Color) {
	st = strings.ToLower(strings.TrimSpace(st))
	if st == "" {
		st = "planned"
	}
	switch st {
	case "done", "passed":
		return "✓", st, pal.StatusColor(st)
	case "merged":
		return "⎇", st, pal.StatusColor("merged")
	case "running", "working", "active":
		return "●", st, pal.StatusColor("running")
	case "review":
		return "◉", st, pal.StatusColor("review")
	case "blocked", "failed":
		return "✗", st, pal.StatusColor(st)
	case "needs_input":
		return "?", "input", pal.StatusColor("needs_input")
	case "parked":
		return "⏸", st, pal.StatusColor("parked")
	case "cancelled":
		return "⊘", st, pal.StatusColor("cancelled")
	default:
		return "○", st, pal.StatusColor("planned")
	}
}

func laneSegmentColor(st string, pal render.Palette) (rune, vt.Color, vt.Attr) {
	st = strings.ToLower(strings.TrimSpace(st))
	switch st {
	case "done", "passed":
		return '━', pal.StatusColor("done"), vt.AttrBold
	case "merged":
		return '━', pal.StatusColor("merged"), vt.AttrBold
	case "running", "working", "active":
		return '━', pal.StatusColor("running"), vt.AttrBold
	case "review":
		return '━', pal.StatusColor("review"), vt.AttrBold
	case "blocked":
		return '━', pal.StatusColor("blocked"), vt.AttrBold
	case "failed":
		return '━', pal.StatusColor("failed"), vt.AttrBold
	case "needs_input":
		return '━', pal.StatusColor("needs_input"), vt.AttrBold
	case "parked":
		return '─', pal.StatusColor("parked"), 0
	case "cancelled":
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
	if focused {
		hx := c.Screen.DrawBadge(padX, y, padX+contentW, "LANES · FOCUSED", pal.Bg, pal.Focus, true) + 1
		c.Screen.DrawTruncated(hx, y, contentW-(hx-padX), fmt.Sprintf("WORKSTREAMS (%d) — space/enter expand · j/k navigate · {/} roots%s", rootCount, p.tabHint()), pal.Text, pal.Bg, vt.AttrBold)
	} else {
		c.Screen.DrawTruncated(padX, y, contentW, fmt.Sprintf("∥ LANES & WORKSTREAMS (%d) — click or tab to focus", rootCount), pal.Cyan, pal.Bg, vt.AttrBold)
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
			c.Screen.DrawTruncated(cx, y, max(8, padX+descColW-cx), title, lblFG, bg, lblAttr)

			// Column 2: Left-Aligned Uniform-Unit Progress Bar
			drawSegmentedBar(c.Screen, barX, y, barColW, unitW, useGap, lr.segments, bg, pal)

			// Completion ratio
			ratio := fmt.Sprintf("%d/%d", lr.doneCount, lr.totalCount)
			ratioCol := pal.Cyan
			if lr.totalCount > 0 && lr.doneCount == lr.totalCount {
				ratioCol = pal.Emerald
			} else if slices.Contains(lr.segments, "running") || slices.Contains(lr.segments, "working") {
				ratioCol = pal.Amber
			} else if slices.Contains(lr.segments, "blocked") || slices.Contains(lr.segments, "failed") {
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
			remW := max(8, padX+contentW-cx)
			if paneTitle != "" && remW >= 26 {
				nameW := max(12, remW-24)
				cx = c.Screen.DrawTruncated(cx, y, nameW, name, lblFG, bg, lblAttr) + 2
				c.Screen.DrawTruncated(cx, y, max(0, padX+contentW-cx), "▸ "+paneTitle, pal.Violet, bg, 0)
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
