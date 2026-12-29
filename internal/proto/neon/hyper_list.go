package neon

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

type millerNode struct {
	name     string
	meta     string
	isDir    bool
	children []millerNode
	preview  []string
}

type hyperList struct {
	root        millerNode
	path        []int          // indices from root into current directory
	savedSel    map[string]int // Yazi invariant: preserve selection per directory!
	sel         int
	filtering   bool
	filterBuf   *textedit.Buffer
	previewReq  int
	previewDone int
	lastTick    time.Time
}

func newHyperList() proto.Component {
	return &hyperList{
		savedSel:  map[string]int{},
		filterBuf: textedit.New(""),
		root: millerNode{
			name:  "bright",
			isDir: true,
			children: []millerNode{
				{
					name: "panes", meta: "4 active", isDir: true,
					children: []millerNode{
						{name: "p-14-mux-resize", meta: "claude · RUN", preview: []string{"Harness: claude-opus-4.7", "Task: T-204", "CPU: 14% · Tokens: 18.4k", "Last: go test -race PASS"}},
						{name: "p-19-pr-418", meta: "codex · WAIT", preview: []string{"Harness: codex-sol", "Task: T-209", "Waiting on owner question Q-19", "Branch: pr-418"}},
						{name: "p-22-retry", meta: "neon · DONE", preview: []string{"Harness: gemini-4-neon", "Task: T-198", "All 28 pipeline tests green", "Ready for merge"}},
						{name: "p-25-docs", meta: "fable · ERR", preview: []string{"Harness: claude-fable", "Task: T-211", "Lint error in docs/keybindings.md", "Exit status: 1"}},
					},
				},
				{
					name: "pipelines", meta: "3 defs", isDir: true,
					children: []millerNode{
						{name: "pr-gate.yaml", meta: "14 steps", preview: []string{"Trigger: pull_request", "Concurrency: 4 workers", "Last run: PASS (1.4s)", "Owner: core-infra"}},
						{name: "archtest-nightly.yaml", meta: "4 checks", preview: []string{"Trigger: cron 0 3 * * *", "Checks: encapsulation, boundary", "Last run: PASS (0.8s)"}},
						{name: "release-sign.yaml", meta: "signed", preview: []string{"Trigger: tag v*", "Target: ~/bin/bright", "Signing: Developer ID"}},
					},
				},
				{
					name: "prs", meta: "3 open", isDir: true,
					children: []millerNode{
						{name: "PR-418", meta: "+5 -3 PASS", preview: []string{"Split mux Snapshot outside resize lock", "Files: resize.go, mux_test.go", "Reviews: 1 approved"}},
						{name: "PR-421", meta: "+92 -12 RUN", preview: []string{"Bounded inline picker height", "Checks: 9/14 running", "Target: main"}},
						{name: "PR-422", meta: "+18 -4 FAIL", preview: []string{"Fix wide CJK right-edge clipping", "Failing: TestWideRuneEdge"}},
					},
				},
				{
					name: "documents", meta: "2 docs", isDir: true,
					children: []millerNode{
						{name: "keybindings.md", meta: "draft", preview: []string{"Zellij-safe bindings", "No Ctrl+A/Ctrl+B exclusive paths", "Updated: 2026-12-21"}},
						{name: "panes-spec.md", meta: "synced", preview: []string{"Non-blocking Snapshot invariant", "DEC Mode 2026 sync output", "Linked to T-204"}},
					},
				},
				{
					name: "questions", meta: "2 open", isDir: true,
					children: []millerNode{
						{name: "Q-19-inline-height", meta: "open", preview: []string{"Default inline picker height?", "Options: 40% / 50% / fullscreen", "Raised by: p-19"}},
						{name: "Q-21-ascii-flag", meta: "open", preview: []string{"Expose BRIGHT_ASCII=1 override?", "Default: auto UTF-8 detect", "Raised by: p-25"}},
					},
				},
			},
		},
	}
}

func (l *hyperList) Title() string { return "Yazi Miller Columns" }
func (l *hyperList) Blurb() string {
	return "Parent/current/preview 1:4:3 columns with preserved per-folder cursor and tagged async preview."
}
func (l *hyperList) Kind() proto.Kind { return proto.KindList }

func (l *hyperList) Hints() []proto.Hint {
	if l.filtering {
		return []proto.Hint{
			{Key: "type", Label: "filter folder"},
			{Key: "enter", Label: "apply"},
			{Key: "esc", Label: "clear"},
		}
	}
	return []proto.Hint{
		{Key: "j/k", Label: "move"},
		{Key: "l/enter", Label: "descend"},
		{Key: "h", Label: "parent"},
		{Key: "/", Label: "filter"},
	}
}

