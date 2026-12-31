package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/view"
)

// rememberVirtualFS registers a browsed/viewed `file` or `dir` record in memory
// so Show, Inspector, and subsequent real actions can resolve it without writing
// a SQLite record just for browsing or viewing.
func (a *App) rememberVirtualFS(rec domain.Record) {
	if rec.Kind != "file" && rec.Kind != "dir" {
		return
	}
	clean := domain.CleanFSPath(rec.StringProp("path"))
	if clean == "" || rec.ID == "" {
		return
	}
	if a.virtualFS == nil {
		a.virtualFS = map[domain.Ref]string{}
	}
	a.virtualFS[rec.Ref()] = clean
}

// virtualFSRecord builds an in-memory `file` or `dir` record for a previously
// remembered filesystem ref when it has not been materialized into SQLite.
func (a *App) virtualFSRecord(ref domain.Ref) (domain.Record, bool) {
	if (ref.Kind != "file" && ref.Kind != "dir") || a.virtualFS == nil {
		return domain.Record{}, false
	}
	rawPath, ok := a.virtualFS[ref]
	if !ok || rawPath == "" {
		return domain.Record{}, false
	}
	info, _ := os.Stat(rawPath)
	return domain.BuildFSRecord(rawPath, ref.Kind == "dir", info, nil), true
}

// materializeVirtualFS persists an in-memory file/dir ref into SQLite when the
// user performs a real write action on it.
func (a *App) materializeVirtualFS(ref domain.Ref) (domain.Record, bool) {
	if (ref.Kind != "file" && ref.Kind != "dir") || a.store == nil {
		return domain.Record{}, false
	}
	if existing, err := a.stored(context.Background(), ref); err == nil {
		return existing, true
	}
	vrec, ok := a.virtualFSRecord(ref)
	if !ok {
		return domain.Record{}, false
	}
	return a.ensureFocusedFSRecord(vrec), true
}

// applyPagePatch persists a page.Patch effect, materializing in-memory file/dir
// records on first write and routing single-property edits through record.set.
func (a *App) applyPagePatch(p page.Page, e page.Patch) {
	if e.Ref.Kind == "file" || e.Ref.Kind == "dir" {
		a.materializeVirtualFS(e.Ref)
	}
	if a.patchesSoon(p, e) {
		return
	}
	a.savedFirst()
	err := a.patchNow(a.writeOriginCtx(), e)
	if err != nil && e.Status {
		a.ui.setStatus(a.store.NotSaved(context.Background(), e.Ref, err).Error(), true)
	}
	a.refreshCacheIfNeeded()
	if e.Action != "" {
		a.do(p, page.Finished{Action: e.Action, Err: err})
	}
}

// patchNow saves a page.Patch. It touches nothing of the window, so the writer can run it too.
func (a *App) patchNow(ctx context.Context, e page.Patch) (err error) {
	routed := false
	if a.dispatcher != nil && len(e.Props) == 1 {
		if _, nounErr := a.store.Get(ctx, domain.Ref{Kind: "noun", ID: e.Ref.Kind}); nounErr == nil {
			for k, v := range e.Props {
				if v != nil {
					_, err = a.dispatcher.Execute(ctx, "record.set", map[string]any{
						"kind":  e.Ref.Kind,
						"id":    e.Ref.ID,
						"key":   k,
						"value": v,
					})
					routed = true
				}
			}
		}
	}
	if !routed {
		_, err = a.store.Patch(ctx, e.Ref, e.Props)
	}
	return err
}

// ensureFocusedFSRecord materializes an untracked focused `file` or `dir`
// record into the store before running real mutating record actions (edit,
// star, pin, mark, tag, relate, project/task assign) so every Mabuchii capability
// works seamlessly from Files and Show without persisting merely browsed files.
func (a *App) ensureFocusedFSRecord(rec domain.Record) domain.Record {
	if (rec.Kind != "file" && rec.Kind != "dir") || a.store == nil {
		return rec
	}
	rawPath := strings.TrimSpace(rec.StringProp("path"))
	if rawPath == "" {
		return rec
	}
	ctx := a.writeOriginCtx()
	if existing, err := a.stored(ctx, rec.Ref()); err == nil {
		return existing
	}
	args := map[string]any{"path": rawPath}
	if pid := a.ui.activeProjectID(); pid != "" {
		args["projectId"] = pid
	}
	res, err := a.execute(ctx, rec.Kind+".track", args)
	if err != nil {
		return rec
	}
	a.reloadCache()
	if created, ok := res.Data.(domain.Record); ok && !created.Ref().IsZero() {
		return created
	}
	if existing, err := a.stored(ctx, rec.Ref()); err == nil {
		return existing
	}
	return rec
}

