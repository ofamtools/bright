// Package tailordocs implements tailored document and page catalog actions.
package tailordocs

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/turntext"
)

const maxDocCopyBytes = 2 << 20 // 2 MiB safety cap for reading files into clipboard

// Run executes one tailored document.* or page.* action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "document.goto_source":
		return runDocumentGotoSource(ctx, env, args)
	case "document.archive_missing":
		return runDocumentArchiveMissing(ctx, env, args)
	case "document.ignore_pattern":
		return runDocumentIgnorePattern(ctx, env, args)
	case "document.open_editor":
		return runDocumentOpenEditor(ctx, env, args)
	case "document.copy_text":
		return runDocumentCopyText(ctx, env, args)
	case "document.ask_agent":
		return runDocumentAskAgent(ctx, env, args)
	case "page.export_markdown":
		return runPageExportMarkdown(ctx, env, args)
	case "page.comment_and_send":
		return runPageCommentAndSend(ctx, env, args)
	case "page.open_browser":
		return runPageOpenBrowser(ctx, env, args)
	case "page.ask_update":
		return runPageAskUpdate(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown document/page tailor action %q", actionID)
	}
}

func runDocumentGotoSource(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("document.goto_source", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	doc, err := env.Store.Get(ctx, domain.Ref{Kind: "document", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneID, turnID := tailorkit.ResolveSourcePaneTurn(ctx, env.Store, doc)
	taskID := strings.TrimSpace(doc.StringProp("taskId"))
	runID := strings.TrimSpace(doc.StringProp("runId"))
	if rels, rerr := env.Store.Related(ctx, doc.Ref(), ""); rerr == nil {
		for _, rel := range rels {
			other := tailorkit.OtherEnd(rel, doc.Ref())
			if other.Kind == "task" && taskID == "" {
				taskID = other.ID
			}
			if other.Kind == "run" && runID == "" {
				runID = other.ID
			}
		}
	}
	if paneID == "" && turnID == "" && taskID == "" && runID == "" {
		return tailorkit.Outcome{}, fmt.Errorf("document %q has no linked source pane, turn, task, or run", doc.Title())
	}
	data := map[string]any{"documentId": id, "paneId": paneID, "turnId": turnID, "taskId": taskID, "runId": runID}
	if paneID != "" {
		if pane, perr := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); perr == nil {
			data["pane"] = pane
		}
	}
	if turnID != "" {
		if tr, terr := env.Store.Get(ctx, domain.Ref{Kind: "turn", ID: turnID}); terr == nil {
			data["turn"] = turntext.Whole(ctx, env.Store, tr)
		}
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Source for %s -> pane=%s turn=%s", doc.Title(), cmp.Or(paneID, "-"), cmp.Or(turnID, "-")),
		UIEffect: "document.goto_source",
		Meta:     map[string]any{"paneId": paneID, "turnId": turnID, "taskId": taskID, "runId": runID},
		Data:     data,
	}, nil
}

func runDocumentArchiveMissing(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	dryRun := tailorkit.BoolArg(args, "dryRun", false)
	docs, err := env.Store.List(ctx, domain.Query{Kind: "document", Limit: 5000})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var refs []domain.Ref
	var ids, missingPaths []string
	for _, doc := range docs {
		if doc.BoolProp("archived") {
			continue
		}
		rawPath := strings.TrimSpace(doc.StringProp("path"))
		if rawPath == "" {
			continue
		}
		resolved := domain.ResolveCwd(rawPath)
		if _, err := os.Stat(resolved); errors.Is(err, os.ErrNotExist) {
			refs = append(refs, doc.Ref())
			ids = append(ids, doc.ID)
			missingPaths = append(missingPaths, resolved)
		}
	}
	if len(refs) == 0 {
		return tailorkit.Outcome{
			Message: "No missing document files to archive",
			Done:    map[string]any{"archivedCount": 0, "archivedIds": []string{}, "missingPaths": []string{}, "dryRun": dryRun},
		}, nil
	}
	if dryRun {
		return tailorkit.Outcome{
			Message: fmt.Sprintf("Would archive %d document(s) missing on disk", len(refs)),
			Done:    map[string]any{"archivedCount": len(refs), "archivedIds": ids, "missingPaths": missingPaths, "dryRun": true},
		}, nil
	}
	archived, err := env.Store.ArchiveBatch(ctx, refs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Archived %d document(s) missing on disk", len(archived)),
		Done:    map[string]any{"archivedCount": len(archived), "archivedIds": ids, "missingPaths": missingPaths, "dryRun": false},
	}, nil
}

func runDocumentIgnorePattern(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("document.ignore_pattern", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	doc, err := env.Store.Get(ctx, domain.Ref{Kind: "document", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	matchKind := cmp.Or(tailorkit.StrArg(args, "matchKind"), "glob")
	pattern := tailorkit.StrArg(args, "pattern")
	if pattern == "" {
		rawPath := domain.ResolveCwd(doc.StringProp("path"))
		if rawPath != "" {
			dir := filepath.Dir(rawPath)
			ext := filepath.Ext(rawPath)
			if ext != "" && dir != "" && dir != "." {
				pattern = filepath.Join(dir, "*"+ext)
			} else {
				pattern = rawPath
			}
		} else {
			pattern = "*" + doc.Title() + "*"
		}
	}
	ruleArgs := map[string]any{
		"matchKind":  matchKind,
		"pattern":    pattern,
		"targetKind": "document",
		"reason":     cmp.Or(tailorkit.StrArg(args, "reason"), fmt.Sprintf("Derived from document %s", doc.Title())),
	}
	if pid := strings.TrimSpace(doc.StringProp("projectId")); pid != "" {
		ruleArgs["projectId"] = pid
	}
	res, err := env.Execute(ctx, "ignore_rule.create", ruleArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if tailorkit.BoolArg(args, "archiveDoc", false) {
		_, _ = env.Store.Archive(ctx, doc.Ref())
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Created ignore rule (%s) %q from %s", matchKind, pattern, doc.Title()),
		Done:    map[string]any{"documentId": id, "matchKind": matchKind, "pattern": pattern, "ignoreRule": res.Done},
	}, nil
}

func runDocumentOpenEditor(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("document.open_editor", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	doc, err := env.Store.Get(ctx, domain.Ref{Kind: "document", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	path := domain.ResolveCwd(doc.StringProp("path"))
	if path == "" {
		return tailorkit.Outcome{}, fmt.Errorf("document %q has no file path on disk", doc.Title())
	}
	spawnArgs := map[string]any{
		"path":  path,
		"cwd":   filepath.Dir(path),
		"title": "Edit " + doc.Title(),
	}
	for _, kv := range [][2]string{
		{"editor", tailorkit.StrArg(args, "editor")},
		{"taskId", strings.TrimSpace(doc.StringProp("taskId"))},
		{"projectId", strings.TrimSpace(doc.StringProp("projectId"))},
	} {
		if kv[1] != "" {
			spawnArgs[kv[0]] = kv[1]
		}
	}
	res, err := env.Execute(ctx, "pane.spawn_editor", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Opened %s in editor", domain.ShortCwd(path)),
		Done:     res.Done,
		UIEffect: res.UIEffect,
		Warnings: res.Warnings,
	}, nil
}

func runDocumentCopyText(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("document.copy_text", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	doc, err := env.Store.Get(ctx, domain.Ref{Kind: "document", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var text, source string
	if p := domain.ResolveCwd(doc.StringProp("path")); p != "" {
		if info, serr := os.Stat(p); serr == nil && !info.IsDir() && info.Size() <= maxDocCopyBytes {
			if raw, rerr := os.ReadFile(p); rerr == nil && len(raw) > 0 {
				text, source = string(raw), "file"
			}
		}
	}
	if text == "" {
		text = cmp.Or(doc.StringProp("body"), doc.Title())
		source = "body"
	}
	if env.CopyClipboard != nil {
		env.CopyClipboard(text)
	}
	if env.StoreRegister != nil {
		env.StoreRegister(text, doc.Title())
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Copied %s (%d bytes from %s)", doc.Title(), len(text), source),
		Data:    map[string]any{"documentId": id, "text": text, "bytes": len(text), "source": source},
	}, nil
}

func runDocumentAskAgent(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("document.ask_agent", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	question, err := tailorkit.ReqArg("document.ask_agent", args, "question")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	doc, err := env.Store.Get(ctx, domain.Ref{Kind: "document", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	path := domain.ResolveCwd(doc.StringProp("path"))
	var b strings.Builder
	fmt.Fprintf(&b, "Regarding document %q (`%s`):\n", doc.Title(), doc.ID)
	if path != "" {
		fmt.Fprintf(&b, "Path: %s\n", path)
	} else if body := strings.TrimSpace(doc.StringProp("body")); body != "" {
		fmt.Fprintf(&b, "\nContent:\n%s\n", body)
	}
	fmt.Fprintf(&b, "\nQuestion:\n%s", question)
	prompt := b.String()

	if paneID := tailorkit.StrArg(args, "paneId"); paneID != "" {
		res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": prompt})
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		return tailorkit.Outcome{
			Message:  fmt.Sprintf("Asked pane %s about %s", paneID, doc.Title()),
			Done:     map[string]any{"documentId": id, "paneId": paneID, "question": question, "send": res.Done},
			Warnings: res.Warnings,
		}, nil
	}
	spawnArgs := map[string]any{
		"title":  "Ask · " + doc.Title(),
		"prompt": prompt,
	}
	if path != "" {
		spawnArgs["cwd"] = filepath.Dir(path)
	}
	for _, kv := range [][2]string{
		{"harness", tailorkit.StrArg(args, "harness")},
		{"taskId", strings.TrimSpace(doc.StringProp("taskId"))},
		{"projectId", strings.TrimSpace(doc.StringProp("projectId"))},
	} {
		if kv[1] != "" {
			spawnArgs[kv[0]] = kv[1]
		}
	}
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneRec, _ := res.Done.(domain.Record)
	if paneRec.ID != "" {
		_, _ = env.Store.Relate(ctx, paneRec.Ref(), "references", doc.Ref(), nil)
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Spawned agent %s to answer about %s", paneRec.ID, doc.Title()),
		Done:     map[string]any{"documentId": id, "paneId": paneRec.ID, "pane": paneRec, "question": question},
		Warnings: res.Warnings,
	}, nil
}

func runPageExportMarkdown(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("page.export_markdown", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pg, err := env.Store.Get(ctx, domain.Ref{Kind: "page", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	slug := cmp.Or(tailorkit.Slugify(pg.StringProp("slug"), 48), tailorkit.Slugify(pg.Title(), 48), tailorkit.Slugify(pg.ID, 36), "page")
	outPath := domain.ResolveCwd(tailorkit.StrArg(args, "path"))
	if outPath == "" {
		dir := ""
		if env.RecordProjects != nil && env.ProjectCwd != nil {
			dir = domain.ResolveCwd(env.ProjectCwd(ctx, env.RecordProjects(ctx, pg.Ref())))
		}
		if dir == "" {
			if home, herr := os.UserHomeDir(); herr == nil {
				dir = filepath.Join(home, "Downloads")
			} else {
				dir = os.TempDir()
			}
		}
		outPath = filepath.Join(dir, slug+".md")
	}
	if !strings.HasSuffix(strings.ToLower(outPath), ".md") {
		outPath += ".md"
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return tailorkit.Outcome{}, err
	}
	content := formatPageMarkdown(pg)
	if err := os.WriteFile(outPath, []byte(content), 0o644); err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Exported %s -> %s", pg.Title(), domain.ShortCwd(outPath)),
		Done:    map[string]any{"pageId": id, "path": outPath, "bytes": len(content)},
	}, nil
}

func formatPageMarkdown(pg domain.Record) string {
	body := strings.TrimSpace(pg.StringProp("body"))
	if body == "" {
		if blocks, ok := pg.Props["blocks"].([]any); ok && len(blocks) > 0 {
			var parts []string
			for _, raw := range blocks {
				if m, ok := raw.(map[string]any); ok {
					title := strings.TrimSpace(domain.FormatValue(m["title"]))
					text := cmp.Or(strings.TrimSpace(domain.FormatValue(m["body"])), strings.TrimSpace(domain.FormatValue(m["text"])))
					if title != "" && text != "" {
						parts = append(parts, "## "+title+"\n\n"+text)
					} else if title != "" {
						parts = append(parts, "## "+title)
					} else if text != "" {
						parts = append(parts, text)
					}
				}
			}
			body = strings.Join(parts, "\n\n")
		}
	}
	if body == "" {
		body = strings.TrimSpace(pg.StringProp("summary"))
	}
	if strings.HasPrefix(body, "# ") {
		return body + "\n"
	}
	if body == "" {
		return "# " + pg.Title() + "\n"
	}
	return "# " + pg.Title() + "\n\n" + body + "\n"
}

func resolvePageAuthorPane(ctx context.Context, env tailorkit.Env, pg domain.Record, override string) string {
	if override != "" {
		return override
	}
	if pid := strings.TrimSpace(pg.StringProp("paneId")); pid != "" {
		return pid
	}
	if rels, err := env.Store.Related(ctx, pg.Ref(), "produced_by"); err == nil {
		for _, rel := range rels {
			if other := tailorkit.OtherEnd(rel, pg.Ref()); other.Kind == "pane" {
				return other.ID
			}
		}
	}
	return ""
}

func runPageCommentAndSend(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("page.comment_and_send", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	body, err := tailorkit.ReqArg("page.comment_and_send", args, "body")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pg, err := env.Store.Get(ctx, domain.Ref{Kind: "page", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	quote := tailorkit.StrArg(args, "quote")
	fullBody := body
	if quote != "" {
		fullBody = "> " + strings.ReplaceAll(quote, "\n", "\n> ") + "\n\n" + body
	}
	commentArgs := map[string]any{
		"targetKind": "page",
		"targetId":   id,
		"body":       fullBody,
	}
	if tid := strings.TrimSpace(pg.StringProp("taskId")); tid != "" {
		commentArgs["taskId"] = tid
	}
	if pid := strings.TrimSpace(pg.StringProp("projectId")); pid != "" {
		commentArgs["projectId"] = pid
	}
	cRes, err := env.Execute(ctx, "comment.add", commentArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneID := resolvePageAuthorPane(ctx, env, pg, tailorkit.StrArg(args, "paneId"))
	if paneID == "" {
		return tailorkit.Outcome{
			Message:  fmt.Sprintf("Saved comment on %s (no authoring pane to send to)", pg.Title()),
			Done:     map[string]any{"pageId": id, "comment": cRes.Done, "sent": false},
			Warnings: []string{"no authoring pane found for page; pass --pane-id to deliver"},
		}, nil
	}
	msg := fmt.Sprintf("Comment on page %q (`%s`):\n%s", pg.Title(), pg.ID, fullBody)
	sRes, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": msg})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Commented on %s and sent to pane %s", pg.Title(), paneID),
		Done:     map[string]any{"pageId": id, "comment": cRes.Done, "paneId": paneID, "sent": true, "send": sRes.Done},
		Warnings: sRes.Warnings,
	}, nil
}

func runPageOpenBrowser(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("page.open_browser", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pg, err := env.Store.Get(ctx, domain.Ref{Kind: "page", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	base := ""
	if env.WebBaseURL != nil {
		base = strings.TrimRight(strings.TrimSpace(env.WebBaseURL(ctx)), "/")
	}
	if base == "" {
		base = "http://127.0.0.1:7420"
	}
	pageURL := base + "/page/" + url.PathEscape(id)
	if env.OpenExternal != nil {
		env.OpenExternal(pageURL)
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Opened %s in browser -> %s", pg.Title(), pageURL),
		Done:     map[string]any{"pageId": id, "url": pageURL},
		UIEffect: "web.open",
	}, nil
}

func runPageAskUpdate(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("page.ask_update", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	instructions, err := tailorkit.ReqArg("page.ask_update", args, "instructions")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pg, err := env.Store.Get(ctx, domain.Ref{Kind: "page", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneID := resolvePageAuthorPane(ctx, env, pg, tailorkit.StrArg(args, "paneId"))
	if paneID == "" {
		return tailorkit.Outcome{}, fmt.Errorf("page %q has no authoring pane; pass --pane-id", pg.Title())
	}
	prompt := fmt.Sprintf("Please update custom page %q (`%s`) using `bright page update --id %s` (or MCP `page.update`):\n\n%s",
		pg.Title(), pg.ID, pg.ID, instructions)
	res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": prompt})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Asked pane %s to update page %s", paneID, pg.Title()),
		Done:     map[string]any{"pageId": id, "paneId": paneID, "instructions": instructions, "send": res.Done},
		Warnings: res.Warnings,
	}, nil
}
