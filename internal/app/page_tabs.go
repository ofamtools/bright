package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	pageTabName  = 12 // longest name of a page in its own tab
	ptyModeLabel = "LIVE PTY (ctrl+a d)"
)

// pageTabs remembers which pages of agents have a tab in this window and in which order, so
// that a tab stays where it is while others come and go.
type pageTabs struct {
	ids    []string
	hidden int       // pages with a sign that got no tab
	here   string    // the page that the owner is on
	ends   time.Time // when the next tab goes
}

func (t *pageTabs) shown() []string { return t.ids }

func (t *pageTabs) more() string {
	if t.hidden == 0 {
		return ""
	}
	return fmt.Sprintf("+%d new", t.hidden)
}

// place gives the chosen pages, most important first, their tabs. A page that had one keeps its
// place, a new one takes the place of one that goes, and the others are added at the end.
func (t *pageTabs) place(chosen []string, hidden int, ends time.Time) {
	fresh := slices.DeleteFunc(slices.Clone(chosen), func(id string) bool { return slices.Contains(t.ids, id) })
	slices.Reverse(fresh) // the newest last
	var ids []string
	for _, id := range t.ids {
		if slices.Contains(chosen, id) {
			ids = append(ids, id)
		} else if len(fresh) > 0 {
			ids, fresh = append(ids, fresh[0]), fresh[1:]
		}
	}
	t.ids, t.hidden, t.ends = append(ids, fresh...), hidden, ends
}

// moveTo records which page the owner is on and returns the one that was left, if any.
func (t *pageTabs) moveTo(id string) (left string) {
	if t.here != id {
		left, t.here = t.here, id
	}
	return left
}

// over reports, once, that a tab has run out.
func (t *pageTabs) over(now time.Time) bool {
	if t.ends.IsZero() || now.Before(t.ends) {
		return false
	}
	t.ends = time.Time{}
	return true
}

func (a *App) pageTabsOn() bool { return a.settingBool(domain.PageTabsSetting, true) }

// pageSign is the sign of a page while an agent wrote something that you have not looked at.
func (a *App) pageSign(rec domain.Record) string {
	if !a.pageTabsOn() {
		return ""
	}
	return domain.PageSign(rec)
}

// pageTabIcon is the mark before the name. All marks of a kind of tab are equally wide.
func pageTabIcon(sign string, pinned bool) string {
	icon := "▤ "
	switch {
	case sign == domain.PageNew:
		icon = "● "
	case sign == domain.PageUpdated:
		icon = "↻ "
	case pinned:
		return "📌 "
	}
	if pinned {
		icon += " "
	}
	return icon
}

func (a *App) pageTab(rec domain.Record, pinned bool, name int) topTab {
	sign := a.pageSign(rec)
	return topTab{
		id:       pageCustom,
		customID: rec.ID,
		label:    pageTabIcon(sign, pinned) + truncateTitle(cmp.Or(rec.Title(), rec.ID), name),
		pinned:   true,
		sign:     sign,
		color:    "violet",
	}
}

// agentPageTabs are the tabs of the pages of agents, as they were last laid out.
func (a *App) agentPageTabs() []topTab {
	if !a.pageTabsOn() {
		return nil
	}
	var tabs []topTab
	for _, id := range a.pageTabs.shown() {
		rec, ok := a.pageByID(id)
		if _, open := domain.PageTabUntil(rec, time.Now(), a.pageTabsKeep()); ok && !rec.BoolProp("pinned") && (open || id == a.openPageID()) {
			tabs = append(tabs, a.pageTab(rec, false, pageTabName))
		}
	}
	return tabs
}

func (a *App) pageByID(id string) (domain.Record, bool) {
	pages := a.findRecords("page", "")
	if i := slices.IndexFunc(pages, func(rec domain.Record) bool { return rec.ID == id }); i >= 0 {
		return pages[i], true
	}
	return domain.Record{}, false
}

func (a *App) pageTabsKeep() time.Duration {
	return time.Duration(a.settingInt(domain.PageTabsKeepSetting, 60)) * time.Minute
}

// openPageID is the page that is on the screen.
func (a *App) openPageID() string { return a.activeCustomPageID() }

