package files

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-tui/presenter"
)

//go:embed view.json
var viewRaw []byte

var viewParts = func() map[string]json.RawMessage {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("files view.json: " + err.Error())
	}
	return parts
}()

// Picked is emitted via page.Result when the File Picker modal confirms a file
// selection. Paths holds all multi-marked paths when marks exist, or []string{Path}.
type Picked struct {
	Path  string
	Paths []string
}

// Page hosts five switchable TUI file picker views backed by one shared
// pickerState so directory, focus, marks, filter, sort, and scroll carry over
// across layouts and between the full Files page and File Picker modal.
type Page struct {
	host           *declarative.Host
	shellHost      *declarative.Host
	drawItems      []entry
	st             *pickerState
	modal          bool
	protoIdx       int
	defaultProto   int
	defaultSetting string
	appliedDefault string
	protoChosen    bool
	searching      bool
	cursor         list.List
	gridCols       int
	viewportH      int
	lastW          int
	lastH          int
	focusRegion    string
	reading        view.MarkdownStyle // how the preview of a file is laid out
	pick           pick
}

func newFilesPage(st *pickerState, modal bool, proto int, setting string, pk pick) *Page {
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p := &Page{
		st:             st,
		modal:          modal,
		protoIdx:       proto,
		defaultProto:   proto,
		defaultSetting: setting,
		gridCols:       3,
		viewportH:      20,
		pick:           pk,
	}
	p.host = declarative.New(declarative.Spec{
		View: viewParts["page"], Arrange: presenter.NewList, MinW: 30, MinH: 10,
		Read: p.readFrame, Do: noop,
		Painters: map[string]declarative.Painter{"shell": p.paintShell},
	})
	p.shellHost = declarative.New(declarative.Spec{
		View: viewParts["shell"], Arrange: presenter.NewList,
		Read: p.readShell, Do: noop,
		Painters: map[string]declarative.Painter{
			"proto_hits":    p.paintProtoHits,
			"list_region":   p.paintListRegion,
			"item_hit":      p.paintItemHit,
			"miller_parent": p.paintMillerParent,
			"inspector":     p.paintInspector,
			"preview":       p.paintPreview,
			"basket":        p.paintBasket,
			"recent":        p.paintRecent,
			"grid_cards":    p.paintGrid,
		},
	})
	return p
}

// views is how the t menu and minor.trait.tabs go through the ways to show the files.
var views = cycles.All(
	cycles.Pair(cycles.Subtab, "", "proto_next", "proto_prev"),
	cycles.Pair(cycles.View, "", "proto_next", "proto_prev"),
)

// Spec registers the backwards-compatible standalone Files page with the app shell.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page {
			return newFilesPage(newPickerState(), false, protoMiller, settingPageDefaultView, pick{})
		},
		Keys:   keys(),
		Cycles: views,
	}
}

// Specs returns the full Files page (defaulting to Tree + Inspector via
// ui.files_page_default_view) and the File Picker modal (defaulting to Dual
// Commander via ui.files_modal_default_view), backed by one shared pickerState.
func Specs() (full, modal page.Spec) {
	st := newPickerState()
	full = page.Spec{
		New:    func() page.Page { return newFilesPage(st, false, protoTree, settingPageDefaultView, pick{}) },
		Keys:   keys(),
		Cycles: views,
	}
	modal = page.Spec{
		New:  func() page.Page { return newFilesPage(st, true, protoCommander, settingModalDefaultView, pick{}) },
		Keys: modalKeys(),
	}
	return full, modal
}

// keys holds only the Files page keys that cannot live in minor.page.files:
// 1..5 are intercepted as vim counts, and y would occlude normal y-chords.
// All other normal-mode Files page keys live in minor.page.files in bindings.json.
func keys() []page.Key {
	return []page.Key{
		{Name: "1", Mode: "normal", Intent: page.Command{Name: "proto_1"}},
		{Name: "2", Mode: "normal", Intent: page.Command{Name: "proto_2"}},
		{Name: "3", Mode: "normal", Intent: page.Command{Name: "proto_3"}},
		{Name: "4", Mode: "normal", Intent: page.Command{Name: "proto_4"}},
		{Name: "5", Mode: "normal", Intent: page.Command{Name: "proto_5"}},
		{Name: "y", Mode: "normal", Intent: page.Command{Name: "yank"}},
	}
}

