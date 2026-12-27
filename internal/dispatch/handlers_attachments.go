package dispatch

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"bright/internal/domain"
)

const maxClipboardTextBytes = 4 << 20 // 4 MiB safety cap for reading text files into clipboard

func (d *Dispatcher) dispatchAttachmentAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "image.copy":
		fullPath, rec, err := d.resolveRecordOrPath(ctx, "image", args)
		if err != nil {
			return Result{}, true, err
		}
		if fullPath == "" {
			return Result{}, true, errors.New("image path is required")
		}
		mimeType := detectFileMime(fullPath, rec.StringProp("mimeType"))
		if !isImageFile(fullPath, mimeType) {
			return Result{}, true, fmt.Errorf("%s is not an image (%s)", filepath.Base(fullPath), cmp.Or(mimeType, "unknown"))
		}
		if _, err := os.Stat(fullPath); err != nil {
			return Result{}, true, err
		}
		copyImageClipboardAsync(fullPath, mimeType)
		return Result{
			ActionID: actionID,
			Message:  "Copied image to clipboard: " + filepath.Base(fullPath),
			Done:     fullPath,
		}, true, nil

	case "image.inspect":
		fullPath, rec, err := d.resolveRecordOrPath(ctx, "image", args)
		if err != nil {
			return Result{}, true, err
		}
		if fullPath == "" {
			return Result{}, true, errors.New("image path is required")
		}
		info, err := inspectImageFile(fullPath)
		if err != nil {
			return Result{}, true, err
		}
		if !rec.Ref().IsZero() {
			patch := map[string]any{
				"mimeType":  info.MimeType,
				"sizeBytes": info.SizeBytes,
				"sha256":    info.SHA256,
			}
			if info.Width > 0 {
				patch["width"] = info.Width
			}
			if info.Height > 0 {
				patch["height"] = info.Height
			}
			if info.Format != "" {
				patch["format"] = info.Format
			}
			if updated, perr := d.store.Patch(ctx, rec.Ref(), patch); perr == nil {
				rec = updated
			}
		}
		dim := ""
		if info.Width > 0 && info.Height > 0 {
			dim = fmt.Sprintf("%dx%d ", info.Width, info.Height)
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%s: %s%s (%d B)", filepath.Base(fullPath), dim, cmp.Or(info.Format, info.MimeType), info.SizeBytes),
			Data:     info,
		}, true, nil

	case "image.copy_markdown":
		fullPath, rec, err := d.resolveRecordOrPath(ctx, "image", args)
		if err != nil {
			return Result{}, true, err
		}
		if fullPath == "" {
			return Result{}, true, errors.New("image path is required")
		}
		alt := cmp.Or(strings.TrimSpace(rec.Title()), filepath.Base(fullPath))
		md := fmt.Sprintf("![%s](%s)", alt, fullPath)
		copyClipboardAsync(md)
		return Result{
			ActionID: actionID,
			Message:  "Copied Markdown image: " + md,
			Done:     md,
		}, true, nil

	case "clipboard.copy_content":
		fullPath, rec, err := d.resolveRecordOrPath(ctx, "clipboard", args)
		if err != nil {
			return Result{}, true, err
		}
		if fullPath != "" {
			mimeType := detectFileMime(fullPath, rec.StringProp("mimeType"))
			if isImageFile(fullPath, mimeType) {
				if _, err := os.Stat(fullPath); err != nil {
					return Result{}, true, err
				}
				copyImageClipboardAsync(fullPath, mimeType)
				return Result{
					ActionID: actionID,
					Message:  "Copied image content to clipboard: " + filepath.Base(fullPath),
					Done:     fullPath,
				}, true, nil
			}
			// The size is checked before reading, so that a huge file never lands in memory.
			info, err := os.Stat(fullPath)
			if err != nil {
				return Result{}, true, err
			}
			if info.Mode().IsRegular() && info.Size() > maxClipboardTextBytes {
				return Result{}, true, fmt.Errorf("%s exceeds %d byte clipboard copy limit", filepath.Base(fullPath), maxClipboardTextBytes)
			}
			raw, err := readRegular(fullPath)
			if err != nil {
				return Result{}, true, err
			}
			text := string(raw)
			copyClipboardAsync(text)
			return Result{
				ActionID: actionID,
				Message:  fmt.Sprintf("Copied content of %s (%d B) to clipboard", filepath.Base(fullPath), len(raw)),
				Done:     text,
			}, true, nil
		}
		content := rec.StringProp("content")
		if content == "" {
			content = rec.Title()
		}
		if content == "" {
			return Result{}, true, errors.New("record has no path or content to copy")
		}
		copyClipboardAsync(content)
		return Result{
			ActionID: actionID,
			Message:  "Copied content to clipboard",
			Done:     content,
		}, true, nil

	case "attachment.copy_mention":
		fullPath, rec, err := d.resolveRecordOrPath(ctx, "attachment", args)
		if err != nil {
			return Result{}, true, err
		}
		if fullPath == "" {
			return Result{}, true, errors.New("attachment path is required")
		}
		mention := "@" + fullPath
		copyClipboardAsync(mention)
		if d.registers != nil {
			entry := domain.RegisterEntry{
				Kind:  domain.RegisterAttachment,
				Text:  mention,
				Token: mention,
				Label: cmp.Or(strings.TrimSpace(rec.Title()), filepath.Base(fullPath)),
			}
			if !rec.Ref().IsZero() {
				cp := rec.Clone()
				entry.Record = &cp
			}
			d.registers.Store(domain.RegAttachment, entry)
		}
		return Result{
			ActionID: actionID,
			Message:  "Copied attachment mention: " + mention,
			Done:     mention,
		}, true, nil

	case "attachment.verify":
		fullPath, rec, err := d.resolveRecordOrPath(ctx, "attachment", args)
		if err != nil {
			return Result{}, true, err
		}
		if fullPath == "" {
			return Result{}, true, errors.New("attachment path is required")
		}
		raw, err := readRegular(fullPath)
		if err != nil {
			return Result{}, true, fmt.Errorf("attachment file missing or unreadable (%s): %w", fullPath, err)
		}
		sum := sha256.Sum256(raw)
		digest := hex.EncodeToString(sum[:])
		mimeType := detectBytesMime(fullPath, raw)
		prevSHA := strings.TrimSpace(rec.StringProp("sha256"))
		changed := prevSHA != "" && prevSHA != digest
		if !rec.Ref().IsZero() {
			patch := map[string]any{
				"filename":  filepath.Base(fullPath),
				"sizeBytes": len(raw),
				"sha256":    digest,
				"mimeType":  mimeType,
			}
			if updated, perr := d.store.Patch(ctx, rec.Ref(), patch); perr == nil {
				rec = updated
			}
		}
		status := "ok"
		if changed {
			status = "updated checksum"
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Verified %s (%s · %d B · %s)", filepath.Base(fullPath), status, len(raw), mimeType),
			Data: map[string]any{
				"path":      fullPath,
				"sizeBytes": len(raw),
				"sha256":    digest,
				"mimeType":  mimeType,
				"changed":   changed,
			},
		}, true, nil

	case "attachment.link_task":
		id := strArg(args, "id")
		taskID := strArg(args, "taskId")
		if id == "" || taskID == "" {
			return Result{}, true, errors.New("id and taskId are required")
		}
		rec, err := d.store.Patch(ctx, domain.Ref{Kind: "attachment", ID: id}, map[string]any{"taskId": taskID})
		if err != nil {
			return Result{}, true, err
		}
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "has_attachment", rec.Ref(), nil)
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Linked %s to task:%s", rec.Title(), taskID),
			Done:     rec,
		}, true, nil

	case "attachment.link_pane":
		id := strArg(args, "id")
		paneID := strArg(args, "paneId")
		if id == "" || paneID == "" {
			return Result{}, true, errors.New("id and paneId are required")
		}
		rec, err := d.store.Patch(ctx, domain.Ref{Kind: "attachment", ID: id}, map[string]any{"paneId": paneID})
		if err != nil {
			return Result{}, true, err
		}
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "has_attachment", rec.Ref(), nil)
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Linked %s to pane:%s", rec.Title(), paneID),
			Done:     rec,
		}, true, nil
	}
	return Result{}, false, nil
}

