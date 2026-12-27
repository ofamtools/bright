package domain

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// ListOfFolders is what PropertySpec.ListOf says when every entry of a list is a folder.
const ListOfFolders = "folder"

// IsPlace reports whether a value of this type is a place on the disk.
func (t PropertyType) IsPlace() bool { return t == PropPath || t == PropFile || t == PropDir }

// RecordPath is a place on the disk that a record names, as it is stored: it can begin with ~
// or be relative.
type RecordPath struct{ Prop, Path string }

// PathsOf are the places that a record names, in the order of its noun. The first one is the
// place of the record.
func (n NounSchema) PathsOf(rec Record) []RecordPath {
	var out []RecordPath
	for _, p := range n.Properties {
		switch {
		case p.Type.IsPlace():
			if path := ResolveCwd(rec.StringProp(p.Name)); path != "" {
				out = append(out, RecordPath{Prop: p.Name, Path: path})
			}
		case p.ListOf == ListOfFolders:
			for _, dir := range Strings(rec.Props[p.Name]) {
				if path := ResolveCwd(dir); path != "" {
					out = append(out, RecordPath{Prop: p.Name, Path: path})
				}
			}
		}
	}
	return out
}

// OnDisk reports whether something is at a path. An error means that nobody can tell.
func OnDisk(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return err == nil, nil
	}
	return false, err
}

// Places are the folder of a line on the board and then its changed files.
func (w WorkItem) Places() []string {
	folder := ResolveCwd(w.Path)
	if folder == "" {
		return nil
	}
	out := []string{folder}
	for _, file := range w.Changed {
		out = append(out, filepath.Join(folder, file))
	}
	return out
}