// layPageTabs chooses which pages of agents get a tab. fixed is what the other tabs take, and
// badges what stands at the right: neither ever gives way.
func (a *App) layPageTabs(sw, fixed int, badges []topBadge, loose int) {
	if !a.pageTabsOn() {
		a.pageTabs.place(nil, 0, time.Time{})
		return
	}
	now, keep, here := time.Now(), a.pageTabsKeep(), a.openPageID()
	var pages []domain.Record
	var ends time.Time
	waiting := 0
	for _, rec := range a.findRecords("page", "") {
		until, shown := domain.PageTabUntil(rec, now, keep)
		if rec.BoolProp("pinned") || !shown && (rec.ID != here || domain.PageNewsAt(rec).IsZero()) {
			continue
		}
		if a.pageSign(rec) != "" {
			waiting++
		} else if shown && (ends.IsZero() || until.Before(ends)) {
			ends = until
		}
		pages = append(pages, rec)
	}
	rank := func(rec domain.Record) int {
		switch {
		case rec.ID == here:
			return 0
		case a.pageSign(rec) != "":
			return 1
		}
		return 2
	}
	slices.SortStableFunc(pages, func(x, y domain.Record) int {
		return cmp.Or(cmp.Compare(rank(x), rank(y)), domain.PageNewsAt(y).Compare(domain.PageNewsAt(x)), cmp.Compare(x.ID, y.ID))
	})
	right, widest := 1, 1
	for _, b := range badges {
		right += badgeWidth(b) + 1
		widest += badgeWidth(b) + 1
		if b.id == "mode" { // so that the tabs stay when you go into a pane
			widest += max(0, runewidth.StringWidth(ptyModeLabel)+2-badgeWidth(b))
		}
	}
	for n := min(len(pages), a.settingInt(domain.PageTabsMaxSetting, 3)); n >= 0; n-- {
		chosen, hidden, need := make([]string, 0, n), waiting, fixed
		for _, rec := range pages[:n] {
			chosen = append(chosen, rec.ID)
			need += runewidth.StringWidth(a.pageTab(rec, false, pageTabName).label) + 2
			if a.pageSign(rec) != "" {
				hidden--
			}
		}
		if !slices.Contains(chosen, here) {
			need += loose
		}
		room := sw - widest
		if n == 0 {
			room = sw - right
		}
		a.pageTabs.place(chosen, hidden, ends)
		if more := a.pageTabs.more(); more != "" {
			need += runewidth.StringWidth(more) + 2
		}
		if need <= room {
			return
		}
	}
	a.pageTabs.place(nil, 0, ends)
}

// notePageLook runs after each key and click of the owner: the page that is on the screen now
// was looked at, and for the one that was left the time starts.
func (a *App) notePageLook() {
	if !a.queue.byUser() {
		return
	}
	here := a.openPageID()
	if left := a.pageTabs.moveTo(here); left != "" {
		if rec, ok := a.storedRecord(domain.Ref{Kind: "page", ID: left}); ok && !domain.PageNewsAt(rec).IsZero() {
			a.sawPage(left)
		}
	}
	if here == "" {
		return
	}
	if rec, ok := a.storedRecord(domain.Ref{Kind: "page", ID: here}); ok && rec.BoolProp("unread") {
		a.sawPage(here)
	}
}

// sawPage keeps that the owner looked at a page.
func (a *App) sawPage(id string) { a.keepOnPage(id, domain.PageSeen(time.Now())) }

func (a *App) closePageTab(id string) { a.keepOnPage(id, domain.PageTabClosed(time.Now())) }

func (a *App) keepOnPage(id string, props map[string]any) {
	if err := a.store.NoteOnPage(context.Background(), id, props); err != nil {
		a.setStatus(err.Error(), true)
	}
}

// topBadge is one of the badges at the right of the top bar. With an id it can be clicked.
type topBadge struct {
	label, id string
	fg, bg    vt.Color
}

func badgeWidth(b topBadge) int { return runewidth.StringWidth(b.label) + 2 }

// drawPageSign draws +N new after the tabs.
func (a *App) drawPageSign(x, end int, pal render.Palette) int {
	more := a.pageTabs.more()
	if more == "" {
		return x
	}
	from := x
	x = a.screen.DrawText(x, 0, end-x, more, pal.Gold, pal.Surface, vt.AttrBold)
	a.screen.AddHit(render.HitZone{Rect: render.Rect{X: from, Y: 0, W: x - from, H: 1}, Scope: "shell", Kind: "badge", ID: "pages"})
	return x + 2
}

func (t *pageTabs) has(id string) bool { return slices.Contains(t.ids, id) }

