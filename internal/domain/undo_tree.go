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
	Origin        string        `json:"origin,omitempty"`
	OriginDetail  string        `json:"originDetail,omitempty"`
	Changes       []FieldChange `json:"changes,omitempty"`
	CreatedAt     time.Time     `json:"createdAt"`
	OnActivePath  bool          `json:"onActivePath"`
	StepsUp       int           `json:"stepsUp"`
	StepsDown     int           `json:"stepsDown"`
}

// IsUserTriggered reports whether this undo node came from a user-triggered action.
func (n UndoNode) IsUserTriggered() bool {
	return IsUserMutationOrigin(n.Origin)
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
	Total             int        `json:"total"` // nodes of the whole tree; Nodes may be only the newest of them
	BranchCount       int        `json:"branchCount"`
	ForkCount         int        `json:"forkCount"`
	Depth             int        `json:"depth"` // steps from root to CurrentID
	Loading           bool       `json:"loading,omitempty"`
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

// UndoLinks is the shape of an undo tree while changes are added to it and taken back: what each
// change follows, which one a redo does next, and where you are. The root is "".
type UndoLinks struct {
	parent, next map[string]string
	at           string
}

// NewUndoLinks is a tree without changes, with you at the change at.
func NewUndoLinks(at string) *UndoLinks {
	return &UndoLinks{parent: map[string]string{}, next: map[string]string{}, at: at}
}

// Put sets what is known about a change. Of the root only next is used.
func (l *UndoLinks) Put(id, parent, next string) {
	if id != "" {
		l.parent[id] = parent
	}
	l.next[id] = next
}

func (l *UndoLinks) At() string              { return l.at }
func (l *UndoLinks) Parent(id string) string { return l.parent[id] }
func (l *UndoLinks) Next(id string) string   { return l.next[id] }

// Add puts a new change after the one where you are, and goes to it.
func (l *UndoLinks) Add(id string) {
	l.parent[id], l.next[l.at], l.at = l.at, id, id
}

// Redone goes to a change that was done again.
func (l *UndoLinks) Redone(id string) {
	if parent, ok := l.parent[id]; ok {
		l.next[parent], l.at = id, id
	}
}

// TakeBack takes a change off the way from the root to where you are, and gives the changes
// whose links are different now. The last change is stepped back over. An earlier one becomes
// a branch of its own, and what came after it follows the change before it.
func (l *UndoLinks) TakeBack(id string) []string {
	parent, ok := l.parent[id]
	if !ok {
		return nil
	}
	if l.at == id {
		l.next[parent], l.at = id, parent
		return []string{parent}
	}
	for _, after := range UndoAncestors(l.parent, l.at) {
		if l.parent[after] == id {
			l.parent[after], l.next[parent], l.next[id] = parent, after, ""
			return []string{after, parent, id}
		}
	}
	return nil // it was off the way already
}

// Window is the tree with only its newest limit nodes, and always the one where you are. What
// the nodes say about the tree (children, distances, counts) stays that of the whole tree.
func (t UndoTreeSnapshot) Window(limit int) UndoTreeSnapshot {
	cut := len(t.Nodes) - limit
	if limit <= 0 || cut <= 0 {
		return t
	}
	isCurrent := func(n UndoNode) bool { return n.ID == t.CurrentID }
	if at := slices.IndexFunc(t.Nodes, isCurrent); at >= 0 && at < cut {
		t.Nodes = append([]UndoNode{t.Nodes[at]}, t.Nodes[cut+1:]...)
	} else {
		t.Nodes = slices.Clone(t.Nodes[cut:])
	}
	return t
}

// undoDistances gives the undo and redo steps from curID to any node, walking each link once.
func undoDistances(parentOf map[string]string, curID string) func(id string) (up, down int) {
	type steps struct{ up, down int }
	chain := UndoAncestors(parentOf, curID)
	root := steps{up: len(chain)}
	known := map[string]steps{"": root}
	for i, id := range chain {
		known[id] = steps{up: i}
	}
	return func(id string) (int, int) {
		var way []string
		for at := id; ; at = parentOf[at] {
			if _, ok := known[at]; ok {
				break
			}
			known[at], way = root, append(way, at) // known already, so that a loop ends
		}
		for _, at := range slices.Backward(way) {
			before := known[parentOf[at]]
			known[at] = steps{up: before.up, down: before.down + 1}
		}
		return known[id].up, known[id].down
	}
}

// UndoWalked says how a walk through the tree went.
func UndoWalked(up, down int) string {
	switch {
	case down == 0:
		return fmt.Sprintf("walked back %d undo step(s)", up)
	case up == 0:
		return fmt.Sprintf("walked forward %d redo step(s)", down)
	default:
		return fmt.Sprintf("switched branch (%d undo, %d redo)", up, down)
	}
}

// FinalizeUndoTree enriches a slice of raw undo nodes with children lists, active-path flags,
// LCA distances from curID, branch/fork counts, and current depth. Give it the whole tree, and
// take the Window of what it returns.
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
	branches, forks, distance := 0, 0, undoDistances(parentOf, curID)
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
		nodes[i].Children = kids
		nodes[i].OnActivePath = activePath[nodes[i].ID]
		nodes[i].StepsUp, nodes[i].StepsDown = distance(nodes[i].ID)
	}
	return UndoTreeSnapshot{
		CurrentID:         curID,
		RootActiveChildID: rootActive,
		Nodes:             nodes,
		Total:             len(nodes),
		BranchCount:       branches,
		ForkCount:         forks,
		Depth:             len(UndoAncestors(parentOf, curID)),
	}
}
