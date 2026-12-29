package undotree

import (
	"cmp"
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/declarative"
)

const (
	filterAll = iota
	filterActive
	filterForks
	filterCount
)

var (
	filterKeys = [filterCount]string{"all", "active", "forks"}
	laneTones  = []string{"blue", "violet", "orange", "emerald", "teal", "gold", "rose", "sky"}
)

func laneTone(lane int) string { return laneTones[max(0, lane)%len(laneTones)] }

type graphRow struct {
	node                          domain.UndoNode
	lane                          int
	isCurrent, isFork, isRoot     bool
	rail                          []declarative.Word
	branchLabel, badge, badgeTone string
	distText                      string
}

func buildGraph(tree domain.UndoTreeSnapshot) []graphRow {
	if len(tree.Nodes) == 0 {
		return nil
	}
	byID, children := make(map[string]domain.UndoNode, len(tree.Nodes)), map[string][]string{}
	for _, n := range tree.Nodes {
		byID[n.ID] = n
		children[n.ParentID] = append(children[n.ParentID], n.ID)
	}
	// A long tree comes without its oldest nodes. What followed those begins here, like the
	// children of the root, and its rail goes on to the bottom.
	var starts []string
	for _, n := range tree.Nodes {
		if _, ok := byID[n.ParentID]; !ok {
			starts = append(starts, n.ID)
		}
	}
	lanes, nextLane := map[string]int{"": 0}, 1
	var assign func(kids []string, lane int)
	assign = func(kids []string, lane int) {
		if len(kids) == 0 {
			return
		}
		active := func(id string) bool { return byID[id].OnActivePath }
		someActive := slices.ContainsFunc(kids, active)
		goesOn := func(i int) bool { return active(kids[i]) || (!someActive && i == 0) }
		for i, cid := range kids {
			if goesOn(i) {
				lanes[cid] = lane
				assign(children[cid], lane)
			}
		}
		for i, cid := range kids {
			if !goesOn(i) {
				lanes[cid] = nextLane
				nextLane++
				assign(children[cid], lanes[cid])
			}
		}
	}
	assign(starts, 0)

	ordered := slices.Clone(tree.Nodes)
	slices.SortFunc(ordered, func(a, b domain.UndoNode) int {
		return cmp.Or(cmp.Compare(b.Seq, a.Seq), cmp.Compare(b.ID, a.ID))
	})

	activeLanes := make([]bool, nextLane)
	rows := make([]graphRow, 0, len(ordered)+1)
	for _, n := range ordered {
		l := lanes[n.ID]
		mergeLanes := childLanesOf(n.ID, l, children, lanes)
		isFork, isCurrent := len(n.Children) > 1, n.ID == tree.CurrentID
		rail := drawRailWords(l, nextLane, activeLanes, mergeLanes, isCurrent, isFork, false, n.OnActivePath, len(n.Children) == 0)
		activeLanes[l] = true
		for _, ml := range mergeLanes {
			activeLanes[ml] = false
		}
		badge, tone := actionBadge(n.Kind)
		branchLbl := "main"
		if l > 0 {
			branchLbl = fmt.Sprintf("branch-%d", l)
		}
		rows = append(rows, graphRow{
			node: n, lane: l, isCurrent: isCurrent, isFork: isFork, rail: rail,
			branchLabel: branchLbl, badge: badge, badgeTone: tone, distText: n.DistanceLabel(),
		})
	}
	rootText := "Initial state (Root)"
	if older := tree.Total - len(tree.Nodes); older > 0 {
		rootText += fmt.Sprintf(" · %d older changes not shown", older)
	}
	rootNode := domain.UndoNode{Children: children[""], Summary: rootText, OnActivePath: true, StepsUp: tree.Depth}
	rootRail := drawRailWords(0, nextLane, activeLanes, childLanesOf("", 0, children, lanes), tree.CurrentID == "", len(children[""]) > 1, true, true, false)
	rows = append(rows, graphRow{
		node: rootNode, isCurrent: tree.CurrentID == "", isFork: len(children[""]) > 1, isRoot: true,
		rail: rootRail, branchLabel: "root", badge: "ROOT", badgeTone: "gold", distText: rootNode.DistanceLabel(),
	})
	return rows
}

