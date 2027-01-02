package sheet

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

func textWidth(text string) int { return runewidth.StringWidth(text) }

// What a click can hit.
const (
	ZoneCard         = "dash_card"
	ZoneRow          = "dash_row"
	ZoneTick         = "dash_tick"
	ZoneFold         = "dash_fold"
	ZoneGauge        = "dash_gauge"
	ZoneUpdateButton = "dash_update_button"
	ZoneUpdateToggle = "dash_update_toggle"
	ZoneActiveFlow   = "dash_active_flow"
	ZoneFilter       = "dash_filter"
	ZonePage         = "dash_page"
	ZoneAdd          = "dash_add"
	ZoneDo           = "dash_do"
	ZoneInspector    = "dash_inspector"
	ZoneBack         = "dash_back"
	ZoneExpand       = "dash_expand"
	ZoneRowMenu      = "dash_row_menu"
	ZoneCardBackdrop = "dash_card_backdrop"
	ZoneCardModal    = "dash_card_modal"
)

const (
	HeaderRows = 2 // the line that does not scroll, and one below it
	titleRows  = 4 // of a card: its border, the title, the filters and a line to type on
	twoColumns = 100
	shareCols  = 14
	dotCols    = 18
	meterCols  = 8 // the bar beside the count of a task or a checklist
	signCols   = 4 // the star and the unread mark before a row
	textCols   = 7 // what stands before the title of a row: the edge, its signs and its glyph
	leadCols   = 3 // one level of a tree
)

// rowLines is how many lines of text a row has. Agents and questions have a second one.
func rowLines(id string) int {
	if id == board.Agents || id == board.Questions {
		return 2
	}
	return 1
}

// below is the height of the line of subagents below the title of a row.
func below(row board.Row) int {
	if row.SubagentRow {
		return 1
	}
	return 0
}

// ViewHeight is how much of the sheet shows at once.
func (v View) ViewHeight() int { return max(1, v.sheetArea().H) }

// FitRows is the most rows of lineH lines (plus gap) that fit in a paged card within this
// viewport, leaving one line of whitespace above the card when space allows.
func (v View) FitRows(lineH int) int {
	const pagedOverhead = titleRows + 1 + 2 // border, title, filters, draft, pager, bottom border
	step := max(1, lineH) + v.Gap
	viewH := v.ViewHeight()
	room := viewH - pagedOverhead
	if viewH > pagedOverhead+step {
		room--
	}
	return max(1, room/step)
}

// sheetArea is what scrolls, relative to the page: below the header, beside the inspector.
func (v View) sheetArea() render.Rect {
	w, h := v.W, v.H-HeaderRows
	if in := v.Inspector(v.Hidden); !v.Small() && in.W > 0 {
		if in.X > 0 {
			w = in.X - 1
		} else {
			h = in.Y - HeaderRows
		}
	}
	return render.Rect{Y: HeaderRows, W: max(1, w), H: max(1, h)}
}

// Arranged is the view with the cards on the sheet, each below the last one of its column. With two
// columns the lists take turns, left and right, so the next list is always the next one to read.
func (v View) Arranged() View {
	v.Cards = make([]Card, 0, len(v.Sections()))
	area := v.sheetArea()
	columns := 1
	if area.W >= twoColumns {
		columns = 2
	}
	w := (area.W - 2*(columns-1)) / columns
	top := v.topStripRows()
	next := []int{top, top}
	for i, sec := range v.Sections() {
		c := Card{Section: i, W: w}
		if columns == 2 && i%2 == 1 {
			c.Col, c.X = 1, w+2
		}
		c.Y, c.H = next[c.Col], titleRows+1
		c.Rows = v.spans(sec, w)
		for _, row := range c.Rows {
			c.H += row.Step
		}
		if sec.Pages > 1 {
			c.H += 2
		}
		next[c.Col] += c.H + 1
		v.Cards = append(v.Cards, c)
	}
	v.Height = max(next[0], next[1])
	return v
}

