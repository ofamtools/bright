package files

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"
)

type hint struct{ k, l string }

// Draw renders the Files page or modal through its declarative view.json hosts.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.lastW, p.lastH = c.Area.W, c.Area.H
	p.host.Draw(c, s)
}

func (p *Page) hitScope() string {
	if p.modal {
		return "modal"
	}
	return "page"
}

func (p *Page) readFrame(page.Snapshot) declarative.Reading {
	return declarative.Reading{
		Values: func() []value.Field { return []value.Field{declarative.Flag("modal", p.modal)} },
	}
}

func (p *Page) paintShell(at declarative.Place) {
	items := p.items()
	if len(items) > 0 && p.protoIdx != protoGrid {
		idx := p.st.focusedIndex(items)
		p.shellHost.Do(page.Settle{W: at.Rect.W, H: at.Rect.H}, at.Snapshot)
		p.shellHost.Do(page.Select{Index: idx}, at.Snapshot)
	}
	sub := at.Canvas
	sub.Area = at.Rect
	p.shellHost.Draw(sub, at.Snapshot)
}

func (p *Page) readShell(s page.Snapshot) declarative.Reading {
	items := p.items()
	p.drawItems = items
	innerW := max(1, p.lastW)
	if p.modal {
		innerW = max(1, p.lastW-2)
	}
	lines := make([]declarative.Line, len(items))
	for i, it := range items {
		it := it
		lines[i] = declarative.Line{
			Key: fmt.Sprintf("%d:%s", i, it.path),
			Values: func() []value.Field {
				mark, markTone := "  ", "muted"
				if p.st.isMarked(it.path) {
					mark, markTone = "✓ ", "emerald"
				}
				icon, iconTone := entryIconAndTone(it)
				treeIcon := icon
				if it.isDir && it.expanded {
					treeIcon = "▾"
				}
				indent := ""
				if it.depth > 0 {
					indent = strings.Repeat("│ ", it.depth-1) + "├ "
				}
				label, relLabel := it.name, it.name
				if it.rel != "" {
					relLabel = it.rel
				}
				if it.isDir {
					label += "/"
					relLabel += "/"
				}
				sz := formatSize(it)
				return []value.Field{
					declarative.Toned("mark", mark, markTone),
					declarative.Toned("icon", icon+" ", iconTone),
					declarative.Toned("treeIcon", treeIcon+" ", iconTone),
					declarative.Text("indent", indent),
					declarative.Text("name", it.name),
					declarative.Text("label", label),
					declarative.Text("relLabel", relLabel),
					declarative.Flag("isDir", it.isDir),
					declarative.Flag("showSize", innerW >= 24),
					declarative.Text("size", sz),
					declarative.Text("sizeCol", fmt.Sprintf("%8s", sz)),
					declarative.Text("ageCol", fmt.Sprintf("%10s", formatAge(it.modTime))),
				}
			},
		}
	}
	return declarative.Reading{
		Lines:  lines,
		Values: func() []value.Field { return p.shellValues(s, items) },
	}
}

