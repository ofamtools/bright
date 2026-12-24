package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/page/input"
)

// ClipboardKind classifies the content captured from the OS clipboard.
type ClipboardKind string

const (
	ClipboardEmpty ClipboardKind = ""
	ClipboardImage ClipboardKind = "image"
	ClipboardFile  ClipboardKind = "file"
	ClipboardText  ClipboardKind = "text"
)

// ClipboardPayload is a value object describing one clipboard capture.
type ClipboardPayload struct {
	Kind     ClipboardKind
	Data     []byte
	Files    []string
	Text     string
	Filename string
	MimeType string
	Source   string
}

// ClipboardReader captures the current system clipboard payload.
type ClipboardReader func() (ClipboardPayload, error)

var (
	clipboardReaderMu sync.RWMutex
	clipboardReaderFn ClipboardReader = readSystemClipboard
)

// SetClipboardReader overrides the clipboard reader (for deterministic tests)
// and returns a function that restores the previous reader.
func SetClipboardReader(fn ClipboardReader) func() {
	clipboardReaderMu.Lock()
	prev := clipboardReaderFn
	if fn == nil {
		clipboardReaderFn = readSystemClipboard
	} else {
		clipboardReaderFn = fn
	}
	clipboardReaderMu.Unlock()
	return func() {
		clipboardReaderMu.Lock()
		clipboardReaderFn = prev
		clipboardReaderMu.Unlock()
	}
}

func currentClipboardReader() ClipboardReader {
	clipboardReaderMu.RLock()
	fn := clipboardReaderFn
	clipboardReaderMu.RUnlock()
	if fn == nil {
		return readSystemClipboard
	}
	return fn
}

func (u *uiState) activeOverlay() overlayKind { return u.overlay }

// AttachmentDir resolves the XDG attachment storage directory:
// $XDG_DATA_HOME/bright/attachments, falling back to ~/.local/share/bright/attachments.
func AttachmentDir() (string, error) {
	return resolveAttachmentDir(os.Getenv, os.UserHomeDir)
}

func resolveAttachmentDir(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	if xdg := strings.TrimSpace(getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "bright", "attachments"), nil
	}
	home, err := homeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory for attachments: %w", err)
	}
	home = strings.TrimSpace(home)
	if home == "" {
		return "", errors.New("empty home directory for attachments")
	}
	return filepath.Join(home, ".local", "share", "bright", "attachments"), nil
}

// FormatAttachmentToken formats "@<abs_path>" with single-space padding on both sides
// while avoiding double spaces at start/end or next to existing whitespace.
func FormatAttachmentToken(existingBefore, existingAfter, absPath string) string {
	clean := strings.TrimSpace(absPath)
	clean = strings.TrimPrefix(clean, "@")
	if clean == "" {
		return ""
	}
	token := "@" + clean
	var b strings.Builder
	if existingBefore != "" && !endsWithWhitespace(existingBefore) {
		b.WriteByte(' ')
	}
	b.WriteString(token)
	if existingAfter == "" || !startsWithWhitespace(existingAfter) {
		b.WriteByte(' ')
	}
	return b.String()
}

func endsWithWhitespace(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s)
	return unicode.IsSpace(r)
}

func startsWithWhitespace(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsSpace(r)
}

func textAroundCaret(text string, cursor int) (before, after string) {
	runes := []rune(text)
	cur := max(0, min(cursor, len(runes)))
	return string(runes[:cur]), string(runes[cur:])
}

func (a *App) activeInputPage() (*input.Page, bool) {
	if a.ui.activeOverlay() != overlayInput {
		return nil, false
	}
	p, ok := a.hosted.modal(overlayInput)
	if !ok {
		return nil, false
	}
	ip, ok := p.(*input.Page)
	return ip, ok
}

