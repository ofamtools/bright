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

type pagetonRecordRow struct {
	name    string
	status  string // active, draft, archived
	age     string
	summary string
	body    []string
}

type pagetonList struct {
	rows      []pagetonRecordRow
	filterTab int // 0=All, 1=Active, 2=Draft, 3=Archived
	searching bool
	searchBuf *textedit.Buffer
	sel       int
	page      int
	pageSize  int
	drilled   bool
	toast     string
}

func newPagetonList() proto.Component {
	return &pagetonList{
		pageSize:  5,
		searchBuf: textedit.New(""),
		rows: []pagetonRecordRow{
			{name: "terminal-bidi-spec.md", status: "active", age: "14m", summary: "Logical-order Unicode & RTL rules", body: []string{"Store logical text unmodified.", "Use display width via runewidth.", "Never manually reverse Arabic strings."}},
			{name: "设计规范-layout.md", status: "active", age: "2h", summary: "CJK wide-rune grid spacing notes", body: []string{"Every CJK glyph occupies 2 cells.", "Columns stay aligned across scripts.", "Truncate cleanly before right edge."}},
			{name: "keybinding-matrix.md", status: "draft", age: "5h", summary: "Zellij-safe shortcut audit", body: []string{"Keep non-Ctrl routes for every action.", "Document Esc unwind contract."}},
			{name: "pane-snapshot-rfc.md", status: "active", age: "1d", summary: "Lock-free VT snapshot pipeline", body: []string{"Copy cells outside resize mutex.", "Verified with -race test suite."}},
			{name: "résumé-release-v04.md", status: "active", age: "2d", summary: "Combining accent & macOS sign log", body: []string{"Signed with Developer ID cert.", "Installed atomically to ~/bin."}},
			{name: "legacy-ansi-notes.md", status: "archived", age: "1w", summary: "Retired 16-color fallback notes", body: []string{"Superseded by Palette token map."}},
			{name: "q19-inline-height.md", status: "draft", age: "3d", summary: "Decision brief for 40% picker mode", body: []string{"Compare inline 40% vs alt screen."}},
		},
	}
}

func (l *pagetonList) Title() string { return "Paginated Data Browser" }
func (l *pagetonList) Blurb() string {
	return "Filter tabs, live search, width-safe Unicode alignment, pagination, and master-detail preview."
}
func (l *pagetonList) Kind() proto.Kind { return proto.KindList }

func (l *pagetonList) Hints() []proto.Hint {
	if l.searching {
		return []proto.Hint{
			{Key: "type", Label: "live filter"},
			{Key: "enter", Label: "apply"},
			{Key: "esc", Label: "clear"},
		}
	}
	if l.drilled {
		return []proto.Hint{
			{Key: "esc", Label: "back to list"},
		}
	}
	return []proto.Hint{
		{Key: "j/k", Label: "move"},
		{Key: "1-4", Label: "filter tab"},
		{Key: "/", Label: "search"},
		{Key: "p/P", Label: "page"},
		{Key: "n", Label: "new"},
		{Key: "enter", Label: "detail"},
	}
}

func (l *pagetonList) filtered() []pagetonRecordRow {
	q := strings.ToLower(strings.TrimSpace(l.searchBuf.String()))
	wantStatus := ""
	switch l.filterTab {
	case 1:
		wantStatus = "active"
	case 2:
		wantStatus = "draft"
	case 3:
		wantStatus = "archived"
	}
	var out []pagetonRecordRow
	for _, rw := range l.rows {
		if wantStatus != "" && rw.status != wantStatus {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(rw.name+" "+rw.summary+" "+rw.status), q) {
			continue
		}
		out = append(out, rw)
	}
	return out
}

