package domain

import (
	"fmt"
	"slices"
	"time"
)

// UndoTreePageSetting toggles the Undo tree page in navigation, page picker, and pins.
const UndoTreePageSetting = "ui.undo_tree_page"

// UndoNode represents one persisted node in the branching undo/redo tree.
type UndoNode struct {
	ID            string        `json:"id"`
	ParentID      string        `json:"parentId"`
	Children      []string      `json:"children,omitempty"`
	ActiveChildID string        `json:"activeChildId,omitempty"`
	Seq           int64         `json:"seq"`
	BatchID       string        `json:"batchId,omitempty"`
	Kind          string        `json:"kind"` // record.created, record.updated, record.deleted, batch
	Ref           Ref           `json:"ref"`
	RecordTitle   string        `json:"recordTitle,omitempty"`
	Summary       string        `json:"summary"`
	Changes       []FieldChange `json:"changes,omitempty"`
	CreatedAt     time.Time     `json:"createdAt"`
	OnActivePath  bool          `json:"onActivePath"`
	StepsUp       int           `json:"stepsUp"`
	StepsDown     int           `json:"stepsDown"`
}

// DistanceLabel formats the tree distance from the current pointer to this node.
func (n UndoNode) DistanceLabel() string {
	switch {
	case n.StepsUp == 0 && n.StepsDown == 0:
		return "current state"
	case n.StepsUp > 0 && n.StepsDown == 0:
		if n.StepsUp == 1 {
			return "1 undo back"
		}
		return fmt.Sprintf("%d undos back", n.StepsUp)
	case n.StepsUp == 0 && n.StepsDown > 0:
		if n.StepsDown == 1 {
			return "1 redo forward"
		}
		return fmt.Sprintf("%d redos forward", n.StepsDown)
	default:
		uWord, rWord := "undos", "redos"
		if n.StepsUp == 1 {
			uWord = "undo"
		}
		if n.StepsDown == 1 {
			rWord = "redo"
		}
		return fmt.Sprintf("%d %s + %d %s across branch", n.StepsUp, uWord, n.StepsDown, rWord)
	}
}

// UndoTreeSnapshot is an immutable snapshot of the persistent branching undo/redo tree.
type UndoTreeSnapshot struct {
	CurrentID         string     `json:"currentId"`
	RootActiveChildID string     `json:"rootActiveChildId,omitempty"`
	Nodes             []UndoNode `json:"nodes"`
	BranchCount       int        `json:"branchCount"`
	ForkCount         int        `json:"forkCount"`
	Depth             int        `json:"depth"` // steps from root to CurrentID
}

// UndoAncestors returns the chain of ancestor node IDs starting at id up toward root "".
func UndoAncestors(parentOf map[string]string, id string) []string {
	var chain []string
	seen := map[string]bool{}
	for id != "" && !seen[id] {
		parent, ok := parentOf[id]
		if !ok {
			break
		}
		seen[id], chain, id = true, append(chain, id), parent
	}
	return chain
}

// UndoPath computes the undo steps up to LCA and redo steps down from LCA between fromID and toID.
func UndoPath(parentOf map[string]string, fromID, toID string) (up, down []string) {
	fromChain, toChain := UndoAncestors(parentOf, fromID), UndoAncestors(parentOf, toID)
	toSet := make(map[string]int, len(toChain))
	for i, id := range toChain {
		toSet[id] = i
	}
	lcaIdxTo := len(toChain)
	for _, id := range fromChain {
		if idx, ok := toSet[id]; ok {
			lcaIdxTo = idx
			break
		}
		up = append(up, id)
	}
	for i := lcaIdxTo - 1; i >= 0; i-- {
		down = append(down, toChain[i])
	}
	return up, down
}

// FinalizeUndoTree enriches a slice of raw undo nodes with children lists, active-path flags,
// LCA distances from curID, branch/fork counts, and current depth.
func FinalizeUndoTree(curID, rootActive string, nodes []UndoNode) UndoTreeSnapshot {
	if len(nodes) == 0 {
		return UndoTreeSnapshot{}
	}
	parentOf := make(map[string]string, len(nodes))
	activeChildOf := make(map[string]string, len(nodes))
	for _, n := range nodes {
		parentOf[n.ID] = n.ParentID
		activeChildOf[n.ID] = n.ActiveChildID
	}
	children := map[string][]string{}
	for i := range nodes {
		if nodes[i].ParentID != "" {
			if _, ok := parentOf[nodes[i].ParentID]; !ok {
				nodes[i].ParentID = ""
				parentOf[nodes[i].ID] = ""
			}
		}
		children[nodes[i].ParentID] = append(children[nodes[i].ParentID], nodes[i].ID)
	}
	if curID != "" {
		if _, ok := parentOf[curID]; !ok {
			curID = ""
		}
	}
	activePath := map[string]bool{}
	for _, id := range UndoAncestors(parentOf, curID) {
		activePath[id] = true
	}
	for walk, seen := curID, map[string]bool{}; ; {
		kids := children[walk]
		if len(kids) == 0 {
			break
		}
		next := rootActive
		if walk != "" {
			next = activeChildOf[walk]
		}
		if next == "" || !slices.Contains(kids, next) {
			next = kids[len(kids)-1]
		}
		if seen[next] {
			break
		}
		seen[next], activePath[next], walk = true, true, next
	}
	branches, forks := 0, 0
	if len(children[""]) > 1 {
		forks++
	}
	for i := range nodes {
		kids := children[nodes[i].ID]
		if len(kids) == 0 {
			branches++
		}
		if len(kids) > 1 {
			forks++
		}
		up, down := UndoPath(parentOf, curID, nodes[i].ID)
		nodes[i].Children = kids
		nodes[i].OnActivePath = activePath[nodes[i].ID]
		nodes[i].StepsUp = len(up)
		nodes[i].StepsDown = len(down)
	}
	return UndoTreeSnapshot{
		CurrentID:         curID,
		RootActiveChildID: rootActive,
		Nodes:             nodes,
		BranchCount:       branches,
		ForkCount:         forks,
		Depth:             len(UndoAncestors(parentOf, curID)),
	}
}
