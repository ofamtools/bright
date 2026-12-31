package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/input"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

type spyMuxBackend struct {
	mux.Backend
	panes  map[string]mux.PaneInfo
	writes map[string][][]byte
}

func (s *spyMuxBackend) IsRemote() bool                             { return false }
func (s *spyMuxBackend) SetDirtyCallback(func(string))              {}
func (s *spyMuxBackend) SetStateChangeCallback(mux.StateChangeFunc) {}
func (s *spyMuxBackend) List() []mux.PaneInfo {
	out := make([]mux.PaneInfo, 0, len(s.panes))
	for _, p := range s.panes {
		out = append(out, p)
	}
	return out
}
func (s *spyMuxBackend) Get(id string) (mux.PaneInfo, bool) {
	p, ok := s.panes[id]
	return p, ok
}
func (s *spyMuxBackend) Write(id string, data []byte) error {
	if s.writes == nil {
		s.writes = map[string][][]byte{}
	}
	s.writes[id] = append(s.writes[id], append([]byte(nil), data...))
	return nil
}
func (s *spyMuxBackend) SendLine(id, text string, _ bool) error {
	return s.Write(id, []byte(text))
}
func (s *spyMuxBackend) Resize(string, int, int) error { return nil }
func (s *spyMuxBackend) SnapshotCells(string, []vt.Cell) (vt.Snapshot, error) {
	return vt.Snapshot{}, nil
}

func newClipboardTestApp(t *testing.T, mb mux.Backend) (*App, *store.Store) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	cat := catalog.NewDefault()
	pipe := pipeline.NewEngine(st, mb, nil)
	disp := dispatch.New(st, cat, mb, pipe)
	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        mb,
		Pipeline:   pipe,
		Dispatcher: disp,
	})
	a.SetSize(140, 40)
	return a, st
}

func samplePNGBytes() []byte {
	return []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R', 0x01, 0x02, 0x03, 0x04}
}

func TestFormatAttachmentTokenWhitespacePadding(t *testing.T) {
	const p = "/tmp/bright/attachments/shot.png"
	cases := []struct {
		name   string
		before string
		after  string
		path   string
		want   string
	}{
		{"empty buffer", "", "", p, "@" + p + " "},
		{"after word at end", "look at", "", p, " @" + p + " "},
		{"after space at end", "look at ", "", p, "@" + p + " "},
		{"after newline at end", "line1\n", "", p, "@" + p + " "},
		{"between two words", "hello", "world", p, " @" + p + " "},
		{"after word before space", "hello", " world", p, " @" + p},
		{"after space before word", "hello ", "world", p, "@" + p + " "},
		{"between spaces", "hello ", " world", p, "@" + p},
		{"at start before word", "", "world", p, "@" + p + " "},
		{"at start before space", "", " world", p, "@" + p},
		{"strips duplicate at", "hi", "", "@" + p, " @" + p + " "},
		{"empty path", "hi", "there", "   ", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatAttachmentToken(tc.before, tc.after, tc.path)
			if got != tc.want {
				t.Fatalf("FormatAttachmentToken(%q, %q, %q) = %q, want %q", tc.before, tc.after, tc.path, got, tc.want)
			}
			combined := tc.before + got + tc.after
			if strings.Contains(combined, "  ") && !strings.Contains(tc.before+tc.after, "  ") {
				t.Fatalf("FormatAttachmentToken introduced double space in %q", combined)
			}
		})
	}
}

func TestClipboardPasteOutsideTextboxSavesDedupedRecordAndToast(t *testing.T) {
	a, st := newClipboardTestApp(t, nil)
	png := samplePNGBytes()
	restore := SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{
			Kind:     ClipboardImage,
			Data:     png,
			Filename: "screen shot.png",
			MimeType: "image/png",
			Source:   "clipboard_image",
		}, nil
	})
	defer restore()

	// Normal mode outside any textbox: paste still captures, saves, creates attachment record, and shows toast.
	recs, err := a.pasteClipboardAttachment()
	if err != nil {
		t.Fatalf("pasteClipboardAttachment: %v", err)
	}
	if len(recs) != 1 {
		t.Fatalf("expected 1 attachment record, got %d", len(recs))
	}
	rec := recs[0]
	savedPath := rec.StringProp("path")
	if !filepath.IsAbs(savedPath) || !strings.Contains(savedPath, filepath.Join("mabuchii", "attachments")) {
		t.Fatalf("unexpected saved attachment path: %q", savedPath)
	}
	diskBytes, err := os.ReadFile(savedPath)
	if err != nil || !bytes.Equal(diskBytes, png) {
		t.Fatalf("saved bytes mismatch: err=%v len=%d", err, len(diskBytes))
	}
	if rec.StringProp("mimeType") != "image/png" || rec.IntProp("sizeBytes") != len(png) || rec.StringProp("sha256") == "" || rec.StringProp("source") != "clipboard_image" {
		t.Fatalf("attachment metadata incomplete: %+v", rec.Props)
	}
	if !strings.Contains(a.ui.statusMsg, "Attached ") || !strings.Contains(a.ui.statusMsg, "@"+savedPath) {
		t.Fatalf("expected concise status toast with @path, got %q", a.ui.statusMsg)
	}

	// Second paste of identical bytes deduplicates on disk and in store.
	recs2, err := a.pasteClipboardAttachment()
	if err != nil {
		t.Fatalf("2nd pasteClipboardAttachment: %v", err)
	}
	if len(recs2) != 1 || recs2[0].ID != rec.ID || recs2[0].StringProp("path") != savedPath {
		t.Fatalf("expected deduplicated attachment record, got %+v vs %+v", recs2, rec)
	}
	allAtts, err := st.List(context.Background(), domain.Query{Kind: "attachment"})
	if err != nil || len(allAtts) != 1 {
		t.Fatalf("expected 1 deduplicated attachment record in store, got %d (err=%v)", len(allAtts), err)
	}

	// Plain text clipboard outside a textbox is also captured & tracked as an attachment record.
	SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{Kind: ClipboardText, Text: "important stack trace", Source: "clipboard_text"}, nil
	})
	txtRecs, err := a.pasteClipboardAttachment()
	if err != nil || len(txtRecs) != 1 {
		t.Fatalf("normal-mode text clipboard paste failed: recs=%+v err=%v", txtRecs, err)
	}
	if txtRecs[0].StringProp("mimeType") != "text/plain" {
		t.Fatalf("text attachment mimeType = %q, want text/plain", txtRecs[0].StringProp("mimeType"))
	}
}

