// Package files implements the Files page with five live-switchable TUI file
// picker prototypes that share one cohesive state (directory, focus, multi-mark,
// filter query, sort, hidden toggle, tree expansion, and preview scroll).
package files

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/searchbox"
)

type sortMode int

const (
	sortName sortMode = iota
	sortModified
	sortSize
	sortType
	sortModeCount
)

func (m sortMode) label() string {
	switch m {
	case sortModified:
		return "modified"
	case sortSize:
		return "size"
	case sortType:
		return "type"
	default:
		return "name"
	}
}

type entry struct {
	name     string
	path     string
	rel      string
	isDir    bool
	size     int64
	modTime  time.Time
	mode     os.FileMode
	depth    int
	expanded bool
}

// entryFileInfo adapts a cached directory entry to os.FileInfo without extra stat calls.
type entryFileInfo struct{ e entry }

func (i entryFileInfo) Name() string       { return i.e.name }
func (i entryFileInfo) Size() int64        { return i.e.size }
func (i entryFileInfo) Mode() fs.FileMode  { return i.e.mode }
func (i entryFileInfo) ModTime() time.Time { return i.e.modTime }
func (i entryFileInfo) IsDir() bool        { return i.e.isDir }
func (i entryFileInfo) Sys() any           { return nil }

type previewData struct {
	path      string
	modTime   time.Time
	size      int64
	isDir     bool
	isBinary  bool
	lines     []string // of a folder
	text      string   // of a file
	cut       bool     // the file goes on after the text
	lineCount int
	errText   string
}

func (d previewData) Path() string       { return d.path }
func (d previewData) ModTime() time.Time { return d.modTime }
func (d previewData) Size() int64        { return d.size }
func (d previewData) IsDir() bool        { return d.isDir }
func (d previewData) IsBinary() bool     { return d.isBinary }
func (d previewData) Lines() []string    { return d.lines }
func (d previewData) Text() string       { return d.text }
func (d previewData) IsCut() bool        { return d.cut }
func (d previewData) LineCount() int     { return d.lineCount }
func (d previewData) ErrText() string    { return d.errText }
func (d previewData) matches(path string, size int64, mod time.Time, isDir bool) bool {
	return d.path == path && d.size == size && d.modTime.Equal(mod) && d.isDir == isDir
}

type protoMeta struct {
	id    string
	num   string
	name  string
	blurb string
}

var prototypes = [...]protoMeta{
	{id: "miller", num: "1", name: "Miller Columns", blurb: "3-pane parent · active · live preview (Ranger/Yazi)"},
	{id: "telescope", num: "2", name: "Telescope Split", blurb: "Fuzzy prompt · ranked matches · tall live preview"},
	{id: "tree", num: "3", name: "Tree + Inspector", blurb: "Expandable directory tree · metadata · preview"},
	{id: "commander", num: "4", name: "Dual Commander", blurb: "Dense table · marked basket · quick-jump roots"},
	{id: "grid", num: "5", name: "Spatial Grid", blurb: "2D card grid · visual scan · bottom preview strip"},
}

const (
	protoMiller = iota
	protoTelescope
	protoTree
	protoCommander
	protoGrid
)

// pickerState owns all shared file-picker data points so cycling between any
// prototype or switching between the Files page and File Picker modal preserves
// directory, focused path, marks, filter, sort, and scroll.
type pickerState struct {
	dir            string
	prevDir        string
	homeDir        string
	focusedPath    string
	cursorByDir    map[string]string
	marked         map[string]bool
	expanded       map[string]bool
	search         *searchbox.Box
	sort           sortMode
	showHidden     bool
	recursive      bool
	previewScroll  int
	entries        []entry
	parentEntries  []entry
	flatEntries    []entry
	treeEntries    []entry
	visited        []string
	preview        previewData
	reading        shownFile
	lastPicked     string
	alignedScopeID string
	scopeRoots     []scopeRoot
	scopeRootIdx   int
	tracked        map[string]bool
	storeMarked    map[string]bool
	lastSyncEpoch  int64
	hasSyncedEpoch bool
	foldersOnly    bool
}

func newPickerState() *pickerState {
	home, _ := os.UserHomeDir()
	wd, err := os.Getwd()
	if err != nil || wd == "" {
		wd = home
	}
	if wd == "" {
		wd = string(filepath.Separator)
	}
	st := &pickerState{
		homeDir:     home,
		cursorByDir: map[string]string{},
		marked:      map[string]bool{},
		expanded:    map[string]bool{},
		tracked:     map[string]bool{},
		storeMarked: map[string]bool{},
		search:      searchbox.New(),
	}
	st.setDir(wd, "")
	return st
}