// spans are the rows of a card, one below the other. A row is as high as what it has to say.
// In an opened checklist tree (Checklists 2nd phase with tree parity enabled), subtasks stay
// tight beneath their parent and siblings (gap = 0) and explicit blank spacers are never
// double-spaced, while top-level root items retain v.Gap between separate trees.
func (v View) spans(sec board.Section, w int) []Span {
	if len(sec.Rows) == 0 {
		return []Span{{Y: titleRows, H: 1, Step: 1}}
	}
	compactTree := sec.ID == board.Tasks && sec.ChecklistTree
	out, y := make([]Span, 0, len(sec.Rows)), titleRows
	for i, row := range sec.Rows {
		divH := 0
		if row.Branch.Divider != "" {
			if v.Gap > 0 || (compactTree && i > 0 && sec.Rows[i-1].Blank) {
				divH = 1
			} else {
				divH = 2
			}
		}
		at := Span{Y: y, DividerH: divH, Preview: board.Preview(row, w-textCols-3, sec.Preview)}
		at.H = divH + rowLines(sec.ID) + below(row) + len(at.Preview)
		gap := v.Gap
		if compactTree {
			hasNext := i+1 < len(sec.Rows)
			if row.Blank || (hasNext && (sec.Rows[i+1].Branch.Depth > 0 || sec.Rows[i+1].Blank)) {
				gap = 0
			}
		}
		at.Step = at.H + gap
		y += at.Step
		out = append(out, at)
	}
	return out
}

// painter draws one frame. It turns a line of the sheet into one of the screen, and leaves out
// what is scrolled away.
type painter struct {
	scr                  *render.Screen
	pal                  render.Palette
	view                 render.Rect // of the sheet, on the screen
	shift                int
	now                  time.Time
	live                 bool
	bars                 bool // a bar beside the count of a task or a checklist
	bigDigitsOn          bool // 3-row half-block figures on scoreboard tiles
	scoreboardSideBySide bool // opt-out: side-by-side labels instead of centered below figures
	expandable           bool // subtle ▶ expand affordance on focused expandable rows
	rowMenuBadge         bool // clickable ··· badge pill on rows for right-click-style context menu
	snap                 page.Snapshot
	bg                   vt.Color
}

func (d painter) on(bg vt.Color) painter { d.bg = bg; return d }

func (d painter) at(y int) (int, bool) {
	y += d.view.Y - d.shift
	return y, y >= d.view.Y && y < d.view.Y+d.view.H
}

func (d painter) color(tone string) vt.Color { return d.pal.SemanticColor(tone) }

func (d painter) text(x, y, w int, text string, fg vt.Color, attrs vt.Attr) int {
	if at, ok := d.at(y); ok && w > 0 {
		return d.scr.DrawTruncated(x, at, w, text, fg, d.bg, attrs)
	}
	return x
}

func (d painter) link(x, y, w int, text string, fg vt.Color, attrs vt.Attr, zone render.HitZone) int {
	if at, ok := d.at(y); ok && w > 0 {
		zone.Scope = "page"
		return d.scr.DrawTextHit(x, at, w, text, fg, d.bg, attrs, zone)
	}
	return x
}

func (d painter) pill(x, y, right int, pill board.Pill) int {
	at, ok := d.at(y)
	if !ok {
		return x
	}
	fg := d.color(pill.Tone)
	if end := d.scr.DrawBadge(x, at, right, pill.Text, fg, render.BlendColor(d.bg, fg, 18, d.pal.SurfaceHi), false); end > x {
		return end + 1
	}
	return x
}

func (d painter) paneStatusBadgeOn() bool {
	return d.snap == nil || d.snap.Flag(domain.DashboardPaneStatusBadgeSetting, true)
}

func (d painter) agentTaskStatusBadgeOn() bool {
	return d.snap == nil || d.snap.Flag(domain.DashboardAgentTaskStatusBadgeSetting, true)
}