func TestClipboardPasteInComposerInputFormReplyAndTasks(t *testing.T) {
	a, st := newClipboardTestApp(t, nil)
	ctx := context.Background()

	// Create a real local file to test file:// URL and file-copy attachment capture.
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "architecture spec.md")
	if err := os.WriteFile(srcFile, []byte("# Spec\nhello"), 0o644); err != nil {
		t.Fatalf("write src file: %v", err)
	}

	restore := SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{
			Kind:   ClipboardText,
			Text:   "file://" + strings.ReplaceAll(srcFile, " ", "%20"),
			Source: "clipboard_path",
		}, nil
	})
	defer restore()

	// 1. Feed Composer in insert mode.
	a.ui.page = pageFeed
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	a.composer.Set("Review")
	recs, err := a.pasteClipboardAttachment()
	if err != nil || len(recs) != 1 {
		t.Fatalf("composer attach failed: recs=%+v err=%v", recs, err)
	}
	attPath := recs[0].StringProp("path")
	wantComposer := "Review @" + attPath + " "
	if a.composer.Text() != wantComposer {
		t.Fatalf("composer text = %q, want %q", a.composer.Text(), wantComposer)
	}

	// 2. Input dialog in insert mode.
	var submitted string
	a.openInput(input.Prompt{Title: "Prompt", Text: "Look"}, false, func(s string) { submitted = s }, nil)
	if _, err := a.pasteClipboardAttachment(); err != nil {
		t.Fatalf("input dialog attach failed: %v", err)
	}
	ip, ok := a.over.activeInputPage()
	if !ok {
		t.Fatal("expected active input page")
	}
	if ip.Text() != "Look @"+attPath+" " {
		t.Fatalf("input text = %q, want %q", ip.Text(), "Look @"+attPath+" ")
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if submitted != "Look @"+attPath+" " {
		t.Fatalf("input submitted = %q, want verbatim @path", submitted)
	}

	// 3. Form modal text field in insert mode.
	rec, err := st.Create(ctx, "task", "task-att-1", map[string]any{"title": "Attach test", "body": "Notes"})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	a.openFormDialog(form.Ask{
		Record: rec,
		Fields: []form.Field{{Name: "body", Label: "Body", Type: domain.PropString, Value: "Notes"}},
	}, false, nil)
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	if _, err := a.pasteClipboardAttachment(); err != nil {
		t.Fatalf("form attach failed: %v", err)
	}
	fp, ok := a.over.activeFormPage()
	if !ok || fp.EditText() != "Notes @"+attPath+" " {
		t.Fatalf("form edit text = %q, want %q", fp.EditText(), "Notes @"+attPath+" ")
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// 4. Reply box in insert mode.
	turnRec, err := st.Create(ctx, "turn", "turn-att-1", map[string]any{"title": "Turn", "taskId": rec.ID})
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}
	a.startReply(turnRec)
	a.reply.Type('H')
	a.reply.Type('i')
	if _, err := a.pasteClipboardAttachment(); err != nil {
		t.Fatalf("reply attach failed: %v", err)
	}
	if got := a.reply.Text(); got != "Hi @"+attPath+" " {
		t.Fatalf("reply text = %q, want %q", got, "Hi @"+attPath+" ")
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// 5. Tasks inline edit in insert mode.
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	if !a.pageEditing() {
		t.Fatal("expected Tasks page to enter inline edit mode on i")
	}
	if _, err := a.pasteClipboardAttachment(); err != nil {
		t.Fatalf("tasks inline edit attach failed: %v", err)
	}
	// Commit inline edit with enter and verify @<abs_path> persisted onto the task!
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	updated, err := st.Get(ctx, rec.Ref())
	if err != nil {
		t.Fatalf("get updated task: %v", err)
	}
	if !strings.Contains(updated.TaskBody(), "@"+attPath) {
		t.Fatalf("tasks inline edit did not receive @path: body=%q title=%q", updated.TaskBody(), updated.Title())
	}
}

func TestClipboardPasteInAttachedLivePaneCapturesAndForwardsKeys(t *testing.T) {
	spy := &spyMuxBackend{
		panes: map[string]mux.PaneInfo{
			"pane-live-1": {ID: "pane-live-1", Title: "Claude", TaskID: "task-99", Status: "running", Alive: true},
		},
	}
	a, st := newClipboardTestApp(t, spy)
	a.ui.attachTerminal("pane-live-1")

	png := samplePNGBytes()
	restore := SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{Kind: ClipboardImage, Data: png, MimeType: "image/png", Source: "clipboard_image"}, nil
	})
	defer restore()

	rawKey := keymap.Key{Name: "ctrl+v", Raw: []byte{0x16}}
	if !a.handleClipboardAttach(rawKey) {
		t.Fatal("expected handleClipboardAttach to handle ctrl+v")
	}

	// Verify attachment record was created and linked to the live pane & task.
	atts, err := st.List(context.Background(), domain.Query{Kind: "attachment"})
	if err != nil || len(atts) != 1 {
		t.Fatalf("expected 1 attachment record from live pane paste, got %d (err=%v)", len(atts), err)
	}
	if atts[0].StringProp("paneId") != "pane-live-1" || atts[0].StringProp("taskId") != "task-99" {
		t.Fatalf("attachment missing paneId/taskId: %+v", atts[0].Props)
	}
	// Verify paste key bytes were STILL forwarded through to the live pane!
	if got := spy.writes["pane-live-1"]; len(got) != 1 || !bytes.Equal(got[0], []byte{0x16}) {
		t.Fatalf("expected raw ctrl+v key forwarded to live pane, got %v", got)
	}
}

