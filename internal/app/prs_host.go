package app

import (
	"time"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/page"
)

const pagePulls pageID = "prs"

const (
	pullReadsEvery = 2 * time.Second // how often the open page looks at the list of reads
	pullOpenFresh  = time.Minute     // while the page is open, a read is not older than this
)

// pullsHost times what the Pull requests page asks of the store. The reading itself is done by
// the daemon, once for all windows.
type pullsHost struct {
	looked, asked time.Time
	fed           pageID // the page that got the list last
}

// due is true when the page on has not got the list for a while, or not at all.
func (h *pullsHost) due(on pageID, now time.Time) bool {
	if on == h.fed && now.Sub(h.looked) < pullReadsEvery {
		return false
	}
	h.looked, h.fed = now, on
	return true
}

// stale reports whether to ask for a read, and notes that it was asked.
func (h *pullsHost) stale(reads []domain.SourceRead, now time.Time) bool {
	for _, r := range reads {
		if r.Asked || now.Sub(r.At) < pullOpenFresh {
			return false
		}
	}
	if now.Sub(h.asked) < pullOpenFresh {
		return false
	}
	h.asked = now
	return true
}

func (a *App) openPulls() dispatch.Result {
	if !a.pullsInNavigation() {
		return dispatch.Result{Message: "The Pull requests page is off (setting " + domain.PullsPageSetting + ")"}
	}
	a.switchPage(pagePulls)
	return dispatch.Result{Message: "Page -> Pull requests"}
}

// pullsInNavigation is false when the setting takes the page away, and the reading with it.
func (a *App) pullsInNavigation() bool {
	return a.settingBool(domain.PullsPageSetting, true)
}

// feedPulls goes before each frame of the page, or of the page for what others want: it hands
// over what Bright read by itself, and asks for a read when the last one is old.
func (a *App) feedPulls() {
	now := time.Now()
	on := pagePulls
	if a.ui.onPage(pageNoise) {
		on = pageNoise
	}
	if !a.ui.onPage(on) || a.store == nil || !a.pulls.due(on, now) {
		return
	}
	reads, err := a.store.SourceReads(a.ctxBG(), domain.PullsSource, 200)
	a.tell(on, page.ShowReads{Reads: reads, Err: err})
	if err == nil && a.settingInt(domain.PullsReadEverySetting, 5) > 0 && a.pulls.stale(reads, now) {
		_ = a.store.AskSourceRead(a.ctxBG(), domain.PullsSource, now)
	}
}

// pullCounts are the owner's own pull requests that need them, and how many of them are new.
func (a *App) pullCounts() (waiting, fresh int) {
	if !a.pullsInNavigation() {
		return 0, 0
	}
	sizes := domain.PullSizes(a.ui.settingValue(domain.PullsSizesSetting, ""))
	for _, rec := range a.ui.cachedPulls() {
		switch need := domain.PullNeedOf(rec, sizes); need.Group {
		case domain.PullNeedsYou, domain.PullReady:
			waiting++
			if need.New {
				fresh++
			}
		}
	}
	return waiting, fresh
}
