package app

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/files"
	"bright/internal/page/form"
	"bright/internal/page/picker"
	"bright/internal/page/reader"
	"bright/internal/render"
)

const readFile, pickFile, readerBytes = "record.read_file", "file.pick", 4 << 20

var dirScopeChips = map[[2]bool][2]string{
	{true, true}: {"★ tracked", "amber"}, {true, false}: {"★ dir", "amber"},
	{false, true}: {"● tracked", "blue"}, {false, false}: {"dir", "muted"},
}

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
	if value = domain.ResolveCwd(value); filepath.IsAbs(value) {
		return value
	}
	near := o.placeNear(rec, prop)
	if value == "" {
		return near
	}
	if info, err := os.Stat(near); err == nil && !info.IsDir() {
		return filepath.Join(filepath.Dir(near), value)
	}
	return filepath.Join(near, value)
}

func (o *overlays) placeNear(rec domain.Record, prop string) string {
	project := ""
	if fp, ok := o.activeFormPage(); ok {
		for _, f := range fp.Fields() {
			if v := domain.FormatValue(f.Value); f.Type.IsPlace() && f.Name != prop && filepath.IsAbs(domain.ResolveCwd(v)) {
				return domain.ResolveCwd(v)
			} else if f.TargetKind == "project" && project == "" {
				project = v
			}
		}
	}
	for _, place := range o.ui.schemaFor(rec.Kind).PathsOf(rec) {
		if place.Prop != prop && filepath.IsAbs(place.Path) {
			return place.Path
		}
	}
	for _, ref := range [][3]string{{"dir", strings.TrimSpace(rec.StringProp("dirId")), "path"}, {"project", cmp.Or(project, rec.StringProp("projectId"), o.ui.activeProjectID()), "cwd"}} {
		if r, ok := o.lib.storedRecord(domain.Ref{Kind: ref[0], ID: ref[1]}); ok {
			if dir := domain.ResolveCwd(r.StringProp(ref[2])); filepath.IsAbs(dir) {
				return dir
			}
		}
	}
	dir, _ := os.Getwd()
	return dir
}

// openFilePicker answers file.pick. With a record property it fills that field; otherwise it
// opens the picker scoped to an explicit, picked (scope=pick), or focused dir record.
func (a *App) openFilePicker(args map[string]any) (dispatch.Result, bool, error) {
	key, path := domain.FormatValue(args["key"]), domain.CleanFSPath(domain.FormatValue(args["path"]))
	if key == "" {
		if sc := strings.ToLower(strings.TrimSpace(domain.FormatValue(args["scope"]))); sc == "pick" || sc == "dirs" {
			a.openDirScopePicker(path)
			return dispatch.Result{Message: "File picker · Dir scopes"}, true, nil
		}
		dirPath, dirRec := a.resolveFilePickerDir(args, path)
		return dispatch.Result{Message: a.openScopedFilePicker(dirRec, dirPath)}, true, nil
	}
	rec, err := a.store.Get(a.ctxBG(), domain.Ref{Kind: domain.FormatValue(args["kind"]), ID: domain.FormatValue(args["id"])})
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
			_ = a.runAction("file.open_bright", map[string]any{"path": picked.Path})
		}
	})
	start := page.Show{}
	if dir != "" {
		start.Record = domain.Record{Kind: "dir", ID: domain.DirRecordID(dir), Props: map[string]any{"path": dir}}
	}
	a.tellOpenModal(start)
}

func (a *App) dirScopeChip(rec domain.Record) [2]string {
	v, has := rec.Prop("tracked")
	return dirScopeChips[[2]bool{a.ui.isRecordStarred(rec), !has || v == nil || domain.Truthy(v)}]
}

func (a *App) openScopedFilePicker(rec domain.Record, dirPath string) string {
	if a.lookForFile(dirPath); dirPath == "" || rec.Kind != "dir" {
		return "File picker"
	}
	msg := "File picker · ⊞ " + cmp.Or(rec.Title(), filepath.Base(dirPath)) + " (" + a.dirScopeChip(rec)[0] + ")"
	a.ui.setStatus(msg, false)
	return msg
}

func (a *App) resolveFilePickerDir(args map[string]any, rawPath string) (string, domain.Record) {
	if rawPath != "" {
		if info, err := os.Stat(rawPath); err == nil && !info.IsDir() {
			rawPath = filepath.Dir(rawPath)
		}
		rec, _ := a.lib.storedRecord(domain.Ref{Kind: "dir", ID: domain.DirRecordID(rawPath)})
		return rawPath, rec
	}
	id := cmp.Or(domain.FormatValue(args["dirId"]), domain.FormatValue(args["scope"]))
	if id == "" && strings.EqualFold(domain.FormatValue(args["kind"]), "dir") {
		id = domain.FormatValue(args["id"])
	}
	if id = strings.TrimSpace(id); id != "" {
		if rec, ok := a.recordByRef(domain.Ref{Kind: "dir", ID: id}); ok {
			return domain.CleanFSPath(rec.StringProp("path")), rec
		}
	}
	if rec, ok := a.focusedRecord(); ok && rec.Kind == "dir" {
		return domain.CleanFSPath(rec.StringProp("path")), rec
	}
	return "", domain.Record{}
}

func (a *App) openDirScopePicker(current string) {
	dirs, starRank, starPrefix := slices.Clone(a.ui.cachedDirs()), map[bool]int{true: 0, false: 1}, map[bool]string{true: "★ "}
	slices.SortStableFunc(dirs, func(x, y domain.Record) int {
		return cmp.Or(cmp.Compare(starRank[a.ui.isRecordStarred(x)], starRank[a.ui.isRecordStarred(y)]), cmp.Compare(y.IntProp("useCount"), x.IntProp("useCount")), strings.Compare(strings.ToLower(x.Title()), strings.ToLower(y.Title())))
	})
	seen, byID, items := map[string]bool{}, map[string]domain.Record{}, make([]picker.Item, 0, len(dirs)+1)
	if current != "" {
		items = append(items, picker.Item{ID: "", Label: "(Current folder)", Detail: domain.ShortCwd(current), Badge: "all", Color: "cyan"})
	}
	for _, r := range dirs {
		p := domain.CleanFSPath(r.StringProp("path"))
		if info, err := os.Stat(p); r.BoolProp("archived") || p == "" || seen[p] || err != nil || !info.IsDir() {
			continue
		}
		seen[p], byID[r.ID] = true, r
		detail, chip := domain.ShortCwd(p), a.dirScopeChip(r)
		if proj, ok := a.lib.storedRecord(domain.Ref{Kind: "project", ID: strings.TrimSpace(r.StringProp("projectId"))}); ok && proj.Title() != "" {
			detail += " · " + proj.Title()
		}
		items = append(items, picker.Item{ID: r.ID, Label: starPrefix[a.ui.isRecordStarred(r)] + cmp.Or(strings.TrimSpace(r.Title()), filepath.Base(p)), Detail: detail, Badge: chip[0], Color: chip[1]})
	}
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
