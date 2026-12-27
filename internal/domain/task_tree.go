package domain

import "strings"

// ScopeIncludesSubtasksSetting controls whether subtasks of a task matching an
// active scope automatically inherit membership in that scope (mirroring Today).
const ScopeIncludesSubtasksSetting = "ui.scope_includes_subtasks"

// TaskSubtreePostOrder returns the active subtree rooted at rootID in cycle-safe
// bottom-up post-order (deepest subtasks first, rootID last). It follows both
// `parentId` properties and any optional extraChildren edges (e.g. `child_of`).
// Returns nil if rootID is not present in tasks.
func TaskSubtreePostOrder(tasks []Record, rootID string, extraChildren map[string][]string) []Record {
	rootID = strings.TrimSpace(rootID)
	if rootID == "" || len(tasks) == 0 {
		return nil
	}
	byID := make(map[string]Record, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}
	if _, ok := byID[rootID]; !ok {
		return nil
	}

	children := make(map[string][]string, len(tasks))
	seenEdge := make(map[string]map[string]bool)
	addChild := func(pid, cid string) {
		if pid == "" || cid == "" || pid == cid {
			return
		}
		if _, ok := byID[pid]; !ok {
			return
		}
		if _, ok := byID[cid]; !ok {
			return
		}
		if seenEdge[pid] == nil {
			seenEdge[pid] = map[string]bool{}
		}
		if !seenEdge[pid][cid] {
			seenEdge[pid][cid] = true
			children[pid] = append(children[pid], cid)
		}
	}
	for _, t := range tasks {
		if pid := strings.TrimSpace(t.StringProp("parentId")); pid != "" {
			addChild(pid, t.ID)
		}
	}
	for pid, kids := range extraChildren {
		for _, cid := range kids {
			addChild(strings.TrimSpace(pid), strings.TrimSpace(cid))
		}
	}

	visited := map[string]bool{}
	var out []Record
	var walk func(id string)
	walk = func(id string) {
		if visited[id] {
			return
		}
		visited[id] = true
		for _, cid := range children[id] {
			walk(cid)
		}
		if rec, ok := byID[id]; ok {
			out = append(out, rec)
		}
	}
	walk(rootID)
	return out
}

// TaskDescendantSet returns the set of all recursive descendant task IDs under
// rootID (excluding rootID itself). Cycle-safe.
func TaskDescendantSet(tasks []Record, rootID string) map[string]bool {
	post := TaskSubtreePostOrder(tasks, rootID, nil)
	out := make(map[string]bool, max(0, len(post)-1))
	for _, t := range post {
		if t.ID != rootID {
			out[t.ID] = true
		}
	}
	return out
}
