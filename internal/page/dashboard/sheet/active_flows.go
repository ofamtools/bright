package sheet

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	defaultActiveFlowsMax = 4 // fallback when ActiveFlowsMax is unset; Page.settle reads ui.dashboard_active_pipelines_max
	activeFlowBarCols     = 8
)

// ShownActiveFlows returns the capped slice of active flows to render and any overflow count.
// Returns nil, 0 when the strip is disabled or nothing is active (auto-collapsing to 0 rows).
func (v View) ShownActiveFlows() ([]board.ActiveFlow, int) {
	if v.Board == nil || !v.ShowActiveFlows || len(v.Board.ActiveFlows) == 0 {
		return nil, 0
	}
	limit := v.ActiveFlowsMax
	if limit <= 0 {
		limit = defaultActiveFlowsMax
	}
	all := v.Board.ActiveFlows
	if len(all) <= limit {
		return all, 0
	}
	return all[:limit], len(all) - limit
}

// ActiveFlowAt returns the i-th visible active flow in the strip.
func (v View) ActiveFlowAt(i int) (board.ActiveFlow, bool) {
	shown, _ := v.ShownActiveFlows()
	if i < 0 || i >= len(shown) {
		return board.ActiveFlow{}, false
	}
	return shown[i], true
}

// HasUpdateButton reports whether the pinned Update button badge should be shown at the top of
// the Active Releases & Pipelines strip.
func (v View) HasUpdateButton() bool {
	return v.ShowUpdateBadge && v.Update.Available
}

// updateDetailLine is one rendered line inside the inline expanded Update details card.
type updateDetailLine struct {
	version string
	title   string
	text    string
	bullet  bool
	footer  bool
}

func (v View) updateDetailLines() []updateDetailLine {
	if !v.HasUpdateButton() || !v.UpdateExpanded {
		return nil
	}
	u := v.Update
	var lines []updateDetailLine
	if len(u.Releases) > 0 {
		for _, rel := range u.Releases {
			if len(rel.Changes) == 0 {
				lines = append(lines, updateDetailLine{version: rel.Version, text: "Release details pending"})
				continue
			}
			for i, ch := range rel.Changes {
				title := strings.TrimSpace(domain.FirstLine(ch.Title))
				text := strings.TrimSpace(domain.FirstLine(ch.Text))
				if i == 0 {
					lines = append(lines, updateDetailLine{version: rel.Version, title: title})
				} else {
					lines = append(lines, updateDetailLine{title: title, bullet: true})
				}
				if text != "" && text != title {
					lines = append(lines, updateDetailLine{text: text})
				}
			}
		}
	} else if len(u.Versions) > 0 {
		for i, ver := range u.Versions {
			desc := ""
			if i == 0 {
				desc = cmp.Or(u.Summary, u.Later)
			}
			lines = append(lines, updateDetailLine{version: ver, text: desc})
		}
	} else {
		lines = append(lines, updateDetailLine{text: cmp.Or(u.Summary, u.Later, "Newer build installed")})
	}
	lines = append(lines, updateDetailLine{footer: true})
	return lines
}

// updateStripRows is the number of rows consumed by the Update row and, when expanded,
// its inline per-release details card (plus a 1-line separator when active flows follow).
func (v View) updateStripRows(hasFlows bool) int {
	if !v.HasUpdateButton() {
		return 0
	}
	if !v.UpdateExpanded {
		return 1
	}
	n := 1 + len(v.updateDetailLines())
	if hasFlows {
		n++
	}
	return n
}

// activeFlowsRows is the height of the full-width active releases & pipelines strip,
// or 0 when nothing is active and no update button is shown.
func (v View) activeFlowsRows() int {
	shown, _ := v.ShownActiveFlows()
	rows := len(shown) + v.updateStripRows(len(shown) > 0)
	if rows == 0 {
		return 0
	}
	return rows + 3 // top border + header + rows + bottom border
}

// topStripRows is where the 2-column card grid begins below the scoreboard, active flows strip,
// and centered omni-composer.
func (v View) topStripRows() int {
	return v.gaugeRows() + v.activeFlowsRows() + 1 + v.composerRows()
}