func modalKeys() []page.Key {
	out := keys()
	add := func(names, mode, cmd string) {
		for _, n := range strings.Fields(names) {
			out = append(out, page.Key{Name: n, Mode: mode, Intent: page.Command{Name: cmd}})
		}
	}
	add("tab v", "normal", "proto_next")
	add("backtab shift+tab V", "normal", "proto_prev")
	add("enter", "normal", "enter")
	add("backspace", "normal", "up")
	add("space", "normal", "mark")
	add("c", "normal", "clear_marks")
	add(".", "normal", "toggle_hidden")
	add("s", "normal", "cycle_sort")
	add("R", "normal", "toggle_recursive")
	add("~", "normal", "go_home")
	add("-", "normal", "go_prev")
	add("J", "normal", "preview_down")
	add("K", "normal", "preview_up")
	add("esc", "normal", "escape")
	out = append(out, page.Key{Name: "S", Mode: "normal", When: "hasScopeRoot", Intent: page.Command{Name: "go_scope_root"}})
	add("q", "normal", "close")
	add("o", "normal", "open_page")
	add("home", "normal", "top")
	add("end", "normal", "bottom")
	add("/", "normal", "start_search")
	add("esc enter", "insert", "exit_search")
	return out
}

// SetDir lets tests or callers point the picker at a specific directory.
func (p *Page) SetDir(dir string) {
	p.st.setDir(dir, "")
	p.syncCursor()
}

// PrototypeID returns the active prototype identifier.
func (p *Page) PrototypeID() string { return prototypes[p.protoIdx].id }

// Dir returns the active directory path.
func (p *Page) Dir() string { return p.st.currentDir() }

// FocusedPath returns the currently focused file or directory path.
func (p *Page) FocusedPath() string { return p.st.focused() }

// MarkedPaths returns all multi-selected paths in sorted order.
func (p *Page) MarkedPaths() []string { return p.st.markedPaths() }

