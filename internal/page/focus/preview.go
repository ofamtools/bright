package focus

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
)

const (
	jump = 8 // lines of a half-page scroll

	turnOpenView = "turn.open" // says what the modal shows of a turn
)

// Preview is the modal that shows one item in full, with a focusable Linked Items dot bar container.
type Preview struct {
	page      *Page
	ref       domain.Ref
	scroll    int
	maxScroll int
	settled   bool
	dotBar    bool // outer container focus on the Linked Items dot bar
}

func previewKeys() []page.Key {
	var keys []page.Key
	add := func(in page.Intent, names ...string) {
		for _, n := range names {
			keys = append(keys, page.Key{Name: n, Mode: "normal", Intent: in})
		}
	}
	add(page.Command{Name: "back"}, "esc")
	add(page.Command{Name: "close"}, "space", "q")
	add(page.Command{Name: "scroll", N: 1}, "j", "down", "ctrl+n")
	add(page.Command{Name: "scroll", N: -1}, "k", "up", "ctrl+p")
	add(page.Command{Name: "scroll", N: jump}, "ctrl+d", "pgdn")
	add(page.Command{Name: "scroll", N: -jump}, "ctrl+u", "pgup")
	add(page.Command{Name: "step_left"}, "h", "left")
	add(page.Command{Name: "step_right"}, "l", "right")
	add(page.Command{Name: "dot", N: 1}, ".")
	add(page.Command{Name: "dot", N: -1}, ",")
	add(page.Command{Name: "read"}, "U", "u")
	add(page.Command{Name: "ignore"}, "D")
	keys = append(keys, page.Key{Name: "d", Mode: "normal", When: "hasRecord", Intent: page.Command{Name: "delete"}})
	add(page.Command{Name: "visit"}, "o")
	add(page.Command{Name: "stop"}, "x")
	add(page.Command{Name: "ask"}, "X")
	add(page.Command{Name: "its_view"}, "E")
	add(page.Command{Name: "replies"}, domain.RepliesKey)
	return keys
}

func (v *Preview) Facts(s page.Snapshot) page.Facts {
	rec, ok := v.record(s)
	f := page.Facts{Focused: rec, HasFocused: ok, Guards: map[string]string{"summaryModal": "true"}}
	if ok {
		f.Extra = map[string]string{"hasRecord": "true"}
		if len(talkOf(rec, s)) > 0 {
			f.View = view.ShapedID(s, "turn", "open", turnOpenView)
		}
	}
	return f
}

// record is the previewed one. When it is gone, the page's focused item takes its place.
func (v *Preview) record(s page.Snapshot) (domain.Record, bool) {
	if rec, ok := s.Current(v.ref); ok {
		return rec, true
	}
	f := v.page.Facts(s)
	return f.Focused, f.HasFocused
}

func (v *Preview) Do(in page.Intent, s page.Snapshot) []page.Effect {
	if show, ok := in.(page.Show); ok {
		v.ref, v.scroll, v.maxScroll, v.settled, v.dotBar = show.Record.Ref(), 0, 0, false, false
		return []page.Effect{page.Status{Text: summaryStatus(s)}}
	}
	rec, ok := v.record(s)
	if !ok {
		return []page.Effect{page.Close{}}
	}
	switch in := in.(type) {
	case page.Settle:
		_, focused := s.FocusedDot()
		rows := shape(render.Rect{W: in.W, H: in.H}, focused, dotstrip.SubagentRows(page.PaneOf(rec), s)).rows
		v.maxScroll = max(0, len(body(rec, in.W, s))-rows)
		v.settled = true
		v.scroll = min(v.scroll, v.maxScroll)
		if !v.hasFocusableDots(rec, s) {
			v.dotBar = false
		}
	case page.Command:
		return v.command(in, rec, s)
	case page.Click:
		if in.Kind == "region" {
			if in.ID == "dots" && v.hasFocusableDots(rec, s) {
				v.dotBar = true
				return []page.Effect{page.Status{Text: linkedStatus(s)}}
			}
			v.dotBar = false
			if _, onDot := s.FocusedDot(); onDot {
				return []page.Effect{page.DotMotion(0)}
			}
		}
	}
	return nil
}

