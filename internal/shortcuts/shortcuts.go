// Package shortcuts makes missing shortcuts (symlinks) in a folder from plain links: a path in
// that folder and the place it points to. It never deletes or replaces anything on disk.
package shortcuts

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Link is one wanted shortcut: Title is its path inside the folder, URL what it points to.
type Link struct{ Title, URL string }

// Plan is what to look at. Without a Folder there is nothing to do.
type Plan struct {
	Home   string // what ~ stands for
	Folder string // where the shortcuts are
	Links  []Link
}

// The states of an Item.
const (
	InPlace = "in place"
	Missing = "missing" // only Look says it: Make would create it
	Created = "created"
	Kept    = "kept"    // something else is at that path
	Skipped = "skipped" // no shortcut can be made
)

// Item is what became of one shortcut.
type Item struct {
	Path   string `json:"path"`
	Target string `json:"target,omitempty"`
	State  string `json:"state"`
	Note   string `json:"note,omitempty"`
}

// Report is what Look or Make found. Note says why nothing was looked at.
type Report struct {
	Folder string `json:"folder,omitempty"`
	Note   string `json:"note,omitempty"`
	Items  []Item `json:"items,omitempty"`
}

// Look only reports.
func Look(p Plan) Report { return run(p, false) }

// Make creates the shortcuts that are missing, with their parent folders.
func Make(p Plan) Report { return run(p, true) }

// Created says if a shortcut was created.
func (r Report) Created() bool {
	return slices.ContainsFunc(r.Items, func(i Item) bool { return i.State == Created })
}

// Lines is the report in plain words. Shortcuts that are in place are only counted.
func (r Report) Lines() []string {
	var out []string
	if r.Note != "" {
		out = append(out, "shortcuts: "+r.Note)
	}
	inPlace := 0
	for _, it := range r.Items {
		if it.State == InPlace && it.Note == "" {
			inPlace++
			continue
		}
		line := fmt.Sprintf("shortcut: %-8s  %s", it.State, it.Path)
		if it.Target != "" {
			line += " -> " + it.Target
		}
		if it.Note != "" {
			line += " (" + it.Note + ")"
		}
		out = append(out, line)
	}
	if inPlace > 0 {
		out = append(out, fmt.Sprintf("shortcuts: %d in place in %s", inPlace, r.Folder))
	}
	return out
}

