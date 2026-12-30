package workqueue

import (
	"context"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// IsTagWorkQueue reports whether q is a tag-based autonomous work queue.
func IsTagWorkQueue(q domain.Record) bool {
	if strings.EqualFold(strings.TrimSpace(q.StringProp("queueKind")), QueueKindTagWork) {
		return true
	}
	return len(QueueMatchTags(q)) > 0 && q.StringProp("runPipelineId") == ""
}

// QueueMatchTags returns the normalized tags (lowercase, no leading '#') that route
// tasks, checklist items, and checklists into q.
func QueueMatchTags(q domain.Record) []string {
	if q.Props == nil {
		return nil
	}
	raw := domain.Strings(q.Props["matchTags"])
	if len(raw) == 0 {
		if s := strings.TrimSpace(q.StringProp("matchTags")); s != "" {
			raw = strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
		}
	}
	return NormalizeTags(raw)
}

// QueueSourceKinds returns the record kinds scanned by q (defaults to task and checklist).
func QueueSourceKinds(q domain.Record) []string {
	raw := domain.Strings(q.Props["sourceKinds"])
	if len(raw) == 0 {
		return []string{"task", "checklist"}
	}
	var out []string
	for _, k := range raw {
		k = strings.ToLower(strings.TrimSpace(k))
		if k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return []string{"task", "checklist"}
	}
	return out
}

// NormalizeTags normalizes tag names to lowercase without leading '#' markers.
func NormalizeTags(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		t = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "#"))
		if t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// RecordMatchesTags reports whether rec carries any tag in want (normalized).
func RecordMatchesTags(rec domain.Record, want []string) bool {
	if len(want) == 0 {
		return false
	}
	for _, rt := range NormalizeTags(rec.Tags()) {
		if slices.Contains(want, rt) {
			return true
		}
	}
	return false
}

// EligibleItems finds open, non-archived items matching q's matchTags across its
// sourceKinds, excluding items already active in q or already being worked on by a live pane.
func EligibleItems(ctx context.Context, st *store.Store, q domain.Record, livePanes []mux.PaneInfo) ([]domain.Record, error) {
	wantTags := QueueMatchTags(q)
	if len(wantTags) == 0 {
		return nil, nil
	}
	sourceKinds := QueueSourceKinds(q)

	// Build set of sourceRefs already active/waiting in this queue.
	activeRefs := map[string]bool{}
	if entries, err := st.List(ctx, domain.Query{Kind: "queue_entry", Filters: map[string]string{"queueId": q.ID}, Limit: 500}); err == nil {
		for _, e := range entries {
			if e.BoolProp("archived") {
				continue
			}
			state := e.StringProp("state")
			if state == domain.EntryDone || state == domain.EntryClosed || state == domain.EntryGivenBack || state == domain.EntryStopped {
				continue
			}
			if sr := strings.TrimSpace(e.StringProp("sourceRef")); sr != "" {
				activeRefs[sr] = true
			}
			if tid := strings.TrimSpace(e.StringProp("taskId")); tid != "" {
				activeRefs[(domain.Ref{Kind: "task", ID: tid}).String()] = true
			}
			if cid := strings.TrimSpace(e.StringProp("checklistId")); cid != "" {
				activeRefs[(domain.Ref{Kind: "checklist", ID: cid}).String()] = true
			}
		}
	}

	// Build set of tasks/checklists already owned by a live non-shell agent pane.
	busyTasks := map[string]bool{}
	for _, p := range livePanes {
		if !p.Alive || strings.EqualFold(p.Harness, "shell") {
			continue
		}
		if p.TaskID != "" {
			busyTasks[p.TaskID] = true
		}
	}

	allChecklists, _ := st.List(ctx, domain.Query{Kind: "checklist", Limit: 500})
	clByID := make(map[string]domain.Record, len(allChecklists))
	statesByList := make(map[string][]domain.ListState, len(allChecklists))
	for _, cl := range allChecklists {
		if cl.BoolProp("archived") {
			continue
		}
		clByID[cl.ID] = cl
		statesByList[cl.ID] = domain.ChecklistStates(cl, true)
	}
	ranks := domain.TaskOrderRanks(allChecklists)

	allTasksRaw, err := st.List(ctx, domain.Query{Kind: "task", Limit: 5000})
	if err != nil {
		return nil, err
	}
	activeTasks := make([]domain.Record, 0, len(allTasksRaw))
	for _, tk := range allTasksRaw {
		if !tk.BoolProp("archived") {
			activeTasks = append(activeTasks, tk)
		}
	}
	tree := domain.BuildTaskTree(activeTasks, ranks)

	isTaskOpen := func(tk domain.Record) bool {
		if isBlankTask(tk) {
			return false
		}
		states := statesByList[domain.TaskChecklistID(tk)]
		if len(states) == 0 {
			states = domain.DefaultTaskStates()
		}
		return !domain.IsTerminalState(states, tk.StringProp("status"))
	}

	var candidates []domain.Record

	// 1. Checklists tagged with matchTags (only when they have at least 1 open item).
	if slices.Contains(sourceKinds, "checklist") {
		matchedChecklists := map[string]bool{}
		for _, cl := range allChecklists {
			if cl.BoolProp("archived") || !RecordMatchesTags(cl, wantTags) {
				continue
			}
			refStr := cl.Ref().String()
			if activeRefs[refStr] || checklistHasLiveAgent(ctx, st, cl.Ref(), livePanes) {
				continue
			}
			if checklistHasOpenItem(cl, tree.Records(), statesByList[cl.ID]) {
				candidates = append(candidates, cl)
				matchedChecklists[cl.ID] = true
			}
		}
		// Avoid double-pulling individual tasks whose parent checklist was already queued here.
		for cid := range matchedChecklists {
			activeRefs["checklist:"+cid] = true
		}
	}

	// 2. Tasks / checklist items tagged with matchTags (skip subtasks whose ancestor also matched).
	if slices.Contains(sourceKinds, "task") {
		matchedTaskIDs := map[string]bool{}
		for _, tk := range tree.Records() {
			if RecordMatchesTags(tk, wantTags) {
				matchedTaskIDs[tk.ID] = true
			}
		}
		for _, tk := range tree.Records() {
			if !matchedTaskIDs[tk.ID] || !isTaskOpen(tk) {
				continue
			}
			if activeRefs[tk.Ref().String()] || busyTasks[tk.ID] {
				continue
			}
			if activeRefs["checklist:"+domain.TaskChecklistID(tk)] {
				continue
			}
			// Skip if an ancestor is also tagged for this queue (ancestor pulls the whole subtree).
			hasMatchedAncestor := false
			for pid := tree.Parent(tk.ID); pid != ""; pid = tree.Parent(pid) {
				if matchedTaskIDs[pid] {
					hasMatchedAncestor = true
					break
				}
			}
			if hasMatchedAncestor {
				continue
			}
			candidates = append(candidates, tk)
		}
	}

	// Starred/pinned candidates first, preserving canonical tree/creation order within each tier.
	slices.SortStableFunc(candidates, func(a, b domain.Record) int {
		sa := candidatePriority(a)
		sb := candidatePriority(b)
		if sa != sb {
			if sa > sb {
				return -1
			}
			return 1
		}
		return 0
	})
	return candidates, nil
}

