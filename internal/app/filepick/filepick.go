// Package filepick holds pure directory-scope and start-path helpers for the App file picker.
package filepick

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
)

var dirScopeChips = map[[2]bool][2]string{
	{true, true}: {"★ tracked", "amber"}, {true, false}: {"★ dir", "amber"},
	{false, true}: {"● tracked", "blue"}, {false, false}: {"dir", "muted"},
}

// ScopeChip returns the badge text and tone for a directory scope record.
func ScopeChip(rec domain.Record, starred bool) [2]string {
	v, has := rec.Prop("tracked")
	return dirScopeChips[[2]bool{starred, !has || v == nil || domain.Truthy(v)}]
}

// PlaceStart resolves the initial filesystem path for a place-typed form field.
func PlaceStart(rec domain.Record, prop, value string, fields []form.Field, schema domain.NounSchema, activeProjectID string, stored func(domain.Ref) (domain.Record, bool)) string {
	if value = domain.ResolveCwd(value); filepath.IsAbs(value) {
		return value
	}
	near := PlaceNear(rec, prop, fields, schema, activeProjectID, stored)
	if value == "" {
		return near
	}
	if info, err := os.Stat(near); err == nil && !info.IsDir() {
		return filepath.Join(filepath.Dir(near), value)
	}
	return filepath.Join(near, value)
}

// PlaceNear picks a sensible nearby directory for rec from form fields, schema paths, or project cwd.
func PlaceNear(rec domain.Record, prop string, fields []form.Field, schema domain.NounSchema, activeProjectID string, stored func(domain.Ref) (domain.Record, bool)) string {
	project := ""
	for _, f := range fields {
		if v := domain.FormatValue(f.Value); f.Type.IsPlace() && f.Name != prop && filepath.IsAbs(domain.ResolveCwd(v)) {
			return domain.ResolveCwd(v)
		} else if f.TargetKind == "project" && project == "" {
			project = v
		}
	}
	for _, place := range schema.PathsOf(rec) {
		if place.Prop != prop && filepath.IsAbs(place.Path) {
			return place.Path
		}
	}
	for _, ref := range [][3]string{{"dir", strings.TrimSpace(rec.StringProp("dirId")), "path"}, {"project", cmp.Or(project, rec.StringProp("projectId"), activeProjectID), "cwd"}} {
		if r, ok := stored(domain.Ref{Kind: ref[0], ID: ref[1]}); ok {
			if dir := domain.ResolveCwd(r.StringProp(ref[2])); filepath.IsAbs(dir) {
				return dir
			}
		}
	}
	dir, _ := os.Getwd()
	return dir
}

// ResolveDir resolves the target directory path and dir record from file.pick args or focus.
func ResolveDir(
	args map[string]any,
	rawPath string,
	stored func(domain.Ref) (domain.Record, bool),
	byRef func(domain.Ref) (domain.Record, bool),
	focused func() (domain.Record, bool),
) (string, domain.Record) {
	if rawPath != "" {
		if info, err := os.Stat(rawPath); err == nil && !info.IsDir() {
			rawPath = filepath.Dir(rawPath)
		}
		rec, _ := stored(domain.Ref{Kind: "dir", ID: domain.DirRecordID(rawPath)})
		return rawPath, rec
	}
	id := cmp.Or(domain.FormatValue(args["dirId"]), domain.FormatValue(args["scope"]))
	if id == "" && strings.EqualFold(domain.FormatValue(args["kind"]), "dir") {
		id = domain.FormatValue(args["id"])
	}
	if id = strings.TrimSpace(id); id != "" {
		if rec, ok := byRef(domain.Ref{Kind: "dir", ID: id}); ok {
			return domain.CleanFSPath(rec.StringProp("path")), rec
		}
	}
	if rec, ok := focused(); ok && rec.Kind == "dir" {
		return domain.CleanFSPath(rec.StringProp("path")), rec
	}
	return "", domain.Record{}
}

// ScopeItems builds the sorted picker rows and ID lookup map for tracked/starred directory scopes.
func ScopeItems(
	dirs []domain.Record,
	current string,
	isStarred func(domain.Record) bool,
	stored func(domain.Ref) (domain.Record, bool),
) ([]picker.Item, map[string]domain.Record) {
	sorted := slices.Clone(dirs)
	starRank, starPrefix := map[bool]int{true: 0, false: 1}, map[bool]string{true: "★ "}
	slices.SortStableFunc(sorted, func(x, y domain.Record) int {
		return cmp.Or(cmp.Compare(starRank[isStarred(x)], starRank[isStarred(y)]), cmp.Compare(y.IntProp("useCount"), x.IntProp("useCount")), strings.Compare(strings.ToLower(x.Title()), strings.ToLower(y.Title())))
	})
	seen, byID, items := map[string]bool{}, map[string]domain.Record{}, make([]picker.Item, 0, len(sorted)+1)
	if current != "" {
		items = append(items, picker.Item{ID: "", Label: "(Current folder)", Detail: domain.ShortCwd(current), Badge: "all", Color: "cyan"})
	}
	for _, r := range sorted {
		p := domain.CleanFSPath(r.StringProp("path"))
		if info, err := os.Stat(p); r.BoolProp("archived") || p == "" || seen[p] || err != nil || !info.IsDir() {
			continue
		}
		seen[p], byID[r.ID] = true, r
		detail, chip := domain.ShortCwd(p), ScopeChip(r, isStarred(r))
		if proj, ok := stored(domain.Ref{Kind: "project", ID: strings.TrimSpace(r.StringProp("projectId"))}); ok && proj.Title() != "" {
			detail += " · " + proj.Title()
		}
		items = append(items, picker.Item{ID: r.ID, Label: starPrefix[isStarred(r)] + cmp.Or(strings.TrimSpace(r.Title()), filepath.Base(p)), Detail: detail, Badge: chip[0], Color: chip[1]})
	}
	return items, byID
}
