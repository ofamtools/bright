package undotree

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
)

const (
	filterAll = iota
	filterManual
	filterForks
	filterCount
)

var (
	filterKeys   = [filterCount]string{"all", "manual", "forks"}
	filterLabels = [filterCount]string{"All", "Manual Edits", "Forks"}
)

const rootCommitHash = "__root__"

// undoIndex pairs the Compare CommitGraph with undo-tree node metadata so every dot
// on the horizontal timeline resolves to its UndoNode, distance from NOW, and diffs.
type undoIndex struct {
	graph       *domain.CommitGraph
	byHash      map[string]domain.UndoNode
	parentOf    map[string]string
	branchOf    map[string]string
	currentHash string
	totalNodes  int
	shownNodes  int
	manualCount int
	forkCount   int
}

// backgroundOnlyFields are automatic daemon/poller fields that churn continuously without
// user intent. Filtering them out in "Manual Edits" mode surfaces real user changes cleanly.
var backgroundOnlyFields = map[string]bool{
	"checkedAt": true, "lastRunAt": true, "nextRunAt": true, "sweptDate": true,
	"summarizedAt": true, "captureSource": true, "promptSummary": true, "contentHash": true,
	"wholeAt": true, "transcriptPath": true, "hookAt": true, "hookOpen": true,
	"hookEvent": true, "overBy": true, "replyAt": true, "answeredWith": true,
	"startedAt": true, "completedAt": true, "durationMs": true, "docCount": true,
	"sessionsCount": true, "sessions24h": true, "sessions7d": true, "messagesCount": true,
	"promptsToday": true, "turnsToday": true, "turnCount": true, "summaryCount": true,
	"quotaBuckets": true, "tokensUsed": true, "costUsd": true, "dailyUsedPct": true,
	"weeklyUsedPct": true, "sessionUsedPct": true, "resetAt": true, "source": true,
}

func isBackgroundNoise(n domain.UndoNode) bool {
	if n.Kind == "record.created" {
		switch n.Ref.Kind {
		case "turn", "summary_report", "provider_usage", "event":
			return true
		}
		return false
	}
	if n.Kind == "record.updated" && len(n.Changes) > 0 {
		for _, fc := range n.Changes {
			if !backgroundOnlyFields[fc.Field] {
				return false
			}
		}
		return true
	}
	return false
}

func matchesUndoNode(n domain.UndoNode, match domain.FilterMatcher, query string) bool {
	fields := make([]string, 0, 4+len(n.Changes))
	fields = append(fields, n.Kind, n.Ref.Kind, n.Ref.ID, n.ID)
	for _, fc := range n.Changes {
		fields = append(fields, fc.Field)
	}
	return searchbox.Matches(match, query, n.Summary, fields...)
}

func buildUndoGraph(tree domain.UndoTreeSnapshot, filter int) undoIndex {
	return buildUndoGraphSearch(tree, filter, domain.FilterMatcher{}, "")
}

