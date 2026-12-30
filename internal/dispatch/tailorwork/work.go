// Package tailorwork implements tailored project.* and checklist.* catalog actions.
package tailorwork

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
)

// ActionIDs returns every catalog action ID handled by tailorwork.
func ActionIDs() []string {
	return []string{
		"project.merge", "project.copy_brief", "project.since_yesterday",
		"checklist.copy_tree", "checklist.uncheck_all", "checklist.dispatch_agent",
	}
}

// Run executes one tailored project.* or checklist.* action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "project.merge":
		return runProjectMerge(ctx, env, args)
	case "project.copy_brief":
		return runProjectCopyBrief(ctx, env, args)
	case "project.since_yesterday":
		return runProjectSinceYesterday(ctx, env, args)
	case "checklist.copy_tree":
		return runChecklistCopyTree(ctx, env, args)
	case "checklist.uncheck_all":
		return runChecklistUncheckAll(ctx, env, args)
	case "checklist.dispatch_agent":
		return runChecklistDispatchAgent(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown work tailor action %q", actionID)
	}
}

func runProjectMerge(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	srcID, err := tailorkit.ReqArg("project.merge", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	dstID, err := tailorkit.ReqArg("project.merge", args, "targetId")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if srcID == dstID {
		return tailorkit.Outcome{}, errors.New("cannot merge a project into itself")
	}
	src, err := env.Store.Get(ctx, domain.Ref{Kind: "project", ID: srcID})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	dst, err := env.Store.Get(ctx, domain.Ref{Kind: "project", ID: dstID})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	dirs := domain.Strings(dst.Props["dirs"])
	addDir := func(d string) {
		if d = strings.TrimSpace(domain.ResolveCwd(d)); d != "" && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	addDir(src.StringProp("cwd"))
	for _, d := range domain.Strings(src.Props["dirs"]) {
		addDir(d)
	}
	dstPatch := map[string]any{"dirs": dirs}
	if strings.TrimSpace(dst.StringProp("cwd")) == "" && strings.TrimSpace(src.StringProp("cwd")) != "" {
		dstPatch["cwd"] = src.StringProp("cwd")
	}
	updatedDst, err := env.Store.Patch(ctx, dst.Ref(), dstPatch)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	movedRels := 0
	if rels, rerr := env.Store.Related(ctx, src.Ref(), ""); rerr == nil {
		for _, rel := range rels {
			other := tailorkit.OtherEnd(rel, src.Ref())
			if other == dst.Ref() || other.IsZero() {
				continue
			}
			if rel.From == src.Ref() {
				_, _ = env.Store.Relate(ctx, dst.Ref(), rel.Edge, other, rel.Meta)
			} else {
				_, _ = env.Store.Relate(ctx, other, rel.Edge, dst.Ref(), rel.Meta)
			}
			_ = env.Store.Unrelate(ctx, rel.From, rel.Edge, rel.To)
			movedRels++
		}
	}
	movedProps := 0
	for _, kind := range []string{"dir", "task", "lane", "pane", "document", "context", "page", "command", "service", "repo", "checklist", "summary_report"} {
		recs, lerr := env.Store.List(ctx, domain.Query{Kind: kind, Filters: map[string]string{"projectId": srcID}, Limit: 2000})
		if lerr != nil {
			continue
		}
		for _, rec := range recs {
			if _, perr := env.Store.SetProperty(ctx, rec.Ref(), "projectId", dstID); perr == nil {
				movedProps++
			}
			_, _ = env.Store.Relate(ctx, rec.Ref(), "in_project", dst.Ref(), nil)
		}
	}
	_, _ = env.Store.Relate(ctx, src.Ref(), "merged_into", dst.Ref(), nil)
	if _, err := env.Store.Archive(ctx, src.Ref()); err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Merged project %s into %s (%d relation(s), %d record(s))", src.Title(), dst.Title(), movedRels, movedProps),
		Done: map[string]any{
			"sourceId": srcID, "targetId": dstID, "movedRelations": movedRels,
			"movedRecords": movedProps, "target": updatedDst,
		},
	}, nil
}

func runProjectCopyBrief(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("project.copy_brief", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	res, err := env.Execute(ctx, "project.context", map[string]any{"id": id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var payload struct {
		Markdown string `json:"markdown"`
	}
	if raw, merr := json.Marshal(res.Data); merr == nil {
		_ = json.Unmarshal(raw, &payload)
	}
	md := cmp.Or(strings.TrimSpace(payload.Markdown), res.Message)
	if lanes, lerr := env.Store.List(ctx, domain.Query{Kind: "lane", Filters: map[string]string{"projectId": id}, Limit: 50}); lerr == nil && len(lanes) > 0 {
		var active []string
		for _, ln := range lanes {
			if st := ln.StringProp("laneStatus"); !ln.BoolProp("archived") && st != "done" && st != "cancelled" {
				active = append(active, fmt.Sprintf("- [%s] `%s` %s", cmp.Or(st, "planned"), ln.ID, ln.Title()))
			}
		}
		if len(active) > 0 {
			md += "\n\n## Active Lanes\n" + strings.Join(active, "\n")
		}
	}
	if env.CopyClipboard != nil {
		env.CopyClipboard(md)
	}
	if env.StoreRegister != nil {
		env.StoreRegister(md, "Project brief "+id)
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Copied project brief for %s (%d bytes)", id, len(md)),
		Data:    map[string]any{"projectId": id, "bytes": len(md), "markdown": md},
	}, nil
}

func runProjectSinceYesterday(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("project.since_yesterday", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	proj, err := env.Store.Get(ctx, domain.Ref{Kind: "project", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	hours := max(1, tailorkit.IntArg(args, "hours", 24))
	since := time.Now().Add(-time.Duration(hours) * time.Hour)
	rels, _ := env.Store.Related(ctx, proj.Ref(), "")
	seen := map[domain.Ref]bool{proj.Ref(): true}
	buckets := map[string][]string{}
	var dirs []string
	if d := strings.TrimSpace(domain.ResolveCwd(proj.StringProp("cwd"))); d != "" {
		dirs = append(dirs, d)
	}
	for _, rel := range rels {
		other := tailorkit.OtherEnd(rel, proj.Ref())
		if seen[other] || other.IsZero() {
			continue
		}
		seen[other] = true
		rec, gerr := env.Store.Get(ctx, other)
		if gerr != nil || rec.BoolProp("archived") {
			continue
		}
		if rec.Kind == "dir" {
			if p := strings.TrimSpace(domain.ResolveCwd(rec.StringProp("path"))); p != "" && !slices.Contains(dirs, p) {
				dirs = append(dirs, p)
			}
			continue
		}
		if rec.UpdatedAt.After(since) {
			buckets[rec.Kind] = append(buckets[rec.Kind], fmt.Sprintf("- `%s` %s (%s)", rec.ID, rec.Title(), cmp.Or(rec.StringProp("status"), rec.StringProp("laneStatus"), "updated")))
		}
	}
	var commits []string
	if domain.Env("NO_EXEC") != "1" {
		sinceArg := since.UTC().Format(time.RFC3339)
		for _, d := range dirs {
			cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			out, cerr := exec.CommandContext(cmdCtx, "git", "-C", d, "log", "--since="+sinceArg, "-n", "15", "--pretty=format:%h %s").Output()
			cancel()
			if cerr == nil {
				for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
					if strings.TrimSpace(line) != "" {
						commits = append(commits, "- "+line)
					}
				}
			}
		}
	}
	if len(commits) > 0 {
		buckets["commit"] = commits
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s — Last %dh\n", proj.Title(), hours)
	total := 0
	kinds := make([]string, 0, len(buckets))
	for k := range buckets {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		fmt.Fprintf(&b, "\n## %s (%d)\n%s\n", k, len(buckets[k]), strings.Join(buckets[k], "\n"))
		total += len(buckets[k])
	}
	if total == 0 {
		b.WriteString("\nNo recorded updates in this window.\n")
	}
	md := strings.TrimSpace(b.String())
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%s: %d update(s) in last %dh", proj.Title(), total, hours),
		Data:    map[string]any{"projectId": id, "hours": hours, "total": total, "buckets": buckets, "markdown": md},
	}, nil
}

func loadChecklistEntries(ctx context.Context, env tailorkit.Env, cl domain.Record) ([]domain.Record, []domain.ListState, error) {
	states := domain.ChecklistStates(cl, true)
	items, err := env.Store.List(ctx, domain.Query{Kind: "checklist_item", Filters: map[string]string{"checklistId": cl.ID}, Limit: 2000})
	if err != nil {
		return nil, nil, err
	}
	tasks, err := env.Store.List(ctx, domain.Query{Kind: "task", Limit: 2000})
	if err != nil {
		return nil, nil, err
	}
	var out []domain.Record
	for _, it := range items {
		if !it.BoolProp("archived") {
			out = append(out, it)
		}
	}
	isDefault := cl.ID == domain.DefaultTasksChecklistID || cl.BoolProp("isDefault")
	for _, tk := range tasks {
		if tk.BoolProp("archived") {
			continue
		}
		cid := strings.TrimSpace(tk.StringProp("checklistId"))
		if cid == cl.ID || (isDefault && cid == "") {
			out = append(out, tk)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if oi, oj := out[i].IntProp("order"), out[j].IntProp("order"); oi != oj {
			return oi < oj
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, states, nil
}

func entryStateProp(rec domain.Record) (propName, val string) {
	if rec.Kind == "task" {
		return "status", rec.StringProp("status")
	}
	return "state", rec.StringProp("state")
}

func formatChecklistMarkdown(cl domain.Record, entries []domain.Record, states []domain.ListState) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", cmp.Or(cl.Title(), "Checklist"))
	for _, e := range entries {
		indent := strings.Repeat("  ", max(1, e.IntProp("level"))-1)
		_, st := entryStateProp(e)
		mark := " "
		if domain.IsTerminalState(states, st) {
			mark = "x"
		}
		fmt.Fprintf(&b, "%s- [%s] %s\n", indent, mark, e.Title())
	}
	return strings.TrimRight(b.String(), "\n")
}

func runChecklistCopyTree(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("checklist.copy_tree", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	cl, err := env.Store.Get(ctx, domain.Ref{Kind: "checklist", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	entries, states, err := loadChecklistEntries(ctx, env, cl)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	md := formatChecklistMarkdown(cl, entries, states)
	if env.CopyClipboard != nil {
		env.CopyClipboard(md)
	}
	if env.StoreRegister != nil {
		env.StoreRegister(md, cl.Title())
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Copied checklist %s (%d item(s))", cl.Title(), len(entries)),
		Data:    map[string]any{"checklistId": id, "count": len(entries), "markdown": md},
	}, nil
}

func runChecklistUncheckAll(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("checklist.uncheck_all", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	cl, err := env.Store.Get(ctx, domain.Ref{Kind: "checklist", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	entries, states, err := loadChecklistEntries(ctx, env, cl)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	initial := states[0].Name
	dryRun := tailorkit.BoolArg(args, "dryRun", false)
	var resetIDs []string
	for _, e := range entries {
		prop, cur := entryStateProp(e)
		if strings.EqualFold(cur, initial) {
			continue
		}
		if !dryRun {
			if _, perr := env.Store.SetProperty(ctx, e.Ref(), prop, initial); perr != nil {
				return tailorkit.Outcome{}, perr
			}
		}
		resetIDs = append(resetIDs, e.ID)
	}
	verb := "Reset"
	if dryRun {
		verb = "Would reset"
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%s %d item(s) in %s -> %s", verb, len(resetIDs), cl.Title(), initial),
		Done:    map[string]any{"checklistId": id, "initialState": initial, "resetCount": len(resetIDs), "resetIds": resetIDs, "dryRun": dryRun},
	}, nil
}

func runChecklistDispatchAgent(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("checklist.dispatch_agent", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	cl, err := env.Store.Get(ctx, domain.Ref{Kind: "checklist", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	entries, states, err := loadChecklistEntries(ctx, env, cl)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var openLines []string
	for _, e := range entries {
		if _, st := entryStateProp(e); !domain.IsTerminalState(states, st) {
			indent := strings.Repeat("  ", max(1, e.IntProp("level"))-1)
			openLines = append(openLines, fmt.Sprintf("%s- [ ] %s (`%s`)", indent, e.Title(), e.ID))
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Work through the open items in checklist %q (`%s`):\n\n", cl.Title(), cl.ID)
	if len(openLines) > 0 {
		b.WriteString(strings.Join(openLines, "\n"))
	} else {
		b.WriteString("(All items are currently complete.)")
	}
	if extra := tailorkit.StrArg(args, "instructions"); extra != "" {
		fmt.Fprintf(&b, "\n\nAdditional instructions:\n%s", extra)
	}
	prompt := b.String()
	if paneID := tailorkit.StrArg(args, "paneId"); paneID != "" {
		res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": prompt})
		return tailorkit.Outcome{Message: fmt.Sprintf("Sent checklist %s (%d open item(s)) to pane %s", cl.Title(), len(openLines), paneID), Done: res.Done, Warnings: res.Warnings}, err
	}
	spawnArgs := map[string]any{"title": "Checklist · " + cl.Title(), "prompt": prompt}
	for _, kv := range [][2]string{{"harness", tailorkit.StrArg(args, "harness")}, {"projectId", cl.StringProp("projectId")}, {"taskId", cl.StringProp("taskId")}} {
		if kv[1] != "" {
			spawnArgs[kv[0]] = kv[1]
		}
	}
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if paneRec, ok := res.Done.(domain.Record); ok && paneRec.ID != "" {
		_, _ = env.Store.Relate(ctx, paneRec.Ref(), "works_on", cl.Ref(), nil)
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Dispatched agent on checklist %s (%d open item(s))", cl.Title(), len(openLines)),
		Done:     map[string]any{"checklistId": id, "openCount": len(openLines), "pane": res.Done},
		UIEffect: "focus_agents",
		Warnings: res.Warnings,
	}, nil
}