func TestClipboardPlainTextInInsertModeAndComposerSubmitPreservesAbsPath(t *testing.T) {
	spy := &spyMuxBackend{
		panes: map[string]mux.PaneInfo{
			"pane-target-1": {ID: "pane-target-1", Title: "Agent", Status: "idle", Alive: true},
		},
	}
	a, st := newClipboardTestApp(t, spy)

	// Enter Feed composer insert mode.
	a.ui.page = pageFeed
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})

	// Plain text clipboard in insert mode inserts literal text without creating an attachment record.
	restore := SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{Kind: ClipboardText, Text: "Inspect", Source: "clipboard_text"}, nil
	})
	defer restore()
	if recs, err := a.pasteClipboardAttachment(); err != nil || len(recs) != 0 {
		t.Fatalf("plain text paste in insert mode should not create attachment: recs=%+v err=%v", recs, err)
	}
	if a.composer.Text() != "Inspect" {
		t.Fatalf("composer text after plain paste = %q, want Inspect", a.composer.Text())
	}

	// Image clipboard in composer insert mode appends padded @<abs_path>.
	SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{Kind: ClipboardImage, Data: samplePNGBytes(), Filename: "bug.png", MimeType: "image/png"}, nil
	})
	recs, err := a.pasteClipboardAttachment()
	if err != nil || len(recs) != 1 {
		t.Fatalf("composer image attach failed: recs=%+v err=%v", recs, err)
	}
	attPath := recs[0].StringProp("path")
	if a.composer.Text() != "Inspect @"+attPath+" " {
		t.Fatalf("composer text = %q, want %q", a.composer.Text(), "Inspect @"+attPath+" ")
	}

	// Submitting composer sends exact verbatim @<abs_path> to the target pane!
	a.composer.SetTarget("pane-target-1")
	a.submitFeedPrompt()
	var sent strings.Builder
	for _, b := range spy.writes["pane-target-1"] {
		sent.Write(b)
	}
	if !strings.Contains(sent.String(), "Inspect @"+attPath) {
		t.Fatalf("submitted composer prompt missing verbatim @abs_path: sent=%q", sent.String())
	}
	// Verify attachment record exists in store.
	atts, err := st.List(context.Background(), domain.Query{Kind: "attachment"})
	if err != nil || len(atts) != 1 {
		t.Fatalf("expected 1 attachment record, got %d (err=%v)", len(atts), err)
	}
}

func TestPasteGoesIntoTheFilterOfAVisualPicker(t *testing.T) {
	h := newUI(t)
	h.press("g", "T", "/")
	restore := SetClipboardReader(func() (ClipboardPayload, error) {
		return ClipboardPayload{Kind: ClipboardText, Text: "emerald", Source: "clipboard_text"}, nil
	})
	defer restore()
	h.press("ctrl+v")
	p, ok := h.a.hosted.modal(overlayPicker)
	if !ok {
		t.Fatal("the theme picker is not open")
	}
	if got := p.Facts(newPageSnapshot(h.a)).EditText; got != "emerald" {
		t.Fatalf("filter after ctrl+v = %q, want emerald", got)
	}
}