func (p *Page) shellValues(s page.Snapshot, items []entry) []value.Field {
	innerW, innerH := max(1, p.lastW), max(1, p.lastH)
	if p.modal {
		innerW, innerH = max(1, p.lastW-2), max(1, p.lastH-2)
	}
	bodyH := max(1, innerH-3)
	sc, hasScope := page.ActiveScope(s)
	if hasScope && sc.IsEmpty() {
		hasScope = false
	}

	// Proto bar tabs + scope chip + blurb fit calculation.
	end := innerW - 1
	x := 2
	if p.modal {
		x = 1 + runewidth.StringWidth(" "+p.pick.badge()+" ") + 1
		if t := p.pick.title(); t != "" {
			x += min(28, runewidth.StringWidth(t)) + 1
		}
	} else {
		x += runewidth.StringWidth("tab/v view ")
	}
	scopePill, scopeTone, scopeW := "", "", 0
	if hasScope {
		chip := sc.Icon + " " + render.Truncate(sc.Title, 16)
		scopeW = len([]rune(chip)) + 3
		if end-scopeW >= 2 {
			scopePill = " " + chip + " "
			scopeTone = scopeToneName(sc)
		}
	}
	tabsEnd := end
	if scopeW > 0 && end-x > scopeW+16 {
		tabsEnd = end - scopeW
	}
	compactTabs := innerW < 105 || p.modal
	var tabs [5]string
	for i, m := range prototypes {
		lbl := fmt.Sprintf(" [%s] %s ", m.num, m.name)
		if compactTabs {
			lbl = fmt.Sprintf(" %s:%s ", m.num, shortProtoName(m.id))
		}
		if x >= tabsEnd {
			break
		}
		tabs[i] = render.Truncate(lbl, tabsEnd-x)
		x += runewidth.StringWidth(tabs[i]) + 1
	}
	blurb := ""
	if !p.modal && x+10 < tabsEnd {
		blurb = "· " + prototypes[p.protoIdx].blurb
	}

	// State bar.
	sPad := 2
	if p.modal {
		sPad = 1
	}
	sEnd := innerW - sPad
	dirText := render.Truncate("▸ "+shortPath(p.st.currentDir(), p.st.home()), max(10, sEnd-sPad-36))
	sx := sPad + runewidth.StringWidth(dirText) + 2
	var searchBadge, markBadge string
	if q := p.st.searchText(); q != "" && sx < sEnd {
		searchBadge = " /" + q + " "
		sx += runewidth.StringWidth(searchBadge) + 1
	} else if p.modal && p.searching && sx < sEnd {
		searchBadge = " /_ "
		sx += runewidth.StringWidth(searchBadge) + 1
	}
	if n := p.st.markedCount(); n > 0 && sx < sEnd {
		markBadge = fmt.Sprintf(" ✓ %d marked ", n)
		sx += runewidth.StringWidth(markBadge) + 1
	}
	meta := ""
	if sx < sEnd {
		meta = fmt.Sprintf("view:%s · sort:%s", shortProtoName(prototypes[p.protoIdx].id), p.st.sortOrder().label())
		if p.st.showingHidden() {
			meta += " · hidden:on"
		}
		if p.protoIdx == protoTelescope && p.st.isRecursive() {
			meta += " · deep:on"
		}
		if hasScope && len(p.st.scopeRootsList()) > 0 {
			meta += " · S:scope root"
		}
	}

	// List title & telescope prompt.
	var listTitle string
	switch p.protoIdx {
	case protoMiller:
		listTitle = fmt.Sprintf(" %s (%d) ", filepath.Base(p.st.currentDir()), len(items))
	case protoTelescope:
		modeTag := "flat"
		if p.st.isRecursive() {
			modeTag = "recursive"
		}
		listTitle = fmt.Sprintf(" Results (%d · %s) ", len(items), modeTag)
	case protoTree:
		listTitle = fmt.Sprintf(" Tree · %s (l expand / h collapse) ", filepath.Base(p.st.currentDir()))
	case protoCommander:
		listTitle = fmt.Sprintf(" Table · %d entries ", len(items))
	}
	q := p.st.searchText()
	telePrompt := page.JoinHints(
		"press "+cmp.Or(page.ActionKey(s, "ui.search.open", "/"), "/")+" to fuzzy-filter",
		page.Hint("toggles recursive", page.CommandKey(s, "files", "toggle_recursive", 0, "R")),
	)
	if q != "" {
		telePrompt = q
	}

	return []value.Field{
		declarative.Flag("modal", p.modal),
		declarative.Text("proto", prototypes[p.protoIdx].id),
		declarative.Text("pickBadge", " "+p.pick.badge()+" "),
		declarative.Text("pickTitle", render.Truncate(p.pick.title(), 28)),
		declarative.Text("t0", tabs[0]), declarative.Flag("p0", p.protoIdx == 0),
		declarative.Text("t1", tabs[1]), declarative.Flag("p1", p.protoIdx == 1),
		declarative.Text("t2", tabs[2]), declarative.Flag("p2", p.protoIdx == 2),
		declarative.Text("t3", tabs[3]), declarative.Flag("p3", p.protoIdx == 3),
		declarative.Text("t4", tabs[4]), declarative.Flag("p4", p.protoIdx == 4),
		declarative.Text("blurb", blurb),
		declarative.Text("scopePill", scopePill), declarative.Text("scopeTone", scopeTone),
		declarative.Text("dirText", dirText),
		declarative.Text("searchBadge", searchBadge), declarative.Text("markBadge", markBadge),
		declarative.Text("stateMeta", meta),
		declarative.Text("listTitle", listTitle),
		declarative.Flag("tallPrompt", bodyH >= 10),
		declarative.Flag("hasSearch", q != ""),
		declarative.Text("telePrompt", telePrompt),
		declarative.Text("teleCount", fmt.Sprintf(" %d matches ", len(items))),
		declarative.Text("teleShort", fmt.Sprintf("⌕ /%s (%d)", q, len(items))),
		declarative.Words("footerWords", p.footerWords()...),
	}
}