func (v *Preview) hasFocusableDots(rec domain.Record, s page.Snapshot) bool {
	if !settingBool(s, "ui.dot_container_focus", true) {
		return false
	}
	dots, opts := s.Dots(rec)
	return opts.Style != domain.DotStyleOff && len(dots) > 0
}

func (v *Preview) command(in page.Command, rec domain.Record, s page.Snapshot) []page.Effect {
	dot, onDot := s.FocusedDot()
	switch in.Name {
	case "scroll":
		if in.N > 0 {
			if onDot || v.dotBar {
				return nil
			}
			if v.settled && v.scroll >= v.maxScroll && v.hasFocusableDots(rec, s) {
				v.dotBar = true
				return []page.Effect{page.Status{Text: linkedStatus(s)}}
			}
			v.scroll = max(0, v.scroll+in.N)
			return nil
		}
		fallthrough
	case "back":
		if onDot {
			if v.dotBar {
				return []page.Effect{page.DotMotion(0), page.Status{Text: linkedStatus(s)}}
			}
			return []page.Effect{page.DotMotion(0)}
		}
		if v.dotBar {
			v.dotBar = false
		} else if in.Name == "back" {
			return []page.Effect{page.Close{}}
		} else {
			v.scroll = max(0, v.scroll+in.N)
		}
	case "step_left":
		if onDot {
			return []page.Effect{page.DotMotion(-1)}
		}
	case "step_right":
		if onDot {
			return []page.Effect{page.DotMotion(1)}
		}
	case "dot":
		return []page.Effect{page.DotMotion(in.N)}
	case "close":
		v.dotBar = false
		return []page.Effect{page.Close{}}
	case "open":
		if onDot {
			v.dotBar = false
			return []page.Effect{page.Close{}, page.OpenDot{Ref: dot.Ref}}
		}
		if v.dotBar && v.hasFocusableDots(rec, s) {
			return []page.Effect{page.DotMotion(1), page.Status{Text: insideStatus(s)}}
		}
		return []page.Effect{page.Close{}, page.Open{Ref: rec.Ref()}}
	case "read":
		if rec.Kind == "summary_report" {
			return run("summary.toggle_read", rec)
		}
		if rec.Kind == "turn" {
			return run("turn.toggle_read", rec)
		}
	case "ignore":
		args := map[string]any{"sourceKind": rec.Kind, "scope": "type"}
		if rec.Kind == "summary_report" {
			args = map[string]any{"id": rec.ID, "scope": "type"}
		}
		return []page.Effect{page.Run{Action: "summary.dont_care", Args: args}, page.Close{}}
	case "delete":
		return []page.Effect{page.Bound{Action: "record.delete"}}
	case "its_view":
		return []page.Effect{page.Bound{Action: "view.open"}}
	case "replies":
		if talk := talkOf(rec, s); len(talk) > 0 {
			return run("turn.toggle_replies", talk[len(talk)-1])
		}
	case "visit":
		if rec.Kind == "service" {
			return run("service.open", rec)
		}
	case "stop":
		if svc, ok := service(rec, s); ok {
			return run("service.stop", svc)
		}
	case "ask":
		if svc, ok := service(rec, s); ok {
			return run("service.ask_stop", svc)
		}
	}
	return nil
}

func run(action string, rec domain.Record) []page.Effect {
	return []page.Effect{page.Run{Action: action, Args: map[string]any{"id": rec.ID}}}
}

// service is the record itself, or the first one that its pane runs.
func service(rec domain.Record, s page.Snapshot) (domain.Record, bool) {
	if rec.Kind == "service" {
		return rec, true
	}
	if svcs := servicesOf(rec.StringProp("paneId"), s); len(svcs) > 0 {
		return svcs[0], true
	}
	return domain.Record{}, false
}

// frame is where the parts of the modal go.
type frame struct {
	x, w, header, body, rows, dots, footer int
}

// shape places the parts; subRows is the height of the line of subagents below the header.
func shape(box render.Rect, dotFocused bool, subRows int) frame {
	f := frame{x: box.X + 2, w: textWidth(box.W), header: box.Y + 1, body: box.Y + 3 + subRows, footer: box.Y + box.H - 2}
	f.dots = f.footer - 2
	if dotFocused {
		f.dots-- // for the line about the focused dot
	}
	f.rows = max(1, f.dots-f.body-1)
	return f
}

