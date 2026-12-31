package picker

import (
	"cmp"
	_ "embed"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/notice"
	"ofam.dev/mabuchii/internal/page/picker/cards"
	"ofam.dev/mabuchii/internal/page/picker/crud"
	"ofam.dev/mabuchii/internal/page/picker/grouped"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRecord []byte

type sight struct {
	filtered                    []Item
	entries                     []cards.Entry
	rows                        []seenRow
	start, cur, maxRows         int
	titleLines                  []string
	barH, facetH, previewH      int
	previewLines                []string
	detailStart                 int
	previewLink, home           string
	maxBadgeW, maxLblW          int
	anyDetail, marked, cardGrid bool
	groupedMode                 bool
	groupEntries                []grouped.Entry
	groupLayout                 grouped.Layout
	groupTop, groupRendered     int
	match                       domain.FilterMatcher
	facets                      []cards.Facet
	activeFacet, cardCols       int
	cardTop, cardVisRows        int
	topNewPainted               bool
}

type seenRow struct {
	idx     int
	item    Item
	focused bool
	detailW int
}

func (p *Page) withHost() *Page {
	see := &sight{}
	p.host = declarative.New(declarative.Spec{
		View: viewRecord, Arrange: presenter.NewList, Scope: "modal",
		Painters: p.painters(see),
		Read:     func(s page.Snapshot) declarative.Reading { return p.read(see, s) },
		Do:       func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
	})
	return p
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.area = c.Area
	p.host.Draw(c, s)
}

func (p *Page) read(see *sight, s page.Snapshot) declarative.Reading {
	box := p.area
	if box.W == 0 && p.lastW > 0 {
		box = render.Rect{W: p.lastW, H: p.lastH}
	}
	iw := max(1, box.W-4)
	filtered := p.filtered(s)
	cardGrid := p.cardGridActive(s)
	groupedMode := !cardGrid && p.groupedActive(s, filtered)
	title := fmt.Sprintf("%s  (%d / %d)", p.title, len(filtered), len(p.items))
	titleLines := render.Wrap(title, max(iw-14, 16))
	if len(titleLines) > 2 {
		titleLines = titleLines[:2]
	}
	_, _, barH, facetH, previewH, bodyH := p.layoutHeights(s, box.W, box.H, len(filtered))
	maxRows := bodyH
	var facets []cards.Facet
	activeFacet, cardCols, cardTop, cardVisRows := 0, 1, 0, 1
	if cardGrid {
		facets, _ = cards.DeriveFacets(s, p.targetKind, toCardEntries(p.items))
		if p.facetIdx > 0 && p.facetIdx < len(facets) {
			activeFacet = p.facetIdx
		}
		cardCols, cardVisRows = cards.Cols(iw), max(1, bodyH/cards.CardHeight)
		cardTop = cards.SettleTop(p.rows.At(len(filtered)), p.cardTop, len(filtered), cardCols, cardVisRows)
	}
	view := p.rows
	view.Settle(len(filtered), maxRows)
	cur, start := view.At(len(filtered)), view.Top()

	var groupEntries []grouped.Entry
	var groupLayout grouped.Layout
	groupTop, groupRendered := 0, 0
	if groupedMode {
		groupEntries = toGroupEntries(filtered)
		groupLayout = grouped.Build(groupEntries, cur, grouped.Variant(s), render.Palette{})
		groupTop = grouped.SettleTop(groupLayout, p.groupTop, maxRows, p.scrolloff, page.ScrollsPastEnd(s))
		groupRendered = min(maxRows, max(0, groupLayout.TotalLines-groupTop))
	}

	maxBadgeW, maxLblW, anyDetail := 0, 0, false
	if !cardGrid && !groupedMode {
		for i := start; i < len(filtered) && i < start+maxRows; i++ {
			it := filtered[i]
			if it.Badge != "" {
				maxBadgeW = max(maxBadgeW, min(16, runewidth.StringWidth(it.Badge)))
			}
			maxLblW = max(maxLblW, runewidth.StringWidth(it.Label))
			if it.Detail != "" {
				anyDetail = true
			}
		}
	}
	badgeSpan := 0
	if maxBadgeW > 0 {
		badgeSpan = maxBadgeW + 1
	}
	home, _ := os.UserHomeDir()
	*see = sight{
		filtered:      filtered,
		entries:       toCardEntries(filtered),
		start:         start,
		cur:           cur,
		maxRows:       maxRows,
		titleLines:    titleLines,
		barH:          barH,
		facetH:        facetH,
		previewH:      previewH,
		maxBadgeW:     maxBadgeW,
		maxLblW:       maxLblW,
		anyDetail:     anyDetail,
		home:          home,
		match:         p.matcher(s),
		marked:        searchbox.Highlights(s),
		cardGrid:      cardGrid,
		groupedMode:   groupedMode,
		groupEntries:  groupEntries,
		groupLayout:   groupLayout,
		groupTop:      groupTop,
		groupRendered: groupRendered,
		facets:        facets,
		activeFacet:   activeFacet,
		cardCols:      cardCols,
		cardTop:       cardTop,
		cardVisRows:   cardVisRows,
	}
	if previewH > 0 && len(filtered) > 0 {
		it := filtered[cur]
		see.previewLink = detailLinkURI(it)
		if !cardGrid {
			plines := render.Wrap(it.Label, iw)
			see.detailStart = len(plines)
			if it.Detail != "" {
				plines = append(plines, render.Wrap(it.Detail, iw)...)
			}
			see.previewLines = plines
		}
	}
	lines := make([]declarative.Line, 0, maxRows)
	if cardGrid || groupedMode {
		for i := range filtered {
			lines = append(lines, declarative.Line{Key: strconv.Itoa(i)})
		}
	} else {
		for i := start; i < len(filtered) && i < start+maxRows; i++ {
			it := filtered[i]
			avail := max(10, iw-2-badgeSpan)
			detailW := 0
			if anyDetail && it.Detail != "" && avail > 24 {
				capLbl := max(16, (iw-badgeSpan-2)*45/100)
				lblW := min(max(16, maxLblW+2), capLbl)
				detailW = max(0, avail-lblW-1)
			}
			row := seenRow{idx: i, item: it, focused: i == cur, detailW: detailW}
			see.rows = append(see.rows, row)
			lines = append(lines, declarative.Line{
				Key: strconv.Itoa(i),
				Values: func() []value.Field {
					return rowValues(row, badgeSpan, maxBadgeW)
				},
			})
		}
	}
	return declarative.Reading{
		Lines:  lines,
		Values: func() []value.Field { return p.frameValues(see, s, iw) },
	}
}

func rowValues(row seenRow, badgeSpan, maxBadgeW int) []value.Field {
	it := row.item
	badge := ""
	if maxBadgeW > 0 && it.Badge != "" {
		badge = render.Truncate(it.Badge, maxBadgeW)
	}
	detailSpan := 0
	if row.detailW > 0 {
		detailSpan = row.detailW + 1
	}
	return []value.Field{
		declarative.Flag("here", row.focused),
		declarative.Flag("hasBadges", badgeSpan > 0),
		{Name: "badgeSpan", Value: value.IntOf(badgeSpan)},
		declarative.Toned("badge", badge, cmp.Or(it.Color, "dim")),
		declarative.Flag("badgeBold", !it.Dim || row.focused),
		declarative.Flag("hasDetail", row.detailW > 0),
		{Name: "detailSpan", Value: value.IntOf(detailSpan)},
	}
}

func (p *Page) frameValues(see *sight, s page.Snapshot, iw int) []value.Field {
	out := []value.Field{
		declarative.Text("title", strings.Join(see.titleLines, "\n")),
		{Name: "titleH", Value: value.IntOf(len(see.titleLines))},
		declarative.Text("notice", notice.Text(p.notice, p.noticeTone)),
		{Name: "noticeH", Value: value.IntOf(notice.Height(p.notice))},
		declarative.Flag("hasNotice", notice.Height(p.notice) > 0),
		declarative.Flag("noticeRose", p.noticeTone == notice.ToneRose),
		declarative.Flag("noticeCyan", p.noticeTone == notice.ToneCyan),
		declarative.Flag("noticeEmerald", p.noticeTone == notice.ToneEmerald),
		declarative.Flag("cardGrid", see.cardGrid),
		declarative.Flag("grouped", see.groupedMode),
		{Name: "barH", Value: value.IntOf(see.barH)},
		{Name: "facetH", Value: value.IntOf(see.facetH)},
		declarative.Flag("hasFacets", see.cardGrid && len(see.facets) >= 2),
		declarative.Text("footer", StartLabel(p.startMode, p.insert)+p.footer(s)),
	}
	if len(see.filtered) == 0 {
		if q, ok := p.missingCreateQuery(s); ok {
			lbl := createKindLabel(p.createKinds)
			prompt := fmt.Sprintf("Create %s %q?", strings.ReplaceAll(lbl, "_", " "), render.Truncate(q, 32))
			inlineNote := see.maxRows < 2 && iw-9-runewidth.StringWidth(prompt)-2 >= 18
			out = append(out,
				declarative.Flag("hasCreateMissing", true),
				declarative.Text("createQuery", q),
				declarative.Text("createPrompt", prompt),
				declarative.Flag("inlineEmptyNote", inlineNote),
				declarative.Flag("hasEmptyHint", see.maxRows >= 2),
				declarative.Text("emptyMsg", CreateEmptyHint("No matching items.", p.createKinds, p.buf.String())),
			)
		} else {
			msg := "No matching items."
			if len(p.createKinds) > 0 {
				msg = CreateEmptyHint(msg, p.createKinds, p.buf.String())
			}
			out = append(out, declarative.Text("emptyMsg", msg))
		}
	}
	if see.previewH > 0 {
		out = append(out, value.Field{Name: "previewH", Value: value.IntOf(see.previewH)})
		if !see.cardGrid && len(see.filtered) > 0 {
			it := see.filtered[see.cur]
			head := "SELECTED"
			if it.Badge != "" {
				head = it.Badge
			}
			lines := slicesClonePreview(see.previewLines, see.previewH-1, iw)
			out = append(out,
				declarative.Text("previewHead", " "+head+" "),
				declarative.Text("previewFirst", strings.Join(lines[:min(1, len(lines))], "")),
				declarative.Text("previewRest", strings.Join(lines[min(1, len(lines)):], "\n")),
			)
		}
	}
	return out
}

func slicesClonePreview(lines []string, avail, w int) []string {
	if avail <= 0 || len(lines) == 0 {
		return nil
	}
	out := make([]string, min(avail, len(lines)))
	copy(out, lines)
	if len(lines) > avail {
		more := fmt.Sprintf(" (+%d more lines)", len(lines)-avail)
		out[avail-1] = render.Truncate(out[avail-1], max(w-len(more), 4)) + more
	}
	return out
}

func addModalHit(sc *render.Screen, z render.HitZone) { sc.AddHit(z) }

func (p *Page) painters(see *sight) map[string]declarative.Painter {
	rowAt := func(at declarative.Place) (seenRow, bool) {
		if at.Line < 0 || at.Line >= len(see.rows) {
			return seenRow{}, false
		}
		return see.rows[at.Line], true
	}
	return map[string]declarative.Painter{
		"crud": func(at declarative.Place) {
			_, canEdit := p.crud.Target(p.createKinds, p.currentID(at.Snapshot))
			crud.Draw(at.Canvas.Screen, at.Rect, at.Canvas.Palette, p.crud.NewKind(p.createKinds), canEdit, p.insert, func(r render.Rect, zone string) {
				addModalHit(at.Canvas.Screen, render.HitZone{Rect: r, Scope: "modal", Kind: zone})
			})
		},
		"position": func(at declarative.Place) {
			pal := at.Canvas.Palette
			if see.cardGrid {
				totalRows := (len(see.filtered) + max(1, see.cardCols) - 1) / max(1, see.cardCols)
				at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y, see.cardTop, min(see.cardVisRows, max(0, totalRows-see.cardTop)), totalRows, pal, pal.Surface)
				return
			}
			if see.groupedMode {
				at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y, see.groupTop, see.groupRendered, see.groupLayout.TotalLines, pal, pal.Surface)
				return
			}
			at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y, see.start, len(see.rows), len(see.filtered), pal, pal.Surface)
		},
		"filter": func(at declarative.Place) {
			s := at.Snapshot
			unified := s == nil || s.Flag(domain.UnifiedFilterModesSetting, true)
			if see.cardGrid && at.Rect.H >= 3 && at.Rect.W >= 24 {
				var modePill, modeTone string
				if unified {
					matcher := domain.CompileFilterMode(p.filterMode(s), p.buf.String())
					modePill, modeTone = matcher.PillBadge(FilterModeKey(s, p.insert))
				}
				actionPill, actionKind, actionID := p.newButtonSpec()
				layout := cards.DrawSearch(at.Canvas.Screen, at.Rect, at.Canvas.Palette, s, cards.SearchOpts{
					Query: p.buf.String(), Caret: p.buf.Cursor(), TargetKind: p.targetKind,
					Matched: len(see.filtered), Focused: p.insert,
					ModePill: modePill, ModeTone: modeTone,
					ActionPill: actionPill, ActionKind: actionKind, ActionID: actionID,
				})
				see.topNewPainted = layout.ActionRect.W > 0
				return
			}
			see.topNewPainted = false
			DrawFilterBarRich(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, "INSERT", p.insert, p.buf, p.filterMode(s),
				len(see.filtered), len(p.items), unified, FilterModeKey(s, p.insert), at.Canvas.Palette)
		},
		"facets": func(at declarative.Place) {
			cards.DrawFacets(at.Canvas.Screen, at.Rect, at.Canvas.Palette, see.facets, see.activeFacet)
		},
		"cards": func(at declarative.Place) {
			cards.DrawGrid(at.Canvas.Screen, at.Rect, at.Canvas.Palette, at.Snapshot, p.targetKind, see.entries, see.cur, see.cardTop, see.cardCols, see.match, see.marked, func(e cards.Entry) string {
				return detailLinkURI(Item{ID: e.ID, Label: e.Label, Detail: e.Detail, Badge: e.Badge, Color: e.Color, Link: e.Link, Dim: e.Dim})
			})
		},
		"grouped": func(at declarative.Place) {
			lay := grouped.Build(see.groupEntries, see.cur, grouped.Variant(at.Snapshot), at.Canvas.Palette)
			top := grouped.SettleTop(lay, see.groupTop, at.Rect.H, p.scrolloff, page.ScrollsPastEnd(at.Snapshot))
			grouped.Draw(at.Canvas.Screen, at.Rect, at.Canvas.Palette, lay, see.groupEntries, see.cur, top, grouped.DrawOpts{
				Match:     see.match,
				Highlight: see.marked,
				Home:      see.home,
				OnHit:     func(z render.HitZone) { addModalHit(at.Canvas.Screen, z) },
			})
		},
		"card_preview": func(at declarative.Place) {
			var entry cards.Entry
			has := len(see.entries) > 0 && see.cur >= 0 && see.cur < len(see.entries)
			if has {
				entry = see.entries[see.cur]
			}
			cards.DrawPreview(at.Canvas.Screen, at.Rect, at.Canvas.Palette, at.Snapshot, p.targetKind, entry, has, see.previewLink)
		},
		"card_footer": func(at declarative.Place) {
			_, canEdit := p.crud.Target(p.createKinds, p.currentID(at.Snapshot))
			_, canClear := p.clearItem()
			actionPill, actionKind, actionID := p.newButtonSpec()
			cards.DrawFooter(at.Canvas.Screen, at.Rect, at.Canvas.Palette, at.Snapshot, cards.FooterOpts{
				Insert: p.insert, HasFacets: len(see.facets) >= 2, HasSelection: len(see.filtered) > 0,
				CanEdit: canEdit, CanClear: canClear, FallbackNew: actionPill != "" && !see.topNewPainted,
				NewHitKind: actionKind, NewHitID: actionID, StartPrefix: StartLabel(p.startMode, p.insert),
			})
		},
		"item_hit": func(at declarative.Place) {
			if row, ok := rowAt(at); ok {
				addModalHit(at.Canvas.Screen, render.HitZone{Rect: at.Rect, Scope: "modal", Kind: "item", ID: row.item.ID, Index: row.idx})
			}
		},
		"label": func(at declarative.Place) {
			row, ok := rowAt(at)
			if !ok {
				return
			}
			pal := at.Canvas.Palette
			fg, attr := pal.Text, vt.AttrBold
			if row.item.Dim && !row.focused {
				fg, attr = pal.Muted, 0
			}
			searchbox.DrawHighlighted(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, row.item.Label, fg, at.Back, attr, see.match.Spans(row.item.Label), pal, see.marked)
		},
		"detail": func(at declarative.Place) {
			row, ok := rowAt(at)
			if !ok || row.detailW <= 0 {
				return
			}
			pal := at.Canvas.Palette
			det := formatDetailPath(row.item.Detail, at.Rect.W, see.home)
			linkURI := detailLinkURI(row.item)
			fg, attr := pal.Muted, vt.Attr(0)
			if linkURI != "" {
				fg, attr = pal.Sky, vt.AttrUnderline
			}
			endX := searchbox.DrawHighlighted(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, det, fg, at.Back, attr, see.match.LiteralSpans(det), pal, see.marked)
			if linkURI != "" && endX > at.Rect.X {
				at.Canvas.Screen.SetLinkRange(at.Rect.X, endX, at.Rect.Y, vt.Link{URI: linkURI})
			}
		},
		"preview_links": func(at declarative.Place) {
			if see.previewLink == "" || see.previewH <= 1 {
				return
			}
			for li := see.detailStart; li < len(see.previewLines) && li < see.previewH-1; li++ {
				w := min(at.Rect.W, runewidth.StringWidth(see.previewLines[li]))
				if w > 0 {
					at.Canvas.Screen.SetLinkRange(at.Rect.X, at.Rect.X+w, at.Rect.Y+1+li, vt.Link{URI: see.previewLink})
				}
			}
		},
	}
}

