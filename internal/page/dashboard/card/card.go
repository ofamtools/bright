// Package card renders the universal, data-driven Expanded Card overlay for any Dashboard row.
package card

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	minW = 48
	maxW = 124
	minH = 12
)

// Rect returns the centered overlay bounds inside area.
func Rect(area render.Rect) render.Rect {
	w := min(area.W-2, max(min(area.W-2, minW), min(maxW, area.W*78/100)))
	h := min(area.H-2, max(min(area.H-2, minH), area.H*82/100))
	w, h = max(16, min(w, area.W)), max(8, min(h, area.H))
	return render.Rect{X: area.X + (area.W-w)/2, Y: area.Y + (area.H-h)/2, W: w, H: h}
}

// BodyHeight returns the scrollable body viewport height inside box.
func BodyHeight(box render.Rect, hasDots, dotFocused bool) int {
	return max(1, box.H-7-dotsHeight(hasDots, dotFocused))
}

func dotsHeight(hasDots, dotFocused bool) int {
	if !hasDots {
		return 0
	}
	if dotFocused {
		return 4
	}
	return 3
}

// ActiveFlowRow projects an Active Releases & Pipelines strip entry into a universal board.Row.
func ActiveFlowRow(flow board.ActiveFlow, s page.Snapshot) board.Row {
	kindLabel, kindTone := "PIPELINE", "amber"
	if flow.Kind == "release" {
		kindLabel, kindTone = "RELEASE", "sky"
	}
	glyph := "○"
	switch flow.Status {
	case "running":
		glyph = "●"
	case "paused", "waiting":
		glyph = "◐"
	}
	pills := []board.Pill{{Text: kindLabel, Tone: kindTone}}
	if b := strings.TrimSpace(flow.Branch); b != "" {
		pills = append(pills, board.Pill{Text: b, Tone: "violet"})
	}
	share, count := -1, ""
	if flow.Total > 0 {
		share = min(100, max(0, flow.Done*100/flow.Total))
		count = fmt.Sprintf("%d/%d", flow.Done, flow.Total)
	}
	var body []board.Line
	if step := strings.TrimSpace(flow.Step); step != "" {
		body = append(body, board.Line{Text: "Current step", Tone: "amber", Head: true}, board.Line{Text: "▸ " + step, Tone: "text"})
	}
	if s != nil && flow.Record.Kind == "run" {
		info := s.Run(flow.Record)
		if len(info.Results) > 0 {
			body = append(body, board.Line{Text: "Steps", Tone: "amber", Head: true})
			for _, res := range info.Results {
				g, t := stepLook(res.Status)
				txt := g + " " + cmp.Or(res.Name, res.ID)
				if res.DurationMs > 0 {
					txt += " (" + (time.Duration(res.DurationMs) * time.Millisecond).Round(100*time.Millisecond).String() + ")"
				}
				body = append(body, board.Line{Text: txt, Tone: t})
			}
		}
		if errTxt := strings.TrimSpace(flow.Record.StringProp("error")); errTxt != "" {
			body = append(body, board.Line{Text: "Error", Tone: "crimson", Head: true}, board.Line{Text: errTxt, Tone: "crimson"})
		}
	} else if flow.Record.Kind == "queue_entry" {
		for _, kv := range [][2]string{{"Reason", flow.Record.StringProp("reason")}, {"Notes", flow.Record.StringProp("text")}} {
			if txt := strings.TrimSpace(kv[1]); txt != "" {
				body = append(body, board.Line{Text: kv[0], Tone: "sky", Head: true}, board.Line{Text: txt})
			}
		}
	}
	row := board.Row{
		Record: flow.Record, Title: flow.Title, Status: flow.Status, Tone: cmp.Or(flow.Tone, kindTone),
		Glyph: glyph, Detail: flow.Step, Pills: pills, Share: share, Count: count, Since: flow.Elapsed, Body: body,
	}
	if _, full := s.(page.NounVersions); full && flow.Record.ID != "" {
		row.Starred = s.Starred(flow.Record)
		row.Dots, row.Style = s.Dots(flow.Record)
	}
	return row
}

func stepLook(status string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "passed", "done", "skipped":
		return "✓", "emerald"
	case "running", "working", "queued":
		return "●", "cyan"
	case "failed", "error":
		return "✗", "crimson"
	case "paused", "waiting":
		return "◆", "amber"
	}
	return "○", "slate"
}