func (d painter) drawActiveFlows(v View) {
	hasUpdate := v.HasUpdateButton()
	shown, overflow := v.ShownActiveFlows()
	updRows := v.updateStripRows(len(shown) > 0)
	bodyRows := len(shown) + updRows
	if bodyRows == 0 {
		return
	}
	y := v.gaugeRows()
	h := bodyRows + 3
	if y+h <= v.Scroll || y >= v.Scroll+d.view.H {
		return
	}

	d.bg = d.pal.Surface
	border := d.pal.Border
	if (v.OnUpdate || v.OnActiveFlows) && d.live {
		border = d.pal.Focus
	}
	r := render.Rect{X: d.view.X, Y: y, W: d.view.W, H: h}
	d.box(r, border, "", "", 0)

	left, right := r.X+2, r.X+r.W-2
	var subParts []string
	if hasUpdate {
		subParts = append(subParts, "update ready")
	}
	if len(shown) > 0 {
		running := 0
		for _, f := range v.Board.ActiveFlows {
			if f.Status == "running" {
				running++
			}
		}
		if running > 0 {
			flowSub := fmt.Sprintf("%d running", running)
			if rest := len(v.Board.ActiveFlows) - running; rest > 0 {
				flowSub += fmt.Sprintf(" · %d queued", rest)
			}
			subParts = append(subParts, flowSub)
		} else {
			subParts = append(subParts, fmt.Sprintf("%d active", len(v.Board.ActiveFlows)))
		}
	}
	subtitle := strings.Join(subParts, " · ")

	hdrRight := right
	if overflow > 0 {
		pill := board.Pill{Text: fmt.Sprintf("+%d more", overflow), Tone: "gold"}
		pw := textWidth(pill.Text) + 2
		if hdrRight-pw > left+12 {
			d.pill(hdrRight-pw, y+1, hdrRight, pill)
			hdrRight -= pw + 1
		}
	}
	end := d.text(left, y+1, hdrRight-left, "ACTIVE RELEASES & PIPELINES", d.color("amber"), vt.AttrBold)
	if subtitle != "" && hdrRight-(end+2) > 0 {
		d.text(end+2, y+1, hdrRight-end-2, subtitle, d.pal.Muted, 0)
	}

	rowOffset := 0
	if hasUpdate {
		d.drawUpdateRow(v.Update, v.UpdateExpanded, v.OnUpdate && d.live, r.X+1, y+2, r.W-2)
		if v.UpdateExpanded {
			d.drawUpdateDetails(v, v.OnUpdate && d.live, len(shown) > 0, r.X+1, y+3, r.W-2)
		}
		rowOffset = updRows
	}

	if len(shown) > 0 {
		focusedIdx := min(v.ActiveFlowIdx, len(shown)-1)
		for i, flow := range shown {
			d.drawActiveFlowRow(flow, i, v.OnActiveFlows && d.live && i == focusedIdx, r.X+1, y+2+rowOffset+i, r.W-2)
		}
	}
}

func (d painter) drawUpdateRow(u page.PendingUpdate, expanded, focused bool, rx, y, rw int) {
	if rw <= 2 {
		return
	}
	rp := d
	if focused {
		rp.bg = d.pal.FocusBg
	}
	toggleZone := render.HitZone{Kind: ZoneUpdateToggle, ID: "toggle"}
	upgradeZone := render.HitZone{Kind: ZoneUpdateButton, ID: "upgrade"}
	rp.link(rx, y, rw, strings.Repeat(" ", rw), d.pal.Text, 0, toggleZone)
	if focused {
		rp.text(rx, y, 1, "▌", d.pal.Focus, vt.AttrBold)
	}

	x, right := rx+1, rx+rw-1
	chev, chevFG := "▶", d.color("cyan")
	if expanded {
		chev, chevFG = "▼", d.color("emerald")
	}
	if x+2 <= right {
		rp.link(x, y, 2, chev+" ", chevFG, vt.AttrBold, toggleZone)
		x += 2
	}

	btnFG, btnBG := d.pal.Bg, d.color("emerald")
	if focused {
		btnBG = d.pal.Focus
	}
	if at, ok := rp.at(y); ok {
		if end := rp.scr.DrawBadgeHitZone(x, at, right, "⬆ Update", btnFG, btnBG, true, "page", ZoneUpdateButton, "upgrade", 0); end > x {
			x = end + 2
		}
	}

	// Right-aligned live keycap hint for app.upgrade (looked up dynamically from keymap).
	if d.keyHints() {
		if key := page.CompactKey(page.KeyFor(d.snap, "app.upgrade")); key != "" {
			kw := textWidth(key) + 2
			if right-kw > x+6 {
				rp.keycap(right-kw, y, right, key, true, &upgradeZone)
				right -= kw + 1
			}
		}
	}

	// Right-aligned scope badge (client / daemon / client + daemon) when room allows.
	var scope board.Pill
	switch {
	case u.ClientOutdated && u.DaemonOutdated:
		scope = board.Pill{Text: "client + daemon", Tone: "amber"}
	case u.DaemonOutdated:
		scope = board.Pill{Text: "daemon", Tone: "amber"}
	case u.ClientOutdated:
		scope = board.Pill{Text: "client", Tone: "cyan"}
	}
	if scope.Text != "" {
		sw := textWidth(scope.Text) + 2
		if right-sw-1 > x+22 {
			rp.pill(right-sw, y, right, scope)
			right -= sw + 1
		}
	}

	// Version transition (e.g. v0.3.428 → v0.3.430).
	from := u.RunningVersion
	if !u.ClientOutdated && u.DaemonOutdated {
		from = u.DaemonVersion
	}
	trans := ""
	switch {
	case from != "" && u.InstalledVersion != "" && from != u.InstalledVersion:
		trans = from + " → " + u.InstalledVersion
	case u.InstalledVersion != "":
		trans = u.InstalledVersion + " (new build)"
	}
	if trans != "" && x < right {
		if end := rp.text(x, y, right-x, trans, d.pal.Text, vt.AttrBold); end > x {
			x = end + 2
		}
	}

	// Pending release version pills showing which versions will be pulled in.
	if len(u.Versions) > 0 && x < right {
		if len(u.Versions) <= 4 {
			for _, ver := range u.Versions {
				pw := textWidth(ver) + 2
				if x+pw > right {
					break
				}
				x = rp.pill(x, y, right, board.Pill{Text: ver, Tone: "sky"})
			}
		} else {
			rng := fmt.Sprintf("%s..%s (%d)", u.Versions[0], u.Versions[len(u.Versions)-1], len(u.Versions))
			if x+textWidth(rng)+2 <= right {
				x = rp.pill(x, y, right, board.Pill{Text: rng, Tone: "sky"})
			}
		}
	}

	// Change count, fallback summary, or deferred daemon notice.
	detail := ""
	switch {
	case u.Changes == 1:
		detail = "· 1 change"
	case u.Changes > 1:
		detail = fmt.Sprintf("· %d changes", u.Changes)
	case len(u.Versions) == 0 && u.Summary != "":
		detail = u.Summary
	case u.Later != "":
		detail = "· " + u.Later
	}
	if detail != "" && x < right {
		rp.text(x, y, right-x, detail, d.pal.TextDim, 0)
	}
}

