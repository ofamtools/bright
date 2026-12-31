package keyboxes

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Render paints the responsive bordered card grid of interactive keycap pills into area,
// registering HitZones for every visible card ("keybox_card") and pill ("keybox_pill").
func Render(sc *render.Screen, area render.Rect, pal render.Palette, lay GridLayout, focusIdx, scrollY int, live bool, filter Filter, query string) {
	if sc == nil || area.W < 8 || area.H < 3 {
		return
	}
	if len(lay.Cards) == 0 {
		renderEmpty(sc, area, pal, filter, query)
		return
	}
	scrollY = lay.ClampScroll(scrollY, area.H)
	focusCard, focusFlat := -1, -1
	if pp, ok := lay.FocusedPill(focusIdx); ok {
		focusCard, focusFlat = pp.Pill.CardIdx, pp.Pill.FlatIdx
	}

	areaBot := area.Y + area.H
	for _, pc := range lay.Cards {
		topY := area.Y + pc.Rect.Y - scrollY
		botY := topY + pc.Rect.H - 1
		if botY < area.Y || topY >= areaBot {
			continue
		}
		cardRect := render.Rect{X: area.X + pc.Rect.X, Y: topY, W: pc.Rect.W, H: pc.Rect.H}
		borderFG := pal.Border
		if live && pc.CardIdx == focusCard {
			borderFG = pal.Cyan
		}
		sc.DrawCardBoxHitClipped(cardRect, area, borderFG, pal.Surface, "page", "keybox_card", pc.Card.ID, pc.CardIdx)

		if headY := topY + 1; headY >= area.Y && headY < areaBot && headY < botY {
			drawCardHeader(sc, cardRect.X+2, headY, cardRect.W-4, pc.Card, pal)
		}
		if len(pc.Pills) == 0 {
			if emptyY := topY + 3; emptyY >= area.Y && emptyY < areaBot && emptyY < botY {
				msg := "no open a–z"
				if pc.Card.UsedCount > 0 {
					msg = fmt.Sprintf("0 open a–z · %d used", pc.Card.UsedCount)
				}
				sc.DrawTruncated(cardRect.X+2, emptyY, max(0, cardRect.W-4), msg, pal.Muted, pal.Surface, vt.AttrItalic)
			}
			continue
		}
		cardRight := cardRect.X + cardRect.W - 2
		for _, pp := range pc.Pills {
			py := area.Y + pp.Rect.Y - scrollY
			if py < area.Y || py >= areaBot || py <= topY || py >= botY {
				continue
			}
			fg, bg, bold := pillColors(pp.Pill, live && pp.Pill.FlatIdx == focusFlat, pal)
			sc.DrawBadgeHitZone(area.X+pp.Rect.X, py, cardRight, pillBadgeLabel(pp.Pill), fg, bg, bold, "page", "keybox_pill", pp.Pill.Key, pp.Pill.FlatIdx)
		}
	}
}

func drawCardHeader(sc *render.Screen, x, y, w int, card Card, pal render.Palette) {
	if w <= 0 {
		return
	}
	right := card.RightText
	if card.Prefix != "" {
		need := 7 + render.StringWidth(card.Prefix) + 2
		if need+1+render.StringWidth(right) > w {
			right = fmt.Sprintf("%d·%d free", card.UsedCount, card.FreeLowerCount)
		}
		if need+1+render.StringWidth(right) > w {
			right = fmt.Sprintf("%d/%d", card.UsedCount, card.FreeLowerCount)
		}
	}
	rightW, leftMax := render.StringWidth(right), w
	if rightW > 0 && w > rightW+2 {
		sc.DrawTruncated(x+w-rightW, y, rightW, right, pal.Muted, pal.Surface, 0)
		leftMax = w - rightW - 1
	}
	if card.Prefix != "" {
		cx := sc.DrawTruncated(x, y, leftMax, "Prefix", pal.Text, pal.Surface, vt.AttrBold)
		if cx+1 < x+leftMax {
			cx = sc.DrawBadge(cx+1, y, x+leftMax, card.Prefix, pal.Amber, pal.Bg, true)
		}
		if card.ModTag != "" && cx+1 < x+leftMax {
			sc.DrawBadge(cx+1, y, x+leftMax, card.ModTag, pal.Bg, pal.Amber, true)
		}
		return
	}
	cx := sc.DrawTruncated(x, y, leftMax, card.Title, pal.Text, pal.Surface, vt.AttrBold)
	if card.ModTag != "" && cx+1 < x+leftMax {
		sc.DrawBadge(cx+1, y, x+leftMax, card.ModTag, pal.Bg, pal.Amber, true)
	}
}