func (s *pickerState) currentDir() string       { return s.dir }
func (s *pickerState) home() string             { return s.homeDir }
func (s *pickerState) focused() string          { return s.focusedPath }
func (s *pickerState) sortOrder() sortMode      { return s.sort }
func (s *pickerState) showingHidden() bool      { return s.showHidden }
func (s *pickerState) isRecursive() bool        { return s.recursive }
func (s *pickerState) previewOffset() int       { return s.previewScroll }
func (s *pickerState) markedCount() int         { return len(s.marked) }
func (s *pickerState) isMarked(p string) bool   { return s.marked[p] }
func (s *pickerState) isTracked(p string) bool  { return s.tracked[p] }
func (s *pickerState) isExpanded(p string) bool { return s.expanded[p] }
func (s *pickerState) lastPickedPath() string   { return s.lastPicked }

// syncTrackedFromSnapshot reconciles tracked file/dir records and persisted
// marks from Bright's store whenever the snapshot epoch advances.
func (s *pickerState) syncTrackedFromSnapshot(snap page.Snapshot) {
	if snap == nil {
		return
	}
	ep := snap.Epoch()
	if s.hasSyncedEpoch && ep == s.lastSyncEpoch {
		return
	}
	s.lastSyncEpoch = ep
	s.hasSyncedEpoch = true

	nextTracked := map[string]bool{}
	nextStoreMarked := map[string]bool{}
	collect := func(kind string) {
		for rec := range snap.Records(kind) {
			if rec.BoolProp("archived") {
				continue
			}
			p := domain.CleanFSPath(rec.StringProp("path"))
			if p == "" {
				continue
			}
			nextTracked[p] = true
			if rec.BoolProp("marked") {
				nextStoreMarked[p] = true
			}
		}
	}
	collect("file")
	collect("dir")

	if snap.Flag("files.track_marks", true) {
		// Remove marks that were previously synced from store and have now been unmarked there.
		for p := range s.storeMarked {
			if !nextStoreMarked[p] {
				delete(s.marked, p)
			}
		}
		// Add any marks persisted in the store (from previous sessions, g M, or CLI/MCP).
		for p := range nextStoreMarked {
			s.marked[p] = true
		}
	}
	s.tracked = nextTracked
	s.storeMarked = nextStoreMarked
}

func (s *pickerState) markTrackedLocally(p string, marked bool) {
	clean := domain.CleanFSPath(p)
	if clean == "" {
		return
	}
	s.tracked[clean] = true
	if marked {
		s.storeMarked[clean] = true
	} else {
		delete(s.storeMarked, clean)
	}
}

func (s *pickerState) searchText() string {
	if s.search == nil {
		return ""
	}
	return s.search.Text()
}

func (s *pickerState) searchFacts() *page.SearchBox {
	if s.search == nil {
		s.search = searchbox.New()
	}
	return s.search.Facts()
}

func (s *pickerState) searchDo(in page.Search) bool {
	if s.search == nil {
		s.search = searchbox.New()
	}
	return s.search.Do(in)
}

func (s *pickerState) scopeRootsList() []scopeRoot {
	out := make([]scopeRoot, len(s.scopeRoots))
	copy(out, s.scopeRoots)
	return out
}

// syncScope updates cached scope roots from s and aligns the active directory
// when a scope newly activates with a valid project/task root directory.
func (s *pickerState) syncScope(snap page.Snapshot) bool {
	if snap == nil {
		return false
	}
	sc, roots, active := resolveScopeRoots(snap)
	if !active {
		s.scopeRoots = nil
		s.alignedScopeID = ""
		s.scopeRootIdx = 0
		return false
	}
	s.scopeRoots = roots
	if len(roots) == 0 {
		s.alignedScopeID = sc.ID
		s.scopeRootIdx = 0
		return false
	}
	if sc.ID != s.alignedScopeID {
		s.alignedScopeID = sc.ID
		s.scopeRootIdx = 0
		if s.dir != roots[0].Dir() {
			s.setDir(roots[0].Dir(), "")
			return true
		}
	}
	return false
}

