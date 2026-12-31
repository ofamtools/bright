package custom

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

type treeNode struct {
	id        string
	parent    string
	label     string
	glyph     string
	badge     string
	detail    string
	tone      string
	ref       domain.Ref
	actName   string
	actArgs   map[string]any
	actPrompt bool
	linkURL   string
	collapsed bool
	active    bool
	children  []*treeNode
}

// treeLines renders a pure-data "tree" or "graph" block from either explicit JSON nodes
// (flat id/parent references or nested children) or a live store query (kind + parentKey).
func (lay layout) treeLines(blk map[string]any, width int, blockID string, inside []container) []line {
	out := titleOf(blk)
	roots := lay.decodeTreeRoots(blk)
	if len(roots) == 0 {
		empty := cmp.Or(strings.TrimSpace(domain.FormatValue(blk["empty"])), "  (no nodes)")
		return append(out, line{text: empty, tone: "muted", weight: "italic"})
	}
	visited := map[*treeNode]bool{}
	for i, root := range roots {
		lay.appendTreeNode(&out, root, blockID, width, nil, i == len(roots)-1, true, inside, visited)
	}
	return out
}

func (lay layout) decodeTreeRoots(blk map[string]any) []*treeNode {
	if rawNodes := decodeBlocks(blk["nodes"]); len(rawNodes) > 0 {
		return buildExplicitTree(rawNodes)
	}
	if kind := strings.TrimSpace(domain.FormatValue(blk["kind"])); kind != "" {
		limit := 50
		if f, ok := blk["limit"].(float64); ok && f > 0 {
			limit = int(f)
		}
		parentKey := cmp.Or(strings.TrimSpace(domain.FormatValue(blk["parentKey"])), "parentId")
		return buildStoreTree(queryRecords(lay.s, kind, limit, whereOf(blk)), parentKey)
	}
	return nil
}

func buildExplicitTree(rawNodes []map[string]any) []*treeNode {
	all := make([]*treeNode, 0, len(rawNodes))
	byID := make(map[string]*treeNode, len(rawNodes))
	var parse func(m map[string]any, fallbackID string) *treeNode
	parse = func(m map[string]any, fallbackID string) *treeNode {
		id := cmp.Or(strings.TrimSpace(domain.FormatValue(m["id"])), fallbackID)
		n := &treeNode{
			id:        id,
			parent:    strings.TrimSpace(domain.FormatValue(m["parent"])),
			label:     cmp.Or(strings.TrimSpace(domain.FormatValue(m["label"])), strings.TrimSpace(domain.FormatValue(m["title"])), strings.TrimSpace(domain.FormatValue(m["text"])), id),
			glyph:     strings.TrimSpace(domain.FormatValue(m["glyph"])),
			badge:     strings.TrimSpace(domain.FormatValue(m["badge"])),
			detail:    cmp.Or(strings.TrimSpace(domain.FormatValue(m["detail"])), strings.TrimSpace(domain.FormatValue(m["after"])), strings.TrimSpace(domain.FormatValue(m["meta"]))),
			tone:      semantic(domain.FormatValue(m["tone"])),
			ref:       parseNodeRef(domain.FormatValue(m["ref"])),
			actName:   strings.TrimSpace(domain.FormatValue(m["action"])),
			actArgs:   argsOf(m),
			actPrompt: domain.Truthy(m["prompt"]),
			linkURL:   cmp.Or(strings.TrimSpace(domain.FormatValue(m["url"])), strings.TrimSpace(domain.FormatValue(m["link"]))),
			collapsed: domain.Truthy(m["collapsed"]),
			active:    domain.Truthy(m["active"]) || domain.Truthy(m["head"]),
		}
		if _, dup := byID[id]; !dup {
			byID[id] = n
		}
		for ci, child := range decodeBlocks(m["children"]) {
			cn := parse(child, fmt.Sprintf("%s/%d", id, ci))
			n.children = append(n.children, cn)
		}
		return n
	}
	for i, m := range rawNodes {
		all = append(all, parse(m, fmt.Sprintf("n%d", i)))
	}
	var roots []*treeNode
	attached := map[*treeNode]bool{}
	for _, n := range all {
		if n.parent != "" {
			if p, ok := byID[n.parent]; ok && p != n && !isAncestor(n, p) {
				if !slices.Contains(p.children, n) {
					p.children = append(p.children, n)
				}
				attached[n] = true
				continue
			}
		}
		roots = append(roots, n)
	}
	// If every node was somehow attached in a cycle, fall back to all top-level nodes.
	if len(roots) == 0 {
		for _, n := range all {
			if !attached[n] {
				roots = append(roots, n)
			}
		}
	}
	return roots
}