func childLanesOf(parentID string, parentLane int, children map[string][]string, lanes map[string]int) []int {
	var out []int
	for _, cid := range children[parentID] {
		if cl := lanes[cid]; cl != parentLane && !slices.Contains(out, cl) {
			out = append(out, cl)
		}
	}
	slices.Sort(out)
	return out
}

func drawRailWords(lane, totalLanes int, active []bool, mergeLanes []int, isCurrent, isFork, isRoot, onActive, isTip bool) []declarative.Word {
	cols, maxMerge := max(1, totalLanes), -1
	if len(mergeLanes) > 0 {
		maxMerge = mergeLanes[len(mergeLanes)-1]
	}
	words := make([]declarative.Word, 0, cols)
	for c := 0; c < cols; c++ {
		switch {
		case c == lane:
			glyph, tone, bold := "○", laneTone(c), false
			switch {
			case isCurrent:
				glyph, tone, bold = "◉", "emerald", true
			case isRoot || isFork:
				glyph, tone, bold = "◆", "gold", true
			case onActive:
				glyph, tone, bold = "●", laneTone(c), true
			}
			suffix := " "
			if maxMerge > lane {
				suffix = "─"
			} else if isTip && lane > 0 && !isCurrent {
				suffix = "╮"
			}
			words = append(words, declarative.Word{Text: glyph + suffix, Tone: tone, Bold: bold})
		case slices.Contains(mergeLanes, c):
			ch := "╯ "
			if c < maxMerge {
				ch = "┴─"
			}
			words = append(words, declarative.Word{Text: ch, Tone: laneTone(c)})
		case c > lane && c < maxMerge:
			if active[c] {
				words = append(words, declarative.Word{Text: "┼─", Tone: laneTone(c)})
			} else {
				words = append(words, declarative.Word{Text: "──", Tone: laneTone(maxMerge)})
			}
		case active[c]:
			words = append(words, declarative.Word{Text: "│ ", Tone: laneTone(c)})
		default:
			words = append(words, declarative.Word{Text: "  ", Tone: "muted"})
		}
	}
	return words
}

func actionBadge(kind string) (string, string) {
	switch kind {
	case "record.created":
		return "CREATE", "emerald"
	case "record.updated":
		return "EDIT", "cyan"
	case "record.deleted":
		return "DELETE", "rose"
	case "batch":
		return "BATCH", "amber"
	default:
		return "CHANGE", "violet"
	}
}

func siblingRowIndex(rows []graphRow, curIdx, delta int) int {
	if curIdx < 0 || curIdx >= len(rows) {
		return -1
	}
	cur := rows[curIdx]
	if !cur.isRoot {
		var sibs []int
		for i, r := range rows {
			if !r.isRoot && r.node.ParentID == cur.node.ParentID {
				sibs = append(sibs, i)
			}
		}
		if len(sibs) > 1 {
			if next := slices.Index(sibs, curIdx) + delta; next >= 0 && next < len(sibs) {
				return sibs[next]
			}
		}
	}
	wantLane := cur.lane + delta
	if wantLane < 0 {
		return -1
	}
	best, bestDist := -1, len(rows)+1
	for i, r := range rows {
		if r.lane == wantLane {
			if d := max(i-curIdx, curIdx-i); d < bestDist {
				best, bestDist = i, d
			}
		}
	}
	return best
}

func forkRowIndex(rows []graphRow, curIdx, delta int) int {
	for i := curIdx + delta; i >= 0 && i < len(rows); i += delta {
		if rows[i].isFork || rows[i].isRoot {
			return i
		}
	}
	return -1
}
