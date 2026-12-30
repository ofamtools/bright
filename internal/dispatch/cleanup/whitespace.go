package cleanup

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
)

// WhitespaceOutcome is the structured result returned by task/checklist whitespace cleanup.
type WhitespaceOutcome struct {
	ArchivedCount int      `json:"archivedCount"`
	ArchivedIDs   []string `json:"archivedIds,omitempty"`
	GroupsScanned int      `json:"groupsScanned"`
	RemoveAll     bool     `json:"removeAll,omitempty"`
	ScopeID       string   `json:"scopeId,omitempty"`
}

// ConsolidateTaskWhitespace collapses redundant childless blank spacer rows in task sibling
// groups and archives them atomically so a single undo restores them.
func ConsolidateTaskWhitespace(ctx context.Context, st *store.Store, args map[string]any) (string, WhitespaceOutcome, error) {
	parentFilter := strArg(args, "parentId")
	removeAll := boolArg(args, "removeAll", false)

	all, err := st.List(ctx, domain.Query{Kind: "task", Limit: 5000})
	if err != nil {
		return "", WhitespaceOutcome{}, err
	}
	active := make([]domain.Record, 0, len(all))
	byID := make(map[string]domain.Record, len(all))
	for _, t := range all {
		if !t.BoolProp("archived") {
			active = append(active, t)
			byID[t.ID] = t
		}
	}

	hasChildren := map[string]bool{}
	groups := map[string][]domain.Record{}
	var groupOrder []string
	for _, t := range active {
		pid := strings.TrimSpace(t.StringProp("parentId"))
		if pid == t.ID {
			pid = ""
		}
		if pid != "" {
			if _, ok := byID[pid]; ok {
				hasChildren[pid] = true
			} else if parentFilter == "" {
				pid = ""
			}
		}
		if parentFilter != "" && pid != parentFilter {
			continue
		}
		if _, seen := groups[pid]; !seen {
			groupOrder = append(groupOrder, pid)
		}
		groups[pid] = append(groups[pid], t)
	}
	slices.Sort(groupOrder)
	doneBottom := workers.SettingBool(ctx, st, "ui.tasks_done_bottom", true)
	unfinished := unfinishedTrees(active, byID)
	tree := domain.BuildTaskTree(active, st.TaskOrderRanks(ctx))

	var toArchive []domain.Ref
	for _, pid := range groupOrder {
		sibs := tree.Siblings(pid)
		if len(sibs) == 0 {
			sibs = groups[pid]
			slices.SortStableFunc(sibs, byTaskOrder)
		}
		for _, section := range taskSections(sibs, pid == "" && doneBottom, unfinished) {
			for _, r := range selectRedundantSpacers(section, isBlankSpacer, hasChildren, removeAll) {
				toArchive = append(toArchive, r.Ref())
			}
		}
	}
	return archiveSpacers(ctx, st, "task", toArchive, WhitespaceOutcome{GroupsScanned: len(groupOrder), RemoveAll: removeAll, ScopeID: parentFilter})
}

// ConsolidateChecklistWhitespace collapses redundant childless blank rows in checklist sibling
// groups and archives them atomically so a single undo restores them.
func ConsolidateChecklistWhitespace(ctx context.Context, st *store.Store, args map[string]any) (string, WhitespaceOutcome, error) {
	checklistID := strArg(args, "checklistId")
	removeAll := boolArg(args, "removeAll", false)

	all, err := st.List(ctx, domain.Query{Kind: "checklist_item", Limit: 5000})
	if err != nil {
		return "", WhitespaceOutcome{}, err
	}
	active := make([]domain.Record, 0, len(all))
	byID := make(map[string]domain.Record, len(all))
	for _, it := range all {
		if it.BoolProp("archived") {
			continue
		}
		cid := strings.TrimSpace(it.StringProp("checklistId"))
		if checklistID != "" && cid != checklistID {
			continue
		}
		active = append(active, it)
		byID[it.ID] = it
	}

	type groupKey struct {
		checklistID string
		parentID    string
	}
	hasChildren := map[string]bool{}
	groups := map[groupKey][]domain.Record{}
	var groupOrder []groupKey
	for _, it := range active {
		cid := strings.TrimSpace(it.StringProp("checklistId"))
		pid := strings.TrimSpace(it.StringProp("parentId"))
		if pid == it.ID {
			pid = ""
		}
		if pid != "" {
			if _, ok := byID[pid]; ok {
				hasChildren[pid] = true
			} else {
				pid = ""
			}
		}
		key := groupKey{checklistID: cid, parentID: pid}
		if _, seen := groups[key]; !seen {
			groupOrder = append(groupOrder, key)
		}
		groups[key] = append(groups[key], it)
	}
	slices.SortFunc(groupOrder, func(a, b groupKey) int {
		return cmp.Or(cmp.Compare(a.checklistID, b.checklistID), cmp.Compare(a.parentID, b.parentID))
	})

	var toArchive []domain.Ref
	for _, key := range groupOrder {
		sibs := groups[key]
		slices.SortStableFunc(sibs, byRecordOrder)
		for _, r := range selectRedundantSpacers(sibs, isBlankSpacer, hasChildren, removeAll) {
			toArchive = append(toArchive, r.Ref())
		}
	}
	return archiveSpacers(ctx, st, "checklist", toArchive, WhitespaceOutcome{GroupsScanned: len(groupOrder), RemoveAll: removeAll, ScopeID: checklistID})
}