type imageMetadata struct {
	Path      string `json:"path"`
	Format    string `json:"format,omitempty"`
	MimeType  string `json:"mimeType"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	SizeBytes int    `json:"sizeBytes"`
	SHA256    string `json:"sha256"`
}

func inspectImageFile(fullPath string) (imageMetadata, error) {
	raw, err := readRegular(fullPath)
	if err != nil {
		return imageMetadata{}, err
	}
	sum := sha256.Sum256(raw)
	meta := imageMetadata{
		Path:      fullPath,
		MimeType:  detectBytesMime(fullPath, raw),
		SizeBytes: len(raw),
		SHA256:    hex.EncodeToString(sum[:]),
	}
	if cfg, format, derr := image.DecodeConfig(bytes.NewReader(raw)); derr == nil {
		meta.Width = cfg.Width
		meta.Height = cfg.Height
		meta.Format = format
		if meta.MimeType == "" || meta.MimeType == "application/octet-stream" {
			meta.MimeType = "image/" + format
		}
	} else if ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(fullPath)), "."); ext != "" {
		meta.Format = ext
	}
	return meta, nil
}

func (d *Dispatcher) resolveRecordOrPath(ctx context.Context, defaultKind string, args map[string]any) (string, domain.Record, error) {
	recKind := cmp.Or(strArg(args, "kind"), defaultKind)
	id := strArg(args, "id")
	var rec domain.Record
	if id != "" {
		if got, err := d.store.Get(ctx, domain.Ref{Kind: recKind, ID: id}); err == nil {
			rec = got
		} else if recKind != defaultKind {
			if got, err := d.store.Get(ctx, domain.Ref{Kind: defaultKind, ID: id}); err == nil {
				rec = got
			}
		} else if defaultKind != "attachment" {
			if got, err := d.store.Get(ctx, domain.Ref{Kind: "attachment", ID: id}); err == nil {
				rec = got
			}
		}
	}
	fullPath := domain.CleanFSPath(strArg(args, "path"))
	if fullPath == "" && !rec.Ref().IsZero() {
		fullPath = domain.CleanFSPath(rec.StringProp("path"))
	}
	if fullPath == "" && rec.Ref().IsZero() {
		return "", domain.Record{}, errors.New("id or path is required")
	}
	return fullPath, rec, nil
}

func detectFileMime(path, hint string) string {
	if h := strings.TrimSpace(hint); h != "" {
		return h
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".bmp":
		return "image/bmp"
	case ".tif", ".tiff":
		return "image/tiff"
	case ".heic":
		return "image/heic"
	}
	if f, err := os.Open(path); err == nil {
		defer func() { _ = f.Close() }()
		var buf [512]byte
		if n, _ := f.Read(buf[:]); n > 0 {
			return http.DetectContentType(buf[:n])
		}
	}
	return ""
}

func detectBytesMime(path string, raw []byte) string {
	if m := detectFileMime(path, ""); m != "" && m != "application/octet-stream" {
		return m
	}
	if len(raw) > 0 {
		return http.DetectContentType(raw)
	}
	return "application/octet-stream"
}

func isImageFile(path, mimeType string) bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), "image/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tif", ".tiff", ".svg", ".heic", ".heif", ".ico":
		return true
	}
	return false
}

func copyImageClipboardAsync(path, mimeType string) {
	if path == "" || noExec() {
		return
	}
	go func() {
		if runtime.GOOS == "darwin" {
			className := "«class PNGf»"
			switch strings.ToLower(filepath.Ext(path)) {
			case ".jpg", ".jpeg":
				className = "JPEG picture"
			case ".tif", ".tiff":
				className = "TIFF picture"
			case ".gif":
				className = "GIF picture"
			}
			script := fmt.Sprintf("on run argv\nset p to POSIX file (item 1 of argv)\nset the clipboard to (read p as %s)\nend run", className)
			_ = exec.Command("osascript", "-e", script, "--", path).Run()
			return
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return
		}
		if mimeType == "" {
			mimeType = "image/png"
		}
		candidates := [][]string{
			{"wl-copy", "--type", mimeType},
			{"xclip", "-selection", "clipboard", "-t", mimeType},
		}
		for _, argv := range candidates {
			if _, err := exec.LookPath(argv[0]); err != nil {
				continue
			}
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Stdin = bytes.NewReader(raw)
			if cmd.Run() == nil {
				return
			}
		}
	}()
}