func (d painter) statusBadge(x, y, right int, pill board.Pill) int {
	at, ok := d.at(y)
	if !ok {
		return x
	}
	col := d.color(pill.Tone)
	switch pill.Tone {
	case "running", "working", "needs_input", "blocked", "failed", "queued", "in_progress", "review":
		if end := d.scr.DrawBadge(x, at, right, pill.Text, d.pal.Bg, col, true); end > x {
			return end + 1
		}
	default:
		if end := d.scr.DrawBadge(x, at, right, pill.Text, col, render.BlendColor(d.bg, col, 22, d.pal.SurfaceHi), pill.Tone == "done"); end > x {
			return end + 1
		}
	}
	return x
}

func (d painter) drawDivider(x, y, w int, label string) {
	if w <= 0 || label == "" {
		return
	}
	cyan := d.color("cyan")
	right := x + w
	if w < textWidth(label)+7 {
		d.text(x, y, w, label, cyan, vt.AttrBold)
		return
	}
	cur := d.text(x, y, 4, "─── ", cyan, 0)
	cur = d.text(cur, y, right-cur, label, cyan, vt.AttrBold)
	if rem := right - cur - 1; rem > 0 {
		d.text(cur+1, y, rem, strings.Repeat("─", rem), cyan, 0)
	}
}

func (d painter) keyHints() bool {
	return d.snap != nil && d.snap.Flag(domain.ChromeKeyHintsSetting, true)
}

func (d painter) modeKey(action string) string {
	if !d.keyHints() {
		return ""
	}
	return page.CompactKey(page.KeyForMode(d.snap, action, Mode))
}

func (d painter) keycap(x, y, right int, key string, enabled bool, zone *render.HitZone) int {
	if key == "" {
		return x
	}
	at, ok := d.at(y)
	if !ok {
		return x
	}
	fg, bg := d.pal.Muted, d.pal.SurfaceHi
	if !enabled {
		fg, bg = d.pal.Border, d.pal.Surface
	}
	if zone != nil && enabled {
		return d.scr.DrawBadgeHitZone(x, at, right, key, fg, bg, false, "page", zone.Kind, zone.ID, zone.Index)
	}
	return d.scr.DrawBadge(x, at, right, key, fg, bg, false)
}

func (d painter) bar(x, y, w, share int, tone vt.Color) {
	if at, ok := d.at(y); ok {
		d.scr.DrawSlantedBar(x, at, w, share, tone, d.pal.Muted, d.bg)
	}
}

func (d painter) meter(x, y, w, share int) {
	tone := d.color("cyan")
	if share >= 100 {
		tone = d.color("emerald")
	}
	d.bar(x, y, w, share, tone)
}

// box draws a card. Only the one with the focus gets a border that shows.
func (d painter) box(r render.Rect, border vt.Color, kind, id string, index int) {
	r.Y += d.view.Y - d.shift
	d.scr.DrawCardBoxHitClipped(r, d.view, border, d.bg, "page", kind, id, index)
}

// Draw paints the sheet portion of a View at its sheetArea offset (used by standalone sheet tests).
func (v View) Draw(c page.Canvas, s page.Snapshot) {
	c.Screen.FillRect(c.Area, ' ', c.Palette.Text, c.Palette.Bg, 0)
	if c.Area.H < 6 || c.Area.W < 30 {
		return
	}
	at := v.sheetArea()
	sub := c
	sub.Area = render.Rect{X: c.Area.X, Y: c.Area.Y + at.Y, W: min(at.W, c.Area.W), H: min(at.H, c.Area.H-at.Y)}
	v.DrawSheet(sub, s)
}

// DrawSheet paints the scrollable gauges, active flows strip, and card grid into c.Area.
func (v View) DrawSheet(c page.Canvas, s page.Snapshot) {
	if v.Board == nil || c.Area.W <= 0 || c.Area.H <= 0 {
		return
	}
	painter{scr: c.Screen, pal: c.Palette, shift: v.Scroll, now: s.Now(), live: c.Live, bars: v.Bars, bigDigitsOn: v.BigDigits, scoreboardSideBySide: v.ScoreboardSideBySide, expandable: v.Expandable, rowMenuBadge: v.RowMenuBadge, snap: s, bg: c.Palette.Bg, view: c.Area}.drawSheet(v)
}

