package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

const (
	brandLabel = "🏮 mabuchii"
	shortTab   = 9 // the least a name is cut to, with its mark
)

func ptyModeLabels(leader string) (full, short string) {
	short = leader + " d"
	return "LIVE PTY (" + short + ")", short
}

// topBar is what the top bar shows. There is always room for the main pages, for the name of
// the page you are on, and for what says that something waits.
type topBar struct {
	tabs    []topTab
	pins    int      // pinned pages that are not shown
	pinsAt  int      // the place of their count among the tabs
	loose   topBadge // the open page when it has no tab
	badges  []topBadge
	noBrand bool
}

func pinSign(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("📌 +%d", n)
}

// textWidth is the room that a text takes in the bar, with the gap after it.
func textWidth(s string) int {
	if s == "" {
		return 0
	}
	return runewidth.StringWidth(s) + 2
}

// badgeWidth is the room of a badge without the gap.
func badgeWidth(b topBadge) int { return runewidth.StringWidth(b.label) + 2 }

func badgesWidth(badges ...topBadge) (w int) {
	for _, b := range badges {
		if b.label != "" {
			w += badgeWidth(b) + 1
		}
	}
	return w
}

// planTopBar decides what gives way when there is little room: first the names of pinned pages
// topTabLabel drops the names of inactive tabs when all names do not fit.
func (u *uiState) topTabLabel(num, label string, active bool, sw int) string {
	need := 10 + 28
	for _, p := range u.standardMainPages() {
		need += len(p.label) + 6
	}
	if num == "" {
		if !active && sw < need {
			return "·"
		}
		return label
	}
	if !active && sw < need {
		return num
	}
	return "[" + num + "] " + label
}

// get shorter, then pinned pages go one by one, then the tabs of the pages of agents.
func (a *App) planTopBar(sw int, open string, badges []topBadge, pal render.Palette) topBar {
	lasting := a.search.lastingTabs()
	current := a.ui.currentTab(lasting, open)
	coreLen := min(len(a.ui.standardMainPages()), len(lasting))
	core, pins := lasting[:coreLen], lasting[coreLen:]
	// An open tab is a badge, which is one wider. The widest main tab counts as open, so that
	// going to another page moves nothing.
	fixed, active, widest := 1+badgesWidth(topBadge{label: brandLabel}), 1, 1
	named := false
	for i, tab := range core {
		w := textWidth(a.ui.topTabLabel(tab.num, tab.label, false, sw))
		more := textWidth(a.ui.topTabLabel(tab.num, tab.label, true, sw)) + 1 - w
		fixed, widest = fixed+w, max(widest, more)
		if i == current {
			named, active = true, more
		}
	}
	openPin := max(-1, current-len(core))
	right := badgesWidth(badges...)

	// The pages of agents get what is left when the pinned ones are only a count.
	pages, ends := a.pagesForTabs()
	room := sw - fixed - right
	if len(badges) > 0 {
		fullPTY, _ := ptyModeLabels(a.ui.muxLeader())
		room -= max(0, runewidth.StringWidth(fullPTY)-runewidth.StringWidth(badges[0].label)) // they stay when you go into a pane
	}
	if openPin >= 0 {
		// Only one tab is open, and the open pin is not among those that are counted.
		room -= max(widest, shortTab+2) + textWidth(pinSign(len(pins)-1))
	} else {
		room -= widest + textWidth(pinSign(len(pins)))
	}
	loose := topBadge{}
	if !named && openPin < 0 {
		loose = a.untabbedPage(pal)
	}
	hasTab := len(pages) > 0 && pages[0].ID == open
	if !hasTab {
		room -= badgesWidth(loose)
	}
	chosen, agents, waiting := a.ui.choosePageTabs(pages, pinsWithSign(pins), room)
	if hasTab && len(chosen) > 0 {
		loose = topBadge{}
	}

	shown := fitPins(pins, openPin, waiting, sw-fixed-widest-right-agents-badgesWidth(loose))
	waiting += pinsWithSign(pins) - pinsWithSign(shown)
	a.pageTabs.place(chosen, waiting, ends)
	bar := topBar{tabs: append(slices.Clone(core), shown...), pins: len(pins) - len(shown), loose: loose, badges: badges}
	bar.pinsAt = len(bar.tabs)
	bar.tabs = append(bar.tabs, a.agentPageTabs()...)
	if loose.label != "" {
		active = 0
	}
	if waiting > 0 {
		active-- // one column between the sign and the badges is enough
	}
	return squeeze(bar, fixed+active+agents+tabsWidth(shown)+textWidth(newSign(waiting)), sw)
}

