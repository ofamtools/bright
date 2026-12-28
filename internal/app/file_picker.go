package app

import (
	"cmp"
	"os"
	"path/filepath"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/files"
	"bright/internal/page/form"
	"bright/internal/page/reader"
	"bright/internal/render"
)

const (
	readFile = "record.read_file"
	pickFile = "file.pick"
	// readerBytes is the most that the reader takes from one file.
	readerBytes = 4 << 20
)

// pickFormPlace opens the file picker over a form, for a field that holds a file or a folder.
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

// placeStart is where the picker opens: at the value there is, or else at another place that
// the form or the record names, or in the folder of the project.
func (o *overlays) placeStart(rec domain.Record, prop, value string) string {
	value = domain.ResolveCwd(value)
	if filepath.IsAbs(value) {
		return value
	}
	near := o.placeNear(rec, prop)
	if value == "" {
		return near
	}
	if info, err := os.Stat(near); err == nil && !info.IsDir() {
		near = filepath.Dir(near)
	}
	return filepath.Join(near, value)
}

func (o *overlays) placeNear(rec domain.Record, prop string) string {
	project := ""
	if fp, ok := o.activeFormPage(); ok {
		for _, f := range fp.Fields() {
			value := domain.FormatValue(f.Value)
			if f.Type.IsPlace() && f.Name != prop && filepath.IsAbs(domain.ResolveCwd(value)) {
				return domain.ResolveCwd(value)
			}
			if f.TargetKind == "project" && project == "" {
				project = value
			}
		}
	}
	for _, place := range o.ui.schemaFor(rec.Kind).PathsOf(rec) {
		if place.Prop != prop && filepath.IsAbs(place.Path) {
			return place.Path
		}
	}
	project = cmp.Or(project, rec.StringProp("projectId"), o.ui.activeProjectID())
	if p, ok := o.lib.storedRecord(domain.Ref{Kind: "project", ID: project}); ok {
		if dir := domain.ResolveCwd(p.StringProp("cwd")); filepath.IsAbs(dir) {
			return dir
		}
	}
	dir, _ := os.Getwd()
	return dir
}

// openFilePicker answers file.pick. With a property of a record, what is picked goes into it.
// Without one it is a way to a file: its page opens.
func (a *App) openFilePicker(args map[string]any) (dispatch.Result, bool, error) {
	key, path := domain.FormatValue(args["key"]), domain.CleanFSPath(domain.FormatValue(args["path"]))
	if key == "" {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			path = filepath.Dir(path)
		}
		a.lookForFile(path)
		return dispatch.Result{Message: "File picker"}, true, nil
	}
	rec, err := a.store.Get(a.ctxBG(), domain.Ref{Kind: domain.FormatValue(args["kind"]), ID: domain.FormatValue(args["id"])})
	if err != nil {
		return dispatch.Result{}, true, err
	}
	spec, _ := a.ui.schemaFor(rec.Kind).PropertySpec(key)
	spec = domain.ValueSpec(rec, spec)
	want := spec.Type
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

// lookForFile opens the picker that shares its folder, filter and marks with the Files page.
func (a *App) lookForFile(dir string) {
	a.openDialog(overlayFiles, a.hosted.modalSpec(overlayFiles), func(answer any) {
		picked, ok := answer.(files.Picked)
		if !ok {
			return
		}
		if len(picked.Paths) > 1 {
			a.openHostedPage(pageFiles, page.Show{}) // it has the same marks
			return
		}
		_ = a.runAction("file.open_bright", map[string]any{"path": picked.Path})
	})
	start := page.Show{}
	if dir != "" {
		start.Record = domain.Record{Kind: "dir", ID: domain.DirRecordID(dir), Props: map[string]any{"path": dir}}
	}
	a.tellOpenModal(start)
}

// modalSpec is a modal of the shell as a dialog, so that it has an answer.
func (h *pageHost) modalSpec(kind overlayKind) page.Spec {
	return page.Spec{New: func() page.Page {
		p, _ := h.standingModal(kind)
		return p
	}, Keys: h.modalKeys[kind]}
}

// openReader shows a whole file. A folder opens on the Files page instead.
func (a *App) openReader(path string) {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		a.openDirInFilesPage(path)
		return
	}
	text, cut, err := domain.ReadFSText(path, readerBytes)
	if err != nil {
		a.ui.setStatus(domain.ShortCwd(path)+": "+err.Error(), true)
		return
	}
	a.openDialog(overlayReader, reader.Spec(reader.File{Path: path, Text: text, Cut: cut}), nil)
}

// dialogBox is the room of an open dialog. A file to read gets more of it.
func (u *uiState) dialogBox(r render.Rect) render.Rect {
	if u.currentOverlay() == overlayReader {
		return render.Rect{X: r.X + r.W/20, Y: r.Y + 1, W: r.W - 2*(r.W/20), H: r.H - 2}
	}
	return u.modalBox(r)
}