// archiveSpacers archives the rows in one step, so that one undo brings them back, and completes out.
func archiveSpacers(ctx context.Context, st *store.Store, noun string, refs []domain.Ref, out WhitespaceOutcome) (string, WhitespaceOutcome, error) {
	if len(refs) == 0 {
		return fmt.Sprintf("No redundant blank %s rows to clean up", noun), out, nil
	}
	archived, err := st.ArchiveBatch(ctx, refs)
	if err != nil {
		return "", WhitespaceOutcome{}, err
	}
	out.ArchivedCount = len(archived)
	for _, r := range archived {
		out.ArchivedIDs = append(out.ArchivedIDs, r.ID)
	}
	return fmt.Sprintf("Cleaned up %d blank %s %s — u to undo", len(archived), noun, pluralWord(len(archived), "row", "rows")), out, nil
}

func isBlankSpacer(r domain.Record) bool {
	return r.BoolProp("spacer") || (strings.TrimSpace(r.StringProp("title")) == "" && strings.TrimSpace(r.StringProp("body")) == "")
}

// unfinishedTrees says of each task whether it, or something below it, is not done. Blank spacers do not count.
func unfinishedTrees(tasks []domain.Record, byID map[string]domain.Record) map[string]bool {
	unfinished := make(map[string]bool, len(tasks))
	for _, t := range tasks {
		if isTaskDone(t) || isBlankSpacer(t) {
			continue
		}
		for up, ok := t, true; ok && !unfinished[up.ID]; up, ok = byID[strings.TrimSpace(up.StringProp("parentId"))] {
			unfinished[up.ID] = true
		}
	}
	return unfinished
}

// taskSections splits siblings the way the Tasks page shows them: with split, the trees that are done
// with everything below them stand in a section of their own under the Done divider.
func taskSections(ordered []domain.Record, split bool, unfinished map[string]bool) [][]domain.Record {
	if !split {
		return [][]domain.Record{ordered}
	}
	var active, done []domain.Record
	for _, t := range ordered {
		if isTaskDone(t) && !unfinished[t.ID] {
			done = append(done, t)
		} else {
			active = append(active, t)
		}
	}
	return [][]domain.Record{active, done}
}

func isTaskDone(t domain.Record) bool {
	return strings.EqualFold(strings.TrimSpace(t.StringProp("status")), "done")
}

// byTaskOrder is the canonical sibling order when no container rank overrides it:
// CreatedAt ascending, then ID ascending (no persisted `order` prop on tasks).
func byTaskOrder(a, b domain.Record) int {
	if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

func byRecordOrder(a, b domain.Record) int {
	return cmp.Or(cmp.Compare(a.IntProp("order"), b.IntProp("order")), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
}

func selectRedundantSpacers(ordered []domain.Record, isBlank func(domain.Record) bool, hasChildren map[string]bool, removeAll bool) []domain.Record {
	removable := func(r domain.Record) bool {
		return isBlank(r) && !hasChildren[r.ID]
	}
	var out []domain.Record
	if removeAll {
		for _, r := range ordered {
			if removable(r) {
				out = append(out, r)
			}
		}
		return out
	}

	firstContent := -1
	lastContent := -1
	for i, r := range ordered {
		if !removable(r) {
			if firstContent < 0 {
				firstContent = i
			}
			lastContent = i
		}
	}
	if firstContent < 0 {
		return append(out, ordered...)
	}

	for i := 0; i < firstContent; i++ {
		out = append(out, ordered[i])
	}
	prevSpacer := false
	for i := firstContent; i <= lastContent; i++ {
		if removable(ordered[i]) {
			if prevSpacer {
				out = append(out, ordered[i])
			}
			prevSpacer = true
		} else {
			prevSpacer = false
		}
	}
	for i := lastContent + 1; i < len(ordered); i++ {
		out = append(out, ordered[i])
	}
	return out
}