func pinsWithSign(pins []topTab) (n int) {
	for _, tab := range pins {
		if tab.sign != "" {
			n++
		}
	}
	return n
}

func tabsWidth(tabs []topTab) (w int) {
	for _, tab := range tabs {
		w += textWidth(tab.label)
	}
	return w
}

// choosePageTabs takes as many pages as there is room for, next to the sign for the others.
// waiting is how many with a sign are left out, pinned how many of those there are among the pins.
func (u *uiState) choosePageTabs(pages []domain.Record, pinned, room int) (ids []string, width, waiting int) {
	for _, rec := range pages {
		if u.pageSign(rec) != "" {
			waiting++
		}
	}
	most := max(0, min(len(pages), u.settingInt(domain.PageTabsMaxSetting, 3)))
	for n := most; n > 0; n-- {
		width, left := 0, waiting
		for _, rec := range pages[:n] {
			width += textWidth(u.pageTab(rec, false, pageTabName).label)
			if u.pageSign(rec) != "" {
				left--
			}
		}
		if width+textWidth(newSign(left+pinned)) > room {
			continue
		}
		for _, rec := range pages[:n] {
			ids = append(ids, rec.ID)
		}
		return ids, width, left
	}
	return nil, 0, waiting
}

// fitPins gives the pinned pages that fit, with names cut as little as possible. The last ones
// go first, but never the open one. waiting is what +N new counts without them.
func fitPins(pins []topTab, open, waiting, room int) []topTab {
	for left := len(pins); left > 0; left-- {
		shown := slices.Clone(pins[:left])
		if open >= left {
			shown[left-1] = pins[open]
		}
		free := room - textWidth(pinSign(len(pins)-left)) - textWidth(newSign(waiting+pinsWithSign(pins)-pinsWithSign(shown)))
		longest, least := 0, 0
		for _, tab := range shown {
			w := runewidth.StringWidth(tab.label)
			longest, least = max(longest, w), least+min(w, shortTab)+2
		}
		if least > free && (left > 1 || open < 0) {
			continue
		}
		for tabsWidth(shown) > free && longest > shortTab {
			longest--
			for i := range shown {
				shown[i].label = render.Truncate(shown[i].label, longest)
			}
		}
		return shown
	}
	return nil
}

// squeeze makes the bar fit when even that was not enough: what says nothing about waiting
// goes first, and the way out of a live pane only gets shorter. used is all but the badges,
// the open page without a tab and the count of pins.
func squeeze(bar topBar, used, sw int) topBar {
	bar.badges = slices.Clone(bar.badges)
	over := func() int {
		return used + badgesWidth(bar.badges...) + badgesWidth(bar.loose) + textWidth(pinSign(bar.pins)) - sw
	}
	drop := func(id string) {
		for i := len(bar.badges) - 1; i >= 0 && over() > 0; i-- {
			if bar.badges[i].id == id {
				bar.badges = slices.Delete(bar.badges, i, i+1)
			}
		}
	}
	shorten := func(b *topBadge, least int) {
		if n := over(); n > 0 && b.label != "" {
			b.label = render.Truncate(b.label, max(least, runewidth.StringWidth(b.label)-n))
		}
	}
	drop("whatsnew")
	shorten(&bar.loose, shortTab)
	drop("") // the filters and the timer
	if over() > 0 && !bar.noBrand {
		used, bar.noBrand = used-badgesWidth(topBadge{label: brandLabel}), true
	}
	if over() > 0 && len(bar.badges) > 0 && bar.badges[0].id == "mode" && bar.badges[0].short != "" {
		bar.badges[0].label = bar.badges[0].short
	}
	for i := range bar.badges {
		if bar.badges[i].id == "messages" {
			count, _, _ := strings.Cut(bar.badges[i].label, "  ")
			shorten(&bar.badges[i], runewidth.StringWidth(count)+1)
		}
	}
	for i := range bar.badges {
		if b := &bar.badges[i]; over() > 0 && b.short != "" {
			b.label = b.short
		}
	}
	if over() > 0 {
		bar.pins = 0
	}
	return bar
}

// topBadge is one of the badges at the right of the top bar. With an id it can be clicked.
type topBadge struct {
	label, id string
	short     string // for a small window, without cutting the text
	fg, bg    vt.Color
	edge      render.Edge
}

