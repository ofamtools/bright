package neon

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

type gfPRRow struct {
	id     string
	title  string
	branch string
	checks int
	ageMin int
	status string // PASS, FAIL, RUN, WAIT
	marked bool
}

type gfargoList struct {
	rows       []gfPRRow
	archived   []gfPRRow
	selID      string
	sortCol    int // 0=id, 1=status, 2=checks, 3=age
	sortDesc   bool
	filtering  bool
	filterBuf  *textedit.Buffer
	frozen     bool
	pendingUpd int
	drilled    bool
	healthMode int // 0=ok, 1=partial, 2=stale
	lastTick   time.Time
	notice     string
}

func newGfargoList() proto.Component {
	l := &gfargoList{
		selID:     "PR-418",
		sortCol:   3,
		sortDesc:  false,
		filterBuf: textedit.New(""),
		rows: []gfPRRow{
			{id: "PR-418", title: "Split mux snapshot copy outside resize lock", branch: "fix/pane-scroll", checks: 14, ageMin: 12, status: "PASS"},
			{id: "PR-421", title: "Add bounded inline height for fuzzy picker", branch: "feat/inline-fzf", checks: 9, ageMin: 27, status: "RUN"},
			{id: "PR-415", title: "Enforce cross-receiver encapsulation archtest", branch: "chore/archtest", checks: 14, ageMin: 64, status: "PASS"},
			{id: "PR-422", title: "Fix wide CJK rune clip on right edge", branch: "fix/wide-clip", checks: 6, ageMin: 5, status: "FAIL"},
			{id: "PR-412", title: "Stream pipeline backoff events to log view", branch: "feat/backoff", checks: 12, ageMin: 140, status: "WAIT"},
			{id: "PR-419", title: "Normalize ISO-8601 dates in record tables", branch: "chore/iso-date", checks: 14, ageMin: 48, status: "PASS"},
			{id: "PR-424", title: "Honor NO_COLOR and ASCII fallback flags", branch: "feat/a11y", checks: 11, ageMin: 19, status: "RUN"},
		},
	}
	return l
}

func (l *gfargoList) Title() string { return "Sortable Live PR Table" }
func (l *gfargoList) Blurb() string {
	return "K9s/htop table with stable-ID selection, live freeze (Z), multi-select, and drill-down."
}
func (l *gfargoList) Kind() proto.Kind { return proto.KindList }

func (l *gfargoList) Hints() []proto.Hint {
	if l.filtering {
		return []proto.Hint{
			{Key: "type", Label: "smart-case filter"},
			{Key: "enter", Label: "apply"},
			{Key: "esc", Label: "clear"},
		}
	}
	if l.drilled {
		return []proto.Hint{
			{Key: "esc", Label: "back to table"},
			{Key: "space", Label: "mark"},
		}
	}
	freezeLabel := "freeze"
	if l.frozen {
		freezeLabel = "resume"
	}
	return []proto.Hint{
		{Key: "j/k", Label: "move"},
		{Key: "enter", Label: "drill in"},
		{Key: "s/S", Label: "sort"},
		{Key: "/", Label: "filter"},
		{Key: "space", Label: "mark"},
		{Key: "Z", Label: freezeLabel},
		{Key: "d/z", Label: "del/undo"},
	}
}

func (l *gfargoList) visibleRows() []gfPRRow {
	q := strings.TrimSpace(l.filterBuf.String())
	caseSensitive := q != strings.ToLower(q) // smart-case
	var out []gfPRRow
	for _, rw := range l.rows {
		if q != "" {
			hay := rw.id + " " + rw.title + " " + rw.branch + " " + rw.status
			if !caseSensitive {
				hay = strings.ToLower(hay)
			}
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, rw)
	}
	slices.SortFunc(out, func(a, b gfPRRow) int {
		var res int
		switch l.sortCol {
		case 0:
			res = cmp.Compare(a.id, b.id)
		case 1:
			res = cmp.Compare(a.status, b.status)
		case 2:
			res = cmp.Compare(a.checks, b.checks)
		default:
			res = cmp.Compare(a.ageMin, b.ageMin)
		}
		if l.sortDesc {
			res = -res
		}
		return cmp.Or(res, cmp.Compare(a.id, b.id))
	})
	return out
}

