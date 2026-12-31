package undotree

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/branches"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"
)

func (p *Page) read(s page.Snapshot) declarative.Reading {
	return declarative.Reading{
		Values: func() []value.Field {
			return []value.Field{
				declarative.Flag("small", p.drawArea.W < minW || p.drawArea.H < minH),
			}
		},
	}
}

func (p *Page) drawWorkspace(at declarative.Place) {
	c, s := at.Canvas, at.Snapshot
	scr, pal := c.Screen, c.Palette
	area := at.Rect
	if area.W < minW || area.H < minH {
		scr.DrawTruncated(area.X+2, area.Y+1, max(10, area.W-4), "Undo tree needs more room", pal.Muted, pal.Bg, 0)
		return
	}

	namesW := branches.NamesWidth(p.walk, area.W-4)
	treeH := max(5, (area.H-5)*55/100)
	shownRows := branches.ShownRows(p.walk, max(3, treeH-1))
	pl := computePlan(area, namesW, shownRows)

	p.drawHeader(scr, pal, s, pl)
	if p.walk == nil {
		msg := "No recorded mutations yet. Create, edit, archive, or delete any record to populate the branching undo tree."
		if p.tree.Loading {
			msg = "Reading the undo tree…"
		}
		scr.DrawTruncated(pl.tree.X, pl.tree.Y+1, pl.tree.W, msg, pal.Muted, pal.Bg, vt.AttrItalic)
		p.drawFooter(scr, pal, s, pl)
		return
	}

	branches.DrawTree(c, p.walk, pl.tree, pl.names, pl.shown)
	p.drawBottomSplit(scr, pal, s, pl)
	p.drawFooter(scr, pal, s, pl)
}

func (p *Page) drawHeader(scr *render.Screen, pal render.Palette, s page.Snapshot, pl undoPlan) {
	x, y := pl.x, pl.top
	right := pl.x + pl.w

	// Line 1: Title + clickable filter chips + summary counters (exact Compare top-bar rhythm).
	cur := scr.DrawText(x, y, right-x, "⎇ Undo tree", pal.Text, pal.Bg, vt.AttrBold)
	cur = scr.DrawText(cur, y, right-cur, "  ", pal.Muted, pal.Bg, 0)
	for i := range filterCount {
		bg, fg := pal.Surface, pal.TextDim
		bold := false
		if i == p.filter {
			bg, fg, bold = pal.Violet, pal.Bg, true
		}
		cur = scr.DrawBadgeHit(cur, y, right-36, filterLabels[i], fg, bg, bold, render.HitZone{
			Scope: "page", Kind: "filter", ID: filterKeys[i],
		}) + 1
	}
	stats := fmt.Sprintf("%s · %d user · %d other · %d branches · %d forks", p.idx.countText(), p.idx.userTotal(), p.idx.otherTotal(), p.tree.BranchCount, p.tree.ForkCount)
	statsX := max(cur+2, right-len(stats))
	scr.DrawTruncated(statsX, y, max(0, right-statsX), stats, pal.Muted, pal.Bg, 0)

	// Line 2: Current cursor summary ("On active <short> [origin] · <summary> · <age> · <distance>").
	y++
	if node, isRoot, ok := p.focusedNode(); ok {
		br := p.idx.branchName(node.ID)
		short := "root"
		if !isRoot && node.ID != "" {
			short = node.ID
			if len(short) > 8 {
				short = short[:8]
			}
		}
		at := scr.DrawText(x, y, right-x, "On ", pal.Muted, pal.Bg, 0)
		at = scr.DrawText(at, y, right-at, br+" ", pal.Cyan, pal.Bg, vt.AttrBold)
		at = scr.DrawText(at, y, right-at, short+" ", pal.Amber, pal.Bg, 0)
		if oLbl, oTone := originBadge(node, isRoot); oLbl != "" {
			at = scr.DrawBadge(at, y, right, oLbl, pal.Bg, pal.SemanticColor(oTone), true)
		}
		at = scr.DrawText(at, y, right-at, " · ", pal.Muted, pal.Bg, 0)
		sum := cmp.Or(strings.TrimSpace(node.Summary), "Origin (initial state)")
		age := "origin"
		if !isRoot && !node.CreatedAt.IsZero() && s != nil {
			age = domain.AgeSince(node.CreatedAt, s.Now())
		}
		tail := " · " + age + " · " + p.idx.distanceText(p.focusedHash())
		room := max(12, right-at-len(tail)-2)
		at = scr.DrawTruncated(at, y, room, sum, pal.Text, pal.Bg, 0)
		scr.DrawTruncated(at, y, max(0, right-at), tail, pal.Muted, pal.Bg, 0)
	}
}

