package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"bright/internal/domain"
)

// ProjectContextItem is one hydrated saved context item or attached artifact
// returned by `project.context` for agents and humans.
type ProjectContextItem struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	ContextKind string `json:"contextKind,omitempty"`
	Body        string `json:"body,omitempty"`
	Path        string `json:"path,omitempty"`
	URL         string `json:"url,omitempty"`
	Command     string `json:"command,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Pinned      bool   `json:"pinned,omitempty"`
	SourceRef   string `json:"sourceRef,omitempty"`
	SourceProp  string `json:"sourceProp,omitempty"`
}

// ProjectContextBundle is the complete project context payload returned by `project.context`.
type ProjectContextBundle struct {
	Project      domain.Record        `json:"project"`
	Dirs         []string             `json:"dirs,omitempty"`
	ContextItems []ProjectContextItem `json:"contextItems"`
	Tasks        []domain.Record      `json:"tasks,omitempty"`
	Markdown     string               `json:"markdown"`
}

func isProjectAssignableKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "project", "noun", "setting", "theme", "binding", "mode", "harness", "profile", "tag", "step_signal":
		return false
	default:
		return true
	}
}

func (d *Dispatcher) projectInheritPaneCwdEnabled(ctx context.Context) bool {
	s, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "project.inherit_pane_cwd"})
	if err != nil {
		return true
	}
	v := strings.ToLower(strings.TrimSpace(s.StringProp("value")))
	return v != "false" && v != "0" && v != "no" && v != "off"
}

func (d *Dispatcher) activeProjectSettingID(ctx context.Context) string {
	s, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "project.active"})
	if err != nil {
		return ""
	}
	pid := strings.TrimSpace(s.StringProp("value"))
	if pid == "" {
		return ""
	}
	if _, err := d.store.Get(ctx, domain.Ref{Kind: "project", ID: pid}); err == nil {
		return pid
	}
	return ""
}

// projectsOfRecord returns all project IDs linked to ref through the single project resolver.
func (d *Dispatcher) projectsOfRecord(ctx context.Context, ref domain.Ref) []string {
	if ref.IsZero() {
		return nil
	}
	rec, err := d.store.Get(ctx, ref)
	if err != nil {
		rec = domain.Record{Kind: ref.Kind, ID: ref.ID}
	}
	projs := domain.ResolveProjects(rec, d.store.ProjectLookup(ctx))
	out := make([]string, 0, len(projs))
	for _, p := range projs {
		if p.ID != "" && !slices.Contains(out, p.ID) {
			out = append(out, p.ID)
		}
	}
	return out
}

// resolveInheritedProjects determines which project IDs a newly created record should belong to:
// 1. Explicit project IDs/names
// 2. Projects of parent/owner refs
// 3. $BRIGHT_PROJECT_ID (when that project exists in store)
// 4. setting:project.active (when set and exists in store)
func (d *Dispatcher) resolveInheritedProjects(ctx context.Context, explicit []string, parentRefs ...domain.Ref) []string {
	var out []string
	add := func(pid string) {
		pid = strings.TrimSpace(pid)
		if pid != "" && !slices.Contains(out, pid) {
			out = append(out, pid)
		}
	}
	for _, raw := range explicit {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if proj, err := d.ensureProjectRecord(ctx, raw); err == nil {
			add(proj.ID)
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, ref := range parentRefs {
		if ref.IsZero() {
			continue
		}
		for _, pid := range d.projectsOfRecord(ctx, ref) {
			add(pid)
		}
	}
	if len(out) > 0 {
		return out
	}
	if envProj := strings.TrimSpace(os.Getenv("BRIGHT_PROJECT_ID")); envProj != "" {
		if _, err := d.store.Get(ctx, domain.Ref{Kind: "project", ID: envProj}); err == nil {
			add(envProj)
		}
	}
	if len(out) > 0 {
		return out
	}
	if active := d.activeProjectSettingID(ctx); active != "" {
		add(active)
	}
	return out
}

func (d *Dispatcher) recordSupportsProjectIDProp(ctx context.Context, rec domain.Record) bool {
	if _, has := rec.Props["projectId"]; has {
		return true
	}
	if nounRec, err := d.store.Get(ctx, domain.Ref{Kind: "noun", ID: rec.Kind}); err == nil {
		if _, ok := nounRec.NounSchema().PropertySpec("projectId"); ok {
			return true
		}
	}
	return false
}

// applyInheritedProjects attaches rec to its resolved projects via `in_project` edges,
// populates `projectId` if declared on the schema and empty, and inherits pane cwd into the project.
func (d *Dispatcher) applyInheritedProjects(ctx context.Context, rec domain.Record, explicit []string, parentRefs ...domain.Ref) []string {
	if !isProjectAssignableKind(rec.Kind) {
		return nil
	}
	if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
		explicit = append([]string{pid}, explicit...)
	}
	projIDs := d.resolveInheritedProjects(ctx, explicit, parentRefs...)
	if len(projIDs) == 0 {
		return nil
	}
	if rec.StringProp("projectId") == "" && d.recordSupportsProjectIDProp(ctx, rec) {
		if updated, err := d.store.SetProperty(ctx, rec.Ref(), "projectId", projIDs[0]); err == nil {
			rec = updated
		}
	}
	for _, pid := range projIDs {
		projRef := domain.Ref{Kind: "project", ID: pid}
		_, _ = d.store.Relate(ctx, rec.Ref(), EdgeInProject, projRef, nil)
		if rec.Kind == "pane" {
			d.inheritPaneCwdToProject(ctx, rec, projRef)
		}
	}
	return projIDs
}

func (d *Dispatcher) projectDefaultCwd(ctx context.Context, projIDs []string) string {
	for _, pid := range projIDs {
		proj, err := d.store.Get(ctx, domain.Ref{Kind: "project", ID: pid})
		if err != nil {
			continue
		}
		if cwd := strings.TrimSpace(proj.StringProp("cwd")); cwd != "" {
			return cwd
		}
		if dirs := domain.Strings(proj.Props["dirs"]); len(dirs) > 0 {
			return dirs[0]
		}
		if dirs := d.projectDirs(ctx, proj); len(dirs) > 0 {
			return dirs[0]
		}
	}
	return ""
}

func (d *Dispatcher) resolveCurrentProject(ctx context.Context, explicit string) (domain.Record, error) {
	if raw := strings.TrimSpace(explicit); raw != "" {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "project", ID: raw}); err == nil {
			return rec, nil
		}
		if all, err := d.store.List(ctx, domain.Query{Kind: "project"}); err == nil {
			for _, p := range all {
				if strings.EqualFold(p.Title(), raw) || strings.EqualFold(p.ID, raw) {
					return p, nil
				}
			}
		}
		return domain.Record{}, fmt.Errorf("project %q not found", raw)
	}
	var refs []domain.Ref
	if pid := strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID")); pid != "" {
		refs = append(refs, domain.Ref{Kind: "pane", ID: pid})
	}
	if tid := strings.TrimSpace(os.Getenv("BRIGHT_TASK_ID")); tid != "" {
		refs = append(refs, domain.Ref{Kind: "task", ID: tid})
	}
	if envProj := strings.TrimSpace(os.Getenv("BRIGHT_PROJECT_ID")); envProj != "" {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "project", ID: envProj}); err == nil {
			return rec, nil
		}
	}
	for _, ref := range refs {
		for _, pid := range d.projectsOfRecord(ctx, ref) {
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "project", ID: pid}); err == nil {
				return rec, nil
			}
		}
	}
	if active := d.activeProjectSettingID(ctx); active != "" {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "project", ID: active}); err == nil {
			return rec, nil
		}
	}
	return domain.Record{}, errors.New("project id is required (or set $BRIGHT_PROJECT_ID / link current task or pane to a project)")
}

func (d *Dispatcher) assignDirToProject(ctx context.Context, projRef domain.Ref, rawPath, title, desc string, forceCwd bool) (domain.Record, error) {
	cleanPath := strings.TrimSpace(domain.ResolveCwd(rawPath))
	if cleanPath == "" {
		return domain.Record{}, errors.New("directory path is required")
	}
	cleanPath = filepath.Clean(cleanPath)
	proj, err := d.store.Get(ctx, projRef)
	if err != nil {
		return domain.Record{}, err
	}
	dirID := "dir-" + shortIDHash(cleanPath)
	if strings.TrimSpace(title) == "" {
		title = filepath.Base(cleanPath)
		if title == "" || title == "." || title == string(filepath.Separator) {
			title = cleanPath
		}
	}
	_, dirName, baseName, _ := domain.FSPathParts(cleanPath, true)
	existing, getErr := d.store.Get(ctx, domain.Ref{Kind: "dir", ID: dirID})
	props := map[string]any{
		"title":    title,
		"path":     cleanPath,
		"dirname":  dirName,
		"basename": baseName,
	}
	if getErr == nil {
		if existingTitle := strings.TrimSpace(existing.StringProp("title")); existingTitle != "" {
			props["title"] = existingTitle
		}
		if existingDesc := strings.TrimSpace(existing.StringProp("description")); existingDesc != "" && desc == "" {
			desc = existingDesc
		}
		if existingProj := strings.TrimSpace(existing.StringProp("projectId")); existingProj != "" {
			props["projectId"] = existingProj
		} else {
			props["projectId"] = proj.ID
		}
	} else {
		props["projectId"] = proj.ID
	}
	if desc != "" {
		props["description"] = desc
	}
	dirRec, err := d.store.Upsert(ctx, "dir", dirID, props)
	if err != nil {
		return domain.Record{}, err
	}
	if err := d.listFolderInProject(ctx, proj, dirRec.Ref(), cleanPath, forceCwd); err != nil {
		return domain.Record{}, err
	}
	return dirRec, nil
}

// listFolderInProject links a folder to a project and adds its path to the project's folders.
func (d *Dispatcher) listFolderInProject(ctx context.Context, proj domain.Record, dir domain.Ref, cleanPath string, forceCwd bool) error {
	if _, err := d.store.Relate(ctx, dir, EdgeInProject, proj.Ref(), nil); err != nil {
		return err
	}

	dirs := domain.Strings(proj.Props["dirs"])
	changed := false
	if !slices.Contains(dirs, cleanPath) {
		dirs = append(dirs, cleanPath)
		changed = true
	}
	patch := map[string]any{}
	if changed {
		patch["dirs"] = dirs
	}
	if forceCwd || strings.TrimSpace(proj.StringProp("cwd")) == "" {
		if proj.StringProp("cwd") != cleanPath {
			patch["cwd"] = cleanPath
		}
	}
	if len(patch) > 0 {
		_, _ = d.store.Patch(ctx, proj.Ref(), patch)
	}
	return nil
}

func (d *Dispatcher) onAttachedToProject(ctx context.Context, itemRef, projRef domain.Ref) {
	if itemRef.Kind != "pane" && itemRef.Kind != "dir" {
		return
	}
	rec, err := d.store.Get(ctx, itemRef)
	if err != nil {
		return
	}
	switch itemRef.Kind {
	case "pane":
		d.inheritPaneCwdToProject(ctx, rec, projRef)
	case "dir":
		if p := rec.StringProp("path"); p != "" {
			_, _ = d.assignDirToProject(ctx, projRef, p, rec.Title(), rec.StringProp("description"), false)
		}
	}
}

func (d *Dispatcher) inheritPaneCwdToProject(ctx context.Context, paneRec domain.Record, projRef domain.Ref) {
	if !d.projectInheritPaneCwdEnabled(ctx) {
		return
	}
	cwd := strings.TrimSpace(paneRec.StringProp("cwd"))
	if cwd == "" {
		return
	}
	_, _ = d.assignDirToProject(ctx, projRef, cwd, "", "", false)
}

// recordCwdUsage records a pane launch in rawPath by bumping useCount and lastUsedAt on
// the corresponding dir record so future CWD pickers rank most-recently-used and most-often-used
// directories accurately.
func (d *Dispatcher) recordCwdUsage(ctx context.Context, rawPath, projID string) {
	cleanPath := strings.TrimSpace(domain.ResolveCwd(rawPath))
	if cleanPath == "" {
		return
	}
	cleanPath = filepath.Clean(cleanPath)
	dirID := "dir-" + shortIDHash(cleanPath)
	now := time.Now().UTC().Format(time.RFC3339)
	existing, err := d.store.Get(ctx, domain.Ref{Kind: "dir", ID: dirID})
	if err == nil {
		patch := map[string]any{
			"useCount":   existing.IntProp("useCount") + 1,
			"lastUsedAt": now,
		}
		if projID != "" && strings.TrimSpace(existing.StringProp("projectId")) == "" {
			patch["projectId"] = projID
		}
		_, _ = d.store.Patch(ctx, existing.Ref(), patch)
		return
	}
	title := filepath.Base(cleanPath)
	if title == "" || title == "." || title == string(filepath.Separator) {
		title = cleanPath
	}
	_, dirName, baseName, _ := domain.FSPathParts(cleanPath, true)
	props := map[string]any{
		"title":      title,
		"path":       cleanPath,
		"dirname":    dirName,
		"basename":   baseName,
		"useCount":   1,
		"lastUsedAt": now,
	}
	if projID != "" {
		props["projectId"] = projID
	}
	rec, err := d.store.Upsert(ctx, "dir", dirID, props)
	if err == nil && projID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), EdgeInProject, domain.Ref{Kind: "project", ID: projID}, nil)
	}
}

func (d *Dispatcher) dispatchProjectAddDir(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	proj, err := d.resolveCurrentProject(ctx, strArg(args, "id"))
	if err != nil {
		return Result{}, err
	}
	dirRec, err := d.assignDirToProject(
		ctx,
		proj.Ref(),
		strArg(args, "path"),
		strArg(args, "title"),
		strArg(args, "description"),
		boolArg(args, "setCwd", false),
	)
	if err != nil {
		return Result{}, err
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Assigned dir %s -> %s", dirRec.StringProp("path"), proj.Title()),
		Done:     dirRec,
	}, nil
}

func (d *Dispatcher) dispatchProjectAddContext(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	proj, err := d.resolveCurrentProject(ctx, strArg(args, "id"))
	if err != nil {
		return Result{}, err
	}

	// Optional attach-existing-record mode.
	if rk, rid := strArg(args, "refKind"), strArg(args, "refId"); rk != "" && rid != "" {
		ref := domain.Ref{Kind: rk, ID: rid}
		target, gerr := d.store.Get(ctx, ref)
		if gerr != nil {
			return Result{}, gerr
		}
		if _, err := d.store.Relate(ctx, ref, EdgeInProject, proj.Ref(), nil); err != nil {
			return Result{}, err
		}
		if ref.Kind == "dir" {
			if p := target.StringProp("path"); p != "" {
				_, _ = d.assignDirToProject(ctx, proj.Ref(), p, target.Title(), target.StringProp("description"), false)
			}
		} else if ref.Kind == "pane" {
			d.inheritPaneCwdToProject(ctx, target, proj.Ref())
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Saved %s as context on %s", target.Title(), proj.Title()),
			Done:     target,
		}, nil
	}

	title := strings.TrimSpace(strArg(args, "title"))
	body := strArg(args, "body")
	path := strings.TrimSpace(strArg(args, "path"))
	url := strings.TrimSpace(strArg(args, "url"))
	if title == "" {
		title = cmp.Or(filepath.Base(path), url)
		if title == "" || title == "." {
			firstLine, _, _ := strings.Cut(strings.TrimSpace(body), "\n")
			if r := []rune(firstLine); len(r) > 48 {
				firstLine = string(r[:48]) + "…"
			}
			title = firstLine
		}
	}
	if title == "" {
		return Result{}, errors.New("title (or body/path/url or refKind+refId) is required")
	}
	ctxKind := strings.TrimSpace(strArg(args, "contextKind"))
	if ctxKind == "" {
		switch {
		case url != "":
			ctxKind = "url"
		case path != "":
			ctxKind = "file"
		default:
			ctxKind = "note"
		}
	}
	props := map[string]any{
		"title":       title,
		"contextKind": ctxKind,
		"body":        body,
		"path":        path,
		"url":         url,
		"pinned":      boolArg(args, "pinned", false),
		"status":      "active",
		"projectId":   proj.ID,
	}
	tid := cmp.Or(strings.TrimSpace(strArg(args, "taskId")), strings.TrimSpace(os.Getenv("BRIGHT_TASK_ID")))
	if tid != "" {
		props["taskId"] = tid
	}
	paneID := cmp.Or(strings.TrimSpace(strArg(args, "paneId")), strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID")))
	if paneID != "" {
		props["paneId"] = paneID
	}
	rec, err := d.store.Create(ctx, "context", "", props)
	if err != nil {
		return Result{}, err
	}
	_, _ = d.store.Relate(ctx, rec.Ref(), EdgeInProject, proj.Ref(), nil)
	if tid != "" {
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: tid}, EdgeHasArtifact, rec.Ref(), nil)
	}
	if paneID != "" {
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "captured", rec.Ref(), nil)
		d.relatePaneArtifact(ctx, paneID, rec.Ref())
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Saved context %q on %s", rec.Title(), proj.Title()),
		Done:     rec,
	}, nil
}

func (d *Dispatcher) projectDirs(ctx context.Context, proj domain.Record) []string {
	var dirs []string
	add := func(p string) {
		p = strings.TrimSpace(domain.ResolveCwd(p))
		if p == "" {
			return
		}
		p = filepath.Clean(p)
		if !slices.Contains(dirs, p) {
			dirs = append(dirs, p)
		}
	}
	add(proj.StringProp("cwd"))
	for _, p := range domain.Strings(proj.Props["dirs"]) {
		add(p)
	}
	if rels, err := d.store.Related(ctx, proj.Ref(), ""); err == nil {
		for _, rel := range rels {
			if rel.Edge != EdgeInProject && rel.Edge != "projectId" {
				continue
			}
			other := rel.To
			if other == proj.Ref() {
				other = rel.From
			}
			if other.Kind != "dir" {
				continue
			}
			if rec, gerr := d.store.Get(ctx, other); gerr == nil && !rec.BoolProp("archived") {
				add(rec.StringProp("path"))
			}
		}
	}
	return dirs
}

func (d *Dispatcher) dispatchProjectContext(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	proj, err := d.resolveCurrentProject(ctx, strArg(args, "id"))
	if err != nil {
		return Result{}, err
	}

	dirs := d.projectDirs(ctx, proj)
	rels, err := d.store.Related(ctx, proj.Ref(), "")
	if err != nil {
		return Result{}, err
	}

	seen := map[domain.Ref]bool{proj.Ref(): true}
	var ctxItems []ProjectContextItem
	var tasks []domain.Record

	showCodeFiles := d.settingText(ctx, domain.CodeFileInArtifactsSetting) == "true"
	for _, rel := range rels {
		if rel.Edge != EdgeInProject && rel.Edge != "projectId" {
			continue
		}
		other := rel.To
		if other == proj.Ref() {
			other = rel.From
		}
		if seen[other] {
			continue
		}
		seen[other] = true
		rec, gerr := d.store.Get(ctx, other)
		if gerr != nil || rec.BoolProp("archived") {
			continue
		}
		switch rec.Kind {
		case "task":
			tasks = append(tasks, rec)
		case "dir":
			if p := rec.StringProp("path"); p != "" && !slices.Contains(dirs, p) {
				dirs = append(dirs, p)
			}
		case "document":
			if !showCodeFiles && domain.ShouldFileAsCodeFile(rec) {
				continue
			}
			ctxItems = append(ctxItems, toProjectContextItem(rec))
		case domain.CodeFileKind:
			if showCodeFiles {
				ctxItems = append(ctxItems, toProjectContextItem(rec))
			}
		case "context", "page", "link", "snippet", "command", "repo", "pr", "question", "decision", "video", "slack_message", "service":
			ctxItems = append(ctxItems, toProjectContextItem(rec))
		}
	}

	sort.SliceStable(ctxItems, func(i, j int) bool {
		if ctxItems[i].Pinned != ctxItems[j].Pinned {
			return ctxItems[i].Pinned
		}
		iCtx := ctxItems[i].Kind == "context"
		jCtx := ctxItems[j].Kind == "context"
		if iCtx != jCtx {
			return iCtx
		}
		if ctxItems[i].Kind != ctxItems[j].Kind {
			return ctxItems[i].Kind < ctxItems[j].Kind
		}
		return strings.ToLower(ctxItems[i].Title) < strings.ToLower(ctxItems[j].Title)
	})
	sort.SliceStable(tasks, func(i, j int) bool {
		return strings.ToLower(tasks[i].Title()) < strings.ToLower(tasks[j].Title())
	})

	md := formatProjectContextMarkdown(proj, dirs, ctxItems, tasks)
	bundle := ProjectContextBundle{
		Project:      proj,
		Dirs:         dirs,
		ContextItems: ctxItems,
		Tasks:        tasks,
		Markdown:     md,
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("%s: %d context item(s), %d dir(s), %d task(s)", proj.Title(), len(ctxItems), len(dirs), len(tasks)),
		Data:     bundle,
	}, nil
}

func toProjectContextItem(rec domain.Record) ProjectContextItem {
	it := ProjectContextItem{
		Kind:        rec.Kind,
		ID:          rec.ID,
		Title:       rec.Title(),
		ContextKind: rec.StringProp("contextKind"),
		Body:        cmp.Or(rec.StringProp("body"), rec.StringProp("code"), rec.StringProp("answer"), rec.StringProp("details")),
		Path:        rec.StringProp("path"),
		URL:         rec.StringProp("url"),
		Command:     rec.StringProp("command"),
		Summary:     cmp.Or(rec.StringProp("summary"), rec.StringProp("description")),
		Pinned:      rec.BoolProp("pinned") || rec.BoolProp("starred"),
		SourceRef:   rec.StringProp("sourceRef"),
		SourceProp:  rec.StringProp("sourceProp"),
	}
	return it
}

func formatProjectContextMarkdown(proj domain.Record, dirs []string, items []ProjectContextItem, tasks []domain.Record) string {
	var b strings.Builder
	icon := cmp.Or(strings.TrimSpace(proj.StringProp("icon")), "◈")
	fmt.Fprintf(&b, "# Project: %s %s (`%s`)\n\n", icon, proj.Title(), proj.ID)
	if st := proj.StringProp("status"); st != "" {
		fmt.Fprintf(&b, "- **Status:** %s\n", st)
	}
	if desc := strings.TrimSpace(proj.StringProp("description")); desc != "" {
		fmt.Fprintf(&b, "- **Description:** %s\n", desc)
	}
	if len(dirs) > 0 {
		b.WriteString("\n## Directories\n")
		for _, d := range dirs {
			fmt.Fprintf(&b, "- `%s`\n", d)
		}
	}
	if len(items) > 0 {
		b.WriteString("\n## Saved Context Items\n")
		for _, it := range items {
			pin := ""
			if it.Pinned {
				pin = " ★"
			}
			kindLabel := it.Kind
			if it.ContextKind != "" {
				kindLabel = it.Kind + "/" + it.ContextKind
			}
			fmt.Fprintf(&b, "\n### %s (`%s:%s` · %s)%s\n", it.Title, it.Kind, it.ID, kindLabel, pin)
			if it.Path != "" {
				fmt.Fprintf(&b, "- **Path:** `%s`\n", it.Path)
			}
			if it.URL != "" {
				fmt.Fprintf(&b, "- **URL:** %s\n", it.URL)
			}
			if it.Command != "" {
				fmt.Fprintf(&b, "- **Command:** `%s`\n", it.Command)
			}
			if it.Summary != "" {
				fmt.Fprintf(&b, "- **Summary:** %s\n", it.Summary)
			}
			if it.SourceRef != "" {
				fmt.Fprintf(&b, "- **Source:** `%s` (%s)\n", it.SourceRef, it.SourceProp)
			}
			if strings.TrimSpace(it.Body) != "" {
				b.WriteString("\n")
				b.WriteString(strings.TrimSpace(it.Body))
				b.WriteString("\n")
			}
		}
	}
	if len(tasks) > 0 {
		b.WriteString("\n## Project Tasks\n")
		for _, tk := range tasks {
			fmt.Fprintf(&b, "- [%s] `%s` %s\n", cmp.Or(tk.StringProp("status"), "todo"), tk.ID, tk.Title())
		}
	}
	return b.String()
}

func (d *Dispatcher) dispatchProjectCapture(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	proj, err := d.resolveCurrentProject(ctx, strArg(args, "projectId"))
	if err != nil {
		return Result{}, err
	}
	selections := parseStringListArg(args["selections"])
	if len(selections) == 0 {
		// Fallback: attach the root record itself when no granular selections provided.
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		if ref.IsZero() {
			return Result{}, errors.New("selections or kind+id are required")
		}
		selections = []string{"ref:" + ref.String()}
	}

	var added []string
	for _, sel := range selections {
		switch {
		case strings.HasPrefix(sel, "ref:"):
			rawRef := strings.TrimPrefix(sel, "ref:")
			k, id, ok := strings.Cut(rawRef, ":")
			if !ok || k == "" || id == "" {
				continue
			}
			ref := domain.Ref{Kind: k, ID: id}
			rec, gerr := d.store.Get(ctx, ref)
			if gerr != nil {
				continue
			}
			if _, err := d.store.Relate(ctx, ref, EdgeInProject, proj.Ref(), nil); err == nil {
				if ref.Kind == "pane" {
					d.inheritPaneCwdToProject(ctx, rec, proj.Ref())
				} else if ref.Kind == "dir" && rec.StringProp("path") != "" {
					_, _ = d.assignDirToProject(ctx, proj.Ref(), rec.StringProp("path"), rec.Title(), rec.StringProp("description"), false)
				}
				added = append(added, ref.String())
			}

		case strings.HasPrefix(sel, "prop:"):
			// Format: prop:<kind>:<id>:<propName>
			rest := strings.TrimPrefix(sel, "prop:")
			k, afterK, ok1 := strings.Cut(rest, ":")
			id, propName, ok2 := strings.Cut(afterK, ":")
			if !ok1 || !ok2 || k == "" || id == "" || propName == "" {
				continue
			}
			ref := domain.Ref{Kind: k, ID: id}
			rec, gerr := d.store.Get(ctx, ref)
			if gerr != nil {
				continue
			}
			if propName == "id" {
				if _, err := d.store.Relate(ctx, ref, EdgeInProject, proj.Ref(), nil); err == nil {
					if ref.Kind == "pane" {
						d.inheritPaneCwdToProject(ctx, rec, proj.Ref())
					} else if ref.Kind == "dir" && rec.StringProp("path") != "" {
						_, _ = d.assignDirToProject(ctx, proj.Ref(), rec.StringProp("path"), rec.Title(), rec.StringProp("description"), false)
					}
					added = append(added, ref.String())
				}
				continue
			}
			rawVal, exists := rec.Prop(propName)
			if !exists {
				continue
			}
			valStr := strings.TrimSpace(domain.FormatValue(rawVal))
			if valStr == "" {
				continue
			}
			// Directory properties (`cwd`, `worktreePath`, or `dir.path`) become assigned project dirs!
			if propName == "cwd" || propName == "worktreePath" || (rec.Kind == "dir" && propName == "path") {
				if dirRec, derr := d.assignDirToProject(ctx, proj.Ref(), valStr, "", "", false); derr == nil {
					_, _ = d.store.Relate(ctx, dirRec.Ref(), "derived_from", rec.Ref(), nil)
					added = append(added, dirRec.Ref().String())
				}
				continue
			}
			// Other content properties become first-class saved `context` items on the project!
			ctxProps := map[string]any{
				"title":      fmt.Sprintf("%s · %s", rec.Title(), propName),
				"status":     "active",
				"projectId":  proj.ID,
				"sourceRef":  rec.Ref().String(),
				"sourceProp": propName,
			}
			switch propName {
			case "url", "remote":
				ctxProps["contextKind"] = "url"
				ctxProps["url"] = valStr
			case "path", "artifactsDir", "manifestPath":
				ctxProps["contextKind"] = "file"
				ctxProps["path"] = valStr
			case "code":
				ctxProps["contextKind"] = "snippet"
				ctxProps["body"] = valStr
			case "command":
				ctxProps["contextKind"] = "command"
				ctxProps["body"] = valStr
			default:
				ctxProps["contextKind"] = "note"
				ctxProps["body"] = valStr
			}
			if ctxRec, cerr := d.store.Create(ctx, "context", "", ctxProps); cerr == nil {
				_, _ = d.store.Relate(ctx, ctxRec.Ref(), EdgeInProject, proj.Ref(), nil)
				_, _ = d.store.Relate(ctx, ctxRec.Ref(), "derived_from", rec.Ref(), nil)
				added = append(added, ctxRec.Ref().String())
			}
		}
	}

	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Added %d item(s) to %s", len(added), proj.Title()),
		Done:     map[string]any{"project": proj, "added": added},
	}, nil
}
