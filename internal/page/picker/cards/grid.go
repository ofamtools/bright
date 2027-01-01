package cards

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	osearch "ofam.dev/o-tui/searchbox"
)

// CardHeight is the fixed terminal height of each bordered card in the 2D grid.
const CardHeight = 4

// Height is the height of each card of items: one line more when any is about a pane that has
// the line of subagents.
func Height(items []Entry, s page.Snapshot) int {
	for _, it := range items {
		if it.Pane != "" && dotstrip.SubagentRows(page.PaneRef(it.Pane), s) > 0 {
			return CardHeight + 1
		}
	}
	return CardHeight
}

// Cols returns the responsive column count for inner grid width iw.
func Cols(iw int) int {
	switch {
	case iw >= 94:
		return 3
	case iw >= 54:
		return 2
	default:
		return 1
	}
}

// Heights computes barH, facetH, previewH, and bodyH for card grid mode.
func Heights(boxW, boxH, titleH, noticeH int, facets []Facet) (barH, facetH, previewH, bodyH int) {
	iw := max(1, boxW-4)
	barH = 1
	if (boxH <= 0 || boxH >= 15) && (boxW <= 0 || iw >= 24) {
		barH = 3
	}
	facetH = FacetRows(iw, facets)
	if boxH <= 0 || boxH >= 15 {
		previewH = PreviewHeight
	}
	if boxH <= 0 {
		return barH, facetH, previewH, CardHeight * 2
	}
	rem := boxH - 3 - titleH - noticeH - barH - facetH - previewH
	if rem < CardHeight && previewH > 0 {
		previewH = 0
		rem = boxH - 3 - titleH - noticeH - barH - facetH
	}
	if rem < CardHeight && barH > 1 {
		barH = 1
		rem = boxH - 3 - titleH - noticeH - barH - facetH
	}
	return barH, facetH, previewH, max(CardHeight, rem)
}

// SettleTop clamps topRow so cur remains visible within visRows of cols-wide rows.
func SettleTop(cur, topRow, n, cols, visRows int) int {
	if n <= 0 {
		return 0
	}
	cols, visRows = max(1, cols), max(1, visRows)
	totalRows, curRow := (n+cols-1)/cols, cur/cols
	if curRow < topRow {
		topRow = curRow
	} else if curRow >= topRow+visRows {
		topRow = curRow - visRows + 1
	}
	return max(0, min(topRow, max(0, totalRows-visRows)))
}

// Placeholder builds a schema-aware search prompt (e.g. "Search model profiles…").
func Placeholder(s page.Snapshot, targetKind string) string {
	if sc, ok := SchemaFor(s, targetKind); ok && strings.TrimSpace(sc.Plural) != "" {
		return "Search " + strings.ToLower(strings.TrimSpace(sc.Plural)) + "…"
	}
	if kind := strings.TrimSpace(targetKind); kind != "" {
		word := strings.ReplaceAll(kind, "_", " ")
		if !strings.HasSuffix(word, "s") {
			word += "s"
		}
		return "Search " + word + "…"
	}
	return "Search records…"
}

// SearchOpts configures the centered Google-style search bar on the Ref Picker.
type SearchOpts struct {
	Query, TargetKind, ModePill, ModeTone, ActionPill, ActionKind, ActionID string
	Caret, Matched                                                          int
	Focused                                                                 bool
}