// drawBarSign draws a count of pages that are not in the bar. A click opens their list.
func (c *chrome) drawBarSign(x, end int, text, id string, fg vt.Color, attr vt.Attr, pal render.Palette) int {
	if text == "" {
		return x
	}
	from := x
	x = c.screen.DrawText(x, 0, end-x, text, fg, pal.Surface, attr)
	c.screen.AddHit(render.HitZone{Rect: render.Rect{X: from, Y: 0, W: x - from, H: 1}, Scope: "shell", Kind: "badge", ID: id})
	return x + 2
}

// untabbedPage names the open page when it has no tab.
func (a *App) untabbedPage(pal render.Palette) topBadge {
	switch cur := a.ui.currentPage(); {
	case cur == pageToday:
		return topBadge{label: "☀ Today", fg: pal.Bg, bg: pal.Amber}
	case cur == pageSchedules:
		return topBadge{label: "⏱ Schedules", fg: pal.Bg, bg: pal.Cyan}
	case cur == pageCustom || cur == pageExtension:
		id := a.openPageID()
		rec, _ := a.search.pageByID(id)
		return topBadge{label: "▤ " + truncateTitle(cmp.Or(rec.Title(), id, "Custom Page"), 20), fg: pal.Bg, bg: pal.Violet}
	case a.ui.onWorkTab() >= 0:
		return topBadge{label: "⇄ Work", fg: pal.Bg, bg: pal.Cyan}
	case a.ui.onPipelineTab() >= 0:
		return topBadge{label: "Pipelines", fg: pal.Bg, bg: pal.Cyan}
	}
	f, _ := a.hostedFacts()
	return topBadge{label: f.Badge.Text, fg: pal.Bg, bg: pal.SemanticColor(f.Badge.Color)}
}

// topBadges are the badges at the right, the outermost first, as far as ui.topbar_right_stats shows them.
func (a *App) topBadges(pal render.Palette, facts domain.Facts) []topBadge {
	show := a.ui.settingValue("ui.topbar_right_stats", "full")
	if show == "off" {
		return nil
	}
	mode := topBadge{label: strings.ToUpper(a.ui.currentMajorMode()), id: "mode", fg: pal.Cyan, bg: pal.SurfaceHi}
	switch {
	case a.ui.inPasteMode():
		mode.label = a.ui.pasteBadgeText()
		mode.fg, mode.bg = pal.Bg, pal.Amber
	case a.ui.typing():
		mode.fg, mode.bg = pal.Bg, pal.Emerald
	case a.ui.inTerminal():
		mode.label, mode.short = ptyModeLabels(a.ui.muxLeader())
		mode.fg, mode.bg = pal.Bg, pal.Amber
	case facts.MajorMode == "live":
		mode.label, mode.fg, mode.bg = "LIVE ("+defaultLiveEscapeKey+")", pal.Bg, pal.Focus
	}
	out := []topBadge{mode}
	if show == "minimal" {
		return out
	}
	if pomo, ok := a.ui.activePomodoro(); ok {
		colors := map[string]vt.Color{"focus": pal.Emerald, "break": pal.Amber, "paused": pal.Muted}
		state := pomo.StringProp("state")
		if bg, runs := colors[state]; runs {
			left := pomo.IntProp("remainingSec")
			out = append(out, topBadge{label: fmt.Sprintf("◉ %s %02d:%02d", strings.ToUpper(state), left/60, left%60), fg: pal.Bg, bg: bg})
		}
	}
	if b, blocked := a.releaseBlockerTopBadge(pal); blocked {
		out = append(out, b)
	}
	if label := a.messageBadge(); label != "" {
		out = append(out, topBadge{label: label, id: "messages", fg: pal.Bg, bg: a.ui.paneQueueAccent(pal)})
	}
	if label := a.search.whatsNewBadge(); label != "" {
		out = append(out, topBadge{label: label, id: "whatsnew", fg: pal.Bg, bg: pal.Sky})
	}
	if b, any := a.decisionBadge(pal); any {
		out = append(out, b)
	}
	if b, any := a.ui.recordTimeOverlayBadge(pal); any {
		out = append(out, b)
	}
	if a.ui.activeProject() != "" {
		b := topBadge{label: "@ " + a.ui.activeProject(), fg: pal.Bg, bg: pal.Cyan}
		if proj, ok := a.ui.projectByID(a.ui.activeProject()); ok {
			icon, col, _ := a.projectVisual(proj, pal)
			b.label, b.bg = icon+" "+truncateTitle(proj.Title(), 18), col
		}
		out = append(out, b)
	}
	if a.ui.activeTag() != "" {
		col, _ := a.ui.tagColor(a.ui.activeTag(), pal)
		out = append(out, topBadge{label: "#" + a.ui.activeTag(), fg: pal.Bg, bg: col})
	}
	return out
}
