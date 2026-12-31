package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

const pageTabName = 12 // longest name of a page in its own tab

// pageTabs remembers which pages of agents have a tab in this window and in which order, so
// that a tab stays where it is while others come and go.
type pageTabs struct {
	ids    []string
	hidden int       // pages with a sign that are not in the bar
	here   string    // the page that the owner is on
	ends   time.Time // when the next tab goes
	news   string    // a page that was new when it was opened and is still on the screen
}

// opened records that a page with a sign is looked at now.
func (t *pageTabs) opened(id string) { t.news = id }

func (t *pageTabs) reading() string {
	if t.news != t.here {
		return ""
	}
	return t.news
}

func (t *pageTabs) shown() []string { return t.ids }

func (t *pageTabs) more() string {
	return newSign(t.hidden)
}

func newSign(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("+%d new", n)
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

func (u *uiState) pageTabsOn() bool { return u.settingBool(domain.PageTabsSetting, true) }

// pageSign is the sign of a page while an agent wrote something that you have not looked at.
func (u *uiState) pageSign(rec domain.Record) string {
	if !u.pageTabsOn() {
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

func (u *uiState) pageTab(rec domain.Record, pinned bool, name int) topTab {
	sign := u.pageSign(rec)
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
	if !a.ui.pageTabsOn() {
		return nil
	}
	var tabs []topTab
	for _, id := range a.pageTabs.shown() {
		rec, ok := a.search.pageByID(id)
		if _, open := domain.PageTabUntil(rec, time.Now(), a.ui.pageTabsKeep()); ok && domain.PageVisible(rec) && !rec.BoolProp("pinned") && (open || id == a.openPageID()) {
			tabs = append(tabs, a.ui.pageTab(rec, false, pageTabName))
		}
	}
	return tabs
}

func (q *searching) pageByID(id string) (domain.Record, bool) {
	pages := q.findRecords("page", "")
	if i := slices.IndexFunc(pages, func(rec domain.Record) bool { return rec.ID == id }); i >= 0 {
		return pages[i], true
	}
	return domain.Record{}, false
}

func (u *uiState) pageTabsKeep() time.Duration {
	return time.Duration(u.settingInt(domain.PageTabsKeepSetting, 60)) * time.Minute
}

// openPageID is the page that is on the screen.
func (a *App) openPageID() string { return a.activeCustomPageID() }

// pagesForTabs are the pages of agents that may have a tab, the most important first: the one
// you are on, then what you have not opened, the newest first. ends is when the next one goes.
func (a *App) pagesForTabs() (pages []domain.Record, ends time.Time) {
	if !a.ui.pageTabsOn() {
		return nil, time.Time{}
	}
	now, keep, here := time.Now(), a.ui.pageTabsKeep(), a.openPageID()
	for _, rec := range a.search.findRecords("page", "") {
		until, shown := domain.PageTabUntil(rec, now, keep)
		if !domain.PageVisible(rec) || rec.BoolProp("pinned") || !shown && (rec.ID != here || domain.PageNewsAt(rec).IsZero()) {
			continue
		}
		if a.ui.pageSign(rec) == "" && shown && (ends.IsZero() || until.Before(ends)) {
			ends = until
		}
		pages = append(pages, rec)
	}
	rank := func(rec domain.Record) int {
		switch {
		case rec.ID == here:
			return 0
		case a.ui.pageSign(rec) != "":
			return 1
		}
		return 2
	}
	slices.SortStableFunc(pages, func(x, y domain.Record) int {
		return cmp.Or(cmp.Compare(rank(x), rank(y)), domain.PageNewsAt(y).Compare(domain.PageNewsAt(x)), cmp.Compare(x.ID, y.ID))
	})
	return pages, ends
}

// notePageLook runs after each key and click of the owner: the page that is on the screen now
// was looked at, and for the one that was left the time starts.
func (a *App) notePageLook() {
	if !a.queue.byUser() || a.sideTabs.HasKeys() {
		return
	}
	a.noteLaterPage()
	here := a.openPageID()
	if left := a.pageTabs.moveTo(here); left != "" {
		if rec, ok := a.lib.storedRecord(domain.Ref{Kind: "page", ID: left}); ok && !domain.PageNewsAt(rec).IsZero() {
			a.sawPage(left)
		}
	}
	if here == "" {
		return
	}
	if rec, ok := a.lib.storedRecord(domain.Ref{Kind: "page", ID: here}); ok && rec.BoolProp("unread") {
		a.pageTabs.opened(here)
		a.sawPage(here)
	}
}

// sawPage keeps that the owner looked at a page.
func (a *App) sawPage(id string) {
	if !a.refused(domain.Ref{Kind: "page", ID: id}) { // else each key would try it again
		a.keepOnPage(id, domain.PageSeen(time.Now()))
	}
}

func (a *App) closePageTab(id string) { a.keepOnPage(id, domain.PageTabClosed(time.Now())) }

func (a *App) keepOnPage(id string, props map[string]any) {
	rec, err := a.stored(context.Background(), domain.Ref{Kind: "page", ID: id})
	if err == nil {
		err = a.noteSoon(optimistic.Change{}.Note(rec, props))
	}
	if err != nil {
		a.ui.setStatus(err.Error(), true)
	}
}
