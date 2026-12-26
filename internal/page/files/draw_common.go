package files

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// Draw paints the view switcher header (plus active scope chip), shared state
// breadcrumb, active view body, and hint footer — framed inside a modal box
// when running as the File Picker modal.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if r.W < 30 || r.H < 10 {
		c.Screen.DrawTruncated(r.X+1, r.Y+1, max(1, r.W-2), "Make terminal larger for Files", pal.Muted, pal.Bg, 0)
		return
	}
	inner := r
	if p.modal {
		borderCol := pal.Accent
		if c.Live {
			borderCol = pal.Focus
		}
		c.Screen.DrawBox(r, borderCol, pal.Surface, true)
		inner = render.Rect{X: r.X + 1, Y: r.Y + 1, W: max(1, r.W-2), H: max(1, r.H-2)}
	}

	sc, hasScope := page.ActiveScope(s)
	if hasScope && sc.IsEmpty() {
		hasScope = false
	}

	y := inner.Y
	p.drawProtoBar(c.Screen, render.Rect{X: inner.X, Y: y, W: inner.W, H: 1}, pal, sc, hasScope)
	y++
	p.drawStateBar(c.Screen, render.Rect{X: inner.X, Y: y, W: inner.W, H: 1}, pal, hasScope)
	y++

	footerY := inner.Y + inner.H - 1
	body := render.Rect{X: inner.X, Y: y, W: inner.W, H: max(1, footerY-y)}

	items := p.items()
	switch p.protoIdx {
	case protoMiller:
		p.drawMiller(c.Screen, body, pal, c.Live, items)
	case protoTelescope:
		p.drawTelescope(c.Screen, body, pal, c.Live, items)
	case protoTree:
		p.drawTree(c.Screen, body, pal, c.Live, items)
	case protoCommander:
		p.drawCommander(c.Screen, body, pal, c.Live, items)
	case protoGrid:
		p.drawGrid(c.Screen, body, pal, c.Live, items)
	}

	p.drawFooter(c.Screen, render.Rect{X: inner.X, Y: footerY, W: inner.W, H: 1}, pal)
}

func (p *Page) drawProtoBar(s *render.Screen, r render.Rect, pal render.Palette, sc domain.ScopeSpec, hasScope bool) {
	scope := "page"
	if p.modal {
		scope = "modal"
	}
	s.AddHit(render.HitZone{Rect: r, Scope: scope, Kind: "region", ID: "protobar"})
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	end := r.X + r.W - 1
	x := r.X + 1
	if !p.modal {
		x = r.X + 2
	}

	if p.modal {
		x = s.DrawBadge(x, r.Y, end, "FILE PICKER", pal.Bg, pal.Cyan, true) + 1
	} else {
		x = s.DrawText(x, r.Y, end-x, "tab/v view ", pal.Muted, pal.Surface, 0)
	}

	// Reserve space for the active Scope chip on the right so it never clips off.
	scopeChip := ""
	scopeChipW := 0
	if hasScope {
		scopeChip = sc.Icon + " " + render.Truncate(sc.Title, 16)
		scopeChipW = len([]rune(scopeChip)) + 3
	}
	tabsEnd := end
	if scopeChipW > 0 && end-x > scopeChipW+16 {
		tabsEnd = end - scopeChipW
	}

	compactTabs := r.W < 105 || p.modal
	for i, m := range prototypes {
		label := fmt.Sprintf(" [%s] %s ", m.num, m.name)
		if compactTabs {
			label = fmt.Sprintf(" %s:%s ", m.num, shortProtoName(m.id))
		}
		fg, bg := pal.Muted, pal.Surface
		attr := vt.Attr(0)
		if i == p.protoIdx {
			fg, bg, attr = pal.Bg, pal.Accent, vt.AttrBold
		}
		if x >= tabsEnd {
			break
		}
		startX := x
		x = s.DrawTruncated(x, r.Y, tabsEnd-x, label, fg, bg, attr) + 1
		if endX := min(tabsEnd, x-1); endX > startX {
			s.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: r.Y, W: endX - startX, H: 1},
				Scope: scope, Kind: "tab", ID: m.id, Index: i,
			})
		}
	}
	if !p.modal && x+10 < tabsEnd {
		s.DrawTruncated(x+1, r.Y, tabsEnd-(x+1), "· "+prototypes[p.protoIdx].blurb, pal.TextDim, pal.Surface, vt.AttrItalic)
	}
	if hasScope && scopeChip != "" && end-scopeChipW >= r.X+2 {
		scopeCol := scopeBadgeColor(sc, pal)
		s.DrawBadge(end-scopeChipW+1, r.Y, end, scopeChip, pal.Bg, scopeCol, true)
	}
}