func (p *Page) focusedRecord(s page.Snapshot) (domain.Record, bool) {
	items := p.items()
	cur, ok := p.st.focusedEntry(items)
	if !ok || cur.path == "" {
		return domain.Record{}, false
	}
	kind := "file"
	id := domain.FileRecordID(cur.path)
	if cur.isDir {
		kind = "dir"
		id = domain.DirRecordID(cur.path)
	}
	var existing *domain.Record
	if s != nil {
		if stored, found := s.Record(domain.Ref{Kind: kind, ID: id}); found {
			existing = &stored
		}
	}
	rec := domain.BuildFSRecord(cur.path, cur.isDir, entryFileInfo{e: cur}, existing)
	if p.st.isMarked(cur.path) {
		rec.Props["marked"] = true
	}
	return rec, true
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	items := p.items()
	at := p.st.focusedIndex(items)
	cols := 1
	rowH := 1
	chrome := 7
	if p.modal {
		chrome = 9
	}
	var vt, vb int
	if p.protoIdx == protoGrid {
		cols = max(1, p.gridCols)
		rowH = 4
		chrome += 4
		if len(items) > 0 {
			totalRows := (len(items) + cols - 1) / cols
			topRow, botRow := p.cursor.ViewRange(totalRows)
			vt = min(len(items)-1, topRow*cols)
			vb = min(len(items)-1, (botRow+1)*cols-1)
		}
	} else {
		vt, vb = p.cursor.ViewRange(len(items))
	}
	meta := prototypes[p.protoIdx]
	focus := p.focusRegion
	if focus == "" {
		focus = "list"
	}
	extra := map[string]string{
		"prototype": meta.id,
		"view":      meta.id,
		"focus":     focus,
	}
	if p.modal {
		extra["modal"] = "true"
	} else {
		extra["nestedNav"] = "true"
	}
	if p.searching {
		extra["searching"] = "true"
	}
	guards := map[string]string{}
	if sc, roots, ok := resolveScopeRoots(s); ok {
		extra["scope"] = sc.ID
		if len(roots) > 0 {
			extra["hasScopeRoot"] = "true"
			guards["hasScopeRoot"] = "true"
		}
	} else if len(p.st.scopeRootsList()) > 0 {
		extra["hasScopeRoot"] = "true"
		guards["hasScopeRoot"] = "true"
	}
	focusedRec, hasFocused := p.focusedRecord(s)
	sb := p.st.searchFacts()
	f := page.Facts{
		Focused:    focusedRec,
		HasFocused: hasFocused,
		Cursor: page.Cursor{
			At:          at,
			Size:        len(items),
			Chrome:      chrome,
			RowHeight:   rowH,
			Columns:     cols,
			ViewTop:     vt,
			ViewBottom:  vb,
			HasViewport: true,
			InHistory:   true,
		},
		Badge:   page.Badge{Text: fmt.Sprintf("▤ Files · %s %s", meta.num, meta.name), Color: "cyan"},
		Search:  sb,
		ModeFor: "*",
		Extra:   extra,
		Guards:  guards,
	}
	if at := cmp.Or(p.st.focused(), p.st.currentDir()); at != "" {
		f.Places = []string{at}
	}
	if p.modal && p.searching && sb != nil {
		f.Editing = true
		f.Caret = sb.Caret
		f.TextLen = utf8.RuneCountInString(sb.Text)
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Show:
		p.searching = false
		p.syncFromSnapshot(s)
		if !in.Record.Ref().IsZero() {
			if raw := cmp.Or(in.Record.StringProp("cwd"), in.Record.StringProp("path")); raw != "" {
				if resolved := domain.ResolveCwd(raw); resolved != "" {
					if info, err := os.Stat(resolved); err == nil && info.IsDir() {
						p.st.setDir(resolved, "")
					}
				}
			}
		}
		p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
		p.syncCursor()
	case page.Settle:
		p.syncFromSnapshot(s)
		p.settle(in.W, in.H)
	case page.Select:
		p.focusRegion = "list"
		items := p.items()
		p.st.focusIndex(in.Index, items)
		p.syncCursor()
	case page.Click:
		switch in.Kind {
		case "tab":
			p.focusRegion = "list"
			return p.switchProto(in.Index)
		case "region":
			if in.ID != "" {
				p.focusRegion = in.ID
			}
		case "row":
			switch in.ID {
			case "parent":
				p.focusRegion = "list"
				pItems := p.st.parentItems()
				if in.Index >= 0 && in.Index < len(pItems) {
					it := pItems[in.Index]
					if it.isDir {
						p.st.setDir(it.path, "")
						p.syncCursor()
						p.settleCursor(p.lastH)
					} else if p.st.goUp() {
						p.st.focusPathOrFirst(it.path, p.items())
						p.st.refreshPreview()
						p.syncCursor()
						p.settleCursor(p.lastH)
					}
				}
			case "recent":
				p.focusRegion = "list"
				recent := p.st.recentDirs()
				if in.Index >= 0 && in.Index < len(recent) {
					p.st.setDir(recent[in.Index], "")
					p.syncCursor()
					p.settleCursor(p.lastH)
				}
			case "basket":
				p.focusRegion = "basket"
				marked := p.st.markedPaths()
				if in.Index >= 0 && in.Index < len(marked) {
					target := marked[in.Index]
					items := p.items()
					for i, it := range items {
						if it.path == target {
							p.st.focusIndex(i, items)
							p.syncCursor()
							p.settleCursor(p.lastH)
							break
						}
					}
				}
			default:
				p.focusRegion = "list"
				items := p.items()
				p.st.focusIndex(in.Index, items)
				p.syncCursor()
				p.settleCursor(p.lastH)
			}
		}
	case page.JumpRoot:
		if p.protoIdx == protoTree {
			items := p.items()
			if len(items) > 0 {
				cur := p.st.focusedIndex(items)
				next := list.JumpRootIndex(cur, len(items), in.Delta, func(i int) bool {
					return items[i].depth == 0
				})
				p.st.focusIndex(next, items)
				p.syncCursor()
			}
		}
	case page.Column:
		return p.handleColumn(in.Step, s)
	case page.Type:
		if p.modal && p.searching {
			if p.st.searchDo(page.Search{Rune: in.Rune}) {
				p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
				p.syncCursor()
			}
		}
	case page.Edit:
		if p.modal && p.searching {
			if p.st.searchDo(page.Search{Op: in.Op}) {
				p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
				p.syncCursor()
			}
		}
	case page.Search:
		if s != nil {
			p.st.setFilterMode(s.FilterMode("*"))
		}
		if p.st.searchDo(in) {
			p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
			p.syncCursor()
		} else if in.Op == "clear" {
			p.st.syncSelectionForProto(p.protoIdx, "")
			p.syncCursor()
		}
	case page.Command:
		return p.command(in.Name, s)
	}
	return nil
}

