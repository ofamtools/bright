package app

import (
	"cmp"
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

const ownTabName = 16 // the longest name of a page without a number in the line at the top

// ownTopBar is whether the line at the top is the list of pages lying down: when you have an
// order of your own, and while the keys are in it.
func (a *App) ownTopBar() bool {
	return !a.ui.sideTabsOn() && a.ui.ownPageOrder() && (a.sideTabs.HasKeys() || a.pageOrderView().Text != "")
}

// ownTab is a page or the start of a group in the line.
type ownTab struct {
	row        sideRow
	open, keys bool
}

// ownLabel is the text of a tab. names is the room for a name, short leaves only the number.
func ownLabel(t ownTab, names int, short, keys bool) string {
	p := t.row.page
	if t.row.head {
		switch {
		case t.row.closed:
			return fmt.Sprintf("▸ %s %d", render.Truncate(p.Title, names), t.row.rows)
		case keys && !t.row.line:
			return "│ " + render.Truncate(p.Title, names)
		}
		return "│"
	}
	if p.Key != "" {
		if short && !t.open && !t.keys {
			return p.Key
		}
		return "[" + p.Key + "] " + p.Title
	}
	icon := cmp.Or(p.Icon, "·") + " "
	if p.Sign != "" {
		icon = pageTabIcon(p.Sign, false)
	}
	return icon + render.Truncate(p.Title, names)
}

// ownBar is the line as it fits: the tabs, their texts, and how many are left out.
type ownBar struct {
	tabs         []ownTab
	texts        []string
	more, unread int
}

func ownWidth(b ownBar) int {
	w := textWidth(moreSign(b)) + textWidth(newSign(b.unread))
	for i, text := range b.texts {
		w += textWidth(text)
		if b.tabs[i].open || b.tabs[i].keys {
			w++
		}
	}
	return w
}

func moreSign(b ownBar) string {
	if b.more == 0 {
		return ""
	}
	return fmt.Sprintf("+%d", b.more)
}

// fitOwnBar first leaves out the names of numbered pages, then cuts the other names, and then
// takes tabs away from the end. The open one and the one with the keys always stay.
func fitOwnBar(tabs []ownTab, keys bool, room int) ownBar {
	lay := func(tabs []ownTab, names int, short bool) ownBar {
		b := ownBar{tabs: tabs}
		for _, t := range tabs {
			b.texts = append(b.texts, ownLabel(t, names, short, keys))
		}
		return b
	}
	if b := lay(tabs, ownTabName, false); ownWidth(b) <= room {
		return b
	}
	for names := ownTabName; names > 6; names-- {
		if b := lay(tabs, names, true); ownWidth(b) <= room {
			return b
		}
	}
	left, more, unread := slices.Clone(tabs), 0, 0
	for {
		b := lay(left, 6, true)
		b.more, b.unread = more, unread
		at := len(left) - 1
		for at >= 0 && (left[at].open || left[at].keys) {
			at--
		}
		if at < 0 || ownWidth(b) <= room {
			return b
		}
		if row := left[at].row; !row.head || row.closed {
			more++
			if row.page.Sign != "" {
				unread++
			}
		}
		left = slices.Delete(left, at, at+1)
	}
}

func (a *App) drawOwnTopBar(sw int, pal render.Palette, facts domain.Facts) {
	l := a.pageLayout()
	rows, current, keys, taken := a.sideRowsOf(l), a.currentSideRow(l.Rows()), a.sideTabsFocused(), a.takenNumbers()
	if keys {
		a.sideTabs.Place(a.ui.sideTargets(rows))
	}
	var tabs []ownTab
	for _, row := range rows {
		if row.page.Kind == "task" {
			continue
		}
		if taken[row.page.Key] {
			row.page.Key = ""
		}
		tabs = append(tabs, ownTab{row: row, open: row.target == current, keys: keys && row.target == a.sideTabs.Row()})
	}
	loose := topBadge{}
	if current == "" {
		loose = a.openPageBadge(pal)
	}
	least := 1 + badgesWidth(topBadge{label: brandLabel})
	for _, t := range tabs {
		if t.open || t.keys {
			least += textWidth(ownLabel(t, ownTabName, true, keys)) + 1
		} else if t.row.page.Key != "" {
			least += textWidth(t.row.page.Key)
		}
	}
	bar := squeeze(topBar{badges: a.topBadges(pal, facts), loose: loose}, least, sw)
	x, end := 1, sw-badgesWidth(bar.badges...)
	if !bar.noBrand {
		x = a.drawBrand(x, 0, end, pal) + 1
	}
	fit := fitOwnBar(tabs, keys, end-x-badgesWidth(bar.loose))
	_, ends := a.pagesForTabs()
	a.pageTabs.place(nil, fit.unread, ends)
	for i, t := range fit.tabs {
		x = a.drawOwnTab(x, end, t, fit.texts[i], pal)
	}
	x = a.chrome.drawBarSign(x, end, moreSign(fit), "pins", pal.TextDim, 0, pal)
	if b := bar.loose; b.label != "" {
		x = a.screen.DrawBadge(x, 0, end, b.label, b.fg, b.bg, true) + 1
	}
	x = a.chrome.drawBarSign(x, end, a.pageTabs.more(), "pages", pal.Gold, vt.AttrBold, pal)
	a.chrome.drawBarEnd(bar.badges, x, sw, pal, facts)
}

func (a *App) drawOwnTab(x, end int, t ownTab, text string, pal render.Palette) int {
	from, p := x, t.row.page
	fg, attr := pal.Muted, vt.Attr(0)
	switch {
	case p.New > 0:
		fg, attr = newDecisionColor(pal), vt.AttrBold
	case p.Sign != "":
		fg, attr = pal.Gold, vt.AttrBold
	case t.row.head && !t.row.closed:
		fg = pal.Border
	}
	switch {
	case t.keys:
		x = a.screen.DrawBadge(x, 0, end, text, pal.Text, pal.FocusBg, true) + 1
	case t.open:
		x = a.screen.DrawBadge(x, 0, end, text, pal.Bg, pal.Accent, true) + 1
	default:
		x = a.screen.DrawText(x, 0, end-x, text, fg, pal.Surface, attr) + 2
	}
	r := render.Rect{X: from, W: min(runewidth.StringWidth(text)+1, end-from), H: 1}
	if r.W <= 0 {
		return x
	}
	if tab, ok := sideTopTab(p); ok && !t.row.head {
		a.screen.AddHit(render.HitZone{Rect: r, Scope: "shell", Kind: "tab", ID: tabTarget(tab), Index: -1})
		if tab.id == pageQuestions {
			a.runDecisionRow(r, false, pal)
		}
	} else {
		a.chrome.sideHit(r, t.row.target)
	}
	return x
}