// handleClipboardAttach handles a global paste key (ctrl+v) across all 3 contexts:
// attached live pane, insert-mode text field, and normal mode outside textboxes.
func (a *App) handleClipboardAttach(k keymap.Key) bool {
	if k.Name != "ctrl+v" {
		return false
	}
	raw := k.Raw
	if len(raw) == 0 {
		raw = []byte{0x16}
	}
	_, _ = a.pasteClipboardAttachmentWith(currentClipboardReader(), raw)
	return true
}

// pasteClipboardAttachment captures the OS clipboard, persists a deduplicated copy under
// the XDG attachments directory, records a first-class `attachment` record in the store,
// and routes the result based on focus (insert-mode text field, live pane, or normal mode).
func (a *App) pasteClipboardAttachment() ([]domain.Record, error) {
	return a.pasteClipboardAttachmentWith(currentClipboardReader(), []byte{0x16})
}

func (a *App) pasteClipboardAttachmentWith(read ClipboardReader, paneRaw []byte) ([]domain.Record, error) {
	if read == nil {
		read = readSystemClipboard
	}
	payload, err := read()
	if err != nil {
		if _, attached := a.ui.attachedTerminal(); attached {
			a.forwardRawToAttachedPane(paneRaw)
		}
		a.setStatus("Clipboard read failed: "+err.Error(), true)
		return nil, err
	}

	// Promote file:// URLs or existing local file paths supplied as text to ClipboardFile.
	if payload.Kind == ClipboardText && strings.TrimSpace(payload.Text) != "" {
		if files := parseClipboardFilePaths(payload.Text); len(files) > 0 {
			payload = ClipboardPayload{
				Kind:   ClipboardFile,
				Files:  files,
				Source: cmpSource(payload.Source, "clipboard_path"),
			}
		}
	}

	// Context 1: Attached live terminal pane — capture & record attachment AND still pass keys to pane.
	if paneID, attached := a.ui.attachedTerminal(); attached {
		pane, ok := a.resolveAttachedPane(paneID)
		var records []domain.Record
		var capErr error
		if payload.Kind == ClipboardImage || payload.Kind == ClipboardFile {
			records, capErr = a.persistClipboardPayload(payload, pane.TaskID, pane.ID)
			if capErr != nil {
				a.setStatus("Attachment save failed: "+capErr.Error(), true)
			} else if len(records) > 0 {
				a.setStatus(formatAttachmentToast(records), false)
			}
		}
		if ok && a.mux != nil && len(paneRaw) > 0 {
			_ = a.mux.Write(pane.ID, paneRaw)
		}
		return records, capErr
	}

	if payload.Kind == ClipboardEmpty {
		a.setStatus("Clipboard is empty", false)
		return nil, nil
	}

	taskID, paneID := a.attachmentContextIDs()

	// Context 2: Focused text field in insert mode (Form, Input, Composer, Reply, Tasks inline edit, search/overlay).
	if insertFn, ok := a.activeInsertTextTarget(); ok {
		if payload.Kind == ClipboardText {
			insertFn(payload.Text, false)
			return nil, nil
		}
		records, err := a.persistClipboardPayload(payload, taskID, paneID)
		if err != nil {
			a.setStatus("Attachment save failed: "+err.Error(), true)
			return nil, err
		}
		for _, rec := range records {
			if p := rec.StringProp("path"); p != "" {
				insertFn(p, true)
			}
		}
		if len(records) > 0 {
			a.setStatus(formatAttachmentToast(records), false)
		}
		return records, nil
	}

	// Context 3: Outside any text box (normal mode) — capture & save everything (images, files, and text).
	records, err := a.persistClipboardPayload(payload, taskID, paneID)
	if err != nil {
		a.setStatus("Attachment save failed: "+err.Error(), true)
		return nil, err
	}
	if len(records) > 0 {
		a.setStatus(formatAttachmentToast(records), false)
	}
	return records, nil
}

