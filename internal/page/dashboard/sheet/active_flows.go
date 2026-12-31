package sheet

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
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

// activeFlowsRows is the height of the full-width active releases & pipelines strip,
// or 0 when nothing is active or the strip is disabled.
func (v View) activeFlowsRows() int {
	shown, _ := v.ShownActiveFlows()
	if len(shown) == 0 {
		return 0
	}
	return len(shown) + 3 // top border + header + rows + bottom border
}

// topStripRows is where the 2-column card grid begins below the scoreboard and active flows strip.
func (v View) topStripRows() int {
	return v.gaugeRows() + v.activeFlowsRows() + 1
}

func (d painter) drawActiveFlows(v View) {
	shown, overflow := v.ShownActiveFlows()
	if len(shown) == 0 {
		return
	}
	y := v.gaugeRows()
	h := len(shown) + 3
	if y+h <= v.Scroll || y >= v.Scroll+d.view.H {
		return
	}

	d.bg = d.pal.Surface
	border := d.pal.Border
	if v.OnActiveFlows && d.live {
		border = d.pal.Focus
	}
	r := render.Rect{X: d.view.X, Y: y, W: d.view.W, H: h}
	d.box(r, border, "", "", 0)

	left, right := r.X+2, r.X+r.W-2
	running := 0
	for _, f := range v.Board.ActiveFlows {
		if f.Status == "running" {
			running++
		}
	}
	subtitle := fmt.Sprintf("%d active", len(v.Board.ActiveFlows))
	if running > 0 {
		subtitle = fmt.Sprintf("%d running", running)
		if rest := len(v.Board.ActiveFlows) - running; rest > 0 {
			subtitle += fmt.Sprintf(" · %d queued", rest)
		}
	}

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
	if hdrRight-(end+2) > 0 {
		d.text(end+2, y+1, hdrRight-end-2, subtitle, d.pal.Muted, 0)
	}

	focusedIdx := min(v.ActiveFlowIdx, len(shown)-1)
	for i, flow := range shown {
		d.drawActiveFlowRow(flow, i, v.OnActiveFlows && d.live && i == focusedIdx, r.X+1, y+2+i, r.W-2)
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
