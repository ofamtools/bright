package undotree

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"
)

func (p *Page) read(s page.Snapshot) declarative.Reading {
	p.tree = page.UndoTreeOf(s)
	allRows := buildGraph(p.tree)
	activeN, forksN := 0, 0
	for _, r := range allRows {
		if r.node.OnActivePath {
			activeN++
		}
		if r.isFork || r.isRoot {
			forksN++
		}
	}
	p.rows = p.rows[:0]
	var lines []declarative.Line
	for _, r := range allRows {
		if !p.matchesFilter(r) || !matchesSearch(s, r) {
			continue
		}
		idx := len(p.rows)
		p.rows = append(p.rows, r)
		row := r
		var rec domain.Record
		if !row.isRoot && !row.node.Ref.IsZero() {
			rec, _ = s.Record(row.node.Ref)
		}
		key := cmp.Or(row.node.ID, "__root__")
		lines = append(lines, declarative.Line{
			Key: key, Record: rec,
			Values: func() []value.Field { return rowFields(row, idx, s) },
		})
	}
	return declarative.Reading{
		Lines:  lines,
		Values: func() []value.Field { return p.pageValues(s, len(allRows), activeN, forksN) },
	}
}

func (p *Page) matchesFilter(r graphRow) bool {
	switch p.filter {
	case filterActive:
		return r.node.OnActivePath || r.isRoot
	case filterForks:
		return r.isFork || r.isCurrent || r.isRoot || len(r.node.Children) == 0
	default:
		return true
	}
}

func matchesSearch(s page.Snapshot, r graphRow) bool {
	parts := []string{r.node.RecordTitle, r.node.Ref.Kind, r.node.Ref.ID, r.badge, r.branchLabel, r.distText}
	for _, fc := range r.node.Changes {
		parts = append(parts, fc.Field, domain.FormatValue(fc.Before), domain.FormatValue(fc.After))
	}
	return searchbox.Shared(s, r.node.Summary, parts...)
}

func rowFields(r graphRow, idx int, s page.Snapshot) []value.Field {
	refPill, branchTag, age := "", "", ""
	if !r.isRoot && !r.node.Ref.IsZero() {
		refPill = "[" + r.node.Ref.Kind + ": " + cmp.Or(strings.TrimSpace(r.node.RecordTitle), r.node.Ref.ID) + "]"
	}
	if r.lane > 0 {
		branchTag = "⎇ " + r.branchLabel
	}
	if !r.isRoot && !r.node.CreatedAt.IsZero() {
		age = domain.AgeSince(r.node.CreatedAt, s.Now())
	} else if r.isRoot {
		age = "origin"
	}
	return []value.Field{
		declarative.Flag("odd", idx%2 == 1), declarative.Flag("isCurrent", r.isCurrent),
		declarative.Flag("onActive", r.node.OnActivePath), declarative.Flag("hasRefPill", refPill != ""),
		declarative.Flag("hasBranchTag", branchTag != ""), declarative.Words("rail", r.rail...),
		declarative.Toned("badge", r.badge, r.badgeTone), declarative.Text("summary", r.node.Summary),
		declarative.Text("refPill", refPill), declarative.Text("branchTag", branchTag), declarative.Text("age", age),
	}
}