func (p *Page) drawBottomSplit(scr *render.Screen, pal render.Palette, s page.Snapshot, pl undoPlan) {
	if pl.left.H < 3 {
		return
	}
	scr.DrawHLine(pl.x, pl.left.Y-1, pl.w, pal.Border, pal.Bg)

	node, isRoot, ok := p.focusedNode()
	if !ok {
		return
	}

	// Bottom-left: Selected Node summary + clickable actions (Compare's COMMITS column).
	lx, ly, lw, maxY := pl.left.X, pl.left.Y, pl.left.W, pl.left.Y+pl.left.H
	badge, tone := nodeBadge(node, isRoot)
	bx := scr.DrawText(lx, ly, lw, "NODE  ", pal.Blue, pal.Bg, vt.AttrBold)
	bx = scr.DrawBadge(bx, ly, lx+lw, badge, pal.Bg, pal.SemanticColor(tone), true) + 1
	if oLbl, oTone := originBadge(node, isRoot); oLbl != "" {
		bx = scr.DrawBadge(bx, ly, lx+lw, oLbl, pal.Bg, pal.SemanticColor(oTone), true) + 1
	}
	if p.focusedHash() == p.idx.current() {
		bx = scr.DrawBadge(bx, ly, lx+lw, "NOW", pal.Bg, pal.Emerald, true) + 1
	}
	scr.DrawTruncated(bx, ly, max(0, lx+lw-bx), p.idx.distanceText(p.focusedHash()), pal.Muted, pal.Bg, 0)
	ly++

	if ly < maxY {
		scr.DrawTruncated(lx, ly, lw, cmp.Or(node.Summary, "Origin"), pal.Text, pal.Bg, vt.AttrBold)
		ly++
	}
	if ly < maxY {
		recLbl := "Initial root state"
		if !isRoot && !node.Ref.IsZero() {
			title := strings.TrimSpace(node.RecordTitle)
			if title == "" && s != nil {
				title = s.Label(node.Ref)
			}
			recLbl = node.Ref.Kind + " · " + cmp.Or(title, node.Ref.ID)
		}
		at := scr.DrawText(lx, ly, min(10, lw), "Record  ", pal.Muted, pal.Bg, 0)
		scr.DrawTruncated(at, ly, max(0, lx+lw-at), recLbl, pal.Cyan, pal.Bg, 0)
		ly++
	}
	if ly < maxY && !isRoot {
		oLbl, oTone := originBadge(node, false)
		originTxt := oLbl
		if detail := strings.TrimSpace(node.OriginDetail); detail != "" {
			originTxt += " (" + detail + ")"
		}
		at := scr.DrawText(lx, ly, min(10, lw), "Origin  ", pal.Muted, pal.Bg, 0)
		scr.DrawTruncated(at, ly, max(0, lx+lw-at), originTxt, pal.SemanticColor(oTone), pal.Bg, 0)
		ly++
	}
	if ly < maxY {
		when := "origin"
		if !isRoot && !node.CreatedAt.IsZero() {
			when = node.CreatedAt.Local().Format("Jan 2 15:04:05")
			if s != nil {
				when += " (" + domain.AgeSince(node.CreatedAt, s.Now()) + ")"
			}
		}
		at := scr.DrawText(lx, ly, min(10, lw), "When    ", pal.Muted, pal.Bg, 0)
		scr.DrawTruncated(at, ly, max(0, lx+lw-at), when, pal.TextDim, pal.Bg, 0)
		ly += 2
	}

	// Clickable action pills on the bottom-left.
	if ly < maxY {
		ax := scr.DrawBadgeHit(lx, ly, lx+lw, "enter Walk Here (All)", pal.Bg, pal.Cyan, true, render.HitZone{
			Scope: "page", Kind: "action", ID: "walk",
		}) + 1
		if !isRoot {
			ax = scr.DrawBadgeHit(ax, ly, lx+lw, "x Undo Node", pal.Rose, pal.Surface, true, render.HitZone{
				Scope: "page", Kind: "action", ID: "undo_node",
			}) + 1
			scr.DrawBadgeHit(ax, ly, lx+lw, "a Redo Node", pal.Emerald, pal.Surface, true, render.HitZone{
				Scope: "page", Kind: "action", ID: "redo_node",
			})
		}
		ly++
	}
	if ly < maxY && !isRoot {
		ax := lx
		if !node.Ref.IsZero() {
			ax = scr.DrawBadgeHit(ax, ly, lx+lw, "o Open Record", pal.Cyan, pal.Surface, false, render.HitZone{
				Scope: "page", Kind: "action", ID: "open_record",
			}) + 1
		}
		if p.idx.otherTotal() > 0 {
			scr.DrawBadgeHit(ax, ly, lx+lw, "Undo Other", pal.Amber, pal.Surface, false, render.HitZone{
				Scope: "page", Kind: "action", ID: "undo_other",
			})
		}
	}

	// Bottom-right: Property Diff (Compare's FILES column).
	rx, ry, rw := pl.right.X, pl.right.Y, pl.right.W
	head := fmt.Sprintf("PROPERTY DIFF  %d", len(node.Changes))
	if isRoot {
		head = "ORIGIN STATE"
	}
	scr.DrawTruncated(rx, ry, rw, head, pal.Blue, pal.Bg, vt.AttrBold)
	ry++

	if isRoot {
		if ry < maxY {
			scr.DrawTruncated(rx, ry, rw, "Press enter to walk all recorded changes back to root.", pal.Muted, pal.Bg, vt.AttrItalic)
		}
		return
	}
	if len(node.Changes) == 0 {
		if ry < maxY {
			scr.DrawTruncated(rx, ry, rw, "No property diff recorded for this node.", pal.Muted, pal.Bg, vt.AttrItalic)
		}
		return
	}
	for i, fc := range node.Changes {
		if ry >= maxY {
			break
		}
		if ry == maxY-1 && i < len(node.Changes)-1 {
			scr.DrawTruncated(rx, ry, rw, fmt.Sprintf("… +%d more properties", len(node.Changes)-i), pal.Muted, pal.Bg, vt.AttrItalic)
			break
		}
		fx := scr.DrawTruncated(rx, ry, min(16, rw/3), fc.Field+" ", pal.TextDim, pal.Bg, vt.AttrBold)
		rem := rx + rw - fx
		if rem > 1 {
			switch {
			case fc.Added:
				scr.DrawTruncated(fx, ry, rem, "+ "+compactVal(fc.After), pal.Emerald, pal.Bg, 0)
			case fc.Removed:
				scr.DrawTruncated(fx, ry, rem, "- "+compactVal(fc.Before), pal.Rose, pal.Bg, 0)
			default:
				cx := scr.DrawTruncated(fx, ry, max(4, (rem-3)/2), compactVal(fc.Before), pal.Rose, pal.Bg, 0)
				cx = scr.DrawTruncated(cx, ry, max(0, rx+rw-cx), " → ", pal.Muted, pal.Bg, 0)
				scr.DrawTruncated(cx, ry, max(0, rx+rw-cx), compactVal(fc.After), pal.Emerald, pal.Bg, 0)
			}
		}
		ry++
	}
}