// jumpScopeRoot navigates to the active scope's root directory (cycling through
// bound project roots when multiple exist).
func (s *pickerState) jumpScopeRoot(snap page.Snapshot) (scopeRoot, bool) {
	if snap != nil {
		_, roots, active := resolveScopeRoots(snap)
		if active {
			s.scopeRoots = roots
		}
	}
	if len(s.scopeRoots) == 0 {
		return scopeRoot{}, false
	}
	if s.scopeRootIdx >= len(s.scopeRoots) {
		s.scopeRootIdx = 0
	}
	target := s.scopeRoots[s.scopeRootIdx]
	if target.Dir() == s.dir && len(s.scopeRoots) > 1 {
		s.scopeRootIdx = (s.scopeRootIdx + 1) % len(s.scopeRoots)
		target = s.scopeRoots[s.scopeRootIdx]
	} else {
		s.scopeRootIdx = (s.scopeRootIdx + 1) % len(s.scopeRoots)
	}
	s.setDir(target.Dir(), "")
	return target, true
}

func (s *pickerState) markedPaths() []string {
	out := make([]string, 0, len(s.marked))
	for p := range s.marked {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

func (s *pickerState) recentDirs() []string {
	out := make([]string, len(s.visited))
	copy(out, s.visited)
	return out
}

func (s *pickerState) parentDir() string {
	if s.dir == "" {
		return ""
	}
	p := filepath.Dir(s.dir)
	if p == s.dir {
		return ""
	}
	return p
}

func (s *pickerState) parentItems() []entry { return s.parentEntries }

func (s *pickerState) setDir(dir, preferred string) {
	cleaned := filepath.Clean(dir)
	if info, err := os.Stat(cleaned); err != nil || !info.IsDir() {
		return
	}
	if s.dir != "" && s.dir != cleaned {
		s.prevDir = s.dir
		if s.focusedPath != "" {
			s.cursorByDir[s.dir] = s.focusedPath
		}
	}
	s.dir = cleaned
	s.recordVisited(cleaned)
	s.reloadDir()
	if preferred == "" {
		preferred = s.cursorByDir[cleaned]
	}
	s.focusPathOrFirst(preferred, s.entries)
	s.previewScroll = 0
	s.refreshPreview()
}

func (s *pickerState) recordVisited(dir string) {
	s.visited = slices.DeleteFunc(s.visited, func(v string) bool { return v == dir })
	s.visited = append([]string{dir}, s.visited...)
	if len(s.visited) > 10 {
		s.visited = s.visited[:10]
	}
}

func (s *pickerState) reloadDir() {
	s.entries = s.read(s.dir)
	if par := s.parentDir(); par != "" {
		s.parentEntries = s.read(par)
	} else {
		s.parentEntries = nil
	}
	s.rebuildTree()
	s.rebuildFlat()
}

func (s *pickerState) rebuildTree() {
	var out []entry
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 4 || len(out) > 400 {
			return
		}
		items := s.read(dir)
		for _, it := range items {
			it.depth = depth
			it.expanded = it.isDir && s.expanded[it.path]
			out = append(out, it)
			if it.expanded {
				walk(it.path, depth+1)
			}
			if len(out) > 400 {
				return
			}
		}
	}
	walk(s.dir, 0)
	s.treeEntries = out
}

func (s *pickerState) rebuildFlat() {
	if !s.recursive {
		s.flatEntries = s.entries
		return
	}
	var out []entry
	const maxItems = 350
	const maxDepth = 3
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > maxDepth || len(out) >= maxItems {
			return
		}
		for _, it := range s.read(dir) {
			if it.name == ".git" || it.name == "node_modules" {
				continue
			}
			if rel, err := filepath.Rel(s.dir, it.path); err == nil {
				it.rel = rel
			}
			out = append(out, it)
			if len(out) >= maxItems {
				return
			}
			if it.isDir && depth < maxDepth {
				walk(it.path, depth+1)
			}
		}
	}
	walk(s.dir, 0)
	s.flatEntries = out
}

func (s *pickerState) visibleItems(protoIdx int, query string) []entry {
	var src []entry
	switch protoIdx {
	case protoTree:
		src = s.treeEntries
	case protoTelescope:
		src = s.flatEntries
	default:
		src = s.entries
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return src
	}
	type scored struct {
		e     entry
		score int
	}
	var matched []scored
	for _, it := range src {
		target := it.name
		if it.rel != "" {
			target = it.rel
		}
		if sc, ok := fuzzyScore(strings.ToLower(target), q); ok {
			matched = append(matched, scored{e: it, score: sc})
		}
	}
	slices.SortStableFunc(matched, func(a, b scored) int {
		return cmp.Compare(b.score, a.score)
	})
	out := make([]entry, len(matched))
	for i, m := range matched {
		out[i] = m.e
	}
	return out
}

func (s *pickerState) focusedIndex(items []entry) int {
	if len(items) == 0 {
		return 0
	}
	for i, it := range items {
		if it.path == s.focusedPath {
			return i
		}
	}
	return 0
}

