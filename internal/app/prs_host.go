package app

import (
	"context"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const pagePulls pageID = "prs"

const (
	pullReadsEvery = 2 * time.Second // how often the open page looks at the list of reads
	pullOpenFresh  = time.Minute     // when the page opens, a read that is older is made again
)

// pullsHost times what the Pull requests page asks of the store. The reading itself is done by
// the daemon, once for all windows.
type pullsHost struct {
	looked, asked time.Time
	fed           pageID // the page that got the list last
	epoch         int64  // the state of the store then
}

// due is true when the page on has not got the list for a while, or not at all.
func (h *pullsHost) due(on pageID, epoch int64, now time.Time) bool {
	if on == h.fed && epoch == h.epoch && now.Sub(h.looked) < pullReadsEvery {
		return false
	}
	h.looked, h.fed, h.epoch = now, on, epoch
	return true
}

// left notes that neither page is on the screen, so that the next look is an opening.
func (h *pullsHost) left() { h.fed = "" }

// opening is true until the page that opens got its list.
func (h *pullsHost) opening(on pageID) bool { return h.fed != on }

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
	if !a.ui.pullsInNavigation() {
		return dispatch.Result{Message: "The Pull requests page is off (setting " + domain.PullsPageSetting + ")"}
	}
	a.switchPage(pagePulls)
	return dispatch.Result{Message: "Page -> Pull requests"}
}

// pullsInNavigation is false when the setting takes the page away, and the reading with it.
func (u *uiState) pullsInNavigation() bool {
	return u.settingBool(domain.PullsPageSetting, true)
}

// feedPulls goes before each frame of the page, or of the page for what others want: it hands
// over what Mabuchii read by itself. When the page opens and the last read is older than a
// minute, it asks for one; after that the reader keeps its own time.
func (a *App) feedPulls() {
	now := time.Now()
	on := pagePulls
	if a.ui.onPage(pageNoise) {
		on = pageNoise
	}
	if !a.ui.onPage(on) || a.store == nil {
		a.pulls.left()
		return
	}
	opening := a.pulls.opening(on)
	if !a.pulls.due(on, a.store.Latest().Number(), now) {
		return
	}
	reads, err := a.reads.shown().SourceReads(a.ctxBG(), domain.PullsSource, 200)
	all, _ := a.reads.query(domain.Query{Kind: "pr", IncludeArchived: true})
	archived := slices.DeleteFunc(all, func(rec domain.Record) bool { return !rec.BoolProp("archived") })
	a.tell(on, page.ShowReads{Reads: reads, Err: err, Archived: archived})
	if err == nil && opening && a.ui.settingInt(domain.PullsReadEverySetting, 5) > 0 && a.pulls.stale(reads, now) {
		a.inBackground(func(ctx context.Context) { // it writes, and this is a frame
			_ = a.store.AskSourceRead(ctx, domain.PullsSource, now, false)
		})
	}
}

// pullCounts are the owner's own pull requests that need them, and how many of them are new.
func (u *uiState) pullCounts() (waiting, fresh int) {
	if !u.pullsInNavigation() {
		return 0, 0
	}
	sizes := domain.PullSizes(u.settingValue(domain.PullsSizesSetting, ""))
	for _, rec := range u.cachedPulls() {
		if how, _ := domain.PullAway(rec, time.Now()); how != "" {
			continue
		}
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