func (l *gfargoList) selectedIndex(vis []gfPRRow) int {
	if len(vis) == 0 {
		return -1
	}
	for i, rw := range vis {
		if rw.id == l.selID {
			return i
		}
	}
	l.selID = vis[0].id
	return 0
}

func (l *gfargoList) Handle(k keymap.Key) bool {
	if l.filtering {
		switch k.Name {
		case "esc":
			l.filtering = false
			l.filterBuf.Clear()
			return true
		case "enter":
			l.filtering = false
			return true
		default:
			return l.filterBuf.HandleReadline(k)
		}
	}

	if l.drilled {
		switch k.Name {
		case "esc", "q":
			l.drilled = false
			return true
		case "space":
			l.toggleMark(l.selID)
			return true
		}
		return false
	}

	vis := l.visibleRows()
	idx := l.selectedIndex(vis)

	switch k.Name {
	case "esc":
		if l.filterBuf.Len() > 0 {
			l.filterBuf.Clear()
			return true
		}
		if l.hasMarks() {
			for i := range l.rows {
				l.rows[i].marked = false
			}
			l.notice = "Cleared selection"
			return true
		}
		if l.notice != "" {
			l.notice = ""
			return true
		}
		return false
	case "/":
		l.filtering = true
		return true
	case "j", "down":
		if idx >= 0 && idx < len(vis)-1 {
			l.selID = vis[idx+1].id
		}
		return true
	case "k", "up":
		if idx > 0 {
			l.selID = vis[idx-1].id
		}
		return true
	case "g", "home":
		if len(vis) > 0 {
			l.selID = vis[0].id
		}
		return true
	case "G", "end":
		if len(vis) > 0 {
			l.selID = vis[len(vis)-1].id
		}
		return true
	case "s":
		l.sortCol = (l.sortCol + 1) % 4
		return true
	case "S":
		l.sortDesc = !l.sortDesc
		return true
	case "Z":
		l.frozen = !l.frozen
		if !l.frozen && l.pendingUpd > 0 {
			l.applyLiveAge(l.pendingUpd)
			l.pendingUpd = 0
		}
		return true
	case "r":
		l.healthMode = (l.healthMode + 1) % 3
		return true
	case "space":
		if idx >= 0 {
			l.toggleMark(vis[idx].id)
		}
		return true
	case "enter":
		if idx >= 0 {
			l.drilled = true
		}
		return true
	case "d":
		l.deleteMarkedOrCurrent(vis, idx)
		return true
	case "z":
		if len(l.archived) > 0 {
			last := l.archived[len(l.archived)-1]
			l.archived = l.archived[:len(l.archived)-1]
			l.rows = append(l.rows, last)
			l.selID = last.id
			l.notice = "✓ Restored " + last.id
			return true
		}
	}
	return false
}

func (l *gfargoList) hasMarks() bool {
	for _, rw := range l.rows {
		if rw.marked {
			return true
		}
	}
	return false
}

func (l *gfargoList) toggleMark(id string) {
	for i := range l.rows {
		if l.rows[i].id == id {
			l.rows[i].marked = !l.rows[i].marked
			return
		}
	}
}

func (l *gfargoList) deleteMarkedOrCurrent(vis []gfPRRow, idx int) {
	if idx < 0 {
		return
	}
	targets := map[string]bool{}
	for _, rw := range l.rows {
		if rw.marked {
			targets[rw.id] = true
		}
	}
	if len(targets) == 0 {
		targets[vis[idx].id] = true
	}
	// Keep selection on nearest surviving neighbor (gfargo rule!)
	nextID := ""
	for i := idx + 1; i < len(vis); i++ {
		if !targets[vis[i].id] {
			nextID = vis[i].id
			break
		}
	}
	if nextID == "" {
		for i := idx - 1; i >= 0; i-- {
			if !targets[vis[i].id] {
				nextID = vis[i].id
				break
			}
		}
	}
	kept := l.rows[:0]
	count := 0
	for _, rw := range l.rows {
		if targets[rw.id] {
			rw.marked = false
			l.archived = append(l.archived, rw)
			count++
		} else {
			kept = append(kept, rw)
		}
	}
	l.rows = kept
	l.selID = nextID
	l.notice = fmt.Sprintf("✓ Archived %d PR(s) (z to undo)", count)
}