// DrawSearch paints the shared o-tui centered search bar with optional [+ New] pill.
func DrawSearch(sc *render.Screen, r render.Rect, pal render.Palette, s page.Snapshot, opts SearchOpts) osearch.CenteredLayout {
	cntLbl, cntTone := strconv.Itoa(opts.Matched), ""
	if strings.TrimSpace(opts.Query) != "" {
		if opts.Matched == 1 {
			cntLbl = "1 match"
		} else {
			cntLbl = fmt.Sprintf("%d matches", opts.Matched)
		}
		if opts.Matched == 0 {
			cntTone = "rose"
		}
	}
	widthPct := 60
	if opts.ActionPill != "" && opts.ModePill != "" && r.W >= 64 && r.W < 108 {
		widthPct = 50
	} else if opts.ActionPill != "" && r.W >= 54 && r.W < 90 {
		widthPct = 54
	}
	return osearch.DrawCentered(sc.Core(), pal, r, osearch.CenteredOpts{
		Query: opts.Query, Caret: opts.Caret, HasCaret: true,
		Placeholder: Placeholder(s, opts.TargetKind), MatchBadge: cntLbl, MatchTone: cntTone,
		ModePill: opts.ModePill, ModeTone: opts.ModeTone,
		ActionPill: opts.ActionPill, ActionTone: "emerald", ActionHitKind: opts.ActionKind, ActionHitID: opts.ActionID,
		Focused: opts.Focused, Scope: "modal",
		SearchHitKind: "search", SearchHitID: "focus", ClearHitKind: "search_clear", ClearHitID: "clear",
		ModeHitKind: "filter_mode", ModeHitID: "cycle", WidthPct: widthPct,
	})
}

// CardMeta extracts the compact Line-2 metadata badge and secondary text for one card.
func CardMeta(s page.Snapshot, targetKind string, it Entry) (badge, badgeColor, secondary string) {
	if it.ID == "" {
		return "clear", "muted", cmp.Or(it.Detail, "Clear reference")
	}
	if sc, ok := SchemaFor(s, targetKind); ok {
		if rec, found := RecordFor(s, targetKind, it); found {
			var parts []string
			for _, col := range sc.Columns {
				if col == sc.EffectiveLabelProp() || col == "id" {
					continue
				}
				if val := strings.TrimSpace(s.Text(rec, col)); val != "" && val != it.Label {
					if parts = append(parts, val); len(parts) == 3 {
						break
					}
				}
			}
			if len(parts) > 0 {
				return parts[0], cmp.Or(it.Color, sc.Color, "cyan"), strings.Join(parts[1:], " · ")
			}
		}
	}
	b := strings.TrimSpace(it.Badge)
	if strings.EqualFold(b, targetKind) {
		b = ""
	}
	return b, cmp.Or(it.Color, "cyan"), strings.TrimSpace(it.Detail)
}

// DrawGrid paints a scrollable 2D multi-column grid of rounded bordered cards.
func DrawGrid(sc *render.Screen, r render.Rect, pal render.Palette, s page.Snapshot, targetKind string, items []Entry, cur, topRow, cols int, match domain.FilterMatcher, highlight bool, linkOf func(Entry) string) {
	high := Height(items, s)
	if len(items) == 0 || r.W < 10 || r.H < high {
		return
	}
	cols = max(1, cols)
	gapX := 1
	if cols == 1 {
		gapX = 0
	}
	cardW, visRows := max(10, (r.W-(cols-1)*gapX)/cols), max(1, r.H/high)
	totalRows := (len(items) + cols - 1) / cols
	startRow := max(0, min(topRow, max(0, totalRows-visRows)))
	for vr := 0; vr < visRows && startRow+vr < totalRows; vr++ {
		cy := r.Y + vr*high
		if cy+high > r.Y+r.H {
			break
		}
		for col := 0; col < cols; col++ {
			idx := (startRow+vr)*cols + col
			if idx >= len(items) {
				break
			}
			cx, cw := r.X+col*(cardW+gapX), cardW
			if col == cols-1 {
				cw = min(cardW+1, r.X+r.W-cx)
			}
			if cw >= 10 {
				drawOneCard(sc, render.Rect{X: cx, Y: cy, W: cw, H: high}, pal, s, targetKind, items[idx], idx, idx == cur, match, highlight, linkOf)
			}
		}
	}
	if startRow > 0 {
		lbl := fmt.Sprintf(" ↑ %d above ", startRow*cols)
		if w := runewidth.StringWidth(lbl); w < r.W {
			sc.DrawTruncated(r.X+r.W-w, r.Y, w, lbl, pal.Cyan, pal.Surface, vt.AttrBold)
		}
	}
	if endIdx := (startRow + visRows) * cols; endIdx < len(items) {
		lbl := fmt.Sprintf(" ↓ %d more ", len(items)-endIdx)
		if w := runewidth.StringWidth(lbl); w < r.W {
			sc.DrawTruncated(r.X+r.W-w, r.Y+r.H-1, w, lbl, pal.Cyan, pal.Surface, vt.AttrBold)
		}
	}
}

