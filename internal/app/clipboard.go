package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/input"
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

func (o *overlays) activeInputPage() (*input.Page, bool) {
	if o.ui.currentOverlay() != overlayInput {
		return nil, false
	}
	p, ok := o.hosted.modal(overlayInput)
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
		a.ui.setStatus("Clipboard read failed: "+err.Error(), true)
		return nil, err
	}

	// Promote file:// URLs or existing local file paths supplied as text to ClipboardFile.
	if payload.Kind == ClipboardText && strings.TrimSpace(payload.Text) != "" {
		if files := parseClipboardFilePaths(payload.Text); len(files) > 0 {
			payload = ClipboardPayload{
				Kind:   ClipboardFile,
				Files:  files,
				Source: cmp.Or(strings.TrimSpace(payload.Source), "clipboard_path"),
			}
		}
	}

	// Context 1: Attached live terminal pane — capture & record attachment AND still pass keys to pane.
	if paneID, attached := a.ui.attachedTerminal(); attached {
		pane, ok := a.resolveAttachedPane(paneID)
		var records []domain.Record
		var capErr error
		if payload.Kind == ClipboardImage || payload.Kind == ClipboardFile {
			records, capErr = a.lib.persistClipboardPayload(payload, pane.TaskID, pane.ID)
			if capErr != nil {
				a.ui.setStatus("Attachment save failed: "+capErr.Error(), true)
			} else if len(records) > 0 {
				a.recordAttachmentInRegisters(records)
				a.ui.setStatus(formatAttachmentToast(records), false)
			}
		}
		if ok && a.mux != nil && len(paneRaw) > 0 {
			a.typeIntoPane(pane.ID, paneRaw)
		}
		return records, capErr
	}

	if payload.Kind == ClipboardEmpty {
		a.ui.setStatus("Clipboard is empty", false)
		return nil, nil
	}

	taskID, paneID := a.attachmentContextIDs()

	// Context 2: Focused text field in insert mode (or Input/Form modal text field even in normal mode!).
	if tgt, ok := a.clipboardTextTarget(); ok {
		if payload.Kind == ClipboardText {
			text := payload.Text
			if !a.editingSettingRecord() {
				text = a.stripPromptText(text)
			}
			if text != "" {
				tgt.insert(text, false)
			}
			return nil, nil
		}
		records, err := a.lib.persistClipboardPayload(payload, taskID, paneID)
		if err != nil {
			a.ui.setStatus("Attachment save failed: "+err.Error(), true)
			return nil, err
		}
		a.recordAttachmentInRegisters(records)
		for _, rec := range records {
			if p := rec.StringProp("path"); p != "" {
				tgt.insert(p, true)
			}
		}
		if len(records) > 0 {
			a.ui.setStatus(formatAttachmentToast(records), false)
		}
		return records, nil
	}

	// Context 3: Outside any text box (normal mode) — capture & save everything (images, files, and text)
	// AND store in the "@ attachment register so pasting into any modal/textbox is one key away.
	records, err := a.lib.persistClipboardPayload(payload, taskID, paneID)
	if err != nil {
		a.ui.setStatus("Attachment save failed: "+err.Error(), true)
		return nil, err
	}
	a.recordAttachmentInRegisters(records)
	if len(records) > 0 {
		a.ui.setStatus(formatAttachmentToast(records)+" · saved in \"@", false)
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
		a.typeIntoPane(pane.ID, raw)
	}
}

func (a *App) resolveAttachedPane(paneID string) (mux.PaneInfo, bool) {
	if a.mux == nil {
		return mux.PaneInfo{}, false
	}
	if paneID != "" {
		if p, ok := a.livePane(paneID); ok {
			return a.lib.enrichPaneInfo(p), true
		}
		return mux.PaneInfo{}, false
	}
	return a.selectedAgentPane()
}