func (d painter) drawSheet(v View) {
	d.drawGauges(v)
	d.drawActiveFlows(v)
	d.drawComposer(v)
	for _, card := range v.Cards {
		if card.Y+card.H > v.Scroll && card.Y < v.Scroll+d.view.H {
			d.drawCard(v, card)
		}
	}
}

// Strip returns the live or projected dots for row.
func (v View) Strip(row board.Row, s page.Snapshot) ([]domain.DotSpec, render.DotRenderOptions) {
	return painter{snap: s}.strip(row)
}

func (d painter) drawCard(v View, c Card) {
	secs := v.Sections()
	if c.Section < 0 || c.Section >= len(secs) {
		return
	}
	sec := secs[c.Section]
	here := d.live && !v.OnStrip() && sec.ID == v.Section
	x, y, w := d.view.X+c.X, c.Y, c.W
	border := d.pal.Bg
	if here {
		border = d.pal.Focus
	}
	d.box(render.Rect{X: x, Y: y, W: w, H: c.H}, border, ZoneCard, sec.ID, c.Section)
	left, right := x+2, x+w-2
	tone := d.color(sec.Tone)

	add := sec.Add
	addKey := ""
	if here && add != "" {
		addKey = d.modeKey("ui.dashboard.quick_add")
	}
	addW := textWidth(add)
	end := left
	if sec.Back != "" {
		end = d.link(left, y+1, w-8, sec.Back, d.pal.Accent, 0, render.HitZone{Kind: ZoneBack, ID: sec.ID})
		end = d.text(end, y+1, right-end, " · ", d.pal.Muted, 0)
	}
	end = d.text(end, y+1, right-end-addW-2, sec.Title, tone, vt.AttrBold)
	meta := fmt.Sprintf("%d shown", len(sec.Rows))
	if sec.Unread > 0 {
		meta += fmt.Sprintf(" · %d unread", sec.Unread)
	}
	end = d.text(end+2, y+1, right-end-4-addW, meta, d.pal.Muted, 0)
	if add != "" {
		addZone := render.HitZone{Kind: ZoneAdd, ID: sec.ID}
		if keyW := textWidth(addKey) + 2; addKey != "" && right-(addW+1+keyW) > end+1 {
			at := right - (addW + 1 + keyW)
			nextX := d.link(at, y+1, addW, add, tone, 0, addZone)
			d.keycap(nextX+1, y+1, right, addKey, true, &addZone)
		} else if at := right - addW; at > end+1 {
			d.link(at, y+1, right-at, add, tone, 0, addZone)
		}
	}
	if at, ok := d.at(y + 2); ok {
		chip := left
		for i, f := range sec.Filters {
			chip = d.scr.DrawFilterChipHitZone(chip, at, right, fmt.Sprintf("%s %d", f.Label, f.Count), f.ID == v.FilterOf(sec), d.pal, "page", ZoneFilter, sec.ID, i)
		}
	}
	if v.DraftIn == sec.ID {
		d.drawDraft(left, y+3, right-left, v.Draft, v.Caret, tone)
	}
	if len(sec.Rows) == 0 {
		empty := sec.Empty
		if v.Search != "" || sec.Filter != board.All {
			empty = "Nothing here fits the filter"
		}
		if here {
			d.text(x+1, y+titleRows, 1, "▌", d.pal.Focus, vt.AttrBold)
		}
		d.text(left+2, y+titleRows, right-left-2, empty, d.pal.Muted, vt.AttrItalic)
	}
	for i, row := range sec.Rows {
		span := c.Rows[i]
		at := render.Rect{X: x + 1, Y: y + span.Y, W: w - 2, H: span.H}
		d.row(sec, row, i, here && i == v.Places[sec.ID].Row, at, span.DividerH, span.Preview)
		var next board.Row
		if i+1 < len(sec.Rows) {
			next = sec.Rows[i+1]
		}
		for line := at.Y + at.H; line < at.Y+span.Step; line++ {
			d.gap(sec, next, i, render.Rect{X: at.X, Y: line, W: at.W, H: 1})
		}
	}
	if sec.Pages > 1 {
		d.pager(sec, v.Places[sec.ID].Page, here, left, y+c.H-2, right)
	}
}

