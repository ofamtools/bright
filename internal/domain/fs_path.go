package domain

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CleanFSPath expands a leading ~ (via ResolveCwd) and cleans a filesystem path.
func CleanFSPath(raw string) string {
	resolved := strings.TrimSpace(ResolveCwd(raw))
	if resolved == "" {
		return ""
	}
	return filepath.Clean(resolved)
}

func shortFSPathHash(cleanPath string) string {
	sum := sha1.Sum([]byte(cleanPath))
	return hex.EncodeToString(sum[:])[:10]
}

// FileRecordID returns the canonical deterministic Mabuchii record ID for a file path.
func FileRecordID(rawPath string) string {
	clean := CleanFSPath(rawPath)
	if clean == "" {
		return ""
	}
	return "file-" + shortFSPathHash(clean)
}

// DirRecordID returns the canonical deterministic Mabuchii record ID for a directory path.
// Matches the ID scheme used by project.add_dir ("dir-" + sha1[:10]).
func DirRecordID(rawPath string) string {
	clean := CleanFSPath(rawPath)
	if clean == "" {
		return ""
	}
	return "dir-" + shortFSPathHash(clean)
}

// FSPathParts decomposes a filesystem path into its canonical full path, parent
// dirname, basename, and lowercase file extension (empty for directories).
func FSPathParts(rawPath string, isDir bool) (fullPath, dirName, baseName, ext string) {
	fullPath = CleanFSPath(rawPath)
	if fullPath == "" {
		return "", "", "", ""
	}
	dirName = filepath.Dir(fullPath)
	baseName = filepath.Base(fullPath)
	if baseName == "" || baseName == "." {
		baseName = fullPath
	}
	if !isDir {
		ext = strings.ToLower(filepath.Ext(baseName))
	}
	return fullPath, dirName, baseName, ext
}

// FormatFileSize formats a byte count into a compact human-readable label.
func FormatFileSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%dB", n)
	}
}

// FSRecordProps returns the canonical inspectable property map for a file or
// directory path, enriched with live os.FileInfo metadata when available.
func FSRecordProps(rawPath string, isDir bool, info os.FileInfo) map[string]any {
	fullPath, dirName, baseName, ext := FSPathParts(rawPath, isDir)
	if fullPath == "" {
		return map[string]any{}
	}
	if info != nil {
		isDir = info.IsDir()
		if isDir {
			ext = ""
		} else {
			ext = strings.ToLower(filepath.Ext(baseName))
		}
	}
	props := map[string]any{
		"title":    baseName,
		"path":     fullPath,
		"dirname":  dirName,
		"basename": baseName,
	}
	if !isDir {
		props["ext"] = ext
		if info != nil {
			props["sizeBytes"] = info.Size()
			props["size"] = FormatFileSize(info.Size())
		}
	}
	if info != nil {
		if !info.ModTime().IsZero() {
			props["modifiedAt"] = info.ModTime().UTC().Format(time.RFC3339)
		}
		if m := info.Mode().String(); m != "" {
			props["mode"] = m
		}
	}
	return props
}

// BuildFSRecord builds an inspectable `file` or `dir` domain.Record for rawPath.
// When existing is non-nil, user-edited stored properties (title, description,
// marked, tracked, starred, pinned, tags, projectId, etc.) are preserved and overlaid
// with live canonical path and stat metadata. A record that does not say counts as tracked.
func BuildFSRecord(rawPath string, isDir bool, info os.FileInfo, existing *Record) Record {
	if info != nil {
		isDir = info.IsDir()
	}
	fullPath, dirName, baseName, ext := FSPathParts(rawPath, isDir)
	kind := "file"
	id := FileRecordID(fullPath)
	if isDir {
		kind = "dir"
		id = DirRecordID(fullPath)
	}

	var rec Record
	if existing != nil {
		rec = existing.Clone()
		rec.Kind = kind
		if rec.ID == "" {
			rec.ID = id
		}
		if rec.Props == nil {
			rec.Props = map[string]any{}
		}
		if strings.TrimSpace(rec.StringProp("title")) == "" {
			rec.Props["title"] = baseName
		}
		if rec.Props["tracked"] == nil {
			rec.Props["tracked"] = true
		}
	} else {
		rec = Record{
			Kind: kind,
			ID:   id,
			Props: map[string]any{
				"title":   baseName,
				"marked":  false,
				"tracked": false,
			},
		}
	}

	rec.Props["path"] = fullPath
	rec.Props["dirname"] = dirName
	rec.Props["basename"] = baseName
	if !isDir {
		rec.Props["ext"] = ext
		if info != nil {
			rec.Props["sizeBytes"] = info.Size()
			rec.Props["size"] = FormatFileSize(info.Size())
		}
	}
	if info != nil {
		if !info.ModTime().IsZero() {
			rec.Props["modifiedAt"] = info.ModTime().UTC().Format(time.RFC3339)
		}
		if m := info.Mode().String(); m != "" {
			rec.Props["mode"] = m
		}
	}
	return rec
}