func (p *Page) syncFromSnapshot(s page.Snapshot) {
	if s == nil {
		return
	}
	p.st.setFilterMode(s.FilterMode("*"))
	if !p.protoChosen && p.defaultSetting != "" {
		raw := settingText(s, p.defaultSetting)
		if raw != "" && raw != p.appliedDefault {
			if idx, ok := protoIndexByID(raw); ok {
				p.protoIdx = idx
				p.appliedDefault = raw
				p.shellHost.Reset()
				p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
				p.cursor.Reset()
				p.syncCursor()
			}
		} else if raw == "" && p.appliedDefault != "" {
			p.protoIdx = p.defaultProto
			p.appliedDefault = ""
			p.shellHost.Reset()
			p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
			p.cursor.Reset()
			p.syncCursor()
		}
	}
	p.reading = view.ReadingStyle(s, settingText(s, settingReader) == "plain")
	if p.pick.asks() { // it stays where the question began, and marks are only for the answer
		return
	}
	if p.st.syncScope(s) {
		p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
		p.cursor.Reset()
		p.syncCursor()
	}
	p.st.syncTrackedFromSnapshot(s)
}

func (p *Page) settle(w, h int) {
	p.lastH = h
	innerW := w
	chromeH := 7
	if p.modal {
		innerW = max(1, w-2)
		chromeH = 9
	}
	p.viewportH = max(4, h-chromeH)
	if innerW >= 120 {
		p.gridCols = 4
	} else if innerW >= 88 {
		p.gridCols = 3
	} else if innerW >= 56 {
		p.gridCols = 2
	} else {
		p.gridCols = 1
	}
	p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
	p.settleCursor(h)
}

func (p *Page) settleCursor(h int) {
	if h <= 0 {
		return
	}
	items := p.items()
	idx := p.st.focusedIndex(items)
	chrome := 3
	if p.modal {
		chrome = 5
	}
	bodyH := max(1, h-chrome)
	if p.protoIdx == protoGrid {
		cols := max(1, p.gridCols)
		row := idx / cols
		totalRows := (len(items) + cols - 1) / cols
		p.cursor.Select(row, totalRows)
		p.cursor.Settle(totalRows, gridVisibleRows(bodyH))
		return
	}
	p.cursor.Select(idx, len(items))
	p.cursor.Settle(len(items), p.listHeight(bodyH))
}

func (p *Page) listHeight(bodyH int) int {
	switch p.protoIdx {
	case protoTelescope:
		promptH := 3
		if bodyH < 10 {
			promptH = 1
		}
		return max(1, max(1, bodyH-promptH)-2)
	case protoCommander:
		return max(1, bodyH-3)
	default:
		return max(1, bodyH-2)
	}
}

func gridVisibleRows(bodyH int) int {
	stripH := min(7, max(4, bodyH/3))
	gridH := max(4, bodyH-stripH)
	return max(1, gridH/4)
}

func (p *Page) listStart(idx, total, height int) int {
	if total <= height || height <= 0 {
		return 0
	}
	top := p.cursor.Top()
	if idx < top {
		top = idx
	} else if idx >= top+height {
		top = idx - height + 1
	}
	return max(0, min(top, total-height))
}

