package cleanup

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/store"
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

	var toArchive []domain.Ref
	for _, pid := range groupOrder {
		sibs := groups[pid]
		slices.SortStableFunc(sibs, byRecordOrder)
		for _, r := range selectRedundantSpacers(sibs, isBlankSpacer, hasChildren, removeAll) {
			toArchive = append(toArchive, r.Ref())
		}
	}
	if len(toArchive) == 0 {
		return "No redundant blank task rows to clean up", WhitespaceOutcome{
			GroupsScanned: len(groupOrder),
			RemoveAll:     removeAll,
			ScopeID:       parentFilter,
		}, nil
	}

	archived, err := st.ArchiveBatch(ctx, toArchive)
	if err != nil {
		return "", WhitespaceOutcome{}, err
	}
	ids := make([]string, len(archived))
	for i, r := range archived {
		ids[i] = r.ID
	}
	return fmt.Sprintf("Cleaned up %d blank task %s — u to undo", len(archived), pluralWord(len(archived), "row", "rows")),
		WhitespaceOutcome{
			ArchivedCount: len(archived),
			ArchivedIDs:   ids,
			GroupsScanned: len(groupOrder),
			RemoveAll:     removeAll,
			ScopeID:       parentFilter,
		}, nil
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
	if len(toArchive) == 0 {
		return "No redundant blank checklist rows to clean up", WhitespaceOutcome{
			GroupsScanned: len(groupOrder),
			RemoveAll:     removeAll,
			ScopeID:       checklistID,
		}, nil
	}

	archived, err := st.ArchiveBatch(ctx, toArchive)
	if err != nil {
		return "", WhitespaceOutcome{}, err
	}
	ids := make([]string, len(archived))
	for i, r := range archived {
		ids[i] = r.ID
	}
	return fmt.Sprintf("Cleaned up %d blank checklist %s — u to undo", len(archived), pluralWord(len(archived), "row", "rows")),
		WhitespaceOutcome{
			ArchivedCount: len(archived),
			ArchivedIDs:   ids,
			GroupsScanned: len(groupOrder),
			RemoveAll:     removeAll,
			ScopeID:       checklistID,
		}, nil
}

func isBlankSpacer(r domain.Record) bool {
	return r.BoolProp("spacer") || (strings.TrimSpace(r.StringProp("title")) == "" && strings.TrimSpace(r.StringProp("body")) == "")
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