func buildUndoGraphSearch(tree domain.UndoTreeSnapshot, filter int, match domain.FilterMatcher, query string) undoIndex {
	idx := undoIndex{
		byHash:     map[string]domain.UndoNode{},
		parentOf:   map[string]string{},
		branchOf:   map[string]string{},
		totalNodes: max(tree.Total, len(tree.Nodes)),
	}
	if len(tree.Nodes) == 0 {
		return idx
	}

	rawByID := make(map[string]domain.UndoNode, len(tree.Nodes))
	rawParent := make(map[string]string, len(tree.Nodes))
	for _, n := range tree.Nodes {
		rawByID[n.ID] = n
		rawParent[n.ID] = n.ParentID
		if !isBackgroundNoise(n) {
			idx.manualCount++
		}
		if len(n.Children) > 1 {
			idx.forkCount++
		}
	}

	// Keep nodes matching the active filter, always preserving CurrentID and fork points
	// so the branching topology stays connected.
	searching := !match.IsEmpty()
	keep := make(map[string]bool, len(tree.Nodes))
	for _, n := range tree.Nodes {
		if searching && n.ID != tree.CurrentID && !matchesUndoNode(n, match, query) {
			continue
		}
		switch filter {
		case filterManual:
			if n.ID == tree.CurrentID || len(n.Children) > 1 || !isBackgroundNoise(n) {
				keep[n.ID] = true
			}
		case filterForks:
			if n.ID == tree.CurrentID || len(n.Children) != 1 || n.ParentID == "" || rawByID[n.ParentID].ID == "" {
				keep[n.ID] = true
			}
		default:
			keep[n.ID] = true
		}
	}
	if len(keep) == 0 && !searching {
		for _, n := range tree.Nodes {
			keep[n.ID] = true
		}
	}
	if len(keep) == 0 {
		return idx
	}

	// Nearest kept ancestor compresses filtered-out intermediate steps cleanly.
	nearestParent := func(id string) string {
		cur := rawParent[id]
		seen := map[string]bool{id: true}
		for cur != "" && !seen[cur] {
			seen[cur] = true
			if keep[cur] {
				return cur
			}
			cur = rawParent[cur]
		}
		return rootCommitHash
	}

	var kept []domain.UndoNode
	for _, n := range tree.Nodes {
		if keep[n.ID] {
			kept = append(kept, n)
			idx.byHash[n.ID] = n
		}
	}
	// Topological oldest-first order (parents strictly before children).
	slices.SortFunc(kept, func(a, b domain.UndoNode) int {
		return cmp.Or(cmp.Compare(a.Seq, b.Seq), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})

	earliest := kept[0].CreatedAt
	if earliest.IsZero() {
		earliest = time.Now()
	}
	rootAt := earliest.Add(-time.Second)

	commits := make([]domain.GraphCommit, 0, len(kept)+1)
	commits = append(commits, domain.GraphCommit{
		Commit: domain.Commit{
			Hash:    rootCommitHash,
			Subject: "Origin (initial state)",
			Author:  "root",
			At:      rootAt,
		},
	})
	children := map[string][]string{}
	for _, n := range kept {
		p := nearestParent(n.ID)
		idx.parentOf[n.ID] = p
		children[p] = append(children[p], n.ID)
		at := n.CreatedAt
		if at.IsZero() {
			at = rootAt.Add(time.Duration(n.Seq) * time.Millisecond)
		}
		commits = append(commits, domain.GraphCommit{
			Commit: domain.Commit{
				Hash:    n.ID,
				Subject: cmp.Or(strings.TrimSpace(n.Summary), n.Kind),
				Author:  cmp.Or(n.Ref.Kind, "record"),
				At:      at,
			},
			Parents: []string{p},
		})
	}

	// Follow ActiveChildID from CurrentID to find the active branch tip (becomes Main: "active").
	currentHash := rootCommitHash
	if tree.CurrentID != "" && keep[tree.CurrentID] {
		currentHash = tree.CurrentID
	}
	idx.currentHash = currentHash

	activeTip := currentHash
	seenTip := map[string]bool{activeTip: true}
	for {
		var next string
		if activeTip == rootCommitHash {
			next = tree.RootActiveChildID
		} else {
			next = idx.byHash[activeTip].ActiveChildID
		}
		if next == "" || !keep[next] || seenTip[next] {
			if kids := children[activeTip]; len(kids) > 0 && !seenTip[kids[len(kids)-1]] {
				next = kids[len(kids)-1]
			} else {
				break
			}
		}
		seenTip[next] = true
		activeTip = next
	}

	// Collect all leaf tips as horizontal branches; active tip is always Main ("active").
	var tips []string
	for _, n := range kept {
		if len(children[n.ID]) == 0 {
			tips = append(tips, n.ID)
		}
	}
	if len(tips) == 0 {
		tips = append(tips, rootCommitHash)
	}
	if !slices.Contains(tips, activeTip) {
		tips = append(tips, activeTip)
	}
	// Newest tips first so active/recent branches appear at the top just like Compare.
	slices.SortFunc(tips, func(a, b string) int {
		if a == activeTip {
			return -1
		}
		if b == activeTip {
			return 1
		}
		return cmp.Or(idx.byHash[b].CreatedAt.Compare(idx.byHash[a].CreatedAt), cmp.Compare(idx.byHash[b].Seq, idx.byHash[a].Seq), cmp.Compare(a, b))
	})

	branches := make([]domain.GraphBranch, 0, len(tips))
	branchNum := 1
	for _, tip := range tips {
		name := "active"
		if tip != activeTip {
			n := idx.byHash[tip]
			if lbl := strings.TrimSpace(n.Ref.Kind); lbl != "" {
				name = fmt.Sprintf("branch-%d/%s", branchNum, lbl)
			} else {
				name = fmt.Sprintf("branch-%d", branchNum)
			}
			branchNum++
		}
		at := rootAt
		if n, ok := idx.byHash[tip]; ok && !n.CreatedAt.IsZero() {
			at = n.CreatedAt
		}
		branches = append(branches, domain.GraphBranch{Name: name, Hash: tip, At: at})
		// Tag nodes along this tip's lineage with their branch name.
		for cur := tip; cur != "" && cur != rootCommitHash; cur = idx.parentOf[cur] {
			if _, tagged := idx.branchOf[cur]; !tagged {
				idx.branchOf[cur] = name
			}
		}
	}

	g, err := domain.NewCommitGraph(domain.GraphData{
		Commits:  commits,
		Branches: branches,
		Main:     "active",
		Folders:  []domain.GraphFolder{{Path: "now", Branch: "active", Head: currentHash}},
	})
	if err != nil {
		return idx
	}
	idx.graph = g
	idx.shownNodes = len(kept)
	return idx
}

// commits is the graph that the page walks over, or nil when nothing was recorded.
func (idx undoIndex) commits() *domain.CommitGraph { return idx.graph }

// current is the hash of the state that the store is in now.
func (idx undoIndex) current() string { return idx.currentHash }

func (idx undoIndex) node(hash string) (domain.UndoNode, bool) {
	n, ok := idx.byHash[hash]
	return n, ok
}

func (idx undoIndex) branchName(id string) string { return cmp.Or(idx.branchOf[id], "active") }

// countText says how many nodes there are, and how many of them the filter shows.
func (idx undoIndex) countText() string {
	if idx.totalNodes <= idx.shownNodes {
		return fmt.Sprintf("%d nodes", idx.shownNodes)
	}
	return fmt.Sprintf("%d of %d nodes", idx.shownNodes, idx.totalNodes)
}

func (idx undoIndex) distanceText(hash string) string {
	if hash == idx.currentHash {
		return "current state"
	}
	curID := idx.currentHash
	if curID == rootCommitHash {
		curID = ""
	}
	targetID := hash
	if targetID == rootCommitHash {
		targetID = ""
	}
	parentMap := make(map[string]string, len(idx.parentOf))
	for k, v := range idx.parentOf {
		if v == rootCommitHash {
			parentMap[k] = ""
		} else {
			parentMap[k] = v
		}
	}
	up, down := domain.UndoPath(parentMap, curID, targetID)
	switch {
	case len(up) > 0 && len(down) == 0:
		return fmt.Sprintf("%d undo %s", len(up), plural(len(up), "step", "steps"))
	case len(up) == 0 && len(down) > 0:
		return fmt.Sprintf("%d redo %s", len(down), plural(len(down), "step", "steps"))
	case len(up) > 0 && len(down) > 0:
		return fmt.Sprintf("fork: %d undo + %d redo", len(up), len(down))
	default:
		return "origin"
	}
}

func nodeBadge(n domain.UndoNode, isRoot bool) (label, tone string) {
	if isRoot {
		return "ROOT", "muted"
	}
	switch n.Kind {
	case "record.created":
		return "CREATE", "emerald"
	case "record.deleted":
		return "DELETE", "rose"
	default:
		return "EDIT", "blue"
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func compactVal(v any) string {
	if s := strings.TrimSpace(domain.FormatValue(v)); s != "" {
		return strings.ReplaceAll(s, "\n", " ↵ ")
	}
	return "∅"
}

// undoPlan computes Compare-identical geometry: 2-line header, top 55% horizontal graph,
// bottom 45% two-column split (node/actions left | property diff right), 1-line footer.
type undoPlan struct {
	x, w, top, names, lines, shown, foot int
	tree, left, right                    render.Rect
	small                                bool
}

func computePlan(r render.Rect, namesW, shownRows int) undoPlan {
	at := undoPlan{x: r.X + 2, w: r.W - 4, top: r.Y, small: r.W < minW || r.H < minH}
	if r.H >= 34 {
		at.top++
	}
	at.foot = r.Y + r.H - 1
	treeH := max(5, (r.H-5)*55/100)
	at.tree = render.Rect{X: at.x, Y: at.top + 3, W: at.w, H: treeH}
	at.lines = max(3, at.tree.H-1)
	at.names = max(11, namesW)
	at.shown = min(at.lines, max(2, shownRows))
	y := at.tree.Y + at.shown + 2
	h := max(0, at.foot-1-y)
	half := at.w * 50 / 100
	at.left = render.Rect{X: at.x, Y: y, W: max(12, half-2), H: h}
	at.right = render.Rect{X: at.x + half + 1, Y: y, W: max(12, at.w-half-1), H: h}
	return at
}