// Found are the files and folders that match.
func (p *Page) Found(_ page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	var found []int
	for i, it := range p.items() {
		if _, ok := match.MatchFields(it.name, cmp.Or(it.rel, it.name), it.name+" "+it.rel); ok {
			found = append(found, i)
		}
	}
	return found, true
}

func (p *Page) items() []entry {
	return p.st.visibleItems(p.protoIdx, p.st.searchText())
}

func (p *Page) syncCursor() {
	items := p.items()
	idx := p.st.focusedIndex(items)
	if p.protoIdx == protoGrid {
		cols := max(1, p.gridCols)
		totalRows := (len(items) + cols - 1) / cols
		p.cursor.Select(idx/cols, totalRows)
		return
	}
	p.cursor.Select(idx, len(items))
}

func (p *Page) switchProto(nextIdx int) []page.Effect {
	n := len(prototypes)
	nextIdx = ((nextIdx % n) + n) % n
	p.protoIdx = nextIdx
	p.protoChosen = true
	p.shellHost.Reset()
	p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
	p.cursor.Reset()
	p.syncCursor()
	p.settleCursor(p.lastH)
	m := prototypes[p.protoIdx]
	return []page.Effect{page.Status{
		Text: fmt.Sprintf("Files [%s/%d] %s — %s · %s (%d marked)",
			m.num, n, m.name, shortPath(p.st.currentDir(), p.st.home()), filepath.Base(p.st.focused()), p.st.markedCount()),
	}}
}

func (p *Page) handleColumn(step int, s page.Snapshot) []page.Effect {
	items := p.items()
	if p.protoIdx == protoGrid {
		idx := p.st.focusedIndex(items) + step
		p.st.focusIndex(idx, items)
		p.syncCursor()
		return nil
	}
	if step < 0 {
		return p.goLeft()
	}
	return p.goRight(false, s)
}

func (p *Page) goLeft() []page.Effect {
	items := p.items()
	if p.protoIdx == protoTree {
		if cur, ok := p.st.focusedEntry(items); ok && p.st.collapseTree(cur.path) {
			p.syncCursor()
			return nil
		}
	}
	if p.st.goUp() {
		p.syncCursor()
		return []page.Effect{page.Status{Text: "Dir -> " + shortPath(p.st.currentDir(), p.st.home())}}
	}
	return nil
}

func (p *Page) goRight(fromEnter bool, s page.Snapshot) []page.Effect {
	items := p.items()
	cur, ok := p.st.focusedEntry(items)
	if !ok {
		if fromEnter && p.pick.takes(true) && p.st.searchText() == "" { // an empty folder
			return p.answerPick(p.st.currentDir())
		}
		return nil
	}
	if fromEnter && p.pick.takesOnEnter(cur.isDir) {
		return p.answerPick(cur.path)
	}
	if cur.isDir {
		if p.protoIdx == protoTree {
			if !p.st.isExpanded(cur.path) {
				p.st.toggleExpand(cur.path)
				p.syncCursor()
				return nil
			}
		}
		p.st.setDir(cur.path, "")
		p.syncCursor()
		return []page.Effect{page.Status{Text: "Dir -> " + shortPath(p.st.currentDir(), p.st.home())}}
	}
	if p.modal {
		if !fromEnter {
			return nil
		}
		return p.pickCurrent(cur)
	}
	if fromEnter && s != nil {
		p.st.markPicked(cur.path)
		args := map[string]any{"path": cur.path}
		if pid := activeScopeProjectID(s); pid != "" {
			args["projectId"] = pid
		}
		return []page.Effect{page.Run{Action: "file.open_mabuchii", Args: args}}
	}
	return p.pickCurrent(cur)
}

