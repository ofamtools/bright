package release

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

const (
	// SettingAutoCleanupMergedRepairPanes controls whether finished repair/rebase panes
	// linked to a shipped branch are automatically stopped and archived on release Done.
	SettingAutoCleanupMergedRepairPanes = "coordination.auto_cleanup_merged_repair_panes"
)

// HandedIn moves a planned or running lane to "review" when its branch is handed into a queue.
func (b *Book) HandedIn(ctx context.Context, laneID string) {
	if b == nil || b.store == nil {
		return
	}
	laneID = strings.TrimSpace(laneID)
	if laneID == "" {
		return
	}
	lane, err := b.store.Get(ctx, domain.Ref{Kind: "lane", ID: laneID})
	if err != nil || lane.BoolProp("archived") {
		return
	}
	switch domain.LaneStatus(lane) {
	case "", "planned", "running":
		_, _ = b.store.Patch(ctx, lane.Ref(), map[string]any{"laneStatus": "review"})
	}
}

func (b *Book) finishShippedParts(ctx context.Context, rel domain.Record, parts []domain.Record) error {
	if b == nil || b.store == nil || len(parts) == 0 {
		return nil
	}
	tag := cmp.Or(strings.TrimSpace(rel.StringProp("tag")), strings.TrimSpace(rel.StringProp("version")))
	return b.finishShippedRecords(ctx, tag, strings.TrimSpace(rel.StringProp("repairOf")), parts, time.Now())
}

func (b *Book) finishShippedEntries(ctx context.Context, tag string, entries []domain.Record) error {
	if b == nil || b.store == nil || len(entries) == 0 {
		return nil
	}
	return b.finishShippedRecords(ctx, strings.TrimSpace(tag), "", entries, time.Now())
}

