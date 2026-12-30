package workqueue

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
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
	if spec.Cwd == "" && spec.ProjectID != "" {
		if proj, err := st.Get(ctx, domain.Ref{Kind: "project", ID: spec.ProjectID}); err == nil {
			spec.Cwd = strings.TrimSpace(proj.StringProp("cwd"))
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Dispatched automatically by work queue %q (`%s`).\n", q.Title(), q.ID)
	if spec.ProjectID != "" {
		fmt.Fprintf(&b, "Project: `%s` (run `bright project context --id %s` for saved project context).\n", spec.ProjectID, spec.ProjectID)
	}
	b.WriteString("\n")

	switch item.Kind {
	case "checklist":
		spec.ChecklistID = item.ID
		spec.TaskID = strings.TrimSpace(item.StringProp("taskId"))
		openLines := gatherChecklistOpenLines(ctx, st, item, includeSubs)
		spec.Subitems = len(openLines)
		fmt.Fprintf(&b, "## Checklist: %s (`%s`)\n\n", cmp.Or(item.Title(), item.ID), item.ID)
		if len(openLines) > 0 {
			b.WriteString(strings.Join(openLines, "\n"))
			b.WriteString("\n")
		} else {
			b.WriteString("(No open items found.)\n")
		}
	default:
		spec.TaskID = item.ID
		spec.ChecklistID = strings.TrimSpace(item.StringProp("checklistId"))
		tree := []domain.Record{item}
		if includeSubs {
			if fetched, err := st.TaskTree(ctx, item.ID); err == nil && len(fetched) > 0 {
				tree = fetched
			}
		}
		spec.Subitems = max(0, len(tree)-1)
		b.WriteString("## Task & Sub-items\n\n")
		b.WriteString(store.FormatTaskTreePrompt(tree))
		b.WriteString("\n")
	}

	if relLines := gatherRelatedContextLines(ctx, st, item.Ref()); len(relLines) > 0 {
		b.WriteString("\n## Linked Context & Artifacts\n\n")
		b.WriteString(strings.Join(relLines, "\n"))
		b.WriteString("\n")
	}

	if planFirst {
		b.WriteString(`
## Execution Protocol (Plan First, Then Process)

1. **Planning Session First:** Inspect all items, sub-items, linked context, and the repository state. Write a concrete plan (scope, files, edge cases, verification) before making edits.
2. **Process Systematically:** Work through the parent item and every open sub-item cleanly. Mark each completed item done (` + "`bright task complete --id <id>`" + `) as you finish it.
3. **Hand In Cleanly:** When code changes are complete, commit on an isolated branch/worktree and hand in via ` + "`bright queue add --handoff <file>`" + ` (never merge or release directly to main).
`)
	} else {
		b.WriteString("\nWork through all open items and sub-items cleanly, mark completed tasks done, and hand in any code branch via `bright queue add --handoff <file>`.\n")
	}

	spec.Prompt = strings.TrimSpace(b.String())
	return spec
}

func gatherChecklistOpenLines(ctx context.Context, st *store.Store, cl domain.Record, includeSubs bool) []string {
	states := domain.ChecklistStates(cl, true)
	all, err := st.List(ctx, domain.Query{Kind: "task", Limit: 5000})
	if err != nil {
		return nil
	}
	isDefault := cl.ID == domain.DefaultTasksChecklistID || cl.BoolProp("isDefault")
	var listTasks []domain.Record
	for _, tk := range all {
		if tk.BoolProp("archived") || isBlankTask(tk) {
			continue
		}
		cid := strings.TrimSpace(tk.StringProp("checklistId"))
		if cid == cl.ID || (isDefault && cid == "") {
			listTasks = append(listTasks, tk)
		}
	}
	tree := domain.BuildTaskTree(listTasks, domain.TaskOrderRanks([]domain.Record{cl}))
	var lines []string
	for _, tk := range tree.Records() {
		if domain.IsTerminalState(states, tk.StringProp("status")) {
			continue
		}
		depth := tree.Depth(tk.ID)
		if !includeSubs && depth > 0 {
			continue
		}
		indent := strings.Repeat("  ", max(0, depth))
		body := cmp.Or(strings.TrimSpace(tk.TaskBody()), tk.Title())
		lines = append(lines, fmt.Sprintf("%s- [ ] %s (`%s`)", indent, body, tk.ID))
	}
	return lines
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
	b.WriteString(`
## Your Mission: Unblock and Drain the Release Queue

1. Inspect each stalled or orphaned entry, its branch, latest run/logs (` + "`bright record show --kind queue_entry --id <id> --json`" + `), and any clash/test failure or dead agent.
2. Check whether ` + "`main`" + ` or the feature branch worktree is dirty FIRST. Never discard or overwrite unexpected dirty files: investigate who created them (` + "`bright coordination check`" + `, ` + "`bright pane list`" + `) and reach out to the owner via ` + "`bright decision ask`" + ` if unsure how to auto-resolve.
3. For any entry whose branch/commit is already merged into ` + "`origin/main`" + `, close it cleanly (` + "`bright queue close --id <id>`" + `).
4. For any unmerged entry: fetch ` + "`origin`" + `, rebase ` + "`main`" + ` onto ` + "`origin/main`" + `, then rebase the feature branch onto ` + "`main`" + `, resolve any conflict or serious failure, verify ` + "`go build ./...`" + ` and ` + "`go vet`" + `, commit, and hand it back in (` + "`bright queue add --handoff <file>`" + `) so Bright releases it.
5. Stop once the queue is actively draining or completely drained.
`)
	return strings.TrimSpace(b.String()), cwd, projectID
}
