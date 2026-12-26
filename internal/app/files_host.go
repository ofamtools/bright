package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"bright/internal/domain"
	"bright/internal/page"
)

// ensureFocusedFSRecord materializes an untracked focused `file` or `dir`
// record into the store before running universal record actions (edit, show,
// star, pin, mark, tag, relate, project/task assign, copy, archive) so every
// Bright capability works seamlessly from the Files page.
func (a *App) ensureFocusedFSRecord(rec domain.Record) domain.Record {
	if (rec.Kind != "file" && rec.Kind != "dir") || a.store == nil {
		return rec
	}
	rawPath := strings.TrimSpace(rec.StringProp("path"))
	if rawPath == "" {
		return rec
	}
	ctx := context.Background()
	if existing, err := a.store.Get(ctx, rec.Ref()); err == nil {
		return existing
	}
	args := map[string]any{"path": rawPath}
	if pid := a.activeProjectID(); pid != "" {
		args["projectId"] = pid
	}
	res, err := a.dispatcher.Execute(ctx, rec.Kind+".track", args)
	if err != nil {
		return rec
	}
	a.reloadCache()
	if created, ok := res.Data.(domain.Record); ok && !created.Ref().IsZero() {
		return created
	}
	if existing, err := a.store.Get(ctx, rec.Ref()); err == nil {
		return existing
	}
	return rec
}

func (a *App) openDirInFilesPage(rawPath string) {
	clean := domain.CleanFSPath(rawPath)
	if clean == "" {
		return
	}
	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		a.setStatus("Directory not found: "+clean, true)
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
func enrichFSShowRoot(rec domain.Record) domain.Record {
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
	if content := readFilePreviewMarkdown(rawPath, info.Size()); content != "" {
		enriched.Props["content"] = content
	}
	return enriched
}

func readFilePreviewMarkdown(path string, size int64) string {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Sprintf("_Unable to read file: %s_", err.Error())
	}
	defer f.Close()
	const maxBytes = 24 * 1024
	buf, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return fmt.Sprintf("_Unable to read file: %s_", err.Error())
	}
	if !utf8.Valid(buf) || slices.Contains(buf, 0) {
		return fmt.Sprintf("_Binary file (%s)_", domain.FormatFileSize(size))
	}
	text := strings.ReplaceAll(string(buf), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	truncated := len(buf) == maxBytes
	if len(lines) > 200 {
		lines = lines[:200]
		truncated = true
	}
	body := strings.Join(lines, "\n")
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".md" || ext == ".markdown" {
		if truncated {
			return body + "\n\n_… (preview truncated)_"
		}
		return body
	}
	lang := strings.TrimPrefix(ext, ".")
	out := "```" + lang + "\n" + body + "\n```"
	if truncated {
		out += "\n\n_… (preview truncated)_"
	}
	return out
}