func buildStoreTree(recs []domain.Record, parentKey string) []*treeNode {
	all := make([]*treeNode, 0, len(recs))
	byID := make(map[string]*treeNode, len(recs))
	for _, r := range recs {
		st := cmp.Or(r.StringProp("status"), r.StringProp("laneStatus"), r.StringProp("runStatus"))
		n := &treeNode{
			id:     r.ID,
			parent: strings.TrimSpace(r.StringProp(parentKey)),
			label:  cmp.Or(strings.TrimSpace(r.Title()), r.ID),
			badge:  st,
			detail: strings.TrimSpace(r.StringProp("summary")),
			tone:   semantic(st),
			ref:    r.Ref(),
			active: st == "running" || st == "in_progress" || st == "working",
		}
		all = append(all, n)
		byID[r.ID] = n
	}
	var roots []*treeNode
	for _, n := range all {
		if n.parent != "" {
			if p, ok := byID[n.parent]; ok && p != n && !isAncestor(n, p) {
				p.children = append(p.children, n)
				continue
			}
		}
		roots = append(roots, n)
	}
	return roots
}

func isAncestor(maybeAnc, target *treeNode) bool {
	seen := map[*treeNode]bool{}
	var walk func(*treeNode) bool
	walk = func(cur *treeNode) bool {
		if cur == target {
			return true
		}
		if seen[cur] {
			return false
		}
		seen[cur] = true
		for _, ch := range cur.children {
			if walk(ch) {
				return true
			}
		}
		return false
	}
	return walk(maybeAnc)
}

func countDescendants(n *treeNode, seen map[*treeNode]bool) int {
	total := 0
	for _, ch := range n.children {
		if seen[ch] {
			continue
		}
		seen[ch] = true
		total += 1 + countDescendants(ch, seen)
	}
	return total
}

func (lay layout) appendTreeNode(out *[]line, n *treeNode, blockID string, width int, ancestorLast []bool, isLast, isRoot bool, inside []container, visited map[*treeNode]bool) {
	if visited[n] {
		return
	}
	visited[n] = true

	var prefix strings.Builder
	prefix.WriteString("  ")
	if !isRoot {
		for _, last := range ancestorLast {
			if last {
				prefix.WriteString("   ")
			} else {
				prefix.WriteString("│  ")
			}
		}
		if isLast {
			prefix.WriteString("└─ ")
		} else {
			prefix.WriteString("├─ ")
		}
	}

	hasChildren := len(n.children) > 0
	foldID := blockID + "/node/" + n.id
	closed := hasChildren && lay.folds.isClosed(foldID, n.collapsed)
	if hasChildren {
		if closed {
			prefix.WriteString("▸ ")
		} else {
			prefix.WriteString("▾ ")
		}
	}

	glyph := n.glyph
	if glyph == "" {
		switch {
		case n.active:
			glyph = "◉"
		case hasChildren:
			glyph = "●"
		default:
			glyph = "○"
		}
	}
	prefix.WriteString(glyph)
	prefix.WriteString(" ")
	if n.badge != "" {
		prefix.WriteString("[")
		prefix.WriteString(n.badge)
		prefix.WriteString("] ")
	}

	after := n.detail
	if closed {
		hidden := countDescendants(n, map[*treeNode]bool{n: true})
		tag := fmt.Sprintf("(%d hidden)", hidden)
		if after != "" {
			after = tag + " · " + after
		} else {
			after = tag
		}
	}

	act := treeNodeAction(n, foldID, hasChildren, closed)
	weight := ""
	if n.active || hasChildren {
		weight = "bold"
	}
	*out = append(*out, line{
		text:   render.Truncate(prefix.String()+n.label, width),
		tone:   n.tone,
		weight: weight,
		raised: n.active,
		after:  after,
		act:    act,
		inside: inside,
	})

	if closed {
		return
	}
	nextAnc := ancestorLast
	if !isRoot {
		nextAnc = append(ancestorLast[:len(ancestorLast):len(ancestorLast)], isLast)
	}
	childInside := inside
	if hasChildren {
		childInside = append(inside[:len(inside):len(inside)], container{id: foldID, tab: -1})
	}
	for i, ch := range n.children {
		lay.appendTreeNode(out, ch, blockID, width, nextAnc, i == len(n.children)-1, false, childInside, visited)
	}
}

func treeNodeAction(n *treeNode, foldID string, hasChildren, closed bool) action {
	var act action
	switch {
	case !n.ref.IsZero():
		act = action{kind: actRecord, ref: n.ref, label: n.label}
	case n.actName != "":
		act = action{kind: actButton, label: n.label, action: n.actName, args: n.actArgs, fill: n.actPrompt}
	case n.linkURL != "":
		act = action{kind: actLink, label: n.linkURL}
	case hasChildren:
		return action{kind: actSection, id: foldID, label: n.label, closed: closed}
	default:
		return action{}
	}
	if hasChildren {
		act.foldID = foldID
		act.closed = closed
	}
	return act
}

func parseNodeRef(raw string) domain.Ref {
	kind, id, ok := strings.Cut(strings.TrimSpace(raw), ":")
	if !ok || strings.TrimSpace(kind) == "" || strings.TrimSpace(id) == "" {
		return domain.Ref{}
	}
	return domain.Ref{Kind: strings.TrimSpace(kind), ID: strings.TrimSpace(id)}
}