// Lines builds all wrapped body lines plus universal schema-driven record properties.
func Lines(row board.Row, w int, s page.Snapshot) []board.Line {
	lines := board.Lines(row, w)
	if propLines := recordPropertyLines(row.Record, s); len(propLines) > 0 {
		wrapped := board.Lines(board.Row{Body: propLines}, w)
		if len(lines) > 0 {
			lines = append(lines, board.Line{})
		}
		lines = append(lines, wrapped...)
	}
	if len(lines) == 0 && strings.TrimSpace(row.Detail) != "" {
		lines = board.Lines(board.Row{Body: []board.Line{{Text: row.Detail}}}, w)
	}
	return lines
}

var skipProp = map[string]bool{
	"title": true, "body": true, "description": true, "prompt": true, "response": true,
	"answer": true, "details": true, "request": true, "summary": true, "text": true,
	"content": true, "evidence": true, "updates": true, "archived": true, "spacer": true,
	"tags": true, "states": true, "error": true,
}

func recordPropertyLines(rec domain.Record, s page.Snapshot) []board.Line {
	if rec.ID == "" || len(rec.Props) == 0 {
		return nil
	}
	schemaLabels, refTargets := map[string]string{}, map[string]string{}
	if _, full := s.(page.NounVersions); full {
		for _, sc := range s.Schemas() {
			if sc.Kind == rec.Kind {
				for _, fld := range sc.Properties {
					if fld.Label != "" {
						schemaLabels[fld.Name] = fld.Label
					}
					if fld.TargetKind != "" {
						refTargets[fld.Name] = fld.TargetKind
					}
				}
				break
			}
		}
	}
	var out []board.Line
	for _, key := range slices.Sorted(maps.Keys(rec.Props)) {
		if skipProp[key] {
			continue
		}
		raw := rec.Props[key]
		if raw == nil {
			continue
		}
		switch raw.(type) {
		case map[string]any, []any:
			continue
		}
		val := strings.TrimSpace(formatProp(rec, key, raw, refTargets[key], s))
		if val == "" || val == "false" || strings.HasPrefix(val, "{") || strings.HasPrefix(val, "[") {
			continue
		}
		lbl := cmp.Or(schemaLabels[key], humanLabel(key))
		if len(out) == 0 {
			out = append(out, board.Line{Text: "Properties", Tone: "sky", Head: true})
		}
		out = append(out, board.Line{Text: lbl + ": " + domain.FirstLine(val), Tone: "dim"})
	}
	return out
}

func formatProp(rec domain.Record, key string, raw any, targetKind string, s page.Snapshot) string {
	val := strings.TrimSpace(domain.FormatValue(raw))
	if val == "" {
		return ""
	}
	if _, full := s.(page.NounVersions); full {
		if formatted := strings.TrimSpace(s.Text(rec, key)); formatted != "" && !strings.HasPrefix(formatted, "{") {
			val = formatted
		}
		switch {
		case key == "paneId" || targetKind == "pane":
			if title := strings.TrimSpace(s.PaneTitle(val)); title != "" {
				return title
			}
		case key == "taskId" || targetKind == "task":
			if title := strings.TrimSpace(s.TaskTitle(val)); title != "" {
				return title
			}
		case targetKind != "":
			if r, ok := s.Record(domain.Ref{Kind: targetKind, ID: val}); ok && r.Title() != "" {
				return r.Title()
			}
		}
	}
	return val
}