func (s *pickerState) focusedEntry(items []entry) (entry, bool) {
	if len(items) == 0 {
		return entry{}, false
	}
	idx := s.focusedIndex(items)
	return items[idx], true
}

func (s *pickerState) focusIndex(idx int, items []entry) {
	if len(items) == 0 {
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(items) {
		idx = len(items) - 1
	}
	next := items[idx].path
	if next != s.focusedPath {
		s.focusedPath = next
		s.cursorByDir[s.dir] = next
		s.previewScroll = 0
		s.refreshPreview()
	}
}

func (s *pickerState) focusPathOrFirst(path string, items []entry) {
	if len(items) == 0 {
		s.focusedPath = ""
		return
	}
	if path != "" {
		for _, it := range items {
			if it.path == path {
				s.focusedPath = path
				s.cursorByDir[s.dir] = path
				return
			}
		}
	}
	s.focusedPath = items[0].path
	s.cursorByDir[s.dir] = s.focusedPath
}

func (s *pickerState) syncSelectionForProto(protoIdx int, query string) {
	items := s.visibleItems(protoIdx, query)
	if len(items) == 0 {
		return
	}
	for _, it := range items {
		if it.path == s.focusedPath {
			s.refreshPreview()
			return
		}
	}
	// If focusedPath is inside a subdirectory (e.g. from Tree or Recursive Telescope),
	// keep it visible when possible, else focus its enclosing dir in currentDir.
	if s.focusedPath != "" && strings.HasPrefix(s.focusedPath, s.dir+string(filepath.Separator)) {
		rel := strings.TrimPrefix(s.focusedPath, s.dir+string(filepath.Separator))
		top := strings.SplitN(rel, string(filepath.Separator), 2)[0]
		topPath := filepath.Join(s.dir, top)
		for _, it := range items {
			if it.path == topPath {
				s.focusedPath = topPath
				s.refreshPreview()
				return
			}
		}
	}
	s.focusedPath = items[0].path
	s.refreshPreview()
}

func (s *pickerState) toggleMark(path string) bool {
	if path == "" {
		return false
	}
	if s.marked[path] {
		delete(s.marked, path)
		return false
	}
	s.marked[path] = true
	return true
}

func (s *pickerState) clearMarks() int {
	n := len(s.marked)
	clear(s.marked)
	return n
}

func (s *pickerState) toggleHidden(protoIdx int, query string) {
	s.showHidden = !s.showHidden
	s.reloadDir()
	s.syncSelectionForProto(protoIdx, query)
}

func (s *pickerState) cycleSort(protoIdx int, query string) {
	s.sort = (s.sort + 1) % sortModeCount
	s.reloadDir()
	s.syncSelectionForProto(protoIdx, query)
}

func (s *pickerState) toggleRecursive(protoIdx int, query string) {
	s.recursive = !s.recursive
	s.rebuildFlat()
	s.syncSelectionForProto(protoIdx, query)
}

func (s *pickerState) toggleExpand(path string) {
	if s.expanded[path] {
		delete(s.expanded, path)
	} else {
		s.expanded[path] = true
	}
	s.rebuildTree()
}

func (s *pickerState) collapseTree(path string) bool {
	if s.expanded[path] {
		delete(s.expanded, path)
		s.rebuildTree()
		return true
	}
	parent := filepath.Dir(path)
	if parent != s.dir && strings.HasPrefix(parent, s.dir) {
		s.focusedPath = parent
		s.refreshPreview()
		return true
	}
	return false
}

func (s *pickerState) goUp() bool {
	par := s.parentDir()
	if par == "" {
		return false
	}
	leaving := s.dir
	s.setDir(par, leaving)
	return true
}

func (s *pickerState) goPrevDir() bool {
	if s.prevDir == "" || s.prevDir == s.dir {
		return false
	}
	s.setDir(s.prevDir, "")
	return true
}

func (s *pickerState) goHome() bool {
	if s.homeDir == "" {
		return false
	}
	s.setDir(s.homeDir, "")
	return true
}

func (s *pickerState) scrollPreview(delta int) {
	next := s.previewScroll + delta
	if next < 0 {
		next = 0
	}
	size := len(s.preview.Lines())
	if s.reading.shows(s.preview) {
		size = s.reading.text().Len()
	}
	if maxOff := max(0, size-3); next > maxOff {
		next = maxOff
	}
	s.previewScroll = next
}

func (s *pickerState) markPicked(path string) { s.lastPicked = path }

func (s *pickerState) currentPreview() previewData { return s.preview }

func (s *pickerState) refreshPreview() {
	p := s.focusedPath
	if p == "" {
		s.preview = previewData{}
		return
	}
	info, err := os.Stat(p)
	if err != nil {
		s.preview = previewData{path: p, errText: err.Error()}
		return
	}
	if s.preview.matches(p, info.Size(), info.ModTime(), info.IsDir()) {
		return
	}
	if info.IsDir() {
		children := readDirEntries(p, s.showHidden, s.sort)
		lines := make([]string, 0, len(children))
		for _, ch := range children {
			prefix := "  "
			if ch.isDir {
				prefix = "▸ "
			}
			lines = append(lines, fmt.Sprintf("%s%-30s %8s", prefix, ch.name, formatSize(ch)))
		}
		if len(lines) == 0 {
			lines = []string{"(empty directory)"}
		}
		s.preview = previewData{
			path: p, modTime: info.ModTime(), size: info.Size(), isDir: true,
			lines: lines, lineCount: len(children),
		}
		return
	}
	text, cut, err := domain.ReadFSText(p, previewBytes)
	switch {
	case errors.Is(err, domain.ErrNotText):
		s.preview = previewData{
			path: p, modTime: info.ModTime(), size: info.Size(), isBinary: true,
			lines: []string{fmt.Sprintf("Binary file (%s)", formatBytes(info.Size()))},
		}
	case err != nil:
		s.preview = previewData{path: p, modTime: info.ModTime(), size: info.Size(), errText: err.Error()}
	default:
		s.preview = previewData{
			path: p, modTime: info.ModTime(), size: info.Size(),
			text: text, cut: cut, lineCount: strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1,
		}
	}
}

// read lists a folder. Where only a folder can be picked, only folders are in it.
func (s *pickerState) read(dir string) []entry {
	all := readDirEntries(dir, s.showHidden, s.sort)
	if s.foldersOnly {
		all = slices.DeleteFunc(all, func(e entry) bool { return !e.isDir })
	}
	return all
}

func readDirEntries(dir string, showHidden bool, mode sortMode) []entry {
	raw, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]entry, 0, len(raw))
	for _, d := range raw {
		name := d.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		info, _ := d.Info()
		var size int64
		var mod time.Time
		var fm os.FileMode
		if info != nil {
			size = info.Size()
			mod = info.ModTime()
			fm = info.Mode()
		}
		out = append(out, entry{
			name:    name,
			path:    filepath.Join(dir, name),
			isDir:   d.IsDir(),
			size:    size,
			modTime: mod,
			mode:    fm,
		})
	}
	sortEntries(out, mode)
	return out
}