func (p *Page) newButtonSpec() (label, kind, id string) {
	if nk := p.crud.NewKind(p.createKinds); nk != "" {
		return "+ New", crud.NewZone, nk
	}
	if len(p.createKinds) > 0 {
		return "+ New", "create_action", p.createKinds[0]
	}
	return "", "", ""
}

// detailLinkURI returns a clickable OSC-8 terminal URI for it.Link or path/URL details.
func detailLinkURI(it Item) string { return grouped.DetailLinkURI(it.Link, it.Detail) }

// formatDetailPath shortens long filesystem paths while preserving the trailing filename.
func formatDetailPath(detail string, width int, home string) string {
	return grouped.FormatDetailPath(detail, width, home)
}

// StartLabel is the part of a footer that names the starting mode and the key that changes it.
func StartLabel(mode string, insert bool) string {
	if mode == "" {
		return ""
	}
	return map[bool]string{true: "alt+s", false: "S"}[insert] + " start:" + mode + " · "
}

func (p *Page) footer(s page.Snapshot) string {
	mode := "picker"
	if p.insert {
		mode = "insert"
	}
	hint := crud.Hint{
		Insert:        p.insert,
		CanDrill:      p.canDrill,
		HasParent:     p.hasParent,
		EnterLabel:    p.enterLabel,
		FilterModeKey: page.KeyForMode(s, "ui.filter_mode.cycle", mode),
	}
	for _, k := range p.rowKeys {
		hint.RowKeys = append(hint.RowKeys, k.Key+" "+k.Label)
	}
	return hint.Text() + CreateFooterSuffix(p.createKinds, p.insert)
}