func (d painter) drawDraft(x, y, w int, text string, caret int, tone vt.Color) {
	x = d.text(x, y, 2, "› ", tone, vt.AttrBold)
	before := []rune(text)[:caret]
	for textWidth(string(before)) > w-6 && len(before) > 0 { // the caret stays in sight
		before = before[1:]
	}
	at := x + textWidth(string(before))
	d.on(d.pal.SurfaceHi).text(x, y, w-2, string(before)+string([]rune(text)[caret:])+strings.Repeat(" ", max(0, w)), d.pal.Text, 0)
	if line, ok := d.at(y); ok {
		d.scr.SetCursor(at, line, true)
	}
}

// gap is a free line below a row. It belongs to the row for a click, and the lines of a tree go on in it.
func (d painter) gap(sec board.Section, next board.Row, i int, r render.Rect) {
	d.link(r.X, r.Y, r.W, strings.Repeat(" ", r.W), d.pal.Text, 0, render.HitZone{Kind: ZoneRow, ID: sec.ID, Index: i})
	if sec.ChecklistTree {
		return
	}
	if lead := lead(next, r.W); lead != "" {
		d.text(r.X+1+signCols, r.Y, r.W-signCols-1, strings.NewReplacer("├─", "│ ", "└─", "│ ").Replace(lead), d.pal.Border, 0)
	}
}

// lead has the lines of the tree before a row. In a narrow card only the last levels show.
func lead(row board.Row, w int) string {
	r := []rune(row.Branch.Lead)
	return string(r[max(0, len(r)-w/3/leadCols*leadCols):])
}

// fold draws the lines of the tree and the sign that folds it, and says where the row goes on.
func (d painter) fold(sec board.Section, row board.Row, i, x int, r render.Rect) int {
	if lead := lead(row, r.W); lead != "" {
		x = d.text(x, r.Y, r.W, lead, d.pal.Border, 0)
	}
	if row.Branch.Folds {
		sign := "▸"
		if row.Branch.Open {
			sign = "▾"
		}
		d.link(x, r.Y, 2, sign+" ", d.color(sec.Tone), vt.AttrBold, render.HitZone{Kind: ZoneFold, ID: sec.ID, Index: i})
	}
	return x + 2
}

// countWidth is the room of the widest count in a list, so that the bars beside them line up.
func countWidth(sec board.Section) int {
	w := 0
	for _, row := range sec.Rows {
		if row.Count != "" {
			w = max(w, textWidth(row.Count)+2)
		}
	}
	return w
}

// pillsThatFit leaves out each pill that has no room after those before it, and says how wide the rest is.
func pillsThatFit(pills []board.Pill, room int) (fit []board.Pill, w int) {
	for _, pill := range pills {
		next := w + textWidth(pill.Text) + 2
		if len(fit) > 0 {
			next++
		}
		if next <= room {
			fit, w = append(fit, pill), next
		}
	}
	return fit, w
}