// layTopBar measures the tabs that are always there, from x on, and gives the pages of agents
// what is left. The widest core tab counts as open, so that going to another page moves nothing.
func (a *App) layTopBar(sw, x int, open string, badges []topBadge, pal render.Palette) {
	extra, lasting := 1, a.lastingTabs()
	for _, tab := range lasting {
		w := runewidth.StringWidth(tab.label)
		if tab.num != "" {
			w = runewidth.StringWidth(a.topTabLabel(tab.num, tab.label, false, sw))
			extra = max(extra, runewidth.StringWidth(a.topTabLabel(tab.num, tab.label, true, sw))+1-w)
		}
		x += w + 2
	}
	loose := 0
	if !slices.ContainsFunc(lasting, func(tab topTab) bool { return a.tabShows(tab, open) }) {
		if b := a.untabbedPage(pal); b.label != "" && x+badgeWidth(b) <= sw-28 {
			loose = badgeWidth(b) + 1
		}
	}
	a.layPageTabs(sw, x+extra, badges, loose)
}

// untabbedPage names the open page when it has no tab.
func (a *App) untabbedPage(pal render.Palette) topBadge {
	switch cur := a.ui.currentPage(); {
	case cur == pageToday:
		return topBadge{label: "☀ Today", fg: pal.Bg, bg: pal.Amber}
	case cur == pageSchedules:
		return topBadge{label: "⏱ Schedules", fg: pal.Bg, bg: pal.Cyan}
	case cur == pageCustom:
		title := "Custom Page"
		if id := a.openPageID(); id != "" {
			title = id
			if rec, ok := a.pageByID(id); ok {
				title = cmp.Or(rec.Title(), id)
			}
		}
		return topBadge{label: "▤ " + truncateTitle(title, 20), fg: pal.Bg, bg: pal.Violet}
	case a.onWorkTab() >= 0:
		return topBadge{label: "⇄ Work", fg: pal.Bg, bg: pal.Cyan}
	}
	f, _ := a.hostedFacts()
	return topBadge{label: f.Badge.Text, fg: pal.Bg, bg: pal.SemanticColor(f.Badge.Color)}
}

// topBadges are the badges at the right, the outermost first.
func (a *App) topBadges(pal render.Palette, facts domain.Facts) []topBadge {
	mode := topBadge{label: strings.ToUpper(a.ui.majorMode), id: "mode", fg: pal.Cyan, bg: pal.SurfaceHi}
	switch {
	case a.ui.majorMode == "insert":
		mode.fg, mode.bg = pal.Bg, pal.Emerald
	case a.ui.majorMode == "terminal":
		mode.label, mode.fg, mode.bg = ptyModeLabel, pal.Bg, pal.Amber
	case facts.MajorMode == "live":
		mode.label, mode.fg, mode.bg = "LIVE (ctrl+g)", pal.Bg, pal.Focus
	}
	out := []topBadge{mode}
	if pomo, ok := a.activePomodoro(); ok {
		colors := map[string]vt.Color{"focus": pal.Emerald, "break": pal.Amber, "paused": pal.Muted}
		state := pomo.StringProp("state")
		if bg, runs := colors[state]; runs {
			left := pomo.IntProp("remainingSec")
			out = append(out, topBadge{label: fmt.Sprintf("◉ %s %02d:%02d", strings.ToUpper(state), left/60, left%60), fg: pal.Bg, bg: bg})
		}
	}
	if label := a.messageBadge(); label != "" {
		out = append(out, topBadge{label: label, id: "messages", fg: pal.Bg, bg: a.paneQueueAccent(pal)})
	}
	if label := a.whatsNewBadge(); label != "" {
		out = append(out, topBadge{label: label, id: "whatsnew", fg: pal.Bg, bg: pal.Sky})
	}
	if n := a.openAgentQuestionCount(); n > 0 {
		out = append(out, topBadge{label: fmt.Sprintf("? %dQ", n), id: "questions", fg: pal.Bg, bg: pal.Amber})
	}
	if a.ui.activeProjectFilter != "" {
		b := topBadge{label: "@ " + a.ui.activeProjectFilter, fg: pal.Bg, bg: pal.Cyan}
		if proj, ok := a.projectByID(a.ui.activeProjectFilter); ok {
			icon, col, _ := a.projectVisual(proj, pal)
			b.label, b.bg = icon+" "+truncateTitle(proj.Title(), 18), col
		}
		out = append(out, b)
	}
	if a.ui.activeTagFilter != "" {
		col, _ := a.tagColor(a.ui.activeTagFilter, pal)
		out = append(out, topBadge{label: "#" + a.ui.activeTagFilter, fg: pal.Bg, bg: col})
	}
	return out
}
