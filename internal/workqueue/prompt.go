package workqueue

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/ondone"
	"ofam.dev/mabuchii/internal/store"
)

// WorkDispatchSpec holds the resolved prompt and metadata for dispatching a pulled queue item.
// Methodless DTO for strict encapsulation.
type WorkDispatchSpec struct {
	Title       string
	Prompt      string
	ProjectID   string
	Cwd         string
	TaskID      string
	ChecklistID string
	Subitems    int
}

// BuildWorkPrompt gathers the item, all its sub-items (when includeSubitems is true),
// and related context/project metadata, producing a planning-first autonomous prompt.
func BuildWorkPrompt(ctx context.Context, st *store.Store, q, item domain.Record) WorkDispatchSpec {
	includeSubs := queueBoolProp(q, "includeSubitems", true)
	planFirst := queueBoolProp(q, "planningFirst", true)

	spec := WorkDispatchSpec{
		Title:     fmt.Sprintf("%s · %s", cmp.Or(q.Title(), "Work Queue"), cmp.Or(item.Title(), item.ID)),
		ProjectID: resolveItemProjectID(ctx, st, item),
		Cwd:       strings.TrimSpace(item.StringProp("cwd")),
	}
	var owningChecklist domain.Record
	if item.Kind == "checklist_item" || (item.Kind == "task" && isCustomChecklistTask(item)) {
		if cid := strings.TrimSpace(item.StringProp("checklistId")); cid != "" && st != nil {
			if cl, err := st.Get(ctx, domain.Ref{Kind: "checklist", ID: cid}); err == nil {
				owningChecklist = cl
				if spec.ProjectID == "" {
					spec.ProjectID = resolveItemProjectID(ctx, st, cl)
				}
				if spec.Cwd == "" {
					spec.Cwd = strings.TrimSpace(cl.StringProp("cwd"))
				}
			}
		}
	}
	if spec.Cwd == "" && spec.ProjectID != "" {
		if proj, err := st.Get(ctx, domain.Ref{Kind: "project", ID: spec.ProjectID}); err == nil {
			spec.Cwd = strings.TrimSpace(proj.StringProp("cwd"))
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Dispatched automatically by work queue %q (`%s`).\n", q.Title(), q.ID)
	if spec.ProjectID != "" {
		fmt.Fprintf(&b, "Project: `%s` (run `mabu project context --id %s` for saved project context).\n", spec.ProjectID, spec.ProjectID)
	}
	b.WriteString("\n")

	completeCmd := "`mabu checklist_item pick_state --id <id> --state done`"
	switch item.Kind {
	case "checklist":
		spec.ChecklistID = item.ID
		openLines, hasItems, hasTasks := gatherChecklistOpenLines(ctx, st, item, includeSubs)
		spec.Subitems = len(openLines)
		switch {
		case hasTasks && !hasItems:
			completeCmd = "`mabu task complete --id <id>`"
		case hasTasks && hasItems:
			completeCmd = "`mabu checklist_item pick_state --id <id> --state done` (or `mabu task complete --id <id>` for task IDs)"
		}
		fmt.Fprintf(&b, "## Checklist: %s (`%s`)\n\n", cmp.Or(item.Title(), item.ID), item.ID)
		if len(openLines) > 0 {
			b.WriteString(strings.Join(openLines, "\n"))
			b.WriteString("\n")
		} else {
			b.WriteString("(No open items found.)\n")
		}
	case "checklist_item":
		spec.ChecklistID = strings.TrimSpace(item.StringProp("checklistId"))
		lines, subCount := formatChecklistItemSubtreePrompt(ctx, st, item, owningChecklist, includeSubs)
		spec.Subitems = subCount
		if owningChecklist.ID != "" {
			fmt.Fprintf(&b, "## Checklist Item & Sub-items (in %s · `%s`)\n\n", cmp.Or(owningChecklist.Title(), owningChecklist.ID), owningChecklist.ID)
		} else {
			b.WriteString("## Checklist Item & Sub-items\n\n")
		}
		b.WriteString(lines)
		b.WriteString("\n")
	default:
		completeCmd = "`mabu task complete --id <id>`"
		spec.TaskID = item.ID
		spec.ChecklistID = strings.TrimSpace(item.StringProp("checklistId"))
		tree := []domain.Record{item}
		if includeSubs {
			if fetched, err := st.TaskTree(ctx, item.ID); err == nil && len(fetched) > 0 {
				tree = fetched
			}
		}
		spec.Subitems = max(0, len(tree)-1)
		if owningChecklist.ID != "" {
			fmt.Fprintf(&b, "## Checklist Item & Sub-items (in %s · `%s`)\n\n", cmp.Or(owningChecklist.Title(), owningChecklist.ID), owningChecklist.ID)
		} else {
			b.WriteString("## Task & Sub-items\n\n")
		}
		b.WriteString(store.FormatTaskTreePrompt(tree))
		b.WriteString("\n")
	}

	relLines := gatherRelatedContextLines(ctx, st, item.Ref())
	if owningChecklist.ID != "" && len(relLines) < 12 {
		for _, line := range gatherRelatedContextLines(ctx, st, owningChecklist.Ref()) {
			if !strings.Contains(strings.Join(relLines, "\n"), line) {
				relLines = append(relLines, line)
				if len(relLines) >= 12 {
					break
				}
			}
		}
	}
	if len(relLines) > 0 {
		b.WriteString("\n## Linked Context & Artifacts\n\n")
		b.WriteString(strings.Join(relLines, "\n"))
		b.WriteString("\n")
	}

	od := ondone.Resolve(ctx, st, ondone.Query{
		TaskID:    spec.TaskID,
		LaneID:    strings.TrimSpace(item.StringProp("laneId")),
		ProjectID: spec.ProjectID,
		Cwd:       spec.Cwd,
	})
	guidance := od.Guidance
	if !od.GuidanceSuppressed {
		if qWords := strings.TrimSpace(q.StringProp("words")); qWords != "" && (od.GuidanceSource == "" || od.GuidanceSource == "setting:"+ondone.SettingDefaultGuidance) {
			if strings.EqualFold(qWords, "none") || strings.EqualFold(qWords, "off") {
				guidance = ""
			} else {
				guidance = qWords
			}
		}
	}

	if planFirst {
		b.WriteString(`
## Execution Protocol (Plan First, Then Process)

1. **Planning Session First:** Inspect all checklist items, sub-items, linked context, and the repository state. Write a concrete plan (scope, files, edge cases, verification) before making edits.
2. **Process Systematically:** Work through the parent item and every open sub-item cleanly. Mark each completed item done (` + completeCmd + `) as you finish it.
`)
		if guidance != "" {
			fmt.Fprintf(&b, "3. **When Done:** %s\n", guidance)
		}
	} else {
		b.WriteString("\nWork through all open items and sub-items cleanly and mark each completed item done (" + completeCmd + ").\n")
		if guidance != "" {
			fmt.Fprintf(&b, "\nWhen done: %s\n", guidance)
		}
	}

	spec.Prompt = strings.TrimSpace(b.String())
	return spec
}

func formatChecklistItemSubtreePrompt(ctx context.Context, st *store.Store, root, cl domain.Record, includeSubs bool) (string, int) {
	states := domain.DefaultTaskStates()
	if cl.ID != "" {
		states = domain.ChecklistStates(cl, true)
	}
	records := []domain.Record{root}
	if includeSubs {
		records = checklistItemSubtree(ctx, st, root, cl)
	}
	var ranks map[string]int
	if cl.ID != "" {
		ranks = domain.TaskOrderRanks([]domain.Record{cl})
	}
	tree := domain.BuildTaskTree(records, ranks)
	rootDepth := tree.Depth(root.ID)
	var b strings.Builder
	rootState := cmp.Or(itemStateName(root), "open")
	rootBody := cmp.Or(strings.TrimSpace(root.TaskBody()), root.Title())
	fmt.Fprintf(&b, "Checklist Item [`%s`] (%s): %s\n", root.ID, rootState, rootBody)
	subCount := 0
	for _, it := range tree.Records() {
		if it.ID == root.ID || isBlankItem(it) {
			continue
		}
		subCount++
		if subCount == 1 {
			b.WriteString("Sub-items:\n")
		}
		depth := max(1, tree.Depth(it.ID)-rootDepth)
		indent := strings.Repeat("  ", depth)
		mark := " "
		if domain.IsTerminalState(states, itemStateName(it)) {
			mark = "x"
		}
		body := cmp.Or(strings.TrimSpace(it.TaskBody()), it.Title())
		fmt.Fprintf(&b, "%s- [%s] (`%s`) %s\n", indent, mark, it.ID, body)
	}
	return strings.TrimRight(b.String(), "\n"), subCount
}

func gatherChecklistOpenLines(ctx context.Context, st *store.Store, cl domain.Record, includeSubs bool) (lines []string, hasItems, hasTasks bool) {
	states := domain.ChecklistStates(cl, true)
	if len(states) == 0 {
		states = domain.DefaultTaskStates()
	}
	ranks := domain.TaskOrderRanks([]domain.Record{cl})
	if items, err := st.List(ctx, domain.Query{Kind: "checklist_item", Filters: map[string]string{"checklistId": cl.ID}, Limit: 5000}); err == nil && len(items) > 0 {
		active := make([]domain.Record, 0, len(items))
		for _, it := range items {
			if !it.BoolProp("archived") && !isMigratedChecklistItem(it) && !isBlankItem(it) {
				active = append(active, it)
			}
		}
		tree := domain.BuildTaskTree(active, ranks)
		for _, it := range tree.Records() {
			if domain.IsTerminalState(states, itemStateName(it)) {
				continue
			}
			depth := tree.Depth(it.ID)
			if !includeSubs && depth > 0 {
				continue
			}
			hasItems = true
			lines = append(lines, fmt.Sprintf("%s- [ ] %s (`%s`)", strings.Repeat("  ", max(0, depth)), cmp.Or(strings.TrimSpace(it.TaskBody()), it.Title()), it.ID))
		}
	}
	if all, err := st.List(ctx, domain.Query{Kind: "task", Limit: 5000}); err == nil && len(all) > 0 {
		isDefault := cl.ID == domain.DefaultTasksChecklistID || cl.BoolProp("isDefault")
		var listTasks []domain.Record
		for _, tk := range all {
			if tk.BoolProp("archived") || isBlankItem(tk) {
				continue
			}
			cid := strings.TrimSpace(tk.StringProp("checklistId"))
			if cid == cl.ID || (isDefault && cid == "") {
				listTasks = append(listTasks, tk)
			}
		}
		tree := domain.BuildTaskTree(listTasks, ranks)
		for _, tk := range tree.Records() {
			if domain.IsTerminalState(states, tk.StringProp("status")) {
				continue
			}
			depth := tree.Depth(tk.ID)
			if !includeSubs && depth > 0 {
				continue
			}
			hasTasks = true
			lines = append(lines, fmt.Sprintf("%s- [ ] %s (`%s`)", strings.Repeat("  ", max(0, depth)), cmp.Or(strings.TrimSpace(tk.TaskBody()), tk.Title()), tk.ID))
		}
	}
	return lines, hasItems, hasTasks
}

func gatherRelatedContextLines(ctx context.Context, st *store.Store, ref domain.Ref) []string {
	if st == nil {
		return nil
	}
	rels, err := st.Related(ctx, ref, "")
	if err != nil || len(rels) == 0 {
		return nil
	}
	var lines []string
	seen := map[domain.Ref]bool{ref: true}
	for _, r := range rels {
		other := r.To
		if other == ref {
			other = r.From
		}
		if seen[other] || other.IsZero() {
			continue
		}
		switch other.Kind {
		case "document", "context", "link", "page", "pr", "attachment":
		default:
			continue
		}
		seen[other] = true
		rec, err := st.Get(ctx, other)
		if err != nil || rec.BoolProp("archived") {
			continue
		}
		detail := cmp.Or(rec.StringProp("path"), rec.StringProp("url"))
		if detail != "" {
			lines = append(lines, fmt.Sprintf("- `%s` %s (%s)", rec.Ref(), rec.Title(), detail))
		} else {
			lines = append(lines, fmt.Sprintf("- `%s` %s", rec.Ref(), rec.Title()))
		}
		if len(lines) >= 12 {
			break
		}
	}
	return lines
}

func resolveItemProjectID(ctx context.Context, st *store.Store, item domain.Record) string {
	if pid := strings.TrimSpace(item.StringProp("projectId")); pid != "" {
		return pid
	}
	if st == nil {
		return ""
	}
	if rels, err := st.Related(ctx, item.Ref(), "in_project"); err == nil {
		for _, r := range rels {
			if r.To.Kind == "project" && r.To.ID != "" {
				return r.To.ID
			}
		}
	}
	return ""
}

// BuildStallDrainPrompt constructs the prompt for an agent tasked with diagnosing
// and draining a stalled release/pipeline queue whose entries have not moved.
func BuildStallDrainPrompt(ctx context.Context, st *store.Store, q domain.Record, entries []domain.Record) (prompt, cwd, projectID string) {
	if repoID := strings.TrimSpace(q.StringProp("repoId")); repoID != "" && st != nil {
		if repo, err := st.Get(ctx, domain.Ref{Kind: "repo", ID: repoID}); err == nil {
			cwd = strings.TrimSpace(repo.StringProp("path"))
			projectID = resolveItemProjectID(ctx, st, repo)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The release queue %q (`%s`) appears stalled — it still has the exact same %d waiting/active item(s) as on the previous periodic check.\n\n", q.Title(), q.ID, len(entries))
	if reason := strings.TrimSpace(q.StringProp("blockReason")); reason != "" {
		fmt.Fprintf(&b, "**Queue Block Reason:** %s\n\n", reason)
	}
	b.WriteString("## Stalled Queue Entries\n\n")
	for _, e := range entries {
		state := e.StringProp("state")
		branch := e.StringProp("branch")
		reason := strings.TrimSpace(e.StringProp("reason"))
		path := strings.TrimSpace(e.StringProp("path"))
		if cwd == "" && path != "" {
			cwd = path
		}
		fmt.Fprintf(&b, "- `%s` **%s** · state=`%s`", e.ID, cmp.Or(e.Title(), branch, e.ID), state)
		if branch != "" {
			fmt.Fprintf(&b, " · branch=`%s`", branch)
		}
		if path != "" {
			fmt.Fprintf(&b, " · dir=`%s`", path)
		}
		b.WriteString("\n")
		if reason != "" {
			firstLine, _, _ := strings.Cut(reason, "\n")
			fmt.Fprintf(&b, "  - Reason: %s\n", firstLine)
		}
	}
	handIn := strings.TrimSpace(q.StringProp("words"))
	if handIn == "" {
		handIn = fmt.Sprintf(
			"commit and hand it back in immediately (`mabu queue add --queue-id %s --handoff <file>`) so Mabuchii ships it forward right away; post-release `kick-off-repair.sh` automatically spawns a follow-up `repair/<tag>` agent for minor/limit failures.",
			q.ID,
		)
	}
	b.WriteString(`
## Your Mission: Unblock and Drain the Release Queue

1. Inspect each stalled or orphaned entry, its branch, latest run/logs (` + "`mabu record show --kind queue_entry --id <id> --json`" + `), and any clash/test failure or dead agent.
2. Check whether ` + "`main`" + ` or the feature branch worktree is dirty FIRST. Never discard or overwrite unexpected dirty files: investigate who created them (` + "`mabu coordination check`" + `, ` + "`mabu pane list`" + `) and reach out to the owner via ` + "`mabu decision ask`" + ` if unsure how to auto-resolve.
3. For any entry whose branch/commit is already merged into ` + "`origin/main`" + `, close it cleanly (` + "`mabu queue close --id <id>`" + `).
4. For any unmerged entry: fetch ` + "`origin`" + `, rebase ` + "`main`" + ` onto ` + "`origin/main`" + `, then rebase the feature branch onto ` + "`main`" + `, resolve any conflict or serious failure, and check **only critical gates** (` + "`gofmt`" + `, ` + "`go build ./...`" + `, ` + "`go vet`" + `, plus any named critical failure — never run huge unrelated test suites). Once nothing critical is broken — even if a minor test or ` + "`limit_crossed`" + ` ratchet fails — ` + handIn + `
5. Never merge into ` + "`main`" + `, push ` + "`main`" + `, tag, sign, or install directly — Mabuchii handles that. Stop once the queue is actively draining or completely drained.
`)
	return strings.TrimSpace(b.String()), cwd, projectID
}