func (p *Page) footerWords() []declarative.Word {
	var hints []hint
	if p.modal {
		hints = []hint{{"enter", "pick/open"}, {"tab/v/1-5", "view"}, {"j/k", "move"}, {"h/l", "parent/dir"}, {"space", "mark"}, {"/", "filter"}, {"o", "full page"}, {"esc/q", "close"}}
		if p.pick.asks() {
			hints = p.pick.hints()
		}
	} else {
		hints = []hint{{"o", "mabuchii"}, {"O", "OS"}, {"r", "reveal"}, {"space", "mark"}, {"Y/D/B", "path/dir/base"}, {"I", "inspector"}, {"tab/1-5", "view"}, {"j/k", "move"}, {"h/l", "dir"}, {"/", "filter"}, {"s", "sort"}, {".", "hidden"}, {"J/K", "scroll"}}
	}
	if len(p.st.scopeRootsList()) > 0 {
		hints = append(hints, hint{"S", "scope root"})
	}
	if p.protoIdx == protoTelescope {
		hints = append(hints, hint{"R", "recursive"})
	}
	if p.st.markedCount() > 0 {
		hints = append(hints, hint{"c", "clear marks"})
	}
	out := make([]declarative.Word, 0, len(hints)*2)
	for _, h := range hints {
		out = append(out, declarative.Word{Text: h.k, Tone: "amber", Bold: true}, declarative.Word{Text: " " + h.l + "  ", Tone: "dim"})
	}
	return out
}

func (p *Page) paintProtoHits(at declarative.Place) {
	s, r, scope := at.Canvas.Screen, at.Rect, p.hitScope()
	s.AddHit(render.HitZone{Rect: r, Scope: scope, Kind: "region", ID: "protobar"})
	sc, hasScope := page.ActiveScope(at.Snapshot)
	if hasScope && sc.IsEmpty() {
		hasScope = false
	}
	end, x := r.X+r.W-1, r.X+2
	if p.modal {
		x = r.X + 1 + runewidth.StringWidth(" "+p.pick.badge()+" ") + 1
		if t := p.pick.title(); t != "" {
			x += min(28, runewidth.StringWidth(t)) + 1
		}
	} else {
		x += runewidth.StringWidth("tab/v view ")
	}
	tabsEnd := end
	if hasScope {
		sw := len([]rune(sc.Icon+" "+render.Truncate(sc.Title, 16))) + 3
		if end-x > sw+16 {
			tabsEnd = end - sw
		}
	}
	compact := r.W < 105 || p.modal
	for i, m := range prototypes {
		lbl := fmt.Sprintf(" [%s] %s ", m.num, m.name)
		if compact {
			lbl = fmt.Sprintf(" %s:%s ", m.num, shortProtoName(m.id))
		}
		if x >= tabsEnd {
			break
		}
		w := runewidth.StringWidth(render.Truncate(lbl, tabsEnd-x))
		if w > 0 {
			s.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: r.Y, W: w, H: 1}, Scope: scope, Kind: "tab", ID: m.id, Index: i})
		}
		x += w + 1
	}
}

func (p *Page) paintListRegion(at declarative.Place) {
	at.Canvas.Screen.AddHit(render.HitZone{Rect: at.Rect, Scope: p.hitScope(), Kind: "region", ID: "list"})
}