type legendItem struct {
	label, short string
	status       PillStatus
	filter       Filter
	filterID     string
}

var legendItems = []legendItem{
	{label: "Open", short: "Open", status: PillOpen, filter: FilterOpen, filterID: "open"},
	{label: "Minor-only", short: "Minor", status: PillMinorOnly, filter: FilterMinorOnly, filterID: "minor"},
	{label: "Used", short: "Used", status: PillUsed, filter: FilterUsed, filterID: "used"},
	{label: "Warn", short: "Warn", status: PillWarn, filter: FilterClashes, filterID: "clashes"},
	{label: "Clash", short: "Clash", status: PillClash, filter: FilterClashes, filterID: "clashes"},
}

// DrawLegend paints the clickable Color Code Legend matching pillColors 1:1 across themes.
func DrawLegend(sc *render.Screen, r render.Rect, pal render.Palette, active Filter) {
	if sc == nil || r.W < 8 || r.H < 1 {
		return
	}
	x, y, maxX := r.X, r.Y, r.X+r.W

	fullW, compactW := 8, 8
	for _, it := range legendItems {
		extra := 3
		if active == it.filter {
			extra += 2
		}
		fullW += render.StringWidth(it.label) + extra
		compactW += render.StringWidth(it.short) + extra
	}
	compact := r.W < fullW-1
	if r.W >= compactW-1 {
		x = sc.DrawTruncated(x, y, maxX-x, "Legend:", pal.Muted, pal.Bg, 0) + 1
	}

	for _, it := range legendItems {
		lbl := it.label
		if compact {
			lbl = it.short
		}
		isActive := active == it.filter
		if isActive {
			lbl = "● " + lbl
		}
		if x+render.StringWidth(lbl)+2 > maxX {
			break
		}
		fg, bg, bold := pillColors(Pill{Status: it.status}, false, pal)
		if isActive {
			bold = true
		}
		x = sc.DrawBadgeHitZone(x, y, maxX, lbl, fg, bg, bold, "page", "sandbox_filter", it.filterID, int(it.filter)) + 1
	}

	if rem := maxX - x; rem >= 18 {
		sc.DrawTruncated(x+1, y, rem-1, "click to filter", pal.Muted, pal.Bg, 0)
	}
}

func pillColors(pl Pill, focused bool, pal render.Palette) (fg, bg vt.Color, bold bool) {
	if focused {
		return pal.Bg, pal.Focus, true
	}
	switch pl.Status {
	case PillClash:
		return pal.Rose, pal.Bg, true
	case PillWarn:
		return pal.Amber, pal.Bg, true
	case PillMinorOnly:
		return pal.Violet, pal.Bg, !pl.Upper
	case PillUsed:
		// Visually dimmed to show the slot is taken, while staying 100% clickable & inspectable.
		if pl.TermReserved != nil {
			return pal.Amber, pal.Surface, false
		}
		return pal.Muted, pal.Surface, false
	default:
		return pal.Cyan, pal.Bg, !pl.Upper
	}
}

func renderEmpty(sc *render.Screen, area render.Rect, pal render.Palette, filter Filter, query string) {
	box := render.Rect{X: area.X, Y: area.Y, W: area.W, H: min(5, area.H)}
	sc.DrawBox(box, pal.Border, pal.Surface, true)
	msg, fg := "No matching key boxes.", pal.Muted
	if q := strings.TrimSpace(query); q != "" {
		msg = fmt.Sprintf("No key boxes or pills match /%s · press esc to clear search", q)
	} else if filter == FilterClashes {
		msg, fg = "✓ Zero binding clashes or prefix occlusions detected.", pal.Emerald
	}
	if box.H >= 3 {
		sc.DrawTruncated(box.X+2, box.Y+1, max(0, box.W-4), msg, fg, pal.Surface, vt.AttrBold)
	}
}