// prepareSyntheticAction handles path enrichment and lazy materialization for synthetic
// records (untracked files/dirs and unpersisted live panes) before executing an action.
// Returns (record, true) when the action was handled/aborted cleanly with a status message.
func (a *App) prepareSyntheticAction(actionID string, args map[string]any, rec domain.Record) (domain.Record, bool) {
	isFSRecord := rec.Kind == "file" || rec.Kind == "dir"
	recPath := strings.TrimSpace(rec.StringProp("path"))
	if recPath != "" {
		if strings.HasPrefix(actionID, "file.") || strings.HasPrefix(actionID, "dir.") ||
			strings.HasPrefix(actionID, "image.") || strings.HasPrefix(actionID, "clipboard.") ||
			strings.HasPrefix(actionID, "attachment.") || strings.HasPrefix(actionID, "place.") {
			if _, hasPath := args["path"]; !hasPath {
				args["path"] = recPath
			}
			if _, hasProj := args["projectId"]; !hasProj && isFSRecord {
				if pid := a.ui.activeProjectID(); pid != "" {
					args["projectId"] = pid
				}
			}
			return rec, false
		}
		if isFSRecord {
			switch actionID {
			case "record.open", "record.show":
				a.rememberVirtualFS(rec)
			case "record.copy", "record.copy_title", "record.copy_id", "record.copy_ref", "record.copy_markdown", "record.copy_prop":
				// In-memory only: copy without persisting a SQLite record.
			case "record.delete":
				if a.store != nil {
					if _, err := a.stored(context.Background(), rec.Ref()); err != nil {
						a.ui.setStatus("Not tracked in Mabuchii (in-memory only)", false)
						return rec, true
					}
				}
			case "record.set":
				// Only materialize on direct key/value writes; opening the edit form stays
				// in-memory until the user actually commits a field change.
				if strings.TrimSpace(domain.FormatValue(args["key"])) != "" {
					rec = a.ensureFocusedFSRecord(rec)
				} else {
					a.rememberVirtualFS(rec)
				}
			case "record.toggle_star", "record.toggle_pin",
				"record.toggle_mark",
				"relation.add", "tag.set", "project.assign", "project.capture", "task.assign":
				rec = a.ensureFocusedFSRecord(rec)
			}
			return rec, false
		}
	}
	if rec.Kind == "pane" {
		switch actionID {
		case "record.delete":
			if a.store != nil {
				if _, err := a.stored(context.Background(), rec.Ref()); err != nil {
					a.ui.setStatus("Live pane is not persisted yet", false)
					return rec, true
				}
			}
		case "record.set":
			if strings.TrimSpace(domain.FormatValue(args["key"])) != "" {
				rec = a.ensurePersistedPaneRecord(rec)
			}
		case "record.toggle_star", "record.toggle_pin",
			"record.toggle_mark",
			"relation.add", "tag.set", "project.assign", "project.capture", "task.assign":
			rec = a.ensurePersistedPaneRecord(rec)
		}
	}
	return rec, false
}

func (a *App) openDirInFilesPage(rawPath string) {
	clean := domain.CleanFSPath(rawPath)
	if clean == "" {
		return
	}
	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		a.ui.setStatus("Directory not found: "+clean, true)
		return
	}
	a.pushNavHistory()
	a.openHostedPage(pageFiles, page.Show{
		Record: domain.Record{Kind: "dir", ID: domain.DirRecordID(clean), Props: map[string]any{"path": clean}},
	})
}

// enrichFSShowRoot overlays live path parts and (for text/markdown files) a
// bounded in-memory content preview onto a Show root without writing large
// file bodies into SQLite.
func enrichFSShowRoot(rec domain.Record, plain bool, readFileKey string) domain.Record {
	if rec.Kind != "file" && rec.Kind != "dir" {
		return rec
	}
	rawPath := domain.CleanFSPath(rec.StringProp("path"))
	if rawPath == "" {
		return rec
	}
	info, statErr := os.Stat(rawPath)
	isDir := rec.Kind == "dir"
	if statErr == nil {
		isDir = info.IsDir()
	}
	enriched := domain.BuildFSRecord(rawPath, isDir, info, &rec)
	if rec.Kind != "file" {
		return enriched
	}
	if statErr != nil {
		enriched.Props["content"] = fmt.Sprintf("_File unavailable on disk: %s_", statErr.Error())
		return enriched
	}
	if info.IsDir() {
		return enriched
	}
	if content := readFilePreviewMarkdown(rawPath, info.Size(), plain, readFileKey); content != "" {
		enriched.Props["content"] = content
	}
	return enriched
}

// The page of a file shows its beginning. The reader shows all of it.
const (
	shownFileBytes = 128 * 1024
	shownFileLines = 200
)

func readFilePreviewMarkdown(path string, size int64, plain bool, readFileKey string) string {
	text, cut, err := domain.ReadFSText(path, shownFileBytes)
	if errors.Is(err, domain.ErrNotText) {
		return fmt.Sprintf("_Binary file (%s)_", domain.FormatFileSize(size))
	}
	if err != nil {
		return fmt.Sprintf("_Unable to read file: %s_", err.Error())
	}
	out := view.FileBlock(path, text, shownFileLines, plain)
	if cut {
		if readFileKey != "" {
			out += "\n\n_The file goes on. " + readFileKey + " reads all of it._"
		} else {
			out += "\n\n_The file goes on._"
		}
	}
	return out
}