func textWidth(box int) int { return max(12, box-4) }

// talkOf are the turns that a record is about, oldest first: a turn itself, and for a
// report on a turn or a pane the turns it was written from. None for any other record.
func talkOf(rec domain.Record, s page.Snapshot) []domain.Record {
	switch rec.Kind {
	case "turn":
		return []domain.Record{rec}
	case "summary_report":
	default:
		return nil
	}
	ids := domain.RecordStringSlice(rec.Props["turnIds"])
	if kind := cmp.Or(rec.StringProp("sourceKind"), rec.StringProp("scope")); len(ids) == 0 && kind == "turn" {
		ids = []string{rec.StringProp("sourceId")}
	}
	var out []domain.Record
	for turn := range s.Records("turn") {
		if slices.Contains(ids, turn.ID) || (len(ids) == 0 && rec.StringProp("paneId") != "" && turn.StringProp("paneId") == rec.StringProp("paneId")) {
			out = append(out, turn)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
	const newest = 20
	return out[max(0, len(out)-newest):]
}

// heading is the title of the modal: for a record about turns, the newest prompt.
func heading(rec domain.Record, s page.Snapshot) string {
	if talk := talkOf(rec, s); len(talk) > 0 {
		first, _, _ := strings.Cut(strings.TrimSpace(talk[len(talk)-1].Title()), "\n")
		return cmp.Or(first, rec.Title())
	}
	return rec.Title()
}

// talkLine is one line of the modal of a record about turns: a line of a turn's view, or a
// line that the modal puts between turns.
type talkLine struct {
	text   string
	viewed *view.Line
	rich   *view.RichLine
}

// talkLines are the turns that a record is about, each as its view says it (turn.open).
// What is shown of a turn is the view's to decide; the modal offers @tail for the newest.
func talkLines(rec domain.Record, w int, s page.Snapshot) []talkLine {
	talk := talkOf(rec, s)
	var out []talkLine
	for i, turn := range talk {
		if i > 0 {
			out = append(out, talkLine{}, talkLine{text: strings.Repeat("─", min(textWidth(w), 36))}, talkLine{})
		}
		var tail []string
		if pane := turn.StringProp("paneId"); pane != "" && i == len(talk)-1 {
			tail = s.RecentLines(pane, 12)
		}
		for _, l := range view.Shaped(s, turn, "open", turnOpenView, view.Tail("focus", tail)).Lines(textWidth(w)) {
			out = append(out, talkLine{text: l.Text(), viewed: &l})
		}
	}
	if len(out) == 0 {
		return nil
	}
	if svcs := servicesOf(rec.StringProp("paneId"), s); len(svcs) > 0 {
		out = append(out, talkLine{}, talkLine{text: "## Running Services"})
		for _, svc := range svcs {
			out = append(out, talkLine{text: serviceLine(svc, s)})
		}
	}
	return out
}

// body is the text of a record, wrapped for a modal of width w.
func body(rec domain.Record, w int, s page.Snapshot) []string {
	lines := bodyLines(rec, w, s, refpill.For(s))
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = line.text
	}
	return out
}

func bodyLines(rec domain.Record, w int, s page.Snapshot, pills refpill.Set) []talkLine {
	if talk := talkLines(rec, w, s); len(talk) > 0 {
		return talk
	}
	text := strings.TrimSpace(rec.StringProp("body"))
	if text == "" {
		text = strings.TrimSpace(cmp.Or(rec.StringProp("summary"), rec.StringProp("outline"), rec.StringProp("prompt"), rec.Title()))
	}
	if svcs := servicesOf(rec.StringProp("paneId"), s); len(svcs) > 0 && !strings.Contains(text, "Running Services") {
		text += "\n\n## Running Services\n"
		for _, svc := range svcs {
			text += serviceLine(svc, s) + "\n"
		}
	}
	var out []talkLine
	for _, line := range view.Rich(s, pills, text, textWidth(w)) {
		out = append(out, talkLine{text: line.Text(), rich: &line})
	}
	return out
}

func (v *Preview) Draw(c page.Canvas, s page.Snapshot) {
	rec, ok := v.record(s)
	if !ok {
		return
	}
	box, pal := c.Area, c.Palette
	dot, onDot := s.FocusedDot()
	subRows := dotstrip.SubagentRows(page.PaneOf(rec), s)
	f := shape(box, onDot, subRows)
	c.Screen.DrawBox(box, pal.Focus, pal.Surface, true)
	for y := box.Y + 1; y < box.Y+box.H-1; y++ {
		c.Screen.SetCell(box.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Surface, Width: 1})
	}

	maxX := box.X + box.W - 2
	x := c.Screen.DrawBadge(f.x, f.header, maxX, "◈ "+strings.ToUpper(rec.Kind), pal.Bg, pal.Cyan, true) + 1
	if rec.Kind == "summary_report" {
		label, bg := "UNREAD · LIVE", pal.Amber
		if rec.BoolProp("read") {
			label, bg = "READ · FROZEN", pal.Muted
		}
		x = c.Screen.DrawBadge(x, f.header, maxX, label, pal.Bg, bg, true) + 1
	}
	c.Screen.DrawTruncated(x, f.header, max(8, maxX-x), heading(rec, s), pal.Text, pal.Surface, vt.AttrBold)
	if subRows > 0 {
		dotstrip.DrawSubagents(c.Screen, x, f.header+1, maxX-x, page.PaneOf(rec), pal.Surface, pal, s)
	}
	c.Screen.DrawHLine(f.x, f.header+1+subRows, f.w, pal.Border, pal.Surface)

	pills := refpill.For(s)
	lines := bodyLines(rec, box.W, s, pills)
	c.Screen.AddHit(render.HitZone{
		Rect:  render.Rect{X: f.x - 1, Y: f.body, W: f.w + 2, H: f.rows},
		Scope: "modal", Kind: "region", ID: "body",
	})
	shown := lines[min(v.scroll, len(lines)):min(v.scroll+f.rows, len(lines))]
	for i, line := range shown {
		fg, attr := lineStyle(line.text, pal)
		switch {
		case line.viewed != nil:
			line.viewed.Draw(c.Screen, f.x, f.body+i, f.w, pal.Surface, pal)
		case line.rich != nil:
			line.rich.Draw(c.Screen, f.x, f.body+i, f.w, pills, refpill.Look{FG: fg, BG: pal.Surface, Attrs: attr}, pal)
		default:
			c.Screen.DrawTruncated(f.x, f.body+i, f.w, line.text, fg, pal.Surface, attr)
		}
	}
	c.Screen.DrawScrollBadge(f.x+f.w, f.body, v.scroll, len(shown), len(lines), pal, pal.Surface)

	if f.dots > f.body {
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: f.x - 1, Y: f.dots, W: f.w + 2, H: 2},
			Scope: "modal", Kind: "region", ID: "dots",
		})
		c.Screen.DrawHLine(f.x, f.dots-1, f.w, pal.Border, pal.Surface)
		containerFocus := v.dotBar && !onDot
		hdr, hdrColor, stripBG := "LINKED ITEMS"+parens(page.JoinHints(page.Hint("step", dotKeys(s)), page.Hint("open", previewKey(s, "open", 0, "enter")))), pal.Blue, pal.Surface
		if containerFocus {
			hdr, hdrColor, stripBG = "LINKED ITEMS · FOCUSED"+parens(browseHints(s)), pal.Focus, pal.FocusBg
			c.Screen.FillRect(render.Rect{X: f.x - 1, Y: f.dots, W: f.w + 1, H: 2}, ' ', pal.Text, pal.FocusBg, 0)
			c.Screen.SetCell(f.x-1, f.dots, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.FocusBg, Width: 1})
			c.Screen.SetCell(f.x-1, f.dots+1, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.FocusBg, Width: 1})
		} else if onDot {
			hdr = "LINKED ITEMS · INSIDE" + parens(page.JoinHints(
				page.HintWith(" or ", "step", stepKeys(s), dotKeys(s)),
				page.Hint("open", previewKey(s, "open", 0, "enter")),
				page.Hint("leave", previewKey(s, "back", 0, "esc"))))
		}
		c.Screen.DrawTruncated(f.x, f.dots, f.w, hdr, hdrColor, stripBG, vt.AttrBold)
		dots, opts := s.Dots(rec)
		opts.RowBG, opts.EmptyHint = stripBG, "No linked items"
		render.DrawDotStrip(c.Screen, f.x, f.dots+1, f.w, dots, pal, opts)
		if onDot {
			render.DrawDotDetail(c.Screen, f.x, f.dots+2, f.w, dot, pal, pal.Surface)
		}
	}

	footer := previewFooter(rec, s)
	c.Screen.DrawTruncated(f.x, f.footer, f.w, footer, pal.Muted, pal.Surface, 0)
}