func sortEntries(items []entry, mode sortMode) {
	slices.SortFunc(items, func(a, b entry) int {
		if a.isDir != b.isDir {
			if a.isDir {
				return -1
			}
			return 1
		}
		switch mode {
		case sortModified:
			if !a.modTime.Equal(b.modTime) {
				if a.modTime.After(b.modTime) {
					return -1
				}
				return 1
			}
		case sortSize:
			if a.size != b.size {
				return cmp.Compare(b.size, a.size)
			}
		case sortType:
			if c := cmp.Compare(strings.ToLower(filepath.Ext(a.name)), strings.ToLower(filepath.Ext(b.name))); c != 0 {
				return c
			}
		}
		return cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
}

func fuzzyScore(haystack, needle string) (int, bool) {
	if needle == "" {
		return 0, true
	}
	if idx := strings.Index(haystack, needle); idx >= 0 {
		bonus := 200 - idx*2
		if idx == 0 {
			bonus += 100
		}
		return bonus - len(haystack), true
	}
	hi, score, streak := 0, 0, 0
	for i := 0; i < len(needle); i++ {
		ch := needle[i]
		found := false
		for hi < len(haystack) {
			if haystack[hi] == ch {
				streak++
				score += 10 + streak*4
				if hi == 0 || haystack[hi-1] == '/' || haystack[hi-1] == '_' || haystack[hi-1] == '-' || haystack[hi-1] == '.' {
					score += 15
				}
				hi++
				found = true
				break
			}
			streak = 0
			hi++
		}
		if !found {
			return 0, false
		}
	}
	return score - len(haystack), true
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%dB", n)
	}
}

func formatSize(e entry) string {
	if e.isDir {
		return "dir"
	}
	return formatBytes(e.size)
}

func shortPath(p, home string) string {
	if home != "" && (p == home || strings.HasPrefix(p, home+string(filepath.Separator))) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}