func (p *Page) drawFooter(scr *render.Screen, pal render.Palette, s page.Snapshot, pl undoPlan) {
	hint := page.FormatKeyHint(s, " · ",
		page.KeyHint{Key: "h l", Label: "node"},
		page.KeyHint{Key: "j k", Label: "branch"},
		page.KeyHint{Key: "w b", Label: "fork"},
		page.KeyHint{Key: "0 $", Label: "ends"},
		page.KeyHint{Key: "space", Label: "pin"},
		page.KeyHint{Key: "~", Label: "flip"},
		page.KeyHint{Key: "enter", Label: "walk here"},
		page.KeyHint{Key: "x", Label: "undo node"},
		page.KeyHint{Key: "a", Label: "redo node"},
		page.KeyHint{Key: "o", Label: "open"},
		page.KeyHint{Key: "f", Label: "filter"},
		page.KeyHint{Action: "record.undo", Mode: "normal", Label: "undo"},
		page.KeyHint{Action: "record.undo_other", Mode: "normal", Label: "undo other"},
		page.KeyHint{Action: "record.redo", Mode: "normal", Label: "redo"},
	)
	right := pl.x + pl.w
	if labels, ok := s.(interface{ ActionLabel(string) string }); ok {
		for _, command := range []string{"clear", "prune"} {
			label := labels.ActionLabel("undo." + command)
			if label == "" {
				continue
			}
			left := right - render.StringWidth(label) - 2
			if left < pl.x {
				continue
			}
			color := pal.Amber
			if command == "clear" {
				color = pal.Rose
			}
			scr.DrawBadgeHit(left, pl.foot, right, label, color, pal.Surface, true, render.HitZone{
				Scope: "page", Kind: "action", ID: command,
			})
			right = left - 1
		}
	}
	scr.DrawTruncated(pl.x, pl.foot, right-pl.x, hint, pal.Muted, pal.Bg, 0)
}