func (a *App) forwardRawToAttachedPane(raw []byte) {
	if len(raw) == 0 || a.mux == nil {
		return
	}
	paneID, attached := a.ui.attachedTerminal()
	if !attached {
		return
	}
	if pane, ok := a.resolveAttachedPane(paneID); ok && pane.ID != "" {
		_ = a.mux.Write(pane.ID, raw)
	}
}

func (a *App) resolveAttachedPane(paneID string) (mux.PaneInfo, bool) {
	if a.mux == nil {
		return mux.PaneInfo{}, false
	}
	if paneID != "" {
		if p, ok := a.mux.Get(paneID); ok {
			return a.enrichPaneInfo(p), true
		}
	}
	panes := a.visibleWorkspacePanes()
	if len(panes) == 0 {
		panes = a.mux.List()
	}
	if len(panes) == 0 {
		return mux.PaneInfo{}, false
	}
	return a.enrichPaneInfo(panes[clampIdx(a.agentPane(), len(panes))]), true
}

func (a *App) attachmentContextIDs() (taskID, paneID string) {
	if a.replyFocused() {
		if t, open := a.reply.Target(); open && a.store != nil {
			if rec, err := a.store.Get(context.Background(), t.Thread); err == nil {
				if rec.Kind == "pane" {
					paneID = rec.ID
				} else {
					paneID = rec.StringProp("paneId")
				}
				if rec.Kind == "task" {
					taskID = rec.ID
				} else {
					taskID = rec.StringProp("taskId")
				}
			}
		}
		return taskID, paneID
	}
	if a.ui.currentPage() == pageFeed && !a.ui.hasOverlay() {
		taskID = a.composer.Task()
		paneID = a.composer.Target()
	}
	if rec, ok := a.focusedRecord(); ok {
		if taskID == "" {
			if rec.Kind == "task" {
				taskID = rec.ID
			} else {
				taskID = rec.StringProp("taskId")
			}
		}
		if paneID == "" {
			if rec.Kind == "pane" {
				paneID = rec.ID
			} else {
				paneID = rec.StringProp("paneId")
			}
		}
	}
	return taskID, paneID
}

// activeInsertTextTarget returns an insertion callback when keyboard focus is inside
// an editable text field in insert mode.
func (a *App) activeInsertTextTarget() (func(value string, isAttachment bool), bool) {
	// 1. Reply box
	if a.replyFocused() {
		return func(value string, isAttachment bool) {
			ins := value
			if isAttachment {
				cur, _ := a.reply.Caret()
				before, after := textAroundCaret(a.reply.Text(), cur)
				ins = FormatAttachmentToken(before, after, value)
			}
			for _, r := range ins {
				a.reply.Type(r)
			}
		}, true
	}

	// 2. Input dialog in insert mode
	if ip, ok := a.activeInputPage(); ok && ip.Facts(nil).Editing {
		return func(value string, isAttachment bool) {
			ins := value
			if isAttachment {
				before, after := ip.TextAroundCaret()
				ins = FormatAttachmentToken(before, after, value)
			}
			ip.InsertText(ins)
		}, true
	}

	// 3. Form modal text field in insert mode
	if fp, ok := a.activeFormPage(); ok && fp.EditingText() {
		return func(value string, isAttachment bool) {
			ins := value
			if isAttachment {
				before, after := fp.EditTextAroundCaret()
				ins = FormatAttachmentToken(before, after, value)
			}
			fp.InsertEditText(ins)
		}, true
	}

	if a.inputMode() != "insert" {
		return nil, false
	}

	// 4. Generic input buffers (palette, actions, inline search bar)
	if buf := a.inputBuffer(); buf != nil {
		return func(value string, isAttachment bool) {
			ins := value
			if isAttachment {
				before, after := textAroundCaret(buf.String(), buf.Cursor())
				ins = FormatAttachmentToken(before, after, value)
			}
			buf.InsertText(ins)
			a.afterInput(buf)
		}, true
	}

	// 5. Feed composer in insert mode
	if a.ui.currentPage() == pageFeed && !a.ui.hasOverlay() && a.pageEditing() {
		return func(value string, isAttachment bool) {
			ins := value
			if isAttachment {
				before, after := a.composer.TextAroundCaret()
				ins = FormatAttachmentToken(before, after, value)
			}
			a.composer.Insert(ins)
			a.saveComposerDraft()
		}, true
	}

	// 6. Tasks modal inline editing or any other hosted page in insert mode (e.g. Tasks outliner, Tasks Hub composer)
	if a.tasksModalOpen() {
		if f, ok := a.modalFacts(overlayTasks); ok && f.Editing {
			return a.pageTypeInsertTarget(), true
		}
		return nil, false
	}
	if a.pageEditing() || a.pageSearching() {
		return a.pageTypeInsertTarget(), true
	}
	return nil, false
}