func humanLabel(key string) string {
	var b strings.Builder
	for i, r := range key {
		switch {
		case r == '_' || r == '-':
			b.WriteByte(' ')
		case i == 0:
			b.WriteRune(unicode.ToUpper(r))
		case unicode.IsUpper(r):
			b.WriteByte(' ')
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// Draw paints the centered Expanded Card overlay and returns the clamped scroll offset and max scroll.
func Draw(c page.Canvas, area render.Rect, s page.Snapshot, row board.Row, sectionLabel string, dots []domain.DotSpec, dotOpts render.DotRenderOptions, scroll int) (clamped, maxScroll int) {
	pal := c.Palette
	box := Rect(area)
	border := pal.Border
	if c.Live {
		border = pal.Focus
	}
	c.Screen.DrawCardBoxHit(box, border, pal.Surface, true, render.HitZone{Scope: "page", Kind: sheet.ZoneCardModal, ID: "card"})
	if c.Live {
		for y := box.Y + 1; y < box.Y+box.H-1; y++ {
			c.Screen.DrawTruncated(box.X+1, y, 1, "▌", pal.Focus, pal.Surface, vt.AttrBold)
		}
	}
	x, right := box.X+3, box.X+box.W-2
	iw := max(8, right-x)
	toneCol := pal.SemanticColor(cmp.Or(row.Tone, "teal"))

	// Header band.
	hdrY := box.Y + 1
	c.Screen.FillRect(render.Rect{X: box.X + 2, Y: hdrY, W: max(0, box.W-3), H: 1}, ' ', pal.Text, pal.SurfaceHi, 0)
	hx, hRight := x, right
	closeLabel := "✕ Collapse"
	if closeW := runewidth.StringWidth(closeLabel) + 2; hRight-closeW > hx+12 {
		c.Screen.DrawBadgeHitZone(hRight-closeW, hdrY, hRight, closeLabel, pal.TextDim, pal.Surface, false, "page", sheet.ZoneDo, "collapse_card", 0)
		hRight -= closeW + 1
	}
	if end := c.Screen.DrawBadge(hx, hdrY, hRight, strings.ToUpper(sectionLabel), pal.Bg, toneCol, true); end > hx {
		hx = end + 1
	}
	if row.Starred && hx+2 <= hRight {
		hx = c.Screen.DrawTruncated(hx, hdrY, 2, "★ ", pal.Gold, pal.SurfaceHi, vt.AttrBold)
	}
	if row.Pinned && hx+2 <= hRight {
		hx = c.Screen.DrawTruncated(hx, hdrY, 2, "⚑ ", pal.Gold, pal.SurfaceHi, 0)
	}
	if row.Unread && hx+2 <= hRight {
		hx = c.Screen.DrawTruncated(hx, hdrY, 2, "● ", pal.Gold, pal.SurfaceHi, vt.AttrBold)
	}
	c.Screen.DrawTruncated(hx, hdrY, max(0, hRight-hx), domain.FirstLine(row.Title), pal.Text, pal.SurfaceHi, vt.AttrBold)

	// Status pills, tags, progress bar, and elapsed age.
	metaY := box.Y + 2
	mx, mRight := x, right
	if s != nil {
		if age := domain.Since(row.Since, s.Now()); age != "" {
			if aw := runewidth.StringWidth(age); mRight-aw > mx+10 {
				c.Screen.DrawTruncated(mRight-aw, metaY, aw, age, pal.Muted, pal.Surface, 0)
				mRight -= aw + 2
			}
		}
	}
	if row.Share >= 0 && mRight-mx > 18 {
		if cw := runewidth.StringWidth(row.Count); cw > 0 {
			c.Screen.DrawTruncated(mRight-cw, metaY, cw, row.Count, pal.TextDim, pal.Surface, 0)
			mRight -= cw + 1
		}
		c.Screen.DrawSlantedBar(mRight-8, metaY, 8, row.Share, toneCol, pal.Muted, pal.Surface)
		mRight -= 10
	}
	pills := append([]board.Pill{{Text: strings.TrimSpace(row.Glyph + " " + strings.ReplaceAll(row.Status, "_", " ")), Tone: row.Tone}}, row.Pills...)
	for _, tag := range row.Record.Tags() {
		pills = append(pills, board.Pill{Text: "#" + tag, Tone: "cyan"})
	}
	for _, pl := range pills {
		if strings.TrimSpace(pl.Text) == "" {
			continue
		}
		fg := pal.SemanticColor(cmp.Or(pl.Tone, "slate"))
		if end := c.Screen.DrawBadge(mx, metaY, mRight, pl.Text, fg, render.BlendColor(pal.Surface, fg, 18, pal.SurfaceHi), false); end > mx {
			mx = end + 1
		}
	}

	// Clickable action pills.
	actY, ax := box.Y+3, x
	drawAct := func(id, label string) {
		if end := c.Screen.DrawBadgeHitZone(ax, actY, right, label, pal.Text, pal.SurfaceHi, false, "page", sheet.ZoneDo, id, 0); end > ax {
			ax = end + 1
		}
	}
	if row.Record.ID != "" || row.Call != 0 {
		drawAct("open", "Open")
	}
	if row.Record.ID != "" {
		drawAct("edit_record", "Edit")
		if row.Starred {
			drawAct("star_record", "Unstar")
		} else {
			drawAct("star_record", "Star")
		}
	}
	if row.Pane != "" {
		drawAct("prompt", "Prompt")
	}
	switch row.Record.Kind {
	case "turn", "question", "link", "pr", "document", "page", "agent_task":
		if row.Unread {
			drawAct("read", "Mark read")
		} else {
			drawAct("read", "Mark unread")
		}
	}
	if row.Prompt != "" || row.Record.Kind == "run" || row.Record.Kind == "lane" {
		drawAct("retry", "Retry")
	}
	if row.Call != 0 || row.Pane != "" || row.Record.Kind == "run" {
		drawAct("cancel", "Cancel")
	}

	c.Screen.DrawHLine(box.X+2, box.Y+4, max(0, box.W-3), pal.Border, pal.Surface)

	var dot domain.DotSpec
	var dotFocused bool
	if s != nil {
		dot, dotFocused = s.FocusedDot()
	}
	bodyY := box.Y + 5
	bodyH := BodyHeight(box, len(dots) > 0, dotFocused)
	lines := Lines(row, iw, s)
	maxScroll = max(0, len(lines)-bodyH)
	clamped = max(0, min(scroll, maxScroll))
	shown := min(bodyH, max(0, len(lines)-clamped))
	for i := range shown {
		ln := lines[clamped+i]
		fg, attrs := pal.Text, vt.Attr(0)
		if ln.Head {
			fg, attrs = pal.SemanticColor(cmp.Or(ln.Tone, "accent")), vt.AttrBold
		} else if ln.Tone != "" {
			fg = pal.SemanticColor(ln.Tone)
		}
		c.Screen.DrawTruncated(x, bodyY+i, iw, ln.Text, fg, pal.Surface, attrs)
	}
	if len(lines) > bodyH {
		c.Screen.DrawScrollBadge(right, bodyY, clamped, shown, len(lines), pal, pal.Surface)
	}

	footerY := box.Y + box.H - 2
	dotsH := dotsHeight(len(dots) > 0, dotFocused)
	if dotsY := footerY - dotsH; len(dots) > 0 && dotsY >= bodyY+bodyH {
		c.Screen.DrawHLine(box.X+2, dotsY, max(0, box.W-3), pal.Border, pal.Surface)
		c.Screen.DrawTruncated(x, dotsY+1, iw, "LINKED DOTS", pal.Blue, pal.Surface, vt.AttrBold)
		dotOpts.RowBG = pal.Surface
		render.DrawDotStrip(c.Screen, x, dotsY+2, iw, dots, pal, dotOpts)
		if dotFocused && dotsY+3 < footerY {
			render.DrawDotDetail(c.Screen, x, dotsY+3, iw, dot, pal, pal.Surface)
		}
	}

	c.Screen.DrawTruncated(x, footerY, iw, FooterHints(s, row.Record.ID != "", len(dots) > 0), pal.Muted, pal.Surface, 0)
	return clamped, maxScroll
}

// FooterHints formats live key hints for the Expanded Card footer via keymap lookups.
func FooterHints(s page.Snapshot, hasRec, hasDots bool) string {
	downK := page.MotionKey(s, "row", 1, "j")
	upK := page.MotionKey(s, "row", -1, "k")
	openK := page.CommandKey(s, "dashboard", "activate", 0, "enter")
	editK := page.ActionKey(s, "record.edit", "e")
	starK := page.ActionKey(s, "record.toggle_star", "*")
	dotK := page.ActionKey(s, "dot.next", ".")
	collapseK := page.CommandKey(s, "dashboard", "collapse_card", 0, "space")
	escK := page.OtherCommandKey(s, "dashboard", "collapse_card", 0, "esc")
	if escK == collapseK {
		escK = "esc"
	}
	parts := []string{page.Hint("scroll", downK, upK)}
	if hasRec {
		parts = append(parts, page.Hint("open", openK), page.Hint("edit", editK), page.Hint("star", starK))
	}
	if hasDots {
		parts = append(parts, page.Hint("dots", dotK))
	}
	parts = append(parts, page.Hint("collapse", collapseK, escK))
	return page.JoinHints(parts...)
}
