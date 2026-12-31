package domain

import (
	"strings"
	"time"
)

// Settings of the tabs that the pages of agents get in the top bar.
const (
	PageTabsSetting     = "ui.page_tabs_new"
	PageTabsMaxSetting  = "ui.page_tabs_max"
	PageTabsKeepSetting = "ui.page_tabs_keep_minutes"
)

// The values of the news property: what an agent did to a page that nobody has looked at since.
const (
	PageNew     = "new"
	PageUpdated = "updated"
)

// pageTime reads one of the times that are kept as a property.
func pageTime(page Record, prop string) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(page.StringProp(prop)))
	return at
}

// PageNewsAt is when an agent made or changed the page. It is zero for a page of the owner and
// for one from before Mabuchii kept this.
func PageNewsAt(page Record) time.Time { return pageTime(page, "newsAt") }

// PageSign is PageNew or PageUpdated while the owner has not looked at what an agent wrote.
func PageSign(page Record) string {
	if !page.BoolProp("unread") || PageNewsAt(page).IsZero() {
		return ""
	}
	return page.StringProp("news")
}

// PageTabUntil says how long a page has a tab without being pinned. A page that was not looked
// at has no end (zero), one that was read stays for keep after the last look.
func PageTabUntil(page Record, now time.Time, keep time.Duration) (until time.Time, shown bool) {
	at := PageNewsAt(page)
	if at.IsZero() || !at.After(pageTime(page, "tabClosedAt")) {
		return time.Time{}, false
	}
	if PageSign(page) != "" {
		return time.Time{}, true
	}
	until = pageTime(page, "seenAt").Add(keep)
	return until, now.Before(until)
}

// PageSeen is what changes on a page when the owner looks at it.
func PageSeen(now time.Time) map[string]any {
	return map[string]any{"unread": false, "seenAt": now.UTC().Format(time.RFC3339Nano)}
}

// PageTabClosed is what changes when the owner closes its tab. A page that was not read stays
// unread in the list.
func PageTabClosed(now time.Time) map[string]any {
	return map[string]any{"tabClosedAt": now.UTC().Format(time.RFC3339Nano)}
}
