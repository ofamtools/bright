package files

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// Draw paints the prototype switcher header, shared state breadcrumb, active
// prototype body, and hint footer.
func (p *Page) Draw(c page.Canvas, _ page.Snapshot) {
	r, pal := c.Area, c.Palette
	if r.W < 30 || r.H < 10 {
		c.Screen.DrawTruncated(r.X+1, r.Y+1, max(1, r.W-2), "Make terminal larger for Files", pal.Muted, pal.Bg, 0)
		return
	}
	y := r.Y
	p.drawProtoBar(c.Screen, render.Rect{X: r.X, Y: y, W: r.W, H: 1}, pal)
	y++
	p.drawStateBar(c.Screen, render.Rect{X: r.X, Y: y, W: r.W, H: 1}, pal)
	y++

	footerY := r.Y + r.H - 1
	body := render.Rect{X: r.X, Y: y, W: r.W, H: max(1, footerY-y)}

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

	p.drawFooter(c.Screen, render.Rect{X: r.X, Y: footerY, W: r.W, H: 1}, pal)
}

func (p *Page) drawProtoBar(s *render.Screen, r render.Rect, pal render.Palette) {
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	end := r.X + r.W - 1
	x := r.X + 2
	x = s.DrawText(x, r.Y, end-x, "tab/v prototype ", pal.Muted, pal.Surface, 0)
	for i, m := range prototypes {
		label := fmt.Sprintf(" [%s] %s ", m.num, m.name)
		if r.W < 105 {
			label = fmt.Sprintf(" %s:%s ", m.num, shortProtoName(m.id))
		}
		fg, bg := pal.Muted, pal.Surface
		attr := vt.Attr(0)
		if i == p.protoIdx {
			fg, bg, attr = pal.Bg, pal.Accent, vt.AttrBold
		}
		if x >= end {
			break
		}
		x = s.DrawTruncated(x, r.Y, end-x, label, fg, bg, attr) + 1
	}
	if x+10 < end {
		s.DrawTruncated(x+1, r.Y, end-(x+1), "· "+prototypes[p.protoIdx].blurb, pal.TextDim, pal.Surface, vt.AttrItalic)
	}
}

func (p *Page) drawStateBar(s *render.Screen, r render.Rect, pal render.Palette) {
	s.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	end := r.X + r.W - 2
	x := r.X + 2

	dirText := shortPath(p.st.currentDir(), p.st.home())
	x = s.DrawTruncated(x, r.Y, max(10, end-x-36), "▸ "+dirText, pal.Cyan, pal.Bg, vt.AttrBold) + 2

	if q := p.search.Text(); q != "" && x < end {
		x = s.DrawBadge(x, r.Y, end, "/"+q, pal.Bg, pal.Amber, true) + 1
	}
	if n := p.st.markedCount(); n > 0 && x < end {
		x = s.DrawBadge(x, r.Y, end, fmt.Sprintf("✓ %d marked", n), pal.Bg, pal.Emerald, true) + 1
	}
	meta := fmt.Sprintf("sort:%s", p.st.sortOrder().label())
	if p.st.showingHidden() {
		meta += " · hidden:on"
	}
	if p.protoIdx == protoTelescope && p.st.isRecursive() {
		meta += " · deep:on"
	}
	if x < end {
		s.DrawTruncated(x, r.Y, end-x, meta, pal.Muted, pal.Bg, 0)
	}
}

func (p *Page) drawFooter(s *render.Screen, r render.Rect, pal render.Palette) {
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	hints := []struct{ k, l string }{
		{"tab/v/1-5", "switch prototype"},
		{"j/k", "move"},
		{"h/l", "parent/open"},
		{"space", "mark"},
		{"/", "filter"},
		{"s", "sort"},
		{".", "hidden"},
		{"J/K", "scroll preview"},
		{"~/-", "home/prev"},
	}
	if p.protoIdx == protoTelescope {
		hints = append(hints, struct{ k, l string }{"R", "recursive"})
	}
	if p.st.markedCount() > 0 {
		hints = append(hints, struct{ k, l string }{"c", "clear marks"})
	}
	x, end := r.X+2, r.X+r.W-2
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