func (l *pagetonList) Handle(k keymap.Key) bool {
	if l.searching {
		switch k.Name {
		case "esc":
			l.searching = false
			l.searchBuf.Clear()
			l.sel = 0
			l.page = 0
			return true
		case "enter":
			l.searching = false
			return true
		default:
			if l.searchBuf.HandleReadline(k) {
				l.sel = 0
				l.page = 0
				return true
			}
			return false
		}
	}

	if l.drilled {
		if k.Name == "esc" || k.Name == "q" {
			l.drilled = false
			return true
		}
		return false
	}

	items := l.filtered()
	totalPages := max(1, (len(items)+l.pageSize-1)/l.pageSize)
	l.page = clamp(l.page, 0, totalPages-1)
	pageStart := l.page * l.pageSize
	pageEnd := min(len(items), pageStart+l.pageSize)
	pageLen := max(0, pageEnd-pageStart)

	switch k.Name {
	case "esc":
		if l.searchBuf.Len() > 0 {
			l.searchBuf.Clear()
			l.sel = 0
			l.page = 0
			return true
		}
		if l.filterTab != 0 {
			l.filterTab = 0
			l.sel = 0
			l.page = 0
			return true
		}
		if l.toast != "" {
			l.toast = ""
			return true
		}
		return false
	case "/":
		l.searching = true
		return true
	case "1", "2", "3", "4":
		l.filterTab = int(k.Name[0] - '1')
		l.sel = 0
		l.page = 0
		return true
	case "j", "down":
		if pageLen > 0 && l.sel < pageLen-1 {
			l.sel++
		}
		return true
	case "k", "up":
		if l.sel > 0 {
			l.sel--
		}
		return true
	case "p", "pgdn", "right":
		if l.page < totalPages-1 {
			l.page++
			l.sel = 0
		}
		return true
	case "P", "pgup", "left":
		if l.page > 0 {
			l.page--
			l.sel = 0
		}
		return true
	case "n":
		idx := len(l.rows) + 1
		l.rows = append([]pagetonRecordRow{{
			name:    fmt.Sprintf("note-%02d.md", idx),
			status:  "draft",
			age:     "now",
			summary: "Newly created workspace document",
			body:    []string{"Created interactively via [n]."},
		}}, l.rows...)
		l.filterTab = 0
		l.page = 0
		l.sel = 0
		l.toast = fmt.Sprintf("✓ Created note-%02d.md", idx)
		return true
	case "enter":
		if pageLen > 0 {
			l.drilled = true
		}
		return true
	}
	return false
}

func (l *pagetonList) Tick(time.Time) bool { return false }