// row draws one row, with its preview below. What a row does not have takes no room, so its title
// goes on until it meets something.
func (d painter) row(sec board.Section, row board.Row, i int, focused bool, r render.Rect, divH int, preview []board.Line) {
	if divH > 0 {
		d.drawDivider(r.X+1, r.Y+divH-1, r.W-2, row.Branch.Divider)
		r.Y += divH
		r.H -= divH
	}
	if focused {
		d.bg = d.pal.FocusBg
	}
	zone := render.HitZone{Kind: ZoneRow, ID: sec.ID, Index: i}
	for y := r.Y; y < r.Y+r.H; y++ {
		d.link(r.X, y, r.W, strings.Repeat(" ", r.W), d.pal.Text, 0, zone)
		if focused {
			d.text(r.X, y, 1, "▌", d.pal.Focus, vt.AttrBold)
		}
	}
	if sec.ChecklistTree && row.Blank {
		return
	}
	if sec.ChecklistTree && !focused && row.GutterBar != "" && (d.snap == nil || d.snap.Flag("ui.checklists_gutter_styling", true)) {
		barAttrs := vt.AttrBold
		if row.Done {
			barAttrs = vt.AttrDim
		} else if row.Fresh {
			barAttrs = 0
		}
		d.text(r.X, r.Y, 1, row.GutterBar, d.color(row.GutterTone), barAttrs)
	}
	for n, line := range preview {
		fg := d.pal.TextDim
		if line.Tone != "" {
			fg = d.color(line.Tone)
		}
		d.text(r.X+textCols, r.Y+rowLines(sec.ID)+below(row)+n, r.W-textCols-1, line.Text, fg, 0)
	}
	at, seen := d.at(r.Y)
	x, right := r.X+1, r.X+r.W-1
	if seen {
		d.scr.DrawStarGutter(x, at, row.Starred, d.bg, d.pal)
		if row.Record.ID != "" {
			d.scr.MarkRecord(row.Record, render.Rect{X: r.X, Y: at, W: r.W, H: 1})
		}
	}
	x += 2
	if row.Unread {
		d.text(x, r.Y, 2, "●", d.pal.Gold, vt.AttrBold)
	}
	x += 2
	if sec.ChecklistTree {
		x = d.checklistFold(sec, row, i, x, r)
	} else if sec.ID == board.Tasks {
		x = d.fold(sec, row, i, x, r)
	}
	if tone := d.color(row.Tone); sec.ID == board.Tasks && !sec.Lists {
		glyphAttrs := vt.AttrBold
		if sec.ChecklistTree && row.Fresh {
			glyphAttrs = 0
		}
		d.link(x, r.Y, 2, row.Glyph, tone, glyphAttrs, render.HitZone{Kind: ZoneTick, ID: sec.ID, Index: i})
	} else {
		d.text(x, r.Y, 2, row.Glyph, tone, vt.AttrBold)
	}
	x += 2

	d.text(right-4, r.Y, 4, fmt.Sprintf("%4s", domain.Since(row.Since, d.now)), d.pal.Muted, 0)
	right -= 6
	if d.rowMenuBadge && right-x > 16 {
		if at, ok := d.at(r.Y); ok {
			menuFG := d.pal.Muted
			menuBG := d.pal.SurfaceHi
			if focused {
				menuFG = d.color("violet")
				menuBG = render.BlendColor(d.bg, menuFG, 22, d.pal.SurfaceHi)
			}
			d.scr.DrawBadgeHit(right-5, at, right, "···", menuFG, menuBG, focused, render.HitZone{
				Scope: "page",
				Kind:  ZoneRowMenu,
				ID:    sec.ID,
				Index: i,
			})
			right -= 6
		}
	}
	if focused && d.expandable && !sec.Lists && !sec.ChecklistTree && sec.ID != board.Panes && row.Record.Kind != "pane" && row.Record.Kind != "checklist" && row.Record.Kind != "checklist_item" && right-x > 14 {
		expandTone := row.Tone
		if expandTone == "" {
			expandTone = sec.Tone
		}
		d.link(right-2, r.Y, 2, "▶ ", d.color(expandTone), vt.AttrBold, render.HitZone{Kind: ZoneExpand, ID: sec.ID, Index: i})
		right -= 2
	}
	wide := rowLines(sec.ID) > 1
	showStatusBadge := row.StatusBadge.Text != "" && ((!wide && (sec.ID != board.Panes || d.paneStatusBadgeOn())) || (sec.ID == board.Agents && d.agentTaskStatusBadgeOn()))
	if showStatusBadge {
		bw := textWidth(row.StatusBadge.Text) + 2
		if right-bw-1 >= x+8 {
			d.statusBadge(right-bw, r.Y, right, row.StatusBadge)
			right -= bw + 1
		}
	}
	if sec.ID == board.Tasks && r.W >= 40 {
		if row.Count != "" {
			d.pill(right-textWidth(row.Count)-2, r.Y, right, board.Pill{Text: row.Count, Tone: sec.Tone})
			if d.bars && row.Share >= 0 && r.W >= 48 {
				right -= countWidth(sec) + meterCols
				d.meter(right, r.Y, meterCols, row.Share)
				right -= 2
			} else {
				right -= textWidth(row.Count) + 3
			}
		}
	}
	if sec.ChecklistTree {
		if row.StatePill.Text != "" {
			pw := textWidth(row.StatePill.Text)
			if right-pw-1 > x+6 {
				pillAttrs := vt.Attr(0)
				if focused {
					pillAttrs = vt.AttrBold
				}
				d.text(right-pw, r.Y, pw, row.StatePill.Text, d.color(row.StatePill.Tone), pillAttrs)
				right -= pw + 1
			}
		}
		if row.Branch.Hidden > 0 {
			badge := fmt.Sprintf("(+%d)", row.Branch.Hidden)
			bw := textWidth(badge)
			if right-bw-1 > x+6 {
				d.text(right-bw, r.Y, bw, badge, d.color("cyan"), vt.AttrBold)
				right -= bw + 1
			}
		}
	}
	if !wide && sec.ID == board.Flows && r.W >= 64 && row.Share >= 0 {
		d.share(right-shareCols, r.Y, row)
		right -= shareCols + 2
	}
	if dots := min(dotCols, r.W/4); dots >= 6 && !wide {
		right = d.dots(row, right-dots, r.Y, right)
	}
	least, room := 78, 24
	if sec.Lists { // what is unread in a list shows in a narrow card too
		least, room = 56, 11
	} else if sec.ID == board.Turns || sec.ID == board.NewFromAgents || sec.ID == board.Topics || sec.ID == board.Unread {
		least, room = 48, 24
	}
	if !wide && r.W >= least {
		if avail := min(room, right-x-10); avail > 0 {
			if pills, w := pillsThatFit(row.Pills, avail); w > 0 {
				end := right - w
				for _, pill := range pills {
					end = d.pill(end, r.Y, right, pill)
				}
				right -= w + 1
			}
		}
	}
	fg, attrs := d.rowTitleStyle(sec, row, focused)
	if row.Pinned {
		x = d.text(x, r.Y, 2, "⚑ ", d.color("gold"), 0)
	}
	d.text(x, r.Y, right-x, domain.FirstLine(row.Title), fg, attrs)
	if row.SubagentRow {
		if at, seen := d.at(r.Y + rowLines(sec.ID)); seen {
			dotstrip.DrawSubagents(d.scr, x, at, r.X+r.W-1-x, page.PaneOf(row.Record), d.bg, d.pal, d.snap)
		}
	}
	if wide {
		d.second(sec, row, x, r.Y+1, r.X+r.W-1)
	}
}