func previewKey(s page.Snapshot, command string, step int, fallback string) string {
	return page.CommandKey(s, "focus.preview", command, step, fallback)
}

func dotKeys(s page.Snapshot) string {
	return page.JoinKeys("/", previewKey(s, "dot", -1, ","), previewKey(s, "dot", 1, "."))
}

func stepKeys(s page.Snapshot) string {
	return page.JoinKeys("/", previewKey(s, "step_left", 0, "h"), previewKey(s, "step_right", 0, "l"))
}

func closeHint(s page.Snapshot) string {
	return page.Hint("close", previewKey(s, "close", 0, "space"), previewKey(s, "back", 0, "esc"))
}

func browseHints(s page.Snapshot) string {
	return page.JoinHints(
		page.Hint("browse", previewKey(s, "open", 0, "enter")),
		page.Hint("leave", previewKey(s, "scroll", -1, "k"), previewKey(s, "back", 0, "esc")))
}

func parens(hints string) string {
	if hints == "" {
		return ""
	}
	return "  (" + hints + ")"
}

func summaryStatus(s page.Snapshot) string {
	hints := page.JoinHints(closeHint(s),
		page.Hint("deep-link", previewKey(s, "open", 0, "enter")),
		page.Hint("toggle read", previewKey(s, "read", 0, "U")),
		page.Hint("don't care", previewKey(s, "ignore", 0, "D")))
	if hints == "" {
		return "Summary preview"
	}
	return "Summary preview (" + hints + ")"
}