func (b *Book) finishShippedRecords(ctx context.Context, tag, relRepairOf string, records []domain.Record, at time.Time) error {
	if b == nil || b.store == nil || len(records) == 0 {
		return nil
	}
	if at.IsZero() {
		at = time.Now()
	}
	laneIDs := map[string]bool{}
	shippedBranches := map[string]bool{}
	shippedRepairPaneIDs := map[string]bool{}
	shippedRepairLaneIDs := map[string]bool{}
	shippedRepairTags := map[string]bool{}
	if relRepairOf != "" {
		shippedRepairTags[relRepairOf] = true
	}

	addLane := func(id string) {
		if id = strings.TrimSpace(id); id != "" {
			laneIDs[id] = true
		}
	}
	addBranch := func(branch string) {
		if branch = strings.TrimSpace(branch); branch != "" {
			shippedBranches[branch] = true
			if rest, ok := strings.CutPrefix(branch, "repair/"); ok && rest != "" {
				shippedRepairTags[rest] = true
			}
		}
	}

	for _, rec := range records {
		addLane(rec.StringProp("laneId"))
		addBranch(rec.StringProp("branch"))
		if rid := strings.TrimSpace(rec.StringProp("repairLaneId")); rid != "" {
			addLane(rid)
			shippedRepairLaneIDs[rid] = true
		}
		if rpid := strings.TrimSpace(rec.StringProp("repairPaneId")); rpid != "" {
			shippedRepairPaneIDs[rpid] = true
		}
		if rof := strings.TrimSpace(rec.StringProp("repairOf")); rof != "" {
			shippedRepairTags[rof] = true
		}
		if entryID := strings.TrimSpace(rec.StringProp("entryId")); entryID != "" && rec.Kind != "queue_entry" {
			if e, err := b.store.Get(ctx, domain.Ref{Kind: "queue_entry", ID: entryID}); err == nil {
				addLane(e.StringProp("laneId"))
				addBranch(e.StringProp("branch"))
				if rid := strings.TrimSpace(e.StringProp("repairLaneId")); rid != "" {
					addLane(rid)
					shippedRepairLaneIDs[rid] = true
				}
				if rpid := strings.TrimSpace(e.StringProp("repairPaneId")); rpid != "" {
					shippedRepairPaneIDs[rpid] = true
				}
				if rof := strings.TrimSpace(e.StringProp("repairOf")); rof != "" {
					shippedRepairTags[rof] = true
				}
			}
		}
	}
	if tag != "" && len(shippedRepairTags) > 0 {
		// Only add tag when a repair branch shipped; ordinary releases do not archive unrelated repair panes.
		shippedRepairTags[tag] = true
	}

	var failed []error
	// 1. Mark every linked lane as done.
	for id := range laneIDs {
		lane, err := b.store.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				failed = append(failed, err)
			}
			continue
		}
		if lane.BoolProp("archived") {
			continue
		}
		st := domain.LaneStatus(lane)
		if st == "done" || st == "cancelled" {
			continue
		}
		if _, perr := b.store.Patch(ctx, lane.Ref(), map[string]any{"laneStatus": "done"}); perr != nil {
			failed = append(failed, perr)
		}
	}

	// 2. Archive finished repair/rebase panes linked to the shipped branch/entry when enabled.
	if !b.store.SettingBool(ctx, SettingAutoCleanupMergedRepairPanes, true) {
		return errors.Join(failed...)
	}
	if len(shippedBranches) == 0 && len(shippedRepairPaneIDs) == 0 && len(shippedRepairLaneIDs) == 0 && len(shippedRepairTags) == 0 {
		return errors.Join(failed...)
	}
	panes, err := b.store.List(ctx, domain.Query{Kind: "pane"})
	if err != nil {
		return errors.Join(append(failed, err)...)
	}
	wtBranch := map[string]string{}
	if wts, werr := b.store.List(ctx, domain.Query{Kind: "worktree", IncludeArchived: true}); werr == nil {
		for _, wt := range wts {
			if br := strings.TrimSpace(wt.StringProp("branch")); br != "" {
				wtBranch[wt.ID] = br
			}
		}
	}
	closer := b.paneCloser()
	archivedAt := at.UTC().Format(time.RFC3339)
	for _, pane := range panes {
		if pane.BoolProp("archived") {
			continue
		}
		paneBranch := cmp.Or(strings.TrimSpace(pane.StringProp("branch")), wtBranch[strings.TrimSpace(pane.StringProp("worktreeId"))])
		if !isShippedRepairPane(pane, paneBranch, shippedBranches, shippedRepairPaneIDs, shippedRepairLaneIDs, shippedRepairTags) {
			continue
		}
		if closer != nil {
			_ = closer(pane.ID)
		}
		if _, perr := b.store.Patch(ctx, pane.Ref(), map[string]any{
			"archived":   true,
			"archivedAt": archivedAt,
			"runStatus":  "archived",
		}); perr != nil {
			failed = append(failed, perr)
		}
	}
	return errors.Join(failed...)
}

func isShippedRepairPane(
	pane domain.Record,
	paneBranch string,
	shippedBranches, shippedRepairPaneIDs, shippedRepairLaneIDs, shippedRepairTags map[string]bool,
) bool {
	if shippedRepairPaneIDs[pane.ID] {
		return true
	}
	if lid := strings.TrimSpace(pane.StringProp("laneId")); lid != "" && shippedRepairLaneIDs[lid] {
		return true
	}
	title := strings.TrimSpace(pane.Title())
	isRepairTitle := strings.HasPrefix(title, "Repair ") || strings.HasPrefix(title, "Rebase ") || strings.HasPrefix(title, "Resolve dirty ")
	isRepairBranch := strings.HasPrefix(paneBranch, "repair/")

	if paneBranch != "" && shippedBranches[paneBranch] && (isRepairTitle || isRepairBranch) {
		return true
	}
	if strings.HasPrefix(title, "Repair ") && titleReferencesExactTarget(title, shippedBranches, shippedRepairTags) {
		return true
	}
	return false
}

func titleReferencesExactTarget(title string, branches, tags map[string]bool) bool {
	for _, set := range []map[string]bool{branches, tags} {
		for target := range set {
			if target != "" && containsToken(title, target) {
				return true
			}
		}
	}
	return false
}

func containsToken(text, target string) bool {
	isWord := func(b byte) bool {
		return b == '-' || b == '_' || b == '/' || b == '.' ||
			('0' <= b && b <= '9') || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
	}
	for from := 0; ; {
		i := strings.Index(text[from:], target)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(target)
		if (i == 0 || !isWord(text[i-1])) && (end == len(text) || !isWord(text[end])) {
			return true
		}
		from = i + 1
	}
}
