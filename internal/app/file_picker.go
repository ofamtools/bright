package app

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/app/filepick"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/files"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/reader"
	"ofam.dev/mabuchii/internal/render"
)

const readFile, pickFile, readerBytes = "record.read_file", "file.pick", 4 << 20

func (a *App) pickFormPlace(ask form.PickPlace) {
	rec := domain.Record{Props: map[string]any{}}
	if fp, ok := a.over.activeFormPage(); ok {
		rec = fp.Record()
	}
	a.pushDialog(overlayFiles, files.PickerSpec(files.PickAsk{
		Title: ask.Field.Label, Want: ask.Field.Type,
		Start: a.over.placeStart(rec, ask.Field.Name, domain.FormatValue(ask.Field.Value)),
	}), func(answer any) {
		if picked, ok := answer.(files.Picked); ok {
			a.applyFormField(ask.FieldIdx, picked.Path)
		}
	})
}

func (o *overlays) placeStart(rec domain.Record, prop, value string) string {
	var fields []form.Field
	if fp, ok := o.activeFormPage(); ok {
		fields = fp.Fields()
	}
	return filepick.PlaceStart(rec, prop, value, fields, o.ui.schemaFor(rec.Kind), o.ui.activeProjectID(), o.lib.storedRecord)
}

func (a *App) openFilePicker(args map[string]any) (dispatch.Result, bool, error) {
	key, path := domain.FormatValue(args["key"]), domain.CleanFSPath(domain.FormatValue(args["path"]))
	if key == "" {
		if sc := strings.ToLower(strings.TrimSpace(domain.FormatValue(args["scope"]))); sc == "pick" || sc == "dirs" {
			a.openDirScopePicker(path)
			return dispatch.Result{Message: "File picker · Dir scopes"}, true, nil
		}
		dirPath, dirRec := filepick.ResolveDir(args, path, a.lib.storedRecord, a.recordByRef, a.focusedRecord)
		return dispatch.Result{Message: a.openScopedFilePicker(dirRec, dirPath)}, true, nil
	}
	rec, err := a.stored(a.ctxBG(), domain.Ref{Kind: domain.FormatValue(args["kind"]), ID: domain.FormatValue(args["id"])})
	if err != nil {
		return dispatch.Result{}, true, err
	}
	spec, _ := a.ui.schemaFor(rec.Kind).PropertySpec(key)
	want := cmp.Or(domain.ValueSpec(rec, spec).Type, domain.PropPath)
	if !want.IsPlace() {
		want = domain.PropPath
	}
	now, _ := rec.Prop(key)
	a.openDialog(overlayFiles, files.PickerSpec(files.PickAsk{
		Title: rec.Title() + " · " + cmp.Or(spec.Label, domain.HumanName(key)), Want: want,
		Start: cmp.Or(path, a.over.placeStart(rec, key, domain.FormatValue(now))),
	}), func(answer any) {
		if picked, ok := answer.(files.Picked); ok {
			_ = a.runAction("record.set", map[string]any{"kind": rec.Kind, "id": rec.ID, "key": key, "value": picked.Path})
		}
	})
	return dispatch.Result{Message: "Pick a place for " + key}, true, nil
}

func (a *App) lookForFile(dir string) {
	a.openDialog(overlayFiles, a.hosted.modalSpec(overlayFiles), func(answer any) {
		if picked, ok := answer.(files.Picked); ok && len(picked.Paths) > 1 {
			a.openHostedPage(pageFiles, page.Show{})
		} else if ok {
			_ = a.runAction("file.open_mabuchii", map[string]any{"path": picked.Path})
		}
	})
	start := page.Show{}
	if dir != "" {
		start.Record = domain.Record{Kind: "dir", ID: domain.DirRecordID(dir), Props: map[string]any{"path": dir}}
	}
	a.tellOpenModal(start)
}

func (a *App) openScopedFilePicker(rec domain.Record, dirPath string) string {
	if a.lookForFile(dirPath); dirPath == "" || rec.Ref().IsZero() {
		return "File picker"
	}
	msg := "File picker · ⊞ " + cmp.Or(rec.Title(), filepath.Base(dirPath)) + " (" + filepick.ScopeChip(rec, a.ui.isRecordStarred(rec))[0] + ")"
	a.ui.setStatus(msg, false)
	return msg
}
func (a *App) openDirScopePicker(current string) {
	items, byID := filepick.ScopeItems(a.ui.cachedDirs(), current, a.ui.isRecordStarred, a.lib.storedRecord)
	a.openPicker("File Picker · Dir Scopes", "Choose a tracked or starred directory scope (Enter open · Esc cancel)", items, func(it picker.Item) {
		if rec, ok := byID[it.ID]; ok {
			a.openScopedFilePicker(rec, domain.CleanFSPath(rec.StringProp("path")))
		} else {
			a.lookForFile(current)
		}
	})
}
func (h *pageHost) modalSpec(kind overlayKind) page.Spec {
	return page.Spec{New: func() page.Page { p, _ := h.standingModal(kind); return p }, Keys: h.modalKeys[kind]}
}
func (a *App) openReader(path string) {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		a.openDirInFilesPage(path)
	} else if text, cut, err := domain.ReadFSText(path, readerBytes); err != nil {
		a.ui.setStatus(domain.ShortCwd(path)+": "+err.Error(), true)
	} else {
		a.openDialog(overlayReader, reader.Spec(reader.File{Path: path, Text: text, Cut: cut}), nil)
	}
}
func (u *uiState) dialogBox(r render.Rect) render.Rect {
	if u.currentOverlay() == overlayReader {
		return render.Rect{X: r.X + r.W/20, Y: r.Y + 1, W: r.W - 2*(r.W/20), H: r.H - 2}
	}
	return u.modalBox(r)
}