func (l *hyperList) pathKey() string {
	parts := make([]string, len(l.path))
	for i, p := range l.path {
		parts[i] = fmt.Sprintf("%d", p)
	}
	return strings.Join(parts, "/")
}

func (l *hyperList) currentDir() millerNode {
	cur := l.root
	for _, idx := range l.path {
		if idx >= 0 && idx < len(cur.children) {
			cur = cur.children[idx]
		}
	}
	return cur
}

func (l *hyperList) parentDir() (millerNode, int, bool) {
	if len(l.path) == 0 {
		return millerNode{}, -1, false
	}
	cur := l.root
	for _, idx := range l.path[:len(l.path)-1] {
		cur = cur.children[idx]
	}
	return cur, l.path[len(l.path)-1], true
}

func (l *hyperList) visibleChildren() []int {
	dir := l.currentDir()
	q := strings.ToLower(strings.TrimSpace(l.filterBuf.String()))
	var out []int
	for i, ch := range dir.children {
		if q == "" || strings.Contains(strings.ToLower(ch.name+" "+ch.meta), q) {
			out = append(out, i)
		}
	}
	return out
}

func (l *hyperList) requestPreview() {
	l.previewReq++
}

func (l *hyperList) Handle(k keymap.Key) bool {
	if l.filtering {
		switch k.Name {
		case "esc":
			l.filtering = false
			l.filterBuf.Clear()
			l.sel = 0
			l.requestPreview()
			return true
		case "enter":
			l.filtering = false
			return true
		default:
			if l.filterBuf.HandleReadline(k) {
				l.sel = 0
				l.requestPreview()
				return true
			}
			return false
		}
	}

	vis := l.visibleChildren()
	switch k.Name {
	case "esc":
		if l.filterBuf.Len() > 0 {
			l.filterBuf.Clear()
			l.sel = 0
			return true
		}
		if len(l.path) > 0 {
			l.ascend()
			return true
		}
		return false
	case "/":
		l.filtering = true
		return true
	case "j", "down":
		if len(vis) > 0 && l.sel < len(vis)-1 {
			l.sel++
			l.savedSel[l.pathKey()] = l.sel
			l.requestPreview()
		}
		return true
	case "k", "up":
		if l.sel > 0 {
			l.sel--
			l.savedSel[l.pathKey()] = l.sel
			l.requestPreview()
		}
		return true
	case "l", "right", "enter":
		if l.sel >= 0 && l.sel < len(vis) {
			realIdx := vis[l.sel]
			node := l.currentDir().children[realIdx]
			if node.isDir && len(node.children) > 0 {
				l.savedSel[l.pathKey()] = l.sel
				l.path = append(l.path, realIdx)
				l.filterBuf.Clear()
				l.sel = clamp(l.savedSel[l.pathKey()], 0, len(node.children)-1)
				l.requestPreview()
			}
		}
		return true
	case "h", "left", "backspace":
		if len(l.path) > 0 {
			l.ascend()
			return true
		}
		return false
	}
	return false
}

func (l *hyperList) ascend() {
	l.savedSel[l.pathKey()] = l.sel
	prevIdx := l.path[len(l.path)-1]
	l.path = l.path[:len(l.path)-1]
	l.filterBuf.Clear()
	l.sel = prevIdx
	l.requestPreview()
}

func (l *hyperList) Tick(now time.Time) bool {
	if l.previewDone == l.previewReq {
		return false
	}
	if !l.lastTick.IsZero() && now.Sub(l.lastTick) < 120*time.Millisecond {
		return false
	}
	l.lastTick = now
	l.previewDone = l.previewReq
	return true
}

func (l *hyperList) breadcrumb() string {
	parts := []string{l.root.name}
	cur := l.root
	for _, idx := range l.path {
		if idx >= 0 && idx < len(cur.children) {
			cur = cur.children[idx]
			parts = append(parts, cur.name)
		}
	}
	return strings.Join(parts, " / ")
}