func (d painter) drawUpdateDetails(v View, focused, hasFlows bool, rx, y, rw int) {
	if rw <= 4 {
		return
	}
	lines := v.updateDetailLines()
	if len(lines) == 0 {
		return
	}
	verColW := 0
	for _, ln := range lines {
		if ln.version != "" {
			verColW = max(verColW, textWidth(ln.version)+3)
		}
	}
	toggleZone := render.HitZone{Kind: ZoneUpdateToggle, ID: "toggle"}
	barCol := d.color("emerald")
	if focused {
		barCol = d.pal.Focus
	}
	right := rx + rw - 1
	curY := y
	for _, ln := range lines {
		d.link(rx, curY, rw, strings.Repeat(" ", rw), d.pal.Text, 0, toggleZone)
		if ln.footer {
			x := d.text(rx+2, curY, 3, "╰─ ", barCol, 0)
			x = d.link(x, curY, right-x, "Collapse", d.color("cyan"), 0, toggleZone)
			if d.keyHints() {
				hint := page.FormatKeyHint(d.snap, " · ",
					page.KeyHint{Action: "app.upgrade", Label: "upgrade", Compact: true},
					page.KeyHint{Action: "ui.dashboard.toggle_inspector", Mode: Mode, Label: "inspector", Compact: true},
				)
				if hint != "" && x+3 < right {
					d.text(x, curY, right-x, " · "+hint, d.pal.Muted, 0)
				}
			}
			curY++
			continue
		}
		d.text(rx+2, curY, 2, "│ ", barCol, 0)
		colX := rx + 4
		titleX := colX
		if verColW > 0 && colX+verColW+8 < right {
			titleX = colX + verColW
		}
		switch {
		case ln.version != "":
			end := d.pill(colX, curY, right, board.Pill{Text: ln.version, Tone: "sky"})
			tx := max(titleX, end)
			if ln.title != "" && tx < right {
				d.text(tx, curY, right-tx, ln.title, d.pal.Text, vt.AttrBold)
			} else if ln.text != "" && tx < right {
				d.text(tx, curY, right-tx, ln.text, d.pal.TextDim, 0)
			}
		case ln.title != "":
			label := ln.title
			if ln.bullet {
				label = "• " + label
			}
			if titleX < right {
				d.text(titleX, curY, right-titleX, label, d.pal.Text, vt.AttrBold)
			}
		case ln.text != "":
			if titleX < right {
				d.text(titleX, curY, right-titleX, ln.text, d.pal.TextDim, 0)
			}
		}
		curY++
	}
	if hasFlows && rw > 2 {
		d.text(rx+1, curY, rw-2, strings.Repeat("─", rw-2), d.pal.Border, 0)
	}
}