func (p *Page) paintItemHit(at declarative.Place) {
	if at.Line >= 0 {
		at.Canvas.Screen.AddHit(render.HitZone{Rect: at.Rect, Scope: p.hitScope(), Kind: "row", ID: "item", Index: at.Line})
	}
}

func (p *Page) paintMillerParent(at declarative.Place) {
	r, s, pal := at.Rect, at.Canvas.Screen, at.Canvas.Palette
	if r.W <= 0 {
		return
	}
	s.AddHit(render.HitZone{Rect: r, Scope: p.hitScope(), Kind: "region", ID: "parent"})
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	title := "Parent"
	if parent := p.st.parentDir(); parent != "" {
		title = filepath.Base(parent)
	}
	s.DrawTruncated(r.X+2, r.Y, r.W-3, title, pal.Muted, pal.Surface, vt.AttrBold)
	pItems, curDir, curIdx := p.st.parentItems(), p.st.currentDir(), 0
	for i, it := range pItems {
		if it.path == curDir {
			curIdx = i
			break
		}
	}
	avail := max(1, r.H-1)
	start := windowStart(curIdx, len(pItems), avail)
	for row := 0; row < avail && start+row < len(pItems); row++ {
		it := pItems[start+row]
		y := r.Y + 1 + row
		icon, fg := entryIconAndColor(it, pal)
		bg, attr := pal.Surface, vt.Attr(0)
		if it.path == curDir {
			bg, fg, attr = pal.SurfaceHi, pal.Text, vt.AttrBold
			s.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', fg, bg, 0)
		}
		s.DrawTruncated(r.X+2, y, r.W-3, icon+" "+it.name, fg, bg, attr)
		s.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: y, W: r.W, H: 1}, Scope: p.hitScope(), Kind: "row", ID: "parent", Index: start + row})
	}
}