func (l *hyperList) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 16 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Miller", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Breadcrumb bar
	c.trunc(2, 0, c.w()-16, l.breadcrumb(), pal.Cyan, pal.Bg, vt.AttrBold)
	reqTag := fmt.Sprintf("preview #%d", l.previewDone)
	if l.previewDone != l.previewReq {
		reqTag = fmt.Sprintf("loading #%d…", l.previewReq)
	}
	c.rightText(0, 2, reqTag, pal.Muted, pal.Bg, 0)

	y := 1
	if l.filtering || l.filterBuf.Len() > 0 {
		fbg := pal.Surface
		if l.filtering {
			fbg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, fbg, 0)
		c.text(1, y, 2, "/", c.focusFG(), fbg, vt.AttrBold)
		drawInputField(c, 3, y, max(1, c.w()-5), l.filterBuf, "filter current column…", l.filtering, fbg)
		y++
	}
	c.hline(1, y, c.w()-2, '─', pal.Border, pal.Bg)
	y++

	bodyH := max(1, c.h()-y-1)
	bodyC := c.sub(0, y, c.w(), bodyH)

	// Responsive Miller ratio:
	// >= 92 cols: 1 : 4 : 3 (parent : current : preview)
	// >= 64 cols: current : preview (52% : 48%)
	// < 64 cols: single current column (stack navigation)
	switch {
	case bodyC.w() >= 92:
		pW := bodyC.w() * 18 / 100
		cW := bodyC.w() * 44 / 100
		prW := bodyC.w() - pW - cW - 2
		l.drawParentCol(bodyC.sub(0, 0, pW, bodyH))
		bodyC.vline(pW, 0, bodyH, '│', pal.Border, pal.Bg)
		l.drawCurrentCol(bodyC.sub(pW+1, 0, cW, bodyH))
		bodyC.vline(pW+1+cW, 0, bodyH, '│', pal.Border, pal.Bg)
		l.drawPreviewCol(bodyC.sub(pW+2+cW, 0, prW, bodyH))
	case bodyC.w() >= 64:
		cW := bodyC.w() * 52 / 100
		prW := bodyC.w() - cW - 1
		l.drawCurrentCol(bodyC.sub(0, 0, cW, bodyH))
		bodyC.vline(cW, 0, bodyH, '│', pal.Border, pal.Bg)
		l.drawPreviewCol(bodyC.sub(cW+1, 0, prW, bodyH))
	default:
		l.drawCurrentCol(bodyC)
	}

	c.drawHintRow(c.h()-1, l.Hints(), pal.Surface)
}

func (l *hyperList) drawParentCol(c canvas) {
	pal := c.palette()
	par, activeIdx, ok := l.parentDir()
	if !ok {
		c.trunc(1, 0, c.w()-2, "(root)", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	for i, ch := range par.children {
		if i >= c.h() {
			break
		}
		bg := pal.Bg
		fg := pal.TextDim
		if i == activeIdx {
			bg = pal.SurfaceHi
			fg = pal.Text
		}
		c.fillRect(0, i, c.w(), 1, ' ', fg, bg, 0)
		c.trunc(1, i, max(1, c.w()-2), ch.name+"/", fg, bg, 0)
	}
}

func (l *hyperList) drawCurrentCol(c canvas) {
	pal := c.palette()
	dir := l.currentDir()
	vis := l.visibleChildren()
	if len(vis) == 0 {
		c.trunc(2, 1, c.w()-4, fmt.Sprintf("No items match %q.", l.filterBuf.String()), pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	l.sel = clamp(l.sel, 0, len(vis)-1)
	start, end := scrollWindow(l.sel, len(vis), c.h())
	y := 0
	for i := start; i < end; i++ {
		ch := dir.children[vis[i]]
		sel := i == l.sel && !l.filtering
		bg := pal.Bg
		fg := pal.Text
		if sel {
			bg = c.focusBG()
		}
		c.fillRect(0, y, c.w(), 1, ' ', fg, bg, 0)
		if sel {
			c.cell(0, y, '▸', c.focusFG(), bg, vt.AttrBold)
		}
		name := ch.name
		nameCol := fg
		if ch.isDir {
			name += "/"
			nameCol = pal.Cyan
		}
		metaW := min(14, max(0, c.w()/3))
		c.trunc(2, y, max(1, c.w()-metaW-4), name, nameCol, bg, vt.AttrBold)
		if metaW > 0 {
			c.rightText(y, 1, ch.meta, pal.TextDim, bg, 0)
		}
		y++
	}
}

func (l *hyperList) drawPreviewCol(c canvas) {
	pal := c.palette()
	dir := l.currentDir()
	vis := l.visibleChildren()
	if len(vis) == 0 {
		return
	}
	ch := dir.children[vis[clamp(l.sel, 0, len(vis)-1)]]
	c.trunc(1, 0, c.w()-2, ch.name, pal.Accent, pal.Bg, vt.AttrBold)
	if ch.isDir {
		for i, sub := range ch.children {
			if 2+i >= c.h() {
				break
			}
			c.trunc(1, 2+i, c.w()-2, "├ "+sub.name+"  "+sub.meta, pal.TextDim, pal.Bg, 0)
		}
		return
	}
	if l.previewDone != l.previewReq {
		c.trunc(1, 2, c.w()-2, fmt.Sprintf("Decoding preview #%d…", l.previewReq), pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	for i, line := range ch.preview {
		if 2+i >= c.h() {
			break
		}
		c.trunc(1, 2+i, c.w()-2, line, pal.Text, pal.Bg, 0)
	}
}