func drawOneCard(sc *render.Screen, box render.Rect, pal render.Palette, s page.Snapshot, targetKind string, it Entry, idx int, focused bool, match domain.FilterMatcher, highlight bool, linkOf func(Entry) string) {
	borderFG, fillBG := pal.Border, pal.Bg
	if focused {
		borderFG, fillBG = pal.Focus, pal.FocusBg
	} else if it.Dim {
		borderFG = pal.Muted
	}
	sc.DrawCardBoxHit(box, borderFG, fillBG, true, render.HitZone{Scope: "modal", Kind: "item", ID: it.ID, Index: idx})
	ix, iw := box.X+2, max(1, box.W-4)
	if iw < 4 {
		return
	}
	dot, dotFG, titleFG, titleAttr := "●", pal.SemanticColor(cmp.Or(it.Color, "cyan")), pal.Text, vt.AttrBold
	switch {
	case it.ID == "":
		dot, dotFG = "⊘", pal.Muted
		if !focused {
			titleFG, titleAttr = pal.TextDim, 0
		}
	case it.Dim && !focused:
		dot, dotFG, titleFG, titleAttr = "○", pal.Muted, pal.Muted, 0
	case focused:
		dotFG = pal.Focus
	}
	if it.Pane != "" && box.H > CardHeight {
		dotstrip.DrawSubagents(sc, ix+2, box.Y+2, iw-2, page.PaneRef(it.Pane), fillBG, pal, s)
	}
	below := box.H - CardHeight // of the line of subagents
	sc.DrawTruncated(ix, box.Y+1, 1, dot, dotFG, fillBG, vt.AttrBold)
	searchbox.DrawHighlighted(sc, ix+2, box.Y+1, max(1, iw-2), it.Label, titleFG, fillBG, titleAttr, match.Spans(it.Label), pal, highlight)

	badge, badgeCol, secondary := CardMeta(s, targetKind, it)
	mx, rem := ix+2, max(0, iw-2)
	if rem <= 0 {
		return
	}
	if badge != "" && it.ID != "" {
		bFG := pal.SemanticColor(badgeCol)
		if it.Dim && !focused {
			bFG = pal.Muted
		}
		bText := render.Truncate(badge, min(rem, 16))
		bw := runewidth.StringWidth(bText)
		sc.DrawTruncated(mx, box.Y+2+below, bw, bText, bFG, fillBG, vt.AttrBold)
		mx, rem = mx+bw, rem-bw
		if secondary != "" && rem > 3 {
			sc.DrawTruncated(mx, box.Y+2+below, 3, " · ", pal.Muted, fillBG, 0)
			mx, rem = mx+3, rem-3
		}
	}
	if secondary != "" && rem > 0 {
		secFG, secAttr, uri := pal.Muted, vt.Attr(0), ""
		if linkOf != nil {
			uri = linkOf(it)
		}
		if uri != "" {
			secFG, secAttr = pal.Sky, vt.AttrUnderline
		}
		if endX := searchbox.DrawHighlighted(sc, mx, box.Y+2+below, rem, secondary, secFG, fillBG, secAttr, match.LiteralSpans(secondary), pal, highlight); uri != "" && endX > mx {
			sc.SetLinkRange(mx, endX, box.Y+2+below, vt.Link{URI: uri})
		}
	}
}