func (l *gfargoList) applyLiveAge(steps int) {
	for i := range l.rows {
		if l.rows[i].status == "RUN" {
			l.rows[i].checks = min(14, l.rows[i].checks+steps)
			if l.rows[i].checks >= 14 {
				l.rows[i].status = "PASS"
			}
		}
	}
}

func (l *gfargoList) Tick(now time.Time) bool {
	if !l.lastTick.IsZero() && now.Sub(l.lastTick) < 900*time.Millisecond {
		return false
	}
	l.lastTick = now
	if l.frozen {
		l.pendingUpd++
		return true
	}
	l.applyLiveAge(1)
	return true
}

func (l *gfargoList) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 16 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "PR Table", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	vis := l.visibleRows()
	idx := l.selectedIndex(vis)

	// Breadcrumb header (k9s address bar)
	addr := "bright > prs"
	if l.drilled && idx >= 0 {
		addr += " > " + vis[idx].id
	}
	c.trunc(1, 0, c.w()-24, addr, pal.Text, pal.Bg, vt.AttrBold)

	// Right-aligned status/count/freeze indicator
	right := fmt.Sprintf("%d/%d", len(vis), len(l.rows))
	rightCol := pal.TextDim
	if l.frozen {
		right = fmt.Sprintf("PAUSED (+%d)", l.pendingUpd)
		rightCol = pal.Amber
	} else if l.healthMode == 1 {
		right = "! 2 of 3 repos"
		rightCol = pal.Amber
	} else if l.healthMode == 2 {
		right = "STALE 2m"
		rightCol = pal.Amber
	}
	c.rightText(0, 1, right, rightCol, pal.Bg, vt.AttrBold)

	y := 1
	if l.filtering || l.filterBuf.Len() > 0 {
		fbg := pal.Surface
		if l.filtering {
			fbg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, fbg, 0)
		c.text(1, y, 2, "/", c.focusFG(), fbg, vt.AttrBold)
		drawInputField(c, 3, y, max(1, c.w()-5), l.filterBuf, "smart-case filter…", l.filtering, fbg)
		y++
	}

	if l.drilled && idx >= 0 {
		l.drawDrillDetail(c.sub(0, y, c.w(), max(1, c.h()-y-1)), vis[idx])
		drawGfargoFooter(c, c.h()-1, l.Hints(), false)
		return
	}

	// Table area (depth 0 — whitespace & alignment, zero decorative borders!)
	tableAttr := vt.Attr(0)
	if l.healthMode == 2 {
		tableAttr = vt.AttrDim
	}

	if len(l.rows) == 0 {
		c.trunc(2, y+1, c.w()-4, "No pull requests in queue.", pal.Text, pal.Bg, vt.AttrBold)
		c.trunc(2, y+2, c.w()-4, "Press z to restore archived PRs.", pal.TextDim, pal.Bg, 0)
		drawGfargoFooter(c, c.h()-1, l.Hints(), false)
		return
	}
	if len(vis) == 0 {
		c.trunc(2, y+1, c.w()-4, fmt.Sprintf("No pull requests match %q.", l.filterBuf.String()), pal.Text, pal.Bg, vt.AttrBold)
		c.trunc(2, y+2, c.w()-4, "Press esc to clear filter.", pal.TextDim, pal.Bg, 0)
		drawGfargoFooter(c, c.h()-1, l.Hints(), false)
		return
	}

	sortGlyph := "▴"
	if l.sortDesc {
		sortGlyph = "▾"
	}
	hdr := func(col int, name string) string {
		if l.sortCol == col {
			return name + " " + sortGlyph
		}
		return name
	}

	wide := c.w() >= 68
	// Column header row
	if y < c.h()-2 {
		c.trunc(3, y, 8, hdr(0, "PR"), pal.Muted, pal.Bg, vt.AttrBold)
		c.trunc(12, y, 8, hdr(1, "STATE"), pal.Muted, pal.Bg, vt.AttrBold)
		if wide {
			titleW := max(12, c.w()-42)
			c.trunc(21, y, titleW, "TITLE", pal.Muted, pal.Bg, vt.AttrBold)
			c.trunc(c.w()-19, y, 9, fmt.Sprintf("%9s", hdr(2, "CHK")), pal.Muted, pal.Bg, vt.AttrBold)
			c.trunc(c.w()-9, y, 8, fmt.Sprintf("%8s", hdr(3, "AGE")), pal.Muted, pal.Bg, vt.AttrBold)
		} else {
			c.trunc(21, y, max(4, c.w()-22), "TITLE", pal.Muted, pal.Bg, vt.AttrBold)
		}
		y++
	}

	footH := 1
	if l.notice != "" && c.h() >= 9 {
		footH = 2
	}
	avail := max(1, c.h()-footH-y)
	start, end := scrollWindow(idx, len(vis), avail)
	for i := start; i < end; i++ {
		rw := vis[i]
		sel := i == idx && !l.filtering
		bg := pal.Bg
		fg := pal.Text
		rowAttr := tableAttr
		if sel {
			bg = c.focusBG()
			rowAttr = vt.AttrBold
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', fg, bg, 0)
		if rw.marked {
			c.cell(1, y, '*', pal.Cyan, bg, vt.AttrBold)
		} else if sel {
			c.cell(1, y, '▸', c.focusFG(), bg, vt.AttrBold)
		}
		c.trunc(3, y, 8, rw.id, pal.Cyan, bg, rowAttr)
		c.trunc(12, y, 8, rw.status, gfStateColor(pal, rw.status), bg, vt.AttrBold|tableAttr)
		if wide {
			titleW := max(12, c.w()-42)
			c.trunc(21, y, titleW, rw.title, fg, bg, rowAttr)
			c.trunc(c.w()-19, y, 9, fmt.Sprintf("%6d/14", rw.checks), pal.TextDim, bg, tableAttr)
			c.trunc(c.w()-9, y, 8, fmt.Sprintf("%6dm", rw.ageMin), pal.TextDim, bg, tableAttr)
		} else {
			c.trunc(21, y, max(4, c.w()-22), rw.title, fg, bg, rowAttr)
		}
		y++
	}

	if footH == 2 {
		c.trunc(2, c.h()-2, c.w()-4, l.notice, pal.Emerald, pal.Bg, 0)
	}
	drawGfargoFooter(c, c.h()-1, l.Hints(), false)
}

func (l *gfargoList) drawDrillDetail(c canvas, rw gfPRRow) {
	pal := c.palette()
	c.hline(1, 0, c.w()-2, '─', pal.Border, pal.Bg)
	if c.isLive() {
		c.cell(0, 1, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
	}
	c.trunc(2, 1, c.w()-4, rw.id+"  "+rw.title, pal.Text, pal.Bg, vt.AttrBold)
	rows := [][2]string{
		{"Branch", rw.branch},
		{"Status", rw.status},
		{"Checks", fmt.Sprintf("%d of 14 passing", rw.checks)},
		{"Age", fmt.Sprintf("%d minutes ago", rw.ageMin)},
		{"Marked", fmt.Sprintf("%v", rw.marked)},
	}
	for i, kv := range rows {
		if 3+i >= c.h() {
			break
		}
		c.trunc(2, 3+i, 10, kv[0], pal.Muted, pal.Bg, 0)
		c.trunc(13, 3+i, c.w()-15, kv[1], pal.Text, pal.Bg, 0)
	}
}