func (p *Page) drawStateBar(s *render.Screen, r render.Rect, pal render.Palette, hasScope bool) {
	s.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	end := r.X + r.W - 2
	x := r.X + 2
	if p.modal {
		x = r.X + 1
		end = r.X + r.W - 1
	}

	dirText := shortPath(p.st.currentDir(), p.st.home())
	x = s.DrawTruncated(x, r.Y, max(10, end-x-36), "▸ "+dirText, pal.Cyan, pal.Bg, vt.AttrBold) + 2

	if q := p.st.searchText(); q != "" && x < end {
		x = s.DrawBadge(x, r.Y, end, "/"+q, pal.Bg, pal.Amber, true) + 1
	} else if p.modal && p.searching && x < end {
		x = s.DrawBadge(x, r.Y, end, "/_", pal.Bg, pal.Amber, true) + 1
	}
	if n := p.st.markedCount(); n > 0 && x < end {
		x = s.DrawBadge(x, r.Y, end, fmt.Sprintf("✓ %d marked", n), pal.Bg, pal.Emerald, true) + 1
	}
	meta := fmt.Sprintf("view:%s · sort:%s", shortProtoName(prototypes[p.protoIdx].id), p.st.sortOrder().label())
	if p.st.showingHidden() {
		meta += " · hidden:on"
	}
	if p.protoIdx == protoTelescope && p.st.isRecursive() {
		meta += " · deep:on"
	}
	if hasScope && len(p.st.scopeRootsList()) > 0 {
		meta += " · S:scope root"
	}
	if x < end {
		s.DrawTruncated(x, r.Y, end-x, meta, pal.Muted, pal.Bg, 0)
	}
}

func (p *Page) drawFooter(s *render.Screen, r render.Rect, pal render.Palette) {
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	var hints []struct{ k, l string }
	if p.modal {
		hints = []struct{ k, l string }{
			{"enter", "pick/open"},
			{"tab/v/1-5", "view"},
			{"j/k", "move"},
			{"h/l", "parent/dir"},
			{"space", "mark"},
			{"/", "filter"},
			{"o", "full page"},
			{"esc/q", "close"},
		}
	} else {
		hints = []struct{ k, l string }{
			{"o", "bright"},
			{"O", "OS"},
			{"r", "reveal"},
			{"space", "mark"},
			{"Y/D/B", "path/dir/base"},
			{"I", "inspector"},
			{"tab/1-5", "view"},
			{"j/k", "move"},
			{"h/l", "dir"},
			{"/", "filter"},
			{"s", "sort"},
			{".", "hidden"},
			{"J/K", "scroll"},
		}
	}
	if len(p.st.scopeRootsList()) > 0 {
		hints = append(hints, struct{ k, l string }{"S", "scope root"})
	}
	if p.protoIdx == protoTelescope {
		hints = append(hints, struct{ k, l string }{"R", "recursive"})
	}
	if p.st.markedCount() > 0 {
		hints = append(hints, struct{ k, l string }{"c", "clear marks"})
	}
	x, end := r.X+2, r.X+r.W-2
	if p.modal {
		x, end = r.X+1, r.X+r.W-1
	}
	for _, h := range hints {
		if x >= end {
			break
		}
		x = s.DrawTruncated(x, r.Y, end-x, h.k, pal.Amber, pal.Surface, vt.AttrBold)
		x = s.DrawTruncated(x, r.Y, end-x, " "+h.l+"  ", pal.TextDim, pal.Surface, 0)
	}
}

func (p *Page) drawPreviewPane(s *render.Screen, r render.Rect, pal render.Palette, title string) {
	if r.W < 12 || r.H < 4 {
		return
	}
	s.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: "region", ID: "preview"})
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
		meta = fmt.Sprintf("%s · %d lines · %s", formatBytes(pv.Size()), pv.LineCount(), formatAge(pv.ModTime()))
	}
	s.DrawTruncated(inner.X, inner.Y, inner.W, meta, pal.Muted, pal.Bg, 0)

	startY := inner.Y + 2
	avail := inner.H - 2
	if avail <= 0 {
		return
	}
	off := p.st.previewOffset()
	lines := pv.Lines()
	for row := 0; row < avail && off+row < len(lines); row++ {
		line := strings.ReplaceAll(lines[off+row], "\t", "  ")
		y := startY + row
		if pv.IsDir() || pv.IsBinary() {
			fg := pal.TextDim
			if strings.HasPrefix(line, "▸ ") {
				fg = pal.Cyan
			}
			s.DrawTruncated(inner.X, y, inner.W, line, fg, pal.Bg, 0)
			continue
		}
		num := fmt.Sprintf("%3d ", off+row+1)
		nx := s.DrawText(inner.X, y, inner.W, num, pal.Muted, pal.Bg, 0)
		s.DrawTruncated(nx, y, inner.X+inner.W-nx, line, previewLineColor(line, pal), pal.Bg, 0)
	}
}

func previewLineColor(line string, pal render.Palette) vt.Color {
	trimmed := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "##"):
		return pal.Cyan
	case strings.HasPrefix(trimmed, "func ") || strings.HasPrefix(trimmed, "type ") || strings.HasPrefix(trimmed, "package "):
		return pal.Amber
	case strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* "):
		return pal.Emerald
	default:
		return pal.TextDim
	}
}

func entryIconAndColor(e entry, pal render.Palette) (string, vt.Color) {
	if e.isDir {
		return "▸", pal.Cyan
	}
	switch strings.ToLower(filepath.Ext(e.name)) {
	case ".go":
		return "◆", pal.Cyan
	case ".md", ".txt":
		return "▤", pal.Emerald
	case ".json", ".yaml", ".yml", ".toml":
		return "◈", pal.Amber
	case ".html", ".css", ".js", ".mjs", ".ts", ".tsx":
		return "◇", pal.Violet
	default:
		return "▪", pal.TextDim
	}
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
	start := idx - height/2
	if start < 0 {
		start = 0
	}
	if start+height > total {
		start = total - height
	}
	return start
}