func run(p Plan, write bool) Report {
	if strings.TrimSpace(p.Folder) == "" {
		return Report{}
	}
	folder, err := localPath(p.Home, strings.TrimSpace(p.Folder))
	if err != nil {
		return Report{Note: fmt.Sprintf("the folder %q is not a full path, so no shortcuts are made", p.Folder)}
	}
	rep := Report{Folder: folder}
	if len(p.Links) == 0 {
		return rep
	}
	// The first folder below home has to be there already (~/hub): not everybody has one.
	// Outside home it is the parent of the folder.
	anchor := filepath.Dir(folder)
	if rel, err := filepath.Rel(p.Home, folder); err == nil && filepath.IsLocal(rel) && rel != "." {
		top, _, _ := strings.Cut(rel, string(filepath.Separator))
		anchor = filepath.Join(p.Home, top)
	}
	if st, err := os.Stat(anchor); err != nil || !st.IsDir() {
		rep.Note = short(p.Home, anchor) + " does not exist, so no shortcuts are made"
		return rep
	}

	wanted := map[string][]string{} // path in the folder -> the URLs that ask for it
	for _, l := range p.Links {
		title := strings.TrimSpace(l.Title)
		clean := filepath.Clean(title)
		if title == "" || clean == "." || strings.HasPrefix(title, "~") || !filepath.IsLocal(clean) || slices.Contains(strings.Split(filepath.ToSlash(title), "/"), "..") {
			rep.Items = append(rep.Items, Item{Path: fmt.Sprintf("%q", l.Title), State: Skipped, Note: "refused: the title has to be a path inside the folder"})
			continue
		}
		wanted[clean] = append(wanted[clean], strings.TrimSpace(l.URL))
	}
	paths := make([]string, 0, len(wanted))
	for path := range wanted {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, rel := range paths {
		rep.Items = append(rep.Items, one(p.Home, folder, rel, wanted[rel], write))
	}
	return rep
}

func one(home, folder, rel string, urls []string, write bool) Item {
	path := filepath.Join(folder, rel)
	it := Item{Path: short(home, path), State: Skipped}
	target, err := localPath(home, urls[0])
	for _, other := range urls[1:] {
		if same, serr := localPath(home, other); serr != nil || err != nil || same != target {
			it.Note = fmt.Sprintf("%d Links have this path and point to different places: %s", len(urls), strings.Join(urls, ", "))
			return it
		}
	}
	if err != nil {
		it.Note = err.Error()
		return it
	}
	it.Target = short(home, target)
	if len(urls) > 1 {
		it.Note = fmt.Sprintf("%d Links have this path", len(urls))
	}
	if !staysInside(folder, path) {
		it.Note = "refused: a parent folder is a shortcut that leads out of the folder"
		return it
	}
	want, targetErr := os.Stat(target)
	switch have, err := os.Lstat(path); {
	case err == nil:
		it.State = Kept
		if have.Mode()&fs.ModeSymlink == 0 {
			it.Note = "a file or folder is there"
			return it
		}
		to, _ := os.Readlink(path)
		if !filepath.IsAbs(to) {
			to = filepath.Join(filepath.Dir(path), to)
		}
		if got, err := os.Stat(path); filepath.Clean(to) == target || err == nil && targetErr == nil && os.SameFile(got, want) {
			it.State = InPlace
			if targetErr != nil {
				it.State, it.Note = Skipped, "the target does not exist"
			}
			return it
		}
		it.Note = "it points to " + short(home, filepath.Clean(to))
	case !errors.Is(err, fs.ErrNotExist):
		it.Note = err.Error()
	case targetErr != nil:
		it.Note = "the target does not exist"
	case !write:
		it.State = Missing
	default:
		if err = os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
			err = os.Symlink(target, path) // fails if something is there by now
		}
		if err != nil {
			it.Note = err.Error()
			return it
		}
		it.State = Created
	}
	return it
}

// staysInside follows the parents of path that exist and says if they are still in folder. The
// folder itself can be a shortcut.
func staysInside(folder, path string) bool {
	for dir := filepath.Dir(path); dir != folder; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); err != nil {
			continue // not there yet, or below a file: making it says so
		}
		real, err := filepath.EvalSymlinks(dir)
		root, rootErr := filepath.EvalSymlinks(folder)
		if err != nil || rootErr != nil {
			return false
		}
		in, err := filepath.Rel(root, real)
		return err == nil && filepath.IsLocal(in)
	}
	return true
}

// localPath reads a full path, a path that starts with ~, or a file: URL.
func localPath(home, raw string) (string, error) {
	notLocal := fmt.Errorf("%q is not a local path", raw)
	path := raw
	if len(raw) >= 5 && strings.EqualFold(raw[:5], "file:") {
		u, err := url.Parse(raw)
		if err != nil || u.Host != "" && u.Host != "localhost" {
			return "", notLocal
		}
		if path = u.Path; u.Opaque != "" { // file:~/notes
			if path, err = url.PathUnescape(u.Opaque); err != nil {
				return "", notLocal
			}
		}
		if strings.HasPrefix(path, "/~") {
			path = path[1:]
		}
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		path = filepath.Join(home, path[1:])
	}
	if !filepath.IsAbs(path) {
		return "", notLocal
	}
	return filepath.Clean(path), nil
}

func short(home, path string) string {
	if rel, err := filepath.Rel(home, path); err == nil && home != "" && filepath.IsLocal(rel) && rel != "." {
		return "~/" + filepath.ToSlash(rel)
	}
	return path
}
