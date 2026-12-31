package data

import (
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/grid"
	"ofam.dev/mabuchii/internal/render"
)

// treeRow is one flattened row of a hierarchical noun rendered in Tree view.
type treeRow struct {
	rec         domain.Record
	depth       int
	prefix      string
	hasChildren bool
	descendants int
	collapsed   bool
}

func (r treeRow) record() domain.Record { return r.rec }
func (r treeRow) level() int            { return r.depth }
func (r treeRow) branch() string        { return r.prefix }
func (r treeRow) foldable() bool        { return r.hasChildren }

// mark puts the lines and the fold sign of the tree before the first cell.
func (r treeRow) mark(v *grid.Value, pal render.Palette) {
	v.Before, v.Mark, v.MarkFG = r.prefix, "· ", pal.Muted
	switch {
	case r.hasChildren && r.collapsed:
		v.Mark, v.MarkFG = "▸ ", pal.Amber
	case r.hasChildren:
		v.Mark, v.MarkFG = "▾ ", pal.Cyan
	}
	if r.collapsed && r.descendants > 0 {
		v.Text = fmt.Sprintf("%s (+%d)", v.Text, r.descendants)
	}
}

// parentPropOf returns the parent reference property for a noun: its declared ParentProp,
// or "parentId" automatically if any loaded record carries a non-empty parentId value.
func parentPropOf(sc domain.NounSchema, rows []domain.Record) string {
	if p := strings.TrimSpace(sc.ParentProp); p != "" {
		return p
	}
	for _, r := range rows {
		if strings.TrimSpace(r.StringProp("parentId")) != "" {
			return "parentId"
		}
	}
	return ""
}

// buildTreeRows orders rows into a cycle-safe parent-child hierarchy with box-drawing
// prefixes and optional branch folding.
func buildTreeRows(rows []domain.Record, parentProp string, collapsed map[string]bool) []treeRow {
	if len(rows) == 0 || parentProp == "" {
		return nil
	}
	byID := make(map[string]int, len(rows))
	for i, r := range rows {
		byID[r.ID] = i
	}

	parentOf := make([]int, len(rows))
	children := make([][]int, len(rows))
	var roots []int
	for i, r := range rows {
		parentOf[i] = -1
		pid := strings.TrimSpace(r.StringProp(parentProp))
		if pid != "" && pid != r.ID {
			if pIdx, ok := byID[pid]; ok {
				parentOf[i] = pIdx
			}
		}
	}
	// Break any cycles so every node is reachable from a root.
	for i := range rows {
		seen := map[int]bool{i: true}
		cur := parentOf[i]
		for cur >= 0 {
			if seen[cur] {
				parentOf[i] = -1
				break
			}
			seen[cur] = true
			cur = parentOf[cur]
		}
		if parentOf[i] < 0 {
			roots = append(roots, i)
		} else {
			children[parentOf[i]] = append(children[parentOf[i]], i)
		}
	}

	sortIndices := func(idxs []int) {
		slices.SortStableFunc(idxs, func(a, b int) int {
			oa, ob := rows[a].IntProp("order"), rows[b].IntProp("order")
			if oa != ob && (oa != 0 || ob != 0) {
				if oa == 0 {
					return 1
				}
				if ob == 0 {
					return -1
				}
				if oa < ob {
					return -1
				}
				return 1
			}
			return 0
		})
	}
	sortIndices(roots)
	for i := range children {
		sortIndices(children[i])
	}

	var countDesc func(idx int) int
	countDesc = func(idx int) int {
		n := len(children[idx])
		for _, ch := range children[idx] {
			n += countDesc(ch)
		}
		return n
	}

	out := make([]treeRow, 0, len(rows))
	var walk func(idx, depth int, guides []bool, isLast bool)
	walk = func(idx, depth int, guides []bool, isLast bool) {
		rec := rows[idx]
		kids := children[idx]
		isCollapsed := len(kids) > 0 && collapsed[rec.Ref().String()]
		var pref strings.Builder
		for _, cont := range guides {
			if cont {
				pref.WriteString("│ ")
			} else {
				pref.WriteString("  ")
			}
		}
		if depth > 0 {
			if isLast {
				pref.WriteString("└─")
			} else {
				pref.WriteString("├─")
			}
		}
		out = append(out, treeRow{
			rec:         rec,
			depth:       depth,
			prefix:      pref.String(),
			hasChildren: len(kids) > 0,
			descendants: countDesc(idx),
			collapsed:   isCollapsed,
		})
		if isCollapsed {
			return
		}
		nextGuides := guides
		if depth > 0 {
			nextGuides = append(slices.Clone(guides), !isLast)
		}
		for ci, ch := range kids {
			walk(ch, depth+1, nextGuides, ci == len(kids)-1)
		}
	}

	for ri, root := range roots {
		walk(root, 0, nil, ri == len(roots)-1)
	}
	return out
}

func (p *Page) treeFold(state string, s page.Snapshot) []page.Effect {
	_, tr, mode, _ := p.displayRows(s)
	if mode != "tree" || len(tr) == 0 {
		return nil
	}
	if p.collapsed == nil {
		p.collapsed = map[string]bool{}
	}
	switch state {
	case "collapse":
		if cur := tr[p.rows.At(len(tr))]; cur.foldable() {
			p.collapsed[cur.record().Ref().String()] = true
		}
	case "expand":
		if cur := tr[p.rows.At(len(tr))]; cur.foldable() {
			delete(p.collapsed, cur.record().Ref().String())
		}
	case "collapse_all":
		for _, r := range tr {
			if r.foldable() {
				p.collapsed[r.record().Ref().String()] = true
			}
		}
	case "expand_all":
		kindPrefix := p.kind(s) + ":"
		for k := range p.collapsed {
			if strings.HasPrefix(k, kindPrefix) {
				delete(p.collapsed, k)
			}
		}
	default: // "toggle"
		return p.toggleFold(s)
	}
	return nil
}