func linkedStatus(s page.Snapshot) string { return page.JoinHints("Linked items", browseHints(s)) }

func insideStatus(s page.Snapshot) string {
	return page.JoinHints("Linked items inside",
		page.Hint("step", stepKeys(s)),
		page.Hint("open", previewKey(s, "open", 0, "enter")),
		page.Hint("back", previewKey(s, "back", 0, "esc")))
}

func serviceLine(svc domain.Record, s page.Snapshot) string {
	line := fmt.Sprintf("- %s: %s", svc.Title(), cmp.Or(svc.StringProp("url"), svc.StringProp("command")))
	hints := page.JoinHints(
		page.Hint("stop", previewKey(s, "stop", 0, "x")),
		page.Hint("ask agent", previewKey(s, "ask", 0, "X")))
	if hints == "" {
		return line
	}
	return line + " (" + hints + ")"
}

func previewFooter(rec domain.Record, s page.Snapshot) string {
	if rec.Kind == "service" {
		return page.JoinHints(
			page.Hint("open URL", previewKey(s, "visit", 0, "o")),
			page.Hint("stop service", previewKey(s, "stop", 0, "x")),
			page.Hint("ask agent to stop", previewKey(s, "ask", 0, "X")),
			page.Hint("show", previewKey(s, "open", 0, "enter")),
			closeHint(s))
	}
	return page.JoinHints(
		page.Hint("deep-link", previewKey(s, "open", 0, "enter")),
		page.Hint("toggle read", previewKey(s, "read", 0, "U")),
		page.Hint("don't care", previewKey(s, "ignore", 0, "D")),
		page.Hint("its view", previewKey(s, "its_view", 0, "E")),
		page.Hint("scroll", previewKey(s, "scroll", 1, "j"), previewKey(s, "scroll", -1, "k")),
		page.Hint("dots", dotKeys(s)),
		closeHint(s))
}

func lineStyle(line string, pal render.Palette) (vt.Color, vt.Attr) {
	switch {
	case strings.HasPrefix(line, "## "), strings.HasPrefix(line, "# "):
		return pal.Cyan, vt.AttrBold
	case strings.HasPrefix(line, "- [UNREAD]"):
		return pal.Amber, vt.AttrBold
	case strings.HasPrefix(line, "- [READ]"):
		return pal.Muted, 0
	case strings.HasPrefix(line, "  - "):
		return pal.TextDim, 0
	}
	return pal.Text, 0
}
