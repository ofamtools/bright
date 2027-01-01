package workqueue

import (
	"cmp"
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
// checklists and checklist items into q.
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

// QueueSourceKinds returns the record kinds scanned by q (defaults to checklist and checklist_item).
func QueueSourceKinds(q domain.Record) []string {
	raw := domain.Strings(q.Props["sourceKinds"])
	if len(raw) == 0 {
		return []string{"checklist", "checklist_item"}
	}
	var out []string
	for _, k := range raw {
		k = strings.ToLower(strings.TrimSpace(k))
		if k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return []string{"checklist", "checklist_item"}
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
				// Only block the whole checklist when the queue entry itself tracks the checklist.
				sr := strings.TrimSpace(e.StringProp("sourceRef"))
				if sr == "" || strings.HasPrefix(sr, "checklist:") {
					activeRefs[(domain.Ref{Kind: "checklist", ID: cid}).String()] = true
				}
			}
		}
	}

	// Build set of tasks already owned by a live non-shell agent pane.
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
	statesByList := make(map[string][]domain.ListState, len(allChecklists))
	for _, cl := range allChecklists {
		if cl.BoolProp("archived") {
			continue
		}
		statesByList[cl.ID] = domain.ChecklistStates(cl, true)
	}
	ranks := domain.TaskOrderRanks(allChecklists)

	needChecklistItems := slices.Contains(sourceKinds, "checklist") || slices.Contains(sourceKinds, "checklist_item")
	var itemTree domain.TaskTreeIndex
	if needChecklistItems {
		allItemsRaw, err := st.List(ctx, domain.Query{Kind: "checklist_item", Limit: 5000})
		if err != nil {
			return nil, err
		}
		activeItems := make([]domain.Record, 0, len(allItemsRaw))
		for _, it := range allItemsRaw {
			if !it.BoolProp("archived") && !isMigratedChecklistItem(it) {
				activeItems = append(activeItems, it)
			}
		}
		itemTree = domain.BuildTaskTree(activeItems, ranks)
	}

	hasChecklistItem := slices.Contains(sourceKinds, "checklist_item")
	needTasks := slices.Contains(sourceKinds, "task") || slices.Contains(sourceKinds, "checklist") || hasChecklistItem
	var taskTree domain.TaskTreeIndex
	if needTasks {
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
		taskTree = domain.BuildTaskTree(activeTasks, ranks)
	}

	isChecklistItemOpen := func(it domain.Record) bool {
		if isBlankItem(it) {
			return false
		}
		states := statesByList[strings.TrimSpace(it.StringProp("checklistId"))]
		if len(states) == 0 {
			states = domain.DefaultTaskStates()
		}
		return !domain.IsTerminalState(states, itemStateName(it))
	}

	isTaskOpen := func(tk domain.Record) bool {
		if isBlankItem(tk) {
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
			if activeRefs[refStr] || recordHasLiveAgent(ctx, st, cl.Ref(), livePanes) {
				continue
			}
			if checklistHasOpenItem(cl, itemTree.Records(), taskTree.Records(), statesByList[cl.ID]) {
				candidates = append(candidates, cl)
				matchedChecklists[cl.ID] = true
			}
		}
		// Avoid double-pulling individual items whose parent checklist was already queued here.
		for cid := range matchedChecklists {
			activeRefs["checklist:"+cid] = true
		}
	}

	// 2. Checklist items tagged with matchTags (skip sub-items whose ancestor also matched).
	// Covers both unmigrated checklist_item records and unified checklist items stored as tasks
	// belonging to an explicit custom checklist (excluding standalone/default-list tasks).
	if hasChecklistItem {
		matchedItemIDs := map[string]bool{}
		for _, it := range itemTree.Records() {
			if RecordMatchesTags(it, wantTags) {
				matchedItemIDs[it.ID] = true
			}
		}
		for _, it := range itemTree.Records() {
			if !matchedItemIDs[it.ID] || !isChecklistItemOpen(it) {
				continue
			}
			if activeRefs[it.Ref().String()] || recordHasLiveAgent(ctx, st, it.Ref(), livePanes) {
				continue
			}
			if cid := strings.TrimSpace(it.StringProp("checklistId")); cid != "" && activeRefs["checklist:"+cid] {
				continue
			}
			if hasMatchedTreeAncestor(itemTree, it.ID, matchedItemIDs) {
				continue
			}
			candidates = append(candidates, it)
		}
		matchedChecklistTasks := map[string]bool{}
		for _, tk := range taskTree.Records() {
			if isCustomChecklistTask(tk) && RecordMatchesTags(tk, wantTags) {
				matchedChecklistTasks[tk.ID] = true
			}
		}
		for _, tk := range taskTree.Records() {
			if !matchedChecklistTasks[tk.ID] || !isTaskOpen(tk) {
				continue
			}
			if activeRefs[tk.Ref().String()] || busyTasks[tk.ID] || recordHasLiveAgent(ctx, st, tk.Ref(), livePanes) {
				continue
			}
			if activeRefs["checklist:"+strings.TrimSpace(tk.StringProp("checklistId"))] {
				continue
			}
			if hasMatchedTreeAncestor(taskTree, tk.ID, matchedChecklistTasks) {
				continue
			}
			candidates = append(candidates, tk)
		}
	}

	// 3. Standalone/default-list tasks tagged with matchTags (only when explicitly enabled in sourceKinds).
	if slices.Contains(sourceKinds, "task") {
		matchedTaskIDs := map[string]bool{}
		for _, tk := range taskTree.Records() {
			if RecordMatchesTags(tk, wantTags) {
				matchedTaskIDs[tk.ID] = true
			}
		}
		for _, tk := range taskTree.Records() {
			if !matchedTaskIDs[tk.ID] || !isTaskOpen(tk) || (hasChecklistItem && isCustomChecklistTask(tk)) {
				continue
			}
			if activeRefs[tk.Ref().String()] || busyTasks[tk.ID] {
				continue
			}
			if activeRefs["checklist:"+domain.TaskChecklistID(tk)] {
				continue
			}
			if hasMatchedTreeAncestor(taskTree, tk.ID, matchedTaskIDs) {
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

func itemStateName(rec domain.Record) string {
	return cmp.Or(strings.TrimSpace(rec.StringProp("state")), strings.TrimSpace(rec.StringProp("status")))
}

func isBlankItem(t domain.Record) bool {
	return t.BoolProp("spacer") || (strings.TrimSpace(t.StringProp("title")) == "" && strings.TrimSpace(t.StringProp("body")) == "")
}

func isMigratedChecklistItem(rec domain.Record) bool {
	return strings.TrimSpace(rec.StringProp("migratedToTaskId")) != ""
}

func isCustomChecklistTask(rec domain.Record) bool {
	cid := strings.TrimSpace(rec.StringProp("checklistId"))
	return cid != "" && cid != domain.DefaultTasksChecklistID
}

func hasMatchedTreeAncestor(tree domain.TaskTreeIndex, id string, matched map[string]bool) bool {
	for pid := tree.Parent(id); pid != ""; pid = tree.Parent(pid) {
		if matched[pid] {
			return true
		}
	}
	return false
}

func checklistHasOpenItem(cl domain.Record, items, tasks []domain.Record, states []domain.ListState) bool {
	if len(states) == 0 {
		states = domain.DefaultTaskStates()
	}
	for _, it := range items {
		if it.BoolProp("archived") || isMigratedChecklistItem(it) || isBlankItem(it) {
			continue
		}
		if strings.TrimSpace(it.StringProp("checklistId")) == cl.ID {
			if !domain.IsTerminalState(states, itemStateName(it)) {
				return true
			}
		}
	}
	isDefault := cl.ID == domain.DefaultTasksChecklistID || cl.BoolProp("isDefault")
	for _, tk := range tasks {
		if tk.BoolProp("archived") || isBlankItem(tk) {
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

func recordHasLiveAgent(ctx context.Context, st *store.Store, ref domain.Ref, livePanes []mux.PaneInfo) bool {
	if len(livePanes) == 0 || st == nil {
		return false
	}
	alive := make(map[string]bool, len(livePanes))
	for _, p := range livePanes {
		if p.Alive && !strings.EqualFold(p.Harness, "shell") {
			alive[p.ID] = true
		}
	}
	rels, err := st.Related(ctx, ref, "works_on")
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

// SourceItemStillOpen reports whether a previously pulled checklist, checklist_item, or task still has open work.
func SourceItemStillOpen(ctx context.Context, st *store.Store, ref domain.Ref) bool {
	if st == nil || ref.IsZero() {
		return false
	}
	rec, err := st.Get(ctx, ref)
	if err != nil || rec.BoolProp("archived") {
		return false
	}
	switch ref.Kind {
	case "checklist_item":
		if tid := strings.TrimSpace(rec.StringProp("migratedToTaskId")); tid != "" {
			return SourceItemStillOpen(ctx, st, domain.Ref{Kind: "task", ID: tid})
		}
		cid := strings.TrimSpace(rec.StringProp("checklistId"))
		states := domain.DefaultTaskStates()
		var cl domain.Record
		if cid != "" {
			if fetched, cerr := st.Get(ctx, domain.Ref{Kind: "checklist", ID: cid}); cerr == nil {
				cl = fetched
				states = domain.ChecklistStates(cl, true)
			}
		}
		if !domain.IsTerminalState(states, itemStateName(rec)) {
			return true
		}
		subtree := checklistItemSubtree(ctx, st, rec, cl)
		for _, sub := range subtree[1:] {
			if !sub.BoolProp("archived") && !isMigratedChecklistItem(sub) && !isBlankItem(sub) && !domain.IsTerminalState(states, itemStateName(sub)) {
				return true
			}
		}
		return false
	case "checklist":
		items, _ := st.List(ctx, domain.Query{Kind: "checklist_item", Limit: 5000})
		tasks, _ := st.List(ctx, domain.Query{Kind: "task", Limit: 5000})
		return checklistHasOpenItem(rec, items, tasks, domain.ChecklistStates(rec, true))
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
			if !sub.BoolProp("archived") && !isBlankItem(sub) && !domain.IsTerminalState(states, sub.StringProp("status")) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func checklistItemSubtree(ctx context.Context, st *store.Store, root, cl domain.Record) []domain.Record {
	if st == nil {
		return []domain.Record{root}
	}
	cid := strings.TrimSpace(root.StringProp("checklistId"))
	q := domain.Query{Kind: "checklist_item", Limit: 5000}
	if cid != "" {
		q.Filters = map[string]string{"checklistId": cid}
	}
	all, err := st.List(ctx, q)
	if err != nil || len(all) == 0 {
		return []domain.Record{root}
	}
	active := make([]domain.Record, 0, len(all))
	for _, it := range all {
		if !it.BoolProp("archived") && !isMigratedChecklistItem(it) {
			active = append(active, it)
		}
	}
	var ranks map[string]int
	if cl.ID != "" {
		ranks = domain.TaskOrderRanks([]domain.Record{cl})
	}
	tree := domain.BuildTaskTree(active, ranks)
	if sub := tree.Subtree(root.ID); len(sub) > 0 {
		return sub
	}
	return []domain.Record{root}
}