func candidatePriority(rec domain.Record) int {
	score := 0
	if rec.BoolProp("pinned") {
		score += 2
	}
	if rec.BoolProp("starred") {
		score += 1
	}
	return score
}

func isBlankTask(t domain.Record) bool {
	return t.BoolProp("spacer") || (strings.TrimSpace(t.StringProp("title")) == "" && strings.TrimSpace(t.StringProp("body")) == "")
}

func checklistHasOpenItem(cl domain.Record, tasks []domain.Record, states []domain.ListState) bool {
	if len(states) == 0 {
		states = domain.DefaultTaskStates()
	}
	isDefault := cl.ID == domain.DefaultTasksChecklistID || cl.BoolProp("isDefault")
	for _, tk := range tasks {
		if tk.BoolProp("archived") || isBlankTask(tk) {
			continue
		}
		cid := strings.TrimSpace(tk.StringProp("checklistId"))
		if cid == cl.ID || (isDefault && cid == "") {
			if !domain.IsTerminalState(states, tk.StringProp("status")) {
				return true
			}
		}
	}
	return false
}

func checklistHasLiveAgent(ctx context.Context, st *store.Store, clRef domain.Ref, livePanes []mux.PaneInfo) bool {
	if len(livePanes) == 0 || st == nil {
		return false
	}
	alive := make(map[string]bool, len(livePanes))
	for _, p := range livePanes {
		if p.Alive && !strings.EqualFold(p.Harness, "shell") {
			alive[p.ID] = true
		}
	}
	rels, err := st.Related(ctx, clRef, "works_on")
	if err != nil {
		return false
	}
	for _, r := range rels {
		if r.From.Kind == "pane" && alive[r.From.ID] {
			return true
		}
	}
	return false
}

// SourceItemStillOpen reports whether a previously pulled task or checklist still has open work.
func SourceItemStillOpen(ctx context.Context, st *store.Store, ref domain.Ref) bool {
	if st == nil || ref.IsZero() {
		return false
	}
	rec, err := st.Get(ctx, ref)
	if err != nil || rec.BoolProp("archived") {
		return false
	}
	switch ref.Kind {
	case "task":
		listID := domain.TaskChecklistID(rec)
		states := domain.DefaultTaskStates()
		if cl, cerr := st.Get(ctx, domain.Ref{Kind: "checklist", ID: listID}); cerr == nil {
			states = domain.ChecklistStates(cl, true)
		}
		if !domain.IsTerminalState(states, rec.StringProp("status")) {
			return true
		}
		tree, err := st.TaskTree(ctx, rec.ID)
		if err != nil {
			return false
		}
		for _, sub := range tree[1:] {
			if !sub.BoolProp("archived") && !isBlankTask(sub) && !domain.IsTerminalState(states, sub.StringProp("status")) {
				return true
			}
		}
		return false
	case "checklist":
		all, err := st.List(ctx, domain.Query{Kind: "task", Limit: 5000})
		if err != nil {
			return false
		}
		return checklistHasOpenItem(rec, all, domain.ChecklistStates(rec, true))
	default:
		return false
	}
}