func (p *Page) pageValues(s page.Snapshot, allN, activeN, forksN int) []value.Field {
	nodes := fmt.Sprint(len(p.tree.Nodes))
	if p.tree.Total > len(p.tree.Nodes) {
		nodes += fmt.Sprintf(" of %d", p.tree.Total)
	}
	metrics := fmt.Sprintf("  %s nodes · %d branches · %d steps from root", nodes, p.tree.BranchCount, p.tree.Depth)
	if p.tree.ForkCount > 0 {
		metrics += fmt.Sprintf(" · %d forks", p.tree.ForkCount)
	}
	searchQ := strings.TrimSpace(s.Search())
	emptyText := "No recorded mutations yet. Create, edit, archive, or delete any record to populate the branching undo tree."
	if len(p.tree.Nodes) > 0 {
		emptyText = "No undo nodes match the current filter or search (press f to switch filter)."
	}
	fields := []value.Field{
		declarative.Text("metrics", metrics), declarative.Text("filter", filterKeys[p.filter]),
		declarative.Text("chipAll", fmt.Sprintf(" All Branches %d ", allN)),
		declarative.Text("chipActive", fmt.Sprintf(" Active Path %d ", activeN)),
		declarative.Text("chipForks", fmt.Sprintf(" Forks Only %d ", forksN)),
		declarative.Flag("searching", searchQ != ""), declarative.Text("searchBadge", " / "+searchQ+" "),
		declarative.Text("graphHint", "◉ current · ● active · ○ branch · ◆ fork"),
		declarative.Text("emptyText", emptyText),
		declarative.Text("foot", "j/k move · h/l sibling branch · {/} forks · enter walk here · x undo node · a redo node · u/^r step · o open · f filter · / search"),
	}
	if r, ok := p.focusedRow(); ok {
		recText, whenText, diffHead := "Initial root state", "origin", fmt.Sprintf("PROPERTY DIFF (%d)", len(r.node.Changes))
		if !r.isRoot && !r.node.Ref.IsZero() {
			recText = r.node.Ref.Kind + " · " + cmp.Or(strings.TrimSpace(r.node.RecordTitle), s.Label(r.node.Ref))
		}
		branchInfo := fmt.Sprintf("%s (lane %d)", r.branchLabel, r.lane)
		if r.isFork {
			branchInfo += fmt.Sprintf(" · %d branches", len(r.node.Children))
		}
		if !r.isRoot && !r.node.CreatedAt.IsZero() {
			whenText = r.node.CreatedAt.Local().Format("Jan 2 15:04:05") + " (" + domain.AgeSince(r.node.CreatedAt, s.Now()) + ")"
		}
		if r.isRoot {
			diffHead = "STATE"
		}
		fields = append(fields,
			declarative.Toned("insBadge", r.badge, r.badgeTone), declarative.Flag("insCurrent", r.isCurrent),
			declarative.Flag("insIsRoot", r.isRoot), declarative.Flag("insCanOpen", !r.isRoot && !r.node.Ref.IsZero()),
			declarative.Text("insDist", r.distText), declarative.Text("insSummary", r.node.Summary),
			declarative.Text("insRecord", recText), declarative.Text("insBranch", branchInfo),
			declarative.Text("insWhen", whenText), declarative.Text("insDiffHead", diffHead),
		)
	}
	return fields
}

func (p *Page) drawDiffBody(at declarative.Place) {
	r, ok := p.focusedRow()
	if !ok || at.Rect.W < 8 || at.Rect.H < 1 {
		return
	}
	scr, pal, bg := at.Canvas.Screen, at.Canvas.Palette, at.Back
	y, maxY := at.Rect.Y, at.Rect.Y+at.Rect.H
	if r.isRoot {
		scr.DrawTruncated(at.Rect.X, y, at.Rect.W, "Walk here to undo all recorded changes back to root.", pal.Muted, bg, vt.AttrItalic)
		return
	}
	if len(r.node.Changes) == 0 {
		scr.DrawTruncated(at.Rect.X, y, at.Rect.W, "No individual property changes captured for this step.", pal.Muted, bg, vt.AttrItalic)
		return
	}
	for i, fc := range r.node.Changes {
		if y >= maxY {
			break
		}
		if y == maxY-1 && i < len(r.node.Changes)-1 {
			scr.DrawTruncated(at.Rect.X, y, at.Rect.W, fmt.Sprintf("… +%d more properties", len(r.node.Changes)-i), pal.Muted, bg, vt.AttrItalic)
			break
		}
		x := scr.DrawTruncated(at.Rect.X, y, min(14, at.Rect.W/3), fc.Field+": ", pal.TextDim, bg, vt.AttrBold)
		if rem := at.Rect.X + at.Rect.W - x; rem > 1 {
			switch {
			case fc.Added:
				scr.DrawTruncated(x, y, rem, "+ "+compactVal(fc.After), pal.Emerald, bg, 0)
			case fc.Removed:
				scr.DrawTruncated(x, y, rem, "- "+compactVal(fc.Before), pal.Rose, bg, 0)
			default:
				cx := scr.DrawTruncated(x, y, max(4, (rem-3)/2), compactVal(fc.Before), pal.Rose, bg, 0)
				cx = scr.DrawTruncated(cx, y, max(0, at.Rect.X+at.Rect.W-cx), " → ", pal.Muted, bg, 0)
				scr.DrawTruncated(cx, y, max(0, at.Rect.X+at.Rect.W-cx), compactVal(fc.After), pal.Emerald, bg, 0)
			}
		}
		y++
	}
}

func compactVal(v any) string {
	if s := strings.TrimSpace(domain.FormatValue(v)); s != "" {
		return strings.ReplaceAll(s, "\n", " ↵ ")
	}
	return "∅"
}