func (l *pagetonList) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 6 {
		c.trunc(0, 0, c.w(), "Records", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	items := l.filtered()
	totalPages := max(1, (len(items)+l.pageSize-1)/l.pageSize)
	l.page = clamp(l.page, 0, totalPages-1)
	pageStart := l.page * l.pageSize
	pageEnd := min(len(items), pageStart+l.pageSize)
	pageItems := items[pageStart:pageEnd]
	if len(pageItems) > 0 {
		l.sel = clamp(l.sel, 0, len(pageItems)-1)
	} else {
		l.sel = 0
	}

	// Title + total
	c.trunc(2, 0, c.w()-18, "Documents", pal.Text, pal.Bg, vt.AttrBold)
	c.rightText(0, 2, fmt.Sprintf("%d total", len(items)), pal.Muted, pal.Bg, 0)

	// Filter chip bar
	y := 1
	if l.searching || l.searchBuf.Len() > 0 {
		sbg := pal.Surface
		if l.searching {
			sbg = c.focusBG()
		}
		c.fillRect(2, y, c.w()-4, 1, ' ', pal.Text, sbg, 0)
		c.text(2, y, 8, "Search: ", pal.Cyan, sbg, vt.AttrBold)
		drawInputField(c, 10, y, max(1, c.w()-14), l.searchBuf, "filter by name or summary…", l.searching, sbg)
	} else {
		tabs := []string{"1 All", "2 Active", "3 Draft", "4 Archived"}
		tx := 2
		for i, lbl := range tabs {
			if tx >= c.w()-2 {
				break
			}
			if i == l.filterTab {
				tx = c.badge(tx, y, c.w()-tx-2, lbl, pal.Text, pal.SurfaceHi, true)
			} else {
				tx = c.text(tx, y, c.w()-tx-2, " "+lbl+" ", pal.Muted, pal.Bg, 0)
			}
			tx++
		}
	}
	y++
	c.hline(1, y, c.w()-2, '─', pal.Border, pal.Bg)
	y++

	bodyH := max(2, c.h()-y-1)
	bodyC := c.sub(0, y, c.w(), bodyH)

	if l.drilled && len(pageItems) > 0 {
		l.drawDetailPane(bodyC.sub(2, 0, max(6, bodyC.w()-4), bodyH), pageItems[l.sel])
		c.drawHintRow(c.h()-1, l.Hints(), pal.Surface)
		return
	}

	if len(items) == 0 {
		cy := max(1, bodyH/2-1)
		if l.searchBuf.Len() > 0 {
			c.trunc(4, y+cy, c.w()-8, fmt.Sprintf("No records match %q", l.searchBuf.String()), pal.Text, pal.Bg, vt.AttrBold)
			c.trunc(4, y+cy+1, c.w()-8, "Press Esc to clear the filter.", pal.TextDim, pal.Bg, 0)
		} else {
			c.trunc(4, y+cy, c.w()-8, "No records in this view.", pal.Text, pal.Bg, vt.AttrBold)
			c.trunc(4, y+cy+1, c.w()-8, "Press n to create a new document, or 1 for All.", pal.TextDim, pal.Bg, 0)
		}
		c.drawHintRow(c.h()-1, l.Hints(), pal.Surface)
		return
	}

	split := bodyC.w() >= 86
	leftW := bodyC.w()
	if split {
		leftW = bodyC.w() * 54 / 100
		bodyC.vline(leftW, 0, bodyH, '│', pal.Border, pal.Bg)
	}

	tableC := bodyC.sub(1, 0, max(10, leftW-2), bodyH)
	l.drawTable(tableC, pageItems, pageStart, len(items))
	if split && len(pageItems) > 0 {
		detailC := bodyC.sub(leftW+2, 0, max(10, bodyC.w()-leftW-3), bodyH)
		l.drawDetailPane(detailC, pageItems[l.sel])
	}

	c.drawHintRow(c.h()-1, l.Hints(), pal.Surface)
}

func (l *pagetonList) drawTable(c canvas, rows []pagetonRecordRow, offset, total int) {
	pal := c.palette()
	y := 0
	nameW := max(12, c.w()-22)
	if c.h() >= 4 {
		c.trunc(2, y, nameW, "Name", pal.Muted, pal.Bg, vt.AttrBold)
		if c.w() >= 38 {
			c.trunc(3+nameW, y, 9, "Status", pal.Muted, pal.Bg, vt.AttrBold)
			c.rightText(y, 1, "Age", pal.Muted, pal.Bg, vt.AttrBold)
		}
		y++
		c.hline(2, y, max(1, c.w()-3), '─', pal.Border, pal.Bg)
		y++
	}

	for i, rw := range rows {
		if y >= c.h()-2 {
			break
		}
		sel := i == l.sel && !l.searching
		bg := pal.Bg
		fg := pal.Text
		if sel {
			bg = c.focusBG()
		}
		c.fillRect(0, y, c.w(), 1, ' ', fg, bg, 0)
		if sel {
			c.cell(0, y, '▸', c.focusFG(), bg, vt.AttrBold)
		}
		c.trunc(2, y, nameW, rw.name, fg, bg, vt.AttrBold)
		if c.w() >= 38 {
			stCol := pal.TextDim
			switch rw.status {
			case "active":
				stCol = pal.Emerald
			case "draft":
				stCol = pal.Amber
			}
			c.trunc(3+nameW, y, 9, rw.status, stCol, bg, 0)
			c.rightText(y, 1, rw.age, pal.Muted, bg, 0)
		}
		y++
	}

	// Bottom pagination badge
	if c.h() >= 3 {
		pg := fmt.Sprintf("[%d-%d of %d]", offset+1, offset+len(rows), total)
		if l.toast != "" {
			c.trunc(2, c.h()-1, max(1, c.w()-len(pg)-4), l.toast, pal.Emerald, pal.Bg, 0)
		}
		c.rightText(c.h()-1, 1, pg, pal.Muted, pal.Bg, 0)
	}
}

func (l *pagetonList) drawDetailPane(c canvas, rw pagetonRecordRow) {
	pal := c.palette()
	c.trunc(0, 0, c.w(), rw.name, pal.Text, pal.Bg, vt.AttrBold)
	c.trunc(0, 1, c.w(), rw.summary, pal.TextDim, pal.Bg, 0)
	y := 3
	if y < c.h() {
		c.trunc(0, y, 10, "Status:", pal.Muted, pal.Bg, 0)
		c.trunc(11, y, c.w()-11, rw.status, pal.Cyan, pal.Bg, 0)
		y++
	}
	if y < c.h() {
		c.trunc(0, y, 10, "Updated:", pal.Muted, pal.Bg, 0)
		c.trunc(11, y, c.w()-11, rw.age+" ago", pal.Text, pal.Bg, 0)
		y += 2
	}
	if y < c.h() {
		c.trunc(0, y, c.w(), "Preview", pal.Muted, pal.Bg, vt.AttrBold)
		y++
	}
	for _, line := range rw.body {
		if y >= c.h() {
			break
		}
		c.trunc(1, y, c.w()-1, line, pal.Text, pal.Bg, 0)
		y++
	}
}