func (p *Page) pickCurrent(cur entry) []page.Effect {
	p.st.markPicked(cur.path)
	var statusText string
	var paths []string
	if n := p.st.markedCount(); n > 0 {
		paths = p.st.markedPaths()
		statusText = fmt.Sprintf("Picked %d marked path(s) · active: %s", n, shortPath(cur.path, p.st.home()))
	} else {
		paths = []string{cur.path}
		statusText = fmt.Sprintf("Picked %s (%s)", shortPath(cur.path, p.st.home()), formatSize(cur))
	}
	if p.modal {
		p.searching = false
		return []page.Effect{
			page.Result{Value: Picked{Path: cur.path, Paths: paths}},
			page.Status{Text: statusText},
			page.Close{},
		}
	}
	return []page.Effect{page.Status{Text: statusText}}
}

func (p *Page) moveCursor(delta int, wrap bool) {
	items := p.items()
	if len(items) == 0 {
		return
	}
	step := delta
	if p.protoIdx == protoGrid {
		step = delta * max(1, p.gridCols)
	}
	next := p.st.focusedIndex(items) + step
	if wrap {
		next = ((next % len(items)) + len(items)) % len(items)
	}
	p.st.focusIndex(next, items)
	p.syncCursor()
	p.settleCursor(p.lastH)
}

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	switch name {
	case "pick_focused":
		if cur, ok := p.st.focusedEntry(p.items()); ok && p.pick.takes(cur.isDir) {
			return p.answerPick(cur.path)
		}
	case "pick_here":
		return p.answerPick(p.st.currentDir())
	case "proto_next":
		return p.switchProto(p.protoIdx + 1)
	case "proto_prev":
		return p.switchProto(p.protoIdx - 1)
	case "proto_1":
		return p.switchProto(protoMiller)
	case "proto_2":
		return p.switchProto(protoTelescope)
	case "proto_3":
		return p.switchProto(protoTree)
	case "proto_4":
		return p.switchProto(protoCommander)
	case "proto_5":
		return p.switchProto(protoGrid)
	case "enter":
		return p.goRight(true, s)
	case "up":
		return p.goLeft()
	case "col_left":
		return p.handleColumn(-1, s)
	case "col_right":
		return p.handleColumn(1, s)
	case "move_down":
		p.moveCursor(1, false)
	case "move_up":
		p.moveCursor(-1, false)
	case "move_down_wrap":
		wrap := s == nil || s.Flag("ui.readline_wrap", true)
		p.moveCursor(1, wrap)
	case "move_up_wrap":
		wrap := s == nil || s.Flag("ui.readline_wrap", true)
		p.moveCursor(-1, wrap)
	case "top":
		items := p.items()
		p.st.focusIndex(0, items)
		p.syncCursor()
		p.settleCursor(p.lastH)
	case "bottom":
		items := p.items()
		if len(items) > 0 {
			p.st.focusIndex(len(items)-1, items)
			p.syncCursor()
			p.settleCursor(p.lastH)
		}
	case "page_down":
		p.moveCursor(max(1, p.viewportH/2), false)
	case "page_up":
		p.moveCursor(-max(1, p.viewportH/2), false)
	case "start_search":
		if p.modal {
			p.searching = true
		}
	case "exit_search", "normal":
		if p.modal && p.searching {
			p.searching = false
		}
	case "mark":
		items := p.items()
		cur, ok := p.st.focusedEntry(items)
		if !ok {
			return nil
		}
		added := p.st.toggleMark(cur.path)
		idx := p.st.focusedIndex(items)
		if idx+1 < len(items) {
			p.st.focusIndex(idx+1, items)
			p.syncCursor()
		}
		verb := "Unmarked"
		if added {
			verb = "Marked"
		}
		effs := []page.Effect{}
		if s != nil && s.Flag(settingTrackMarks, false) {
			action := "file.track"
			if cur.isDir {
				action = "dir.track"
			}
			args := map[string]any{"path": cur.path, "marked": added}
			if pid := activeScopeProjectID(s); pid != "" {
				args["projectId"] = pid
			}
			p.st.markTrackedLocally(cur.path, added)
			effs = append(effs, page.Run{Action: action, Args: args})
		}
		effs = append(effs, page.Status{
			Text: fmt.Sprintf("%s %s (%d marked)", verb, cur.name, p.st.markedCount()),
		})
		return effs
	case "clear_marks":
		prev := p.st.markedPaths()
		n := p.st.clearMarks()
		effs := []page.Effect{}
		if s != nil && s.Flag(settingTrackMarks, false) {
			for _, mp := range prev {
				fileRef := domain.Ref{Kind: "file", ID: domain.FileRecordID(mp)}
				dirRef := domain.Ref{Kind: "dir", ID: domain.DirRecordID(mp)}
				action := ""
				if _, found := s.Record(dirRef); found {
					action = "dir.track"
				} else if _, found := s.Record(fileRef); found {
					action = "file.track"
				}
				if action == "" {
					continue
				}
				p.st.markTrackedLocally(mp, false)
				effs = append(effs, page.Run{Action: action, Args: map[string]any{"path": mp, "marked": false}})
			}
		}
		effs = append(effs, page.Status{Text: fmt.Sprintf("Cleared %d mark(s)", n)})
		return effs
	case "toggle_hidden":
		p.st.toggleHidden(p.protoIdx, p.st.searchText())
		p.syncCursor()
		return []page.Effect{page.Status{Text: fmt.Sprintf("Hidden files = %v", p.st.showingHidden())}}
	case "cycle_sort":
		p.st.cycleSort(p.protoIdx, p.st.searchText())
		p.syncCursor()
		return []page.Effect{page.Status{Text: "Sort = " + p.st.sortOrder().label()}}
	case "toggle_recursive":
		p.st.toggleRecursive(p.protoIdx, p.st.searchText())
		p.syncCursor()
		return []page.Effect{page.Status{Text: fmt.Sprintf("Recursive index = %v", p.st.isRecursive())}}
	case "go_home":
		if p.st.goHome() {
			p.syncCursor()
			return []page.Effect{page.Status{Text: "Dir -> " + shortPath(p.st.currentDir(), p.st.home())}}
		}
	case "go_prev":
		if p.st.goPrevDir() {
			p.syncCursor()
			return []page.Effect{page.Status{Text: "Dir -> " + shortPath(p.st.currentDir(), p.st.home())}}
		}
	case "go_scope_root":
		if target, ok := p.st.jumpScopeRoot(s); ok {
			p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
			p.cursor.Reset()
			p.syncCursor()
			p.settleCursor(p.lastH)
			return []page.Effect{page.Status{Text: fmt.Sprintf("Scope root (%s) -> %s", target.Label(), shortPath(target.Dir(), p.st.home()))}}
		}
	case "preview_down":
		p.st.scrollPreview(5)
	case "preview_up":
		p.st.scrollPreview(-5)
	case "yank":
		if n := p.st.markedCount(); n > 0 {
			return []page.Effect{page.Status{
				Text: fmt.Sprintf("Selection (%d): %s", n, strings.Join(p.st.markedPaths(), "  ")),
			}}
		}
		if cur, ok := p.st.focusedEntry(p.items()); ok && cur.path != "" {
			if s != nil {
				action := "file.copy_path"
				if cur.isDir {
					action = "dir.copy_path"
				}
				return []page.Effect{page.Run{Action: action, Args: map[string]any{"path": cur.path}}}
			}
			return []page.Effect{page.Status{Text: "Path: " + cur.path}}
		}
	case "close":
		if p.modal {
			p.searching = false
			return []page.Effect{page.Close{}}
		}
	case "open_page":
		if p.modal {
			p.searching = false
			return []page.Effect{page.Close{}, page.GoTo{Page: "files"}}
		}
	case "reset":
		if s != nil {
			p.st.setFilterMode(s.FilterMode("*"))
		}
		p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
		p.syncCursor()
		p.settleCursor(p.lastH)
	case "escape", "esc":
		if p.modal {
			if p.searching {
				p.searching = false
				return nil
			}
			return []page.Effect{page.Close{}}
		}
		if p.st.searchText() != "" {
			p.st.searchDo(page.Search{Op: "clear"})
			p.st.syncSelectionForProto(p.protoIdx, "")
			p.syncCursor()
			return []page.Effect{page.Status{Text: "Cleared filter"}}
		}
		return []page.Effect{page.Back{}}
	}
	return nil
}
