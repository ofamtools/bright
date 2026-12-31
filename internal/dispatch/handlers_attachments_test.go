package dispatch

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestAttachmentImageClipboardAndComposedFileActions(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	d := New(st, catalog.NewDefault(), nil, nil)

	dir := t.TempDir()
	imgPath := filepath.Join(dir, "shot.png")
	img := image.NewRGBA(image.Rect(0, 0, 12, 8))
	img.Set(0, 0, color.RGBA{R: 56, G: 189, B: 248, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if err := os.WriteFile(imgPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}
	txtPath := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(txtPath, []byte("hello attachment"), 0o644); err != nil {
		t.Fatalf("write txt: %v", err)
	}

	att, err := st.Create(ctx, "attachment", "atta-img1", map[string]any{
		"title":    "Screenshot",
		"filename": "shot.png",
		"path":     imgPath,
		"mimeType": "image/png",
		"source":   "clipboard_image",
	})
	if err != nil {
		t.Fatalf("create attachment: %v", err)
	}
	txtAtt, err := st.Create(ctx, "attachment", "atta-txt1", map[string]any{
		"title":    "Note",
		"filename": "note.txt",
		"path":     txtPath,
		"mimeType": "text/plain",
		"source":   "clipboard_text",
	})
	if err != nil {
		t.Fatalf("create text attachment: %v", err)
	}
	taskRec, err := st.Create(ctx, "task", "task-att1", map[string]any{"title": "Attachment task"})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	paneRec, err := st.Create(ctx, "pane", "pane-att1", map[string]any{"title": "Attachment pane"})
	if err != nil {
		t.Fatalf("create pane: %v", err)
	}

	// image.inspect decodes PNG dimensions and syncs onto the attachment record.
	inspRes, err := d.Execute(ctx, "image.inspect", map[string]any{"kind": "attachment", "id": att.ID})
	if err != nil {
		t.Fatalf("image.inspect: %v", err)
	}
	if !strings.Contains(inspRes.Message, "12x8") || !strings.Contains(inspRes.Message, "png") {
		t.Fatalf("image.inspect message = %q, want 12x8 png", inspRes.Message)
	}
	reloaded, err := st.Get(ctx, att.Ref())
	if err != nil {
		t.Fatalf("get attachment: %v", err)
	}
	if reloaded.IntProp("width") != 12 || reloaded.IntProp("height") != 8 {
		t.Fatalf("synced dimensions = %dx%d, want 12x8", reloaded.IntProp("width"), reloaded.IntProp("height"))
	}

	// image.copy works on PNG and rejects plain text cleanly.
	if _, err := d.Execute(ctx, "image.copy", map[string]any{"kind": "attachment", "id": att.ID}); err != nil {
		t.Fatalf("image.copy on png: %v", err)
	}
	if _, err := d.Execute(ctx, "image.copy", map[string]any{"kind": "attachment", "id": txtAtt.ID}); err == nil {
		t.Fatalf("expected image.copy to reject text/plain attachment")
	}

	// image.copy_markdown produces Markdown image syntax.
	mdRes, err := d.Execute(ctx, "image.copy_markdown", map[string]any{"kind": "attachment", "id": att.ID})
	if err != nil {
		t.Fatalf("image.copy_markdown: %v", err)
	}
	if got := domain.FormatValue(mdRes.Data); got != "![Screenshot]("+imgPath+")" {
		t.Fatalf("image.copy_markdown data = %q, want ![Screenshot](%s)", got, imgPath)
	}

	// clipboard.copy_content handles both text and image attachments.
	clipTxt, err := d.Execute(ctx, "clipboard.copy_content", map[string]any{"kind": "attachment", "id": txtAtt.ID})
	if err != nil {
		t.Fatalf("clipboard.copy_content text: %v", err)
	}
	if got := domain.FormatValue(clipTxt.Data); got != "hello attachment" {
		t.Fatalf("clipboard.copy_content text = %q", got)
	}
	if _, err := d.Execute(ctx, "clipboard.copy_content", map[string]any{"kind": "attachment", "id": att.ID}); err != nil {
		t.Fatalf("clipboard.copy_content image: %v", err)
	}

	// clipboard.copy_content refuses a file over the limit (sparse, so nothing is written).
	bigPath := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(bigPath, nil, 0o644); err != nil {
		t.Fatalf("write big: %v", err)
	}
	if err := os.Truncate(bigPath, maxClipboardTextBytes+1); err != nil {
		t.Fatalf("grow big: %v", err)
	}
	if _, err := d.Execute(ctx, "clipboard.copy_content", map[string]any{"path": bigPath}); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("clipboard.copy_content over the limit = %v, want the limit error", err)
	}

	// attachment.copy_mention copies @path and populates "@ register.
	mentRes, err := d.Execute(ctx, "attachment.copy_mention", map[string]any{"id": att.ID})
	if err != nil {
		t.Fatalf("attachment.copy_mention: %v", err)
	}
	if got := domain.FormatValue(mentRes.Data); got != "@"+imgPath {
		t.Fatalf("attachment.copy_mention = %q, want @%s", got, imgPath)
	}
	if reg, ok := d.Registers().Get(domain.RegAttachment); !ok || reg.Token != "@"+imgPath {
		t.Fatalf("attachment register = %+v (ok=%v), want @%s", reg, ok, imgPath)
	}

	// attachment.verify syncs checksum/size and errors on missing files.
	verRes, err := d.Execute(ctx, "attachment.verify", map[string]any{"id": att.ID})
	if err != nil {
		t.Fatalf("attachment.verify: %v", err)
	}
	if !strings.Contains(verRes.Message, "Verified shot.png") {
		t.Fatalf("attachment.verify message = %q", verRes.Message)
	}

	// attachment.link_task & attachment.link_pane wire refs + relations.
	if _, err := d.Execute(ctx, "attachment.link_task", map[string]any{"id": att.ID, "taskId": taskRec.ID}); err != nil {
		t.Fatalf("attachment.link_task: %v", err)
	}
	if _, err := d.Execute(ctx, "attachment.link_pane", map[string]any{"id": att.ID, "paneId": paneRec.ID}); err != nil {
		t.Fatalf("attachment.link_pane: %v", err)
	}
	linked, err := st.Get(ctx, att.Ref())
	if err != nil {
		t.Fatalf("get linked attachment: %v", err)
	}
	if linked.StringProp("taskId") != taskRec.ID || linked.StringProp("paneId") != paneRec.ID {
		t.Fatalf("linked refs = task:%s pane:%s, want %s / %s", linked.StringProp("taskId"), linked.StringProp("paneId"), taskRec.ID, paneRec.ID)
	}

	// Composed file.* actions work on attachment via path or kind+id.
	cpRes, err := d.Execute(ctx, "file.copy_path", map[string]any{"kind": "attachment", "id": att.ID})
	if err != nil {
		t.Fatalf("file.copy_path on attachment: %v", err)
	}
	if got := domain.FormatValue(cpRes.Data); got != imgPath {
		t.Fatalf("file.copy_path data = %q, want %q", got, imgPath)
	}
}