func (a *App) attachmentContextIDs() (taskID, paneID string) {
	if a.replyFocused() {
		if t, open := a.reply.Target(); open && a.store != nil {
			if rec, err := a.stored(context.Background(), t.Thread); err == nil {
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

// clipboardTextTarget returns a textTarget for ctrl+v pasting: any insert-mode
// textbox, OR an open Input/Form modal text field even while in modal normal mode.
func (a *App) clipboardTextTarget() (textTarget, bool) {
	if tgt, ok := a.activeTextTarget(false); ok {
		return tgt, true
	}
	if a.ui.currentOverlay() == overlayInput || a.ui.currentOverlay() == overlayForm {
		return a.activeTextTarget(true)
	}
	return textTarget{}, false
}

func (l *library) persistClipboardPayload(payload ClipboardPayload, taskID, paneID string) ([]domain.Record, error) {
	file := dispatch.AttachmentFile{
		Data: payload.Data, Filename: payload.Filename, MimeType: payload.MimeType,
		Source: cmp.Or(strings.TrimSpace(payload.Source), "clipboard_"+string(payload.Kind)), TaskID: taskID, PaneID: paneID,
	}
	switch payload.Kind {
	case ClipboardImage:
		if len(payload.Data) == 0 {
			return nil, errors.New("clipboard image is empty")
		}
	case ClipboardFile:
		return dispatch.SaveAttachedFiles(context.Background(), l.store, payload.Files, file)
	case ClipboardText:
		if payload.Text == "" {
			return nil, nil
		}
		file.Data, file.MimeType = []byte(payload.Text), cmp.Or(strings.TrimSpace(payload.MimeType), "text/plain")
	default:
		return nil, nil
	}
	rec, err := dispatch.SaveAttachment(context.Background(), l.store, file)
	if err != nil {
		return nil, err
	}
	return []domain.Record{rec}, nil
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

	// 1. Check Finder-copied file URLs and image-type presence in a single JXA call.
	files, hasImage := readMacOSFileURLs(ctx)
	if len(files) > 0 {
		return ClipboardPayload{Kind: ClipboardFile, Files: files, Source: "clipboard_file"}, nil
	}

	// 2. Read clipboard image only when NSPasteboard actually advertises PNG/TIFF data.
	if hasImage {
		if img, ok := readMacOSImage(ctx); ok {
			return ClipboardPayload{Kind: ClipboardImage, Data: img, MimeType: "image/png", Source: "clipboard_image"}, nil
		}
	}

	// 3. Plain text / file:// URL / local path via pbpaste.
	out, err := exec.CommandContext(ctx, "pbpaste").Output()
	if err != nil {
		return ClipboardPayload{}, err
	}
	text := string(out)
	if strings.TrimSpace(text) == "" {
		return ClipboardPayload{Kind: ClipboardEmpty}, nil
	}
	if files := parseClipboardFilePaths(text); len(files) > 0 {
		return ClipboardPayload{Kind: ClipboardFile, Files: files, Source: "clipboard_path"}, nil
	}
	return ClipboardPayload{Kind: ClipboardText, Text: text, Source: "clipboard_text"}, nil
}

func readMacOSFileURLs(ctx context.Context) ([]string, bool) {
	script := `ObjC.import('AppKit');
var pb = $.NSPasteboard.generalPasteboard;
var urls = pb.readObjectsForClassesOptions($([$.NSURL]), $({NSPasteboardURLReadingFileURLsOnlyKey: true}));
var out = [];
if (urls) {
  for (var i = 0; i < urls.count; i++) {
    var u = urls.objectAtIndex(i);
    if (u.isFileURL) out.push(ObjC.unwrap(u.path));
  }
}
var imgType = pb.availableTypeFromArray($([$.NSPasteboardTypePNG, $.NSPasteboardTypeTIFF])); // its nil is truthy
if (out.length > 0) { "F\n" + out.join("\n"); }
else if (imgType && !imgType.isNil()) { "I"; }
else { ""; }`
	out, err := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", script).Output()
	if err != nil {
		return nil, true
	}
	raw := strings.TrimSpace(string(out))
	if rest, ok := strings.CutPrefix(raw, "F\n"); ok {
		return parseClipboardFilePaths(rest), false
	}
	return nil, raw == "I"
}

func readMacOSImage(ctx context.Context) ([]byte, bool) {
	if pngpaste, err := exec.LookPath("pngpaste"); err == nil && pngpaste != "" {
		if out, err := exec.CommandContext(ctx, pngpaste, "-").Output(); err == nil && len(out) > 0 {
			return out, true
		}
	}
	tmp, err := os.CreateTemp("", "mabuchii-clip-*.png")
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