func (a *App) pageTypeInsertTarget() func(value string, isAttachment bool) {
	return func(value string, isAttachment bool) {
		ins := value
		if isAttachment {
			at, size, _ := a.pageCaret()
			before, after := "", ""
			if at > 0 {
				before = "x"
			}
			if at < size {
				after = "x"
			}
			ins = FormatAttachmentToken(before, after, value)
		}
		for _, r := range ins {
			a.pageType(r)
		}
	}
}

func (a *App) persistClipboardPayload(payload ClipboardPayload, taskID, paneID string) ([]domain.Record, error) {
	ctx := context.Background()
	switch payload.Kind {
	case ClipboardImage:
		if len(payload.Data) == 0 {
			return nil, errors.New("clipboard image is empty")
		}
		rec, err := a.saveAttachmentBytes(ctx, payload.Data, payload.Filename, payload.MimeType, cmpSource(payload.Source, "clipboard_image"), taskID, paneID)
		if err != nil {
			return nil, err
		}
		return []domain.Record{rec}, nil

	case ClipboardFile:
		var out []domain.Record
		for _, path := range payload.Files {
			rec, err := a.saveAttachmentFile(ctx, path, cmpSource(payload.Source, "clipboard_file"), taskID, paneID)
			if err != nil {
				return out, err
			}
			out = append(out, rec)
		}
		if len(out) == 0 {
			return nil, errors.New("no readable files on clipboard")
		}
		return out, nil

	case ClipboardText:
		if payload.Text == "" {
			return nil, nil
		}
		rec, err := a.saveAttachmentBytes(ctx, []byte(payload.Text), payload.Filename, cmpSource(payload.MimeType, "text/plain"), cmpSource(payload.Source, "clipboard_text"), taskID, paneID)
		if err != nil {
			return nil, err
		}
		return []domain.Record{rec}, nil
	default:
		return nil, nil
	}
}

func (a *App) saveAttachmentFile(ctx context.Context, srcPath, source, taskID, paneID string) (domain.Record, error) {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return domain.Record{}, fmt.Errorf("read %s: %w", srcPath, err)
	}
	base := filepath.Base(srcPath)
	mimeType := detectMimeType(data, filepath.Ext(base))
	return a.saveAttachmentBytes(ctx, data, base, mimeType, source, taskID, paneID)
}