func (d painter) drawActiveFlowRow(flow board.ActiveFlow, idx int, focused bool, rx, y, rw int) {
	if rw <= 2 {
		return
	}
	rp := d
	if focused {
		rp.bg = d.pal.FocusBg
	}
	zone := render.HitZone{Kind: ZoneActiveFlow, ID: flow.Record.ID, Index: idx}
	rp.link(rx, y, rw, strings.Repeat(" ", rw), d.pal.Text, 0, zone)
	if focused {
		rp.text(rx, y, 1, "▌", d.pal.Focus, vt.AttrBold)
	}
	if at, ok := rp.at(y); ok && flow.Record.ID != "" {
		rp.scr.MarkRecord(flow.Record, render.Rect{X: rx, Y: at, W: rw, H: 1})
	}

	x, right := rx+1, rx+rw-1
	glyph, tone, glyphAttr := activeFlowGlyph(flow, d.pal)
	rp.text(x, y, 2, glyph, tone, glyphAttr)
	x += 2

	if right-x > 26 {
		badge := board.Pill{Text: "PIPELINE", Tone: "amber"}
		if flow.Kind == "release" {
			badge = board.Pill{Text: "RELEASE", Tone: "sky"}
		}
		x = rp.pill(x, y, right, badge)
	}

	// Right-aligned expand affordance when focused.
	if focused && d.expandable && right-x > 14 {
		rp.link(right-2, y, 2, "▶ ", tone, vt.AttrBold, render.HitZone{Kind: ZoneExpand, ID: "active_flow", Index: idx})
		right -= 2
	}

	// Right-aligned elapsed age.
	if age := flowAge(flow.Elapsed, d.now); age != "" && right-x > textWidth(age)+10 {
		aw := textWidth(age)
		rp.text(right-aw, y, aw, age, d.pal.Muted, 0)
		right -= aw + 2
	}

	// Right-aligned step progress bar + done/total.
	if flow.Total > 0 {
		count := fmt.Sprintf("%d/%d", flow.Done, flow.Total)
		cw := textWidth(count)
		share := min(100, max(0, flow.Done*100/flow.Total))
		if right-x >= activeFlowBarCols+1+cw+18 {
			rp.text(right-cw, y, cw, count, d.pal.TextDim, 0)
			barX := right - cw - 1 - activeFlowBarCols
			rp.bar(barX, y, activeFlowBarCols, share, tone)
			right = barX - 2
		} else if right-x >= cw+12 {
			rp.text(right-cw, y, cw, count, d.pal.TextDim, 0)
			right -= cw + 2
		}
	}

	// Middle content: bold title, optional branch pill, and current step.
	avail := right - x
	if avail <= 0 {
		return
	}
	title := domain.FirstLine(flow.Title)
	stepText := ""
	if s := strings.TrimSpace(domain.FirstLine(flow.Step)); s != "" {
		stepText = "▸ " + s
	}
	branchText := strings.TrimSpace(flow.Branch)
	branchNeed := 0
	if branchText != "" {
		branchNeed = textWidth(branchText) + 3 // pill padding + trailing space
	}

	titleW := textWidth(title)
	stepW := textWidth(stepText)
	if stepText != "" && titleW+stepW+2 > avail {
		// Give title up to ~48% of available space so the live step remains readable.
		titleCap := max(12, min(titleW, avail*48/100))
		if avail-titleCap < 10 {
			titleCap = avail
		}
		titleW = titleCap
	} else {
		titleW = min(titleW, avail)
	}
	x = rp.text(x, y, titleW, title, d.pal.Text, vt.AttrBold)
	x++

	if branchText != "" && x < right {
		rem := right - x
		minAfterBranch := 0
		if stepText != "" {
			minAfterBranch = 14
		}
		if rem >= branchNeed+minAfterBranch {
			x = rp.pill(x, y, right, board.Pill{Text: branchText, Tone: "violet"})
		}
	}

	if stepText != "" && x < right {
		rp.text(x, y, right-x, stepText, d.pal.TextDim, 0)
	}
}

func activeFlowGlyph(flow board.ActiveFlow, pal render.Palette) (string, vt.Color, vt.Attr) {
	switch flow.Status {
	case "running":
		return "●", pal.SemanticColor(cmp.Or(flow.Tone, "cyan")), vt.AttrBold
	case "waiting", "paused":
		return "◐", pal.SemanticColor("amber"), vt.AttrBold
	default:
		return "○", pal.Muted, 0
	}
}

func flowAge(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	d := now.Sub(at)
	if d < 0 {
		return "0s"
	}
	if d < time.Minute {
		return strconv.Itoa(int(d/time.Second)) + "s"
	}
	return domain.Since(at, now)
}
