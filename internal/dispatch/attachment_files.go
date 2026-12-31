package dispatch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// AttachmentFile is a file to keep, and what it belongs to. Without a MimeType its content says it.
type AttachmentFile struct {
	Data                       []byte
	Filename, MimeType, Source string
	TaskID, PaneID             string
}

// SaveAttachedFiles keeps a copy of each file on disk. The rest of a file is as in like.
func SaveAttachedFiles(ctx context.Context, st *store.Store, paths []string, like AttachmentFile) ([]domain.Record, error) {
	var out []domain.Record
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return out, fmt.Errorf("read %s: %w", path, err)
		}
		like.Data, like.Filename, like.MimeType = data, filepath.Base(path), ""
		rec, err := SaveAttachment(ctx, st, like)
		if err != nil {
			return out, err
		}
		out = append(out, rec)
	}
	if len(out) == 0 {
		return nil, errors.New("no readable files on clipboard")
	}
	return out, nil
}

// SaveAttachment keeps a copy of the file among the attachments of Mabuchii. The same content is kept once: the
// record that has it gets the task and the pane when it has none.
func SaveAttachment(ctx context.Context, st *store.Store, f AttachmentFile) (domain.Record, error) {
	sum := sha256.Sum256(f.Data)
	digest := hex.EncodeToString(sum[:])

	origFilename := strings.TrimSpace(f.Filename)
	ext := strings.ToLower(filepath.Ext(origFilename))
	mimeType := f.MimeType
	if mimeType == "" {
		mimeType = detectMimeType(f.Data, ext)
	}
	if ext == "" {
		ext = extensionForMime(mimeType)
	}

	// Deduplicate by content sha256 when an existing saved copy is still on disk.
	if existing, ok := findAttachmentBySHA256(ctx, st, digest); ok {
		existingPath := existing.StringProp("path")
		if fi, err := os.Stat(existingPath); err == nil && !fi.IsDir() {
			patch := map[string]any{}
			if f.TaskID != "" && existing.StringProp("taskId") == "" {
				patch["taskId"] = f.TaskID
			}
			if f.PaneID != "" && existing.StringProp("paneId") == "" {
				patch["paneId"] = f.PaneID
			}
			if len(patch) > 0 {
				if updated, err := st.Patch(ctx, existing.Ref(), patch); err == nil {
					existing = updated
				}
			}
			return existing, nil
		}
	}

	dir, err := AttachmentDir()
	if err != nil {
		return domain.Record{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return domain.Record{}, fmt.Errorf("create attachment dir: %w", err)
	}

	ts := time.Now().UTC().Format("20060102-150405")
	shortHash := digest[:8]
	filename, title := buildAttachmentFilename(ts, shortHash, origFilename, ext)
	savedPath := filepath.Join(dir, filename)
	if abs, err := filepath.Abs(savedPath); err == nil {
		savedPath = abs
	}

	if err := writeAttachmentAtomically(savedPath, f.Data); err != nil {
		return domain.Record{}, err
	}

	props := map[string]any{
		"title":     title,
		"filename":  filepath.Base(savedPath),
		"path":      savedPath,
		"mimeType":  mimeType,
		"sizeBytes": len(f.Data),
		"source":    f.Source,
		"sha256":    digest,
		"taskId":    f.TaskID,
		"paneId":    f.PaneID,
	}
	return st.Create(ctx, "attachment", "", props)
}

func findAttachmentBySHA256(ctx context.Context, st *store.Store, digest string) (domain.Record, bool) {
	recs, err := st.List(ctx, domain.Query{Kind: "attachment", IncludeArchived: true})
	if err != nil {
		return domain.Record{}, false
	}
	for _, r := range recs {
		if strings.EqualFold(r.StringProp("sha256"), digest) {
			return r, true
		}
	}
	return domain.Record{}, false
}

func writeAttachmentAtomically(dst string, data []byte) error {
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".att-*")
	if err != nil {
		return fmt.Errorf("create temp attachment: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write attachment: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("chmod attachment: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close attachment: %w", err)
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("install attachment: %w", err)
	}
	return nil
}

func buildAttachmentFilename(ts, shortHash, origFilename, ext string) (filename, title string) {
	ext = sanitizeExtension(ext)
	if origFilename != "" {
		base := filepath.Base(origFilename)
		origExt := filepath.Ext(base)
		stem := strings.TrimSuffix(base, origExt)
		if ext == "" {
			ext = sanitizeExtension(origExt)
		}
		cleanStem := sanitizeFilenameStem(stem)
		if cleanStem != "" {
			return fmt.Sprintf("%s-%s-%s%s", ts, shortHash, cleanStem, ext), cleanStem + ext
		}
	}
	name := fmt.Sprintf("clipboard-%s-%s%s", ts, shortHash, ext)
	return name, name
}

func sanitizeFilenameStem(stem string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range stem {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.':
			b.WriteRune(r)
			lastDash = false
		case r == '-' || unicode.IsSpace(r):
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 48 {
			break
		}
	}
	return strings.Trim(b.String(), "-.")
}

func sanitizeExtension(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" || ext == "." {
		return ""
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	var b strings.Builder
	b.WriteByte('.')
	for _, r := range ext[1:] {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
		if b.Len() >= 12 {
			break
		}
	}
	if b.Len() == 1 {
		return ""
	}
	return b.String()
}

// AttachmentDir resolves the XDG attachment storage directory:
// $XDG_DATA_HOME/mabuchii/attachments, falling back to ~/.local/share/mabuchii/attachments.
func AttachmentDir() (string, error) {
	return resolveAttachmentDir(os.Getenv, os.UserHomeDir)
}

func resolveAttachmentDir(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	if xdg := strings.TrimSpace(getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "mabuchii", "attachments"), nil
	}
	home, err := homeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory for attachments: %w", err)
	}
	home = strings.TrimSpace(home)
	if home == "" {
		return "", errors.New("empty home directory for attachments")
	}
	return filepath.Join(home, ".local", "share", "mabuchii", "attachments"), nil
}