func (p *Page) paintInspector(at declarative.Place) {
	r, s, pal := at.Rect, at.Canvas.Screen, at.Canvas.Palette
	if r.W < 18 {
		return
	}
	s.AddHit(render.HitZone{Rect: r, Scope: p.hitScope(), Kind: "region", ID: "preview"})
	s.DrawBox(r, pal.Border, pal.Surface, true)
	s.DrawTruncated(r.X+2, r.Y, r.W-4, " Inspector ", pal.Text, pal.Surface, vt.AttrBold)
	inner := render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	fp := p.st.focused()
	if fp == "" {
		s.DrawTruncated(inner.X, inner.Y, inner.W, "Nothing focused", pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}
	cur, hasCur := p.st.focusedEntry(p.drawItems)
	isDir := hasCur && cur.isDir
	fullPath, dirName, baseName, ext := domain.FSPathParts(fp, isDir)
	x, end := inner.X, inner.X+inner.W
	x = s.DrawTruncated(x, inner.Y, max(8, inner.W-20), baseName, pal.Text, pal.Surface, vt.AttrBold) + 1
	if ext != "" && x < end {
		x = s.DrawBadge(x, inner.Y, end, ext, pal.Bg, pal.Cyan, false) + 1
	} else if isDir && x < end {
		x = s.DrawBadge(x, inner.Y, end, "dir", pal.Bg, pal.Amber, false) + 1
	}
	if p.st.isMarked(fp) && x < end {
		s.DrawBadge(x, inner.Y, end, "✓ marked", pal.Bg, pal.Emerald, true)
	} else if p.st.isTracked(fp) && x < end {
		s.DrawBadge(x, inner.Y, end, "● tracked", pal.Bg, pal.Blue, false)
	}
	if inner.H >= 2 {
		lx := s.DrawTruncated(inner.X, inner.Y+1, 6, "dir  ", pal.Muted, pal.Surface, 0)
		s.DrawTruncated(lx, inner.Y+1, max(1, end-lx), dirName, pal.TextDim, pal.Surface, 0)
	}
	if inner.H >= 3 {
		lx := s.DrawTruncated(inner.X, inner.Y+2, 6, "path ", pal.Muted, pal.Surface, 0)
		s.DrawTruncated(lx, inner.Y+2, max(1, end-lx), fullPath, pal.Cyan, pal.Surface, 0)
	}
	if inner.H >= 4 {
		pv := p.st.currentPreview()
		meta := fmt.Sprintf("%s · %s", formatBytes(pv.Size()), formatAge(pv.ModTime()))
		if isDir {
			meta = fmt.Sprintf("dir · %s", formatAge(pv.ModTime()))
		}
		if hasCur && cur.mode != 0 {
			meta += " · " + cur.mode.String()
		}
		if n := p.st.markedCount(); n > 0 {
			meta += fmt.Sprintf(" · %d marked", n)
		}
		s.DrawTruncated(inner.X, inner.Y+3, inner.W, meta, pal.Muted, pal.Surface, 0)
	}
	if inner.H >= 5 {
		snap := at.Snapshot
		mode := "minor.file"
		prefix := "file."
		if isDir {
			mode, prefix = "minor.dir", "dir."
		}
		hints := page.JoinHints(
			page.Hint("mabuchii", page.ActionKeyIn(snap, prefix+"open_mabuchii", mode, "o")),
			page.Hint("OS", page.ActionKeyIn(snap, prefix+"open_os", mode, "O")),
			page.Hint("reveal", page.ActionKeyIn(snap, prefix+"reveal", mode, "r")),
			page.Hint("path", page.ActionKeyIn(snap, prefix+"copy_path", mode, "Y")),
			page.Hint("dir", page.ActionKeyIn(snap, prefix+"copy_dirname", mode, "D")),
			page.Hint("base", page.ActionKeyIn(snap, prefix+"copy_basename", mode, "B")),
			page.Hint("mark", page.CommandKey(snap, "files", "mark", 0, "space")),
		)
		s.DrawTruncated(inner.X, inner.Y+4, inner.W, hints, pal.TextDim, pal.Surface, vt.AttrItalic)
	}
}

func (p *Page) paintPreview(at declarative.Place) {
	title := ""
	switch p.protoIdx {
	case protoTelescope:
		if at.Rect.W < 16 {
			return
		}
		title = "Live Preview"
	case protoTree:
		if at.Rect.W < 18 {
			return
		}
		title = "Content"
	case protoGrid:
		title = "Focused Peek"
	case protoMiller:
		if at.Rect.W < 14 {
			return
		}
	}
	r, s, pal := at.Rect, at.Canvas.Screen, at.Canvas.Palette
	if r.W < 12 || r.H < 4 {
		return
	}
	s.AddHit(render.HitZone{Rect: r, Scope: p.hitScope(), Kind: "region", ID: "preview"})
	s.DrawBox(r, pal.Border, pal.Bg, true)
	inner := render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	pv := p.st.currentPreview()
	head := title
	if head == "" && pv.Path() != "" {
		head = filepath.Base(pv.Path())
	}
	if head == "" {
		head = "Preview"
	}
	s.DrawTruncated(r.X+2, r.Y, r.W-4, " "+head+" ", pal.Text, pal.Bg, vt.AttrBold)
	if pv.Path() == "" {
		s.DrawTruncated(inner.X, inner.Y, inner.W, "No file selected", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	if pv.ErrText() != "" {
		s.DrawTruncated(inner.X, inner.Y, inner.W, pv.ErrText(), pal.Rose, pal.Bg, 0)
		return
	}
	meta := fmt.Sprintf("%s · %s", formatBytes(pv.Size()), formatAge(pv.ModTime()))
	if pv.IsDir() {
		meta = fmt.Sprintf("directory · %d item(s) · %s", pv.LineCount(), formatAge(pv.ModTime()))
	} else if !pv.IsBinary() {
		count := fmt.Sprintf("%d lines", pv.LineCount())
		if pv.IsCut() {
			count = "more than " + count
		}
		meta = fmt.Sprintf("%s · %s · %s · %s", view.FormatOf(pv.Path()), formatBytes(pv.Size()), count, formatAge(pv.ModTime()))
	}
	s.DrawTruncated(inner.X, inner.Y, inner.W, meta, pal.Muted, pal.Bg, 0)
	startY, avail, off := inner.Y+2, inner.H-2, p.st.previewOffset()
	if avail <= 0 {
		return
	}
	if pv.IsDir() || pv.IsBinary() {
		lines := pv.Lines()
		for row := 0; row < avail && off+row < len(lines); row++ {
			fg := pal.TextDim
			if strings.HasPrefix(lines[off+row], "▸ ") {
				fg = pal.Cyan
			}
			s.DrawTruncated(inner.X, startY+row, inner.W, lines[off+row], fg, pal.Bg, 0)
		}
		return
	}
	text := p.st.readPreview(inner.W, p.reading)
	for row := 0; row < avail && off+row < text.Len(); row++ {
		text.Draw(s, off+row, inner.X, startY+row, inner.W, pal.TextDim, pal.Bg, pal)
	}
	if atRow := text.Len() - off; pv.IsCut() && atRow < avail {
		readKey := page.ActionKey(at.Snapshot, "record.read_file", defaultReadFileKey)
		more := "… the file goes on"
		if readKey != "" {
			more += ": " + readKey + " reads it"
		}
		s.DrawTruncated(inner.X, startY+atRow, inner.W, more, pal.Muted, pal.Bg, 0)
	}
}

const defaultReadFileKey = "g ."

func (p *Page) paintBasket(at declarative.Place) {
	r, s, pal := at.Rect, at.Canvas.Screen, at.Canvas.Palette
	if r.W < 18 {
		return
	}
	s.AddHit(render.HitZone{Rect: r, Scope: p.hitScope(), Kind: "region", ID: "basket"})
	s.DrawBox(r, pal.Border, pal.Bg, true)
	marked := p.st.markedPaths()
	s.DrawTruncated(r.X+2, r.Y, r.W-4, fmt.Sprintf(" Selected Basket (%d) ", len(marked)), pal.Emerald, pal.Bg, vt.AttrBold)
	inner := render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	if len(marked) == 0 {
		s.DrawTruncated(inner.X, inner.Y, inner.W, "Press space to mark files", pal.Muted, pal.Bg, vt.AttrItalic)
		if inner.H >= 2 {
			s.DrawTruncated(inner.X, inner.Y+1, inner.W, "Marks are tracked in Mabuchii!", pal.TextDim, pal.Bg, 0)
		}
		return
	}
	for row := 0; row < inner.H && row < len(marked); row++ {
		s.DrawTruncated(inner.X, inner.Y+row, inner.W, "✓ "+shortPath(marked[row], p.st.home()), pal.Emerald, pal.Bg, 0)
		s.AddHit(render.HitZone{Rect: render.Rect{X: inner.X, Y: inner.Y + row, W: inner.W, H: 1}, Scope: p.hitScope(), Kind: "row", ID: "basket", Index: row})
	}
}

func (p *Page) paintRecent(at declarative.Place) {
	r, s, pal := at.Rect, at.Canvas.Screen, at.Canvas.Palette
	if r.W < 18 {
		return
	}
	s.AddHit(render.HitZone{Rect: r, Scope: p.hitScope(), Kind: "region", ID: "recent"})
	s.DrawBox(r, pal.Border, pal.Surface, true)
	scopeRoots, title := p.st.scopeRootsList(), " Recent Dirs & Peek "
	if len(scopeRoots) > 0 {
		title = " Scope Roots & Recent "
	}
	s.DrawTruncated(r.X+2, r.Y, r.W-4, title, pal.Text, pal.Surface, vt.AttrBold)
	inner := render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	row := 0
	for _, sr := range scopeRoots {
		if row >= inner.H {
			break
		}
		prefix, fg := "◎ ", pal.Violet
		if sr.Dir() == p.st.currentDir() {
			prefix, fg = "▸ ", pal.Cyan
		}
		s.DrawTruncated(inner.X, inner.Y+row, inner.W, prefix+sr.Label()+" · "+shortPath(sr.Dir(), p.st.home()), fg, pal.Surface, vt.AttrBold)
		row++
	}
	for i, dir := range p.st.recentDirs() {
		if row >= inner.H {
			break
		}
		prefix, fg := "  ", pal.TextDim
		if dir == p.st.currentDir() {
			prefix, fg = "▸ ", pal.Cyan
		}
		s.DrawTruncated(inner.X, inner.Y+row, inner.W, prefix+shortPath(dir, p.st.home()), fg, pal.Surface, 0)
		s.AddHit(render.HitZone{Rect: render.Rect{X: inner.X, Y: inner.Y + row, W: inner.W, H: 1}, Scope: p.hitScope(), Kind: "row", ID: "recent", Index: i})
		row++
	}
}

func (p *Page) paintGrid(at declarative.Place) {
	gridRect, s, pal, live, items := at.Rect, at.Canvas.Screen, at.Canvas.Palette, at.Canvas.Live, p.drawItems
	s.AddHit(render.HitZone{Rect: gridRect, Scope: p.hitScope(), Kind: "region", ID: "list"})
	cols, cardH := max(1, p.gridCols), 4
	cardW := max(16, (gridRect.W-4-(cols-1))/cols)
	if len(items) == 0 {
		s.DrawTruncated(gridRect.X+2, gridRect.Y+1, gridRect.W-4, "(no matching items)", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	idx := p.st.focusedIndex(items)
	curRow, totalRows, visRows := idx/cols, (len(items)+cols-1)/cols, max(1, gridRect.H/cardH)
	startRow := p.listStart(curRow, totalRows, visRows)
	for vr := 0; vr < visRows && startRow+vr < totalRows; vr++ {
		for col := 0; col < cols; col++ {
			itemIdx := (startRow+vr)*cols + col
			if itemIdx >= len(items) {
				break
			}
			it := items[itemIdx]
			cx, cy := gridRect.X+2+col*(cardW+1), gridRect.Y+vr*cardH
			border, bg := pal.Border, pal.Surface
			if itemIdx == idx {
				border, bg = pal.Accent, pal.SurfaceHi
				if live {
					border, bg = pal.Focus, pal.FocusBg
				}
			} else if p.st.isMarked(it.path) {
				border = pal.Emerald
			}
			tile := render.Rect{X: cx, Y: cy, W: cardW, H: cardH}
			s.DrawBox(tile, border, bg, true)
			icon, iconFG := entryIconAndColor(it, pal)
			mark := ""
			if p.st.isMarked(it.path) {
				mark = "✓ "
			}
			s.DrawTruncated(cx+2, cy+1, cardW-4, mark+icon+" "+it.name, pal.Text, bg, vt.AttrBold)
			s.DrawTruncated(cx+2, cy+2, cardW-4, fmt.Sprintf("%s · %s", formatSize(it), formatAge(it.modTime)), iconFG, bg, 0)
			s.AddHit(render.HitZone{Rect: tile, Scope: p.hitScope(), Kind: "row", ID: "item", Index: itemIdx})
		}
	}
}

func entryIconAndTone(e entry) (string, string) {
	if e.isDir {
		return "▸", "cyan"
	}
	switch strings.ToLower(filepath.Ext(e.name)) {
	case ".go":
		return "◆", "cyan"
	case ".md", ".txt":
		return "▤", "emerald"
	case ".json", ".yaml", ".yml", ".toml":
		return "◈", "amber"
	case ".html", ".css", ".js", ".mjs", ".ts", ".tsx":
		return "◇", "violet"
	default:
		return "▪", "dim"
	}
}

func entryIconAndColor(e entry, pal render.Palette) (string, vt.Color) {
	icon, tone := entryIconAndTone(e)
	return icon, pal.SemanticColor(tone)
}

func scopeToneName(sc domain.ScopeSpec) string {
	t := strings.ToLower(strings.TrimSpace(sc.Color))
	if t == "" || t == "focus" || t == "focusbg" {
		return "violet"
	}
	return t
}

func shortProtoName(id string) string {
	switch id {
	case "miller":
		return "Miller"
	case "telescope":
		return "Telescope"
	case "tree":
		return "Tree"
	case "commander":
		return "Dual"
	default:
		return "Grid"
	}
}

func formatAge(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Format("2006-01-02")
	}
}

func windowStart(idx, total, height int) int {
	if total <= height || height <= 0 {
		return 0
	}
	return max(0, min(idx-height/2, total-height))
}