func (d painter) checklistFold(sec board.Section, row board.Row, i, x int, r render.Rect) int {
	most := max(0, r.W-26)
	x += min(row.Branch.Depth*leadCols, most)
	if !sec.HasTreeIndent && !row.Branch.Folds {
		return x
	}
	if row.Branch.Folds {
		sign, fg, attrs := "▸", d.color("cyan"), vt.AttrBold
		if row.Branch.Open {
			sign, fg, attrs = "▾", d.pal.Muted, 0
		}
		d.link(x, r.Y, 2, sign+" ", fg, attrs, render.HitZone{Kind: ZoneFold, ID: sec.ID, Index: i})
	}
	return x + 2
}

func (d painter) rowTitleStyle(sec board.Section, row board.Row, focused bool) (vt.Color, vt.Attr) {
	if sec.ChecklistTree {
		strike := d.snap == nil || d.snap.Flag("ui.tasks_done_strikethrough", true)
		plain := d.snap == nil || d.snap.Flag("ui.tasks_focus_plain_title", true)
		switch {
		case focused && plain:
			return d.pal.Text, 0
		case row.Done:
			if strike {
				return d.pal.Muted, vt.AttrItalic | vt.AttrStrike
			}
			return d.pal.Muted, vt.AttrDim
		case row.Starred:
			return d.color("amber"), vt.AttrBold
		case row.Tone == "rose":
			return d.color("rose"), vt.AttrBold
		case focused || row.Unread || !row.Fresh:
			return d.pal.Text, vt.AttrBold
		default:
			return d.pal.Text, 0
		}
	}
	fg, attrs := d.pal.Text, vt.Attr(0)
	switch {
	case row.Done && !row.Unread && !focused:
		fg = d.pal.TextDim
	case row.Unread || focused:
		attrs = vt.AttrBold
	}
	return fg, attrs
}

