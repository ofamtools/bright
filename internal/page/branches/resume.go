package branches

import (
	"encoding/json"
	"maps"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

// keptWalk names commits by their hash. What is not saved has none, so there the walk starts
// again at the folder.
type keptWalk struct {
	At       string   `json:"at,omitempty"`
	Pins     []string `json:"pins,omitempty"`
	Turned   bool     `json:"turned,omitempty"`
	All      bool     `json:"all,omitempty"`
	Commits  int      `json:"commits,omitempty"` // the row in the list of commits
	OnFiles  bool     `json:"onFiles,omitempty"`
	File     string   `json:"file,omitempty"`
	DiffOpen bool     `json:"diffOpen,omitempty"`
}

type kept struct {
	Search string                     `json:"search,omitempty"`
	Walks  map[string]json.RawMessage `json:"walks"`
}

func (w *Walker) keep() keptWalk {
	k := keptWalk{At: w.graph.Commit(w.cursor).Hash, Turned: w.turned, All: w.all}
	for _, pin := range w.pins {
		k.Pins = append(k.Pins, w.graph.Commit(pin).Hash)
	}
	return k
}

func (w *Walker) resume(k keptWalk) {
	if k.All != w.all {
		w.All()
	}
	var pins []int
	for _, hash := range k.Pins {
		at := w.graph.Find(hash)
		if hash == "" || at == domain.NoCommit || !w.GoTo(at) {
			break // the range is not there any more
		}
		pins = append(pins, at)
	}
	if at := w.graph.Find(k.At); k.At != "" && at != domain.NoCommit {
		w.GoTo(at)
	}
	if w.note = ""; len(pins) == len(k.Pins) {
		w.pins, w.turned = pins, k.Turned
		w.follow()
	}
}

func (p *Page) Keep(page.Snapshot) any {
	k := kept{Search: p.search.Text(), Walks: maps.Clone(p.kept)}
	if k.Walks == nil {
		k.Walks = map[string]json.RawMessage{}
	}
	for repo, walk := range p.walks {
		w := walk.keep()
		if walk == p.walk {
			w.Commits, w.OnFiles, w.DiffOpen = p.commits.Keep(0, nil).At, p.onFiles, p.open != (wanted{})
			if r, ok := p.fileRows.Current(p.rows()); ok {
				f, _ := r.File()
				w.File = f.Path
			}
		}
		if raw, err := json.Marshal(w); err == nil {
			k.Walks[repo] = raw
		}
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.search.Return(k.Search)
	p.kept = k.Walks
}

// goBack puts the walk through this repo where it was before the update, once its commits are read.
func (p *Page) goBack() {
	raw, ok := p.kept[p.in.RepoID]
	if !ok || p.walk == nil {
		return
	}
	delete(p.kept, p.in.RepoID)
	var k keptWalk
	if !page.ReadKept(raw, &k) {
		return
	}
	p.walk.resume(k)
	p.refresh()
	p.commits.Return(list.Kept{At: k.Commits}, len(p.selection.Range.Commits), nil)
	p.onFiles = k.OnFiles && p.locked()
	p.keptFile, p.keptDiff = k.File, k.DiffOpen && p.locked()
	if p.keptDiff && !p.onFiles {
		p.keptDiff = false
		p.openDiff()
	}
	p.settle()
}

// backToFile does the same for the list of files, which is read later.
func (p *Page) backToFile() {
	if p.keptFile == "" {
		return
	}
	p.fileRows.Find(p.rows(), p.files.Source, p.keptFile)
	if p.keptDiff {
		p.openDiff()
	}
	p.keptFile, p.keptDiff = "", false
}
