package mdweb

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// browseEntry is one folder or document that the picker of the index offers.
type browseEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  bool   `json:"dir"`
}

// browseListing is what the picker shows for one folder. OtherFiles counts the
// files in it that the index can not hold.
type browseListing struct {
	Path       string        `json:"path"`
	Parent     string        `json:"parent,omitempty"`
	Home       string        `json:"home,omitempty"`
	Entries    []browseEntry `json:"entries"`
	OtherFiles int           `json:"otherFiles"`
}

// handleAPIIndexBrowse lists one folder for the picker: /api/index/browse?dir=.
// Without a dir it lists the served root, or the home folder.
func (h *Handler) handleAPIIndexBrowse(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	listing, err := h.browseFolder(r.URL.Query().Get("dir"))
	if err != nil {
		writeHTTPError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, listing)
}

func (h *Handler) browseFolder(dir string) (browseListing, error) {
	home, _ := os.UserHomeDir()
	if strings.TrimSpace(dir) == "" {
		if dir = home; !h.cfg.AllowAnyLocalFile {
			dir = h.rootDir
		}
	}
	abs, err := resolveIndexTargetPath(dir, h.rootDir)
	if err != nil {
		return browseListing{}, err
	}
	if !h.cfg.AllowAnyLocalFile {
		// A server for one folder shows nothing outside of it.
		if err := h.checkJailed(abs); err != nil {
			return browseListing{}, err
		}
		home = h.rootDir
	}
	found, err := os.ReadDir(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return browseListing{}, &httpError{http.StatusNotFound, "folder not found: " + abs}
		}
		return browseListing{}, &httpError{http.StatusBadRequest, "cannot open folder: " + err.Error()}
	}
	out := browseListing{Path: abs, Home: home, Entries: []browseEntry{}}
	if parent := filepath.Dir(abs); parent != abs && (h.cfg.AllowAnyLocalFile || h.checkJailed(parent) == nil) {
		out.Parent = parent
	}
	for _, e := range found {
		entry := browseEntry{Name: e.Name(), Path: filepath.Join(abs, e.Name()), Dir: e.IsDir()}
		if e.Type()&os.ModeSymlink != 0 {
			real, err := filepath.EvalSymlinks(entry.Path)
			if !h.cfg.AllowAnyLocalFile && (err != nil || !containsPath(h.evalRoot, filepath.Clean(real))) {
				// A link that leads out of the served folder is not shown.
				continue
			}
			if err == nil {
				// A scan does not follow a link, so the folder behind it is offered.
				if info, err := os.Stat(real); err == nil && info.IsDir() {
					entry.Path, entry.Dir = h.servedPath(filepath.Clean(real)), true
				}
			}
		}
		if !entry.Dir && !isIndexableFile(entry.Name) {
			out.OtherFiles++
			continue
		}
		out.Entries = append(out.Entries, entry)
	}
	sort.SliceStable(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if a.Dir != b.Dir {
			return a.Dir
		}
		if ah, bh := strings.HasPrefix(a.Name, "."), strings.HasPrefix(b.Name, "."); ah != bh {
			return bh
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out, nil
}

// servedPath names a resolved path the way the server names its root, which may
// itself lie behind a link (/tmp on a Mac). Other paths stay as they are.
func (h *Handler) servedPath(real string) string {
	if h.cfg.AllowAnyLocalFile {
		return real
	}
	rel, err := filepath.Rel(h.evalRoot, real)
	if err != nil {
		return real
	}
	return filepath.Join(h.rootDir, rel)
}