var (
	extToMime = map[string]string{
		".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
		".gif": "image/gif", ".webp": "image/webp", ".tiff": "image/tiff", ".tif": "image/tiff",
		".svg": "image/svg+xml", ".pdf": "application/pdf", ".md": "text/markdown",
		".markdown": "text/markdown", ".json": "application/json",
		".txt": "text/plain", ".log": "text/plain", ".go": "text/plain",
		".ts": "text/plain", ".js": "text/plain", ".py": "text/plain",
		".sh": "text/plain", ".yaml": "text/plain", ".yml": "text/plain",
	}
	mimeToExt = map[string]string{
		"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif",
		"image/webp": ".webp", "image/tiff": ".tiff", "image/svg+xml": ".svg",
		"application/pdf": ".pdf", "application/json": ".json",
		"text/markdown": ".md", "text/plain": ".txt",
	}
)

func detectMimeType(data []byte, ext string) string {
	switch {
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return "image/png"
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp"
	case bytes.HasPrefix(data, []byte{'I', 'I', 0x2A, 0x00}) || bytes.HasPrefix(data, []byte{'M', 'M', 0x00, 0x2A}):
		return "image/tiff"
	case bytes.HasPrefix(data, []byte("%PDF-")):
		return "application/pdf"
	}
	if m, ok := extToMime[strings.ToLower(ext)]; ok {
		return m
	}
	if len(data) > 0 {
		detected, _, _ := strings.Cut(http.DetectContentType(data), ";")
		return strings.TrimSpace(detected)
	}
	return "application/octet-stream"
}

func extensionForMime(mimeType string) string {
	if ext, ok := mimeToExt[strings.ToLower(strings.TrimSpace(mimeType))]; ok {
		return ext
	}
	return ".bin"
}