// second is the line below the title of a roomy row: progress, who works on it, and more words.
func (d painter) second(sec board.Section, row board.Row, x, y, right int) {
	if sec.ID == board.Agents {
		if row.Share >= 0 {
			d.share(x, y, row)
			x += shareCols + 2
		}
		pills := row.Pills
		if row.StatusBadge.Text == "" || !d.agentTaskStatusBadgeOn() {
			pills = append([]board.Pill{{Text: strings.ReplaceAll(row.Status, "_", " "), Tone: row.Tone}}, row.Pills...)
		}
		for _, pill := range pills {
			x = d.pill(x, y, right, pill)
		}
	}
	if dots := min(dotCols, (right-x)/2); dots >= 6 && len(row.Dots) > 0 {
		right = d.dots(row, right-dots, y, right)
	}
	d.text(x, y, right-x, row.Detail, d.pal.TextDim, 0)
}

// dots draws the strip that the worker made, and says where the room before it ends. The row that
// the owner steps through has the live one.
func (d painter) dots(row board.Row, left, y, right int) int {
	at, ok := d.at(y)
	if !ok || row.Record.ID == "" {
		return right
	}
	strip, style := d.strip(row)
	return page.DrawRightDots(d.scr, left-2, right, at, row.Record, d.bg, d.pal, stripOf{dots: strip, style: style})
}

func (d painter) strip(row board.Row) ([]domain.DotSpec, render.DotRenderOptions) {
	if live, ok := d.snap.(interface {
		ProjectedDots(domain.Record, []domain.DotSpec, render.DotRenderOptions) ([]domain.DotSpec, render.DotRenderOptions)
	}); ok {
		return live.ProjectedDots(row.Record, row.Dots, row.Style)
	}
	return row.Dots, row.Style
}

func (d painter) share(x, y int, row board.Row) {
	if row.Share < 0 {
		return
	}
	d.bar(x, y, shareCols-6, row.Share, d.color(row.Tone))
	d.text(x+shareCols-5, y, 5, fmt.Sprintf("%5s", row.Count), d.pal.TextDim, 0)
}

func (d painter) pager(sec board.Section, now int, focused bool, x, y, right int) {
	summary := fmt.Sprintf("Page %d/%d · %d items", now+1, sec.Pages, sec.Total)
	prevKey, nextKey := "", ""
	if focused {
		prevKey = d.modeKey("ui.dashboard.prev_page")
		nextKey = d.modeKey("ui.dashboard.next_page")
		baseW := textWidth("‹ Prev") + 2 + textWidth(summary) + 2 + textWidth("Next ›")
		extraW := 0
		if prevKey != "" {
			extraW += 1 + textWidth(prevKey) + 2
		}
		if nextKey != "" {
			extraW += 1 + textWidth(nextKey) + 2
		}
		if x+baseW+extraW > right {
			prevKey, nextKey = "", ""
		}
	}
	step := func(x int, label, key string, by int, on bool) int {
		zone := render.HitZone{Kind: ZonePage, ID: sec.ID, Index: by}
		if !on {
			x = d.text(x, y, right-x, label, d.pal.Border, 0)
		} else {
			x = d.link(x, y, right-x, label, d.color(sec.Tone), 0, zone)
		}
		if key != "" && x+1+textWidth(key)+2 <= right {
			x = d.keycap(x+1, y, right, key, on, &zone)
		}
		return x
	}
	x = step(x, "‹ Prev", prevKey, -1, now > 0)
	x = d.text(x+2, y, right-x-2, summary, d.pal.Muted, 0)
	step(x+2, "Next ›", nextKey, 1, now < sec.Pages-1)
}

// stripOf hands the dots that the worker made to the strip that all pages share.
type stripOf struct {
	dots  []domain.DotSpec
	style render.DotRenderOptions
}

func (o stripOf) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return o.dots, o.style
}