func (a *App) saveAttachmentBytes(ctx context.Context, data []byte, origFilename, mimeType, source, taskID, paneID string) (domain.Record, error) {
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])

	origFilename = strings.TrimSpace(origFilename)
	ext := strings.ToLower(filepath.Ext(origFilename))
	if mimeType == "" {
		mimeType = detectMimeType(data, ext)
	}
	if ext == "" {
		ext = extensionForMime(mimeType)
	}

	// Deduplicate by content sha256 when an existing saved copy is still on disk.
	if existing, ok := a.findAttachmentBySHA256(ctx, digest); ok {
		existingPath := existing.StringProp("path")
		if fi, err := os.Stat(existingPath); err == nil && !fi.IsDir() {
			patch := map[string]any{}
			if taskID != "" && existing.StringProp("taskId") == "" {
				patch["taskId"] = taskID
			}
			if paneID != "" && existing.StringProp("paneId") == "" {
				patch["paneId"] = paneID
			}
			if len(patch) > 0 && a.store != nil {
				if updated, err := a.store.Patch(ctx, existing.Ref(), patch); err == nil {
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

	if err := writeAttachmentAtomically(savedPath, data); err != nil {
		return domain.Record{}, err
	}

	props := map[string]any{
		"title":     title,
		"filename":  filepath.Base(savedPath),
		"path":      savedPath,
		"mimeType":  mimeType,
		"sizeBytes": len(data),
		"source":    source,
		"sha256":    digest,
		"taskId":    taskID,
		"paneId":    paneID,
	}
	if a.store == nil {
		return domain.Record{Kind: "attachment", Props: props}, nil
	}
	return a.store.Create(ctx, "attachment", "", props)
}

func (a *App) findAttachmentBySHA256(ctx context.Context, digest string) (domain.Record, bool) {
	if a.store == nil || digest == "" {
		return domain.Record{}, false
	}
	recs, err := a.store.List(ctx, domain.Query{Kind: "attachment", IncludeArchived: true})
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

func formatAttachmentToast(records []domain.Record) string {
	if len(records) == 0 {
		return ""
	}
	if len(records) == 1 {
		rec := records[0]
		name := rec.StringProp("title")
		if name == "" {
			name = rec.StringProp("filename")
		}
		return fmt.Sprintf("Attached %s -> @%s", name, rec.StringProp("path"))
	}
	return fmt.Sprintf("Attached %d files (latest: @%s)", len(records), records[len(records)-1].StringProp("path"))
}

func cmpSource(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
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

// parseClipboardFilePaths resolves file:// URLs or existing local file paths (one per line).
// Returns nil if any non-empty line is not an existing regular file.
func parseClipboardFilePaths(raw string) []string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var out []string
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		candidate, ok := resolveExistingFilePath(s)
		if !ok {
			return nil
		}
		out = append(out, candidate)
	}
	return out
}

func resolveExistingFilePath(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && ((s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"')) {
		s = s[1 : len(s)-1]
	}
	if strings.HasPrefix(s, "file://") {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "file" {
			return "", false
		}
		decoded, err := url.PathUnescape(u.Path)
		if err == nil && decoded != "" {
			s = decoded
		} else {
			s = u.Path
		}
	} else {
		// Unescape common shell-dragged path escapes (e.g. "/path/my\ file.png").
		s = strings.ReplaceAll(s, `\ `, " ")
		if strings.HasPrefix(s, "~/") {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				s = filepath.Join(home, s[2:])
			}
		}
	}
	if !filepath.IsAbs(s) {
		return "", false
	}
	fi, err := os.Stat(s)
	if err != nil || fi.IsDir() {
		return "", false
	}
	return filepath.Clean(s), true
}

func readSystemClipboard() (ClipboardPayload, error) {
	if runtime.GOOS == "darwin" {
		return readMacOSClipboard()
	}
	return readGenericClipboard()
}

func readMacOSClipboard() (ClipboardPayload, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// 1. Check for Finder-copied file URLs via AppKit NSPasteboard.
	if files := readMacOSFileURLs(ctx); len(files) > 0 {
		return ClipboardPayload{
			Kind:   ClipboardFile,
			Files:  files,
			Source: "clipboard_file",
		}, nil
	}

	// 2. Check for clipboard image via pngpaste (fast path) or AppKit PNG/TIFF fallback.
	if img, ok := readMacOSImage(ctx); ok {
		return ClipboardPayload{
			Kind:     ClipboardImage,
			Data:     img,
			MimeType: detectMimeType(img, ".png"),
			Source:   "clipboard_image",
		}, nil
	}

	// 3. Fallback to plain text / file:// URL / local path via pbpaste.
	out, err := exec.CommandContext(ctx, "pbpaste").Output()
	if err != nil {
		return ClipboardPayload{}, err
	}
	text := string(out)
	if strings.TrimSpace(text) == "" {
		return ClipboardPayload{Kind: ClipboardEmpty}, nil
	}
	if files := parseClipboardFilePaths(text); len(files) > 0 {
		return ClipboardPayload{
			Kind:   ClipboardFile,
			Files:  files,
			Source: "clipboard_path",
		}, nil
	}
	return ClipboardPayload{
		Kind:   ClipboardText,
		Text:   text,
		Source: "clipboard_text",
	}, nil
}

func readMacOSFileURLs(ctx context.Context) []string {
	script := `ObjC.import('AppKit');
var pb = $.NSPasteboard.generalPasteboard;
var opts = $({NSPasteboardURLReadingFileURLsOnlyKey: true});
var urls = pb.readObjectsForClassesOptions($([$.NSURL]), opts);
var out = [];
if (urls) {
  for (var i = 0; i < urls.count; i++) {
    var u = urls.objectAtIndex(i);
    if (u.isFileURL) out.push(ObjC.unwrap(u.path));
  }
}
out.join("\n");`
	out, err := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", script).Output()
	if err != nil {
		return nil
	}
	return parseClipboardFilePaths(string(out))
}

func readMacOSImage(ctx context.Context) ([]byte, bool) {
	if pngpaste, err := exec.LookPath("pngpaste"); err == nil && pngpaste != "" {
		if out, err := exec.CommandContext(ctx, pngpaste, "-").Output(); err == nil && len(out) > 0 {
			return out, true
		}
	}
	tmp, err := os.CreateTemp("", "bright-clip-*.png")
	if err != nil {
		return nil, false
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	script := `ObjC.import('AppKit');
function run(argv) {
  var outPath = argv[0];
  var pb = $.NSPasteboard.generalPasteboard;
  var data = pb.dataForType($.NSPasteboardTypePNG);
  if (!data || data.length === 0) {
    var tiff = pb.dataForType($.NSPasteboardTypeTIFF);
    if (tiff && tiff.length > 0) {
      var rep = $.NSBitmapImageRep.imageRepWithData(tiff);
      if (rep) data = rep.representationUsingTypeProperties($.NSBitmapImageFileTypePNG, $({}));
    }
  }
  if (data && data.length > 0) {
    data.writeToFileAtomically(outPath, true);
    return "ok";
  }
  return "";
}`
	out, err := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", script, "--", tmpPath).Output()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		return nil, false
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}

func readGenericClipboard() (ClipboardPayload, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, spec := range []struct {
		bin     string
		imgArgs []string
		txtArgs []string
	}{
		{"wl-paste", []string{"--type", "image/png"}, []string{"--no-newline"}},
		{"xclip", []string{"-selection", "clipboard", "-t", "image/png", "-o"}, []string{"-selection", "clipboard", "-o"}},
	} {
		bin, err := exec.LookPath(spec.bin)
		if err != nil || bin == "" {
			continue
		}
		if img, err := exec.CommandContext(ctx, bin, spec.imgArgs...).Output(); err == nil && len(img) > 0 {
			return ClipboardPayload{Kind: ClipboardImage, Data: img, MimeType: "image/png", Source: "clipboard_image"}, nil
		}
		if txt, err := exec.CommandContext(ctx, bin, spec.txtArgs...).Output(); err == nil && len(txt) > 0 {
			if files := parseClipboardFilePaths(string(txt)); len(files) > 0 {
				return ClipboardPayload{Kind: ClipboardFile, Files: files, Source: "clipboard_path"}, nil
			}
			return ClipboardPayload{Kind: ClipboardText, Text: string(txt), Source: "clipboard_text"}, nil
		}
	}
	return ClipboardPayload{Kind: ClipboardEmpty}, nil
}
