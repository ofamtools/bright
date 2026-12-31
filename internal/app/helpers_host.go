package app

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
)

const (
	pageHelpers pageID = "helpers"

	helpersEvery = time.Second
	helpersLimit = 300
)

// helpersHost reads the AI calls of Mabuchii while a page shows them. A call writes no history and
// moves no epoch, so nothing else would redraw the page.
type helpersHost struct {
	found backgroundRead[page.ShowHelpers]

	mu    sync.Mutex
	next  time.Time
	print string // of the last reading
	count int
}

// start reports whether to read now. open is the call that the page has open.
func (h *helpersHost) start(now time.Time, soon bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !soon && now.Before(h.next) || !h.found.begin(0, true, now) {
		return false
	}
	h.next = now.Add(helpersEvery)
	return true
}

// finish keeps what was read, and reports whether that looks different on the screen.
func (h *helpersHost) finish(read page.ShowHelpers) bool {
	h.found.finish(read)
	h.mu.Lock()
	defer h.mu.Unlock()
	was := h.print
	h.count = read.View.Running
	h.print = fmt.Sprint(read.Err, read.Open.ID, read.Open.State, read.View.Kinds, read.View.TextDays)
	for _, c := range read.View.Calls {
		h.print += fmt.Sprint(c.ID, c.State, c.StopAsked)
	}
	return h.print != was || read.View.Running > 0 // the time of one that runs goes on
}

func (h *helpersHost) take() (page.ShowHelpers, bool) { return h.found.take() }

func (h *helpersHost) atWork() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.count
}

func (a *App) openHelpers() dispatch.Result {
	a.switchPage(pageHelpers)
	return dispatch.Result{Message: "Page -> Helpers"}
}

// helpersInNavigation is false when the setting takes the page out of the page picker, the pins
// and the tabs.
func (u *uiState) helpersInNavigation() bool { return u.settingBool(domain.HelpersPageSetting, true) }

// helpersTab is the name of the page with how many are at work now, for a row of tabs.
func (a *App) helpersTab() string {
	if n := a.helpers.atWork(); n > 0 {
		return fmt.Sprintf("Helpers ● %d", n)
	}
	return "Helpers"
}

func (u *uiState) helpersPickerItems() []picker.Item {
	if !u.helpersInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID: "page:" + string(pageHelpers), Label: "● Helpers (Every AI Call That Mabuchii Makes)", Badge: "page",
		Detail: "What Mabuchii asks a model by itself: summaries, topics and the message check", Color: "violet",
	}}
}

// readHelpers reads the calls again while a page shows them or their number. It asks for a new
// frame only when there is something new to see.
func (a *App) readHelpers(now time.Time) {
	if a.store == nil || !a.ui.onPage(pageHelpers) && !a.ui.onPage(pageDashboard) && a.ui.onPipelineTab() < 0 {
		return
	}
	var open int64
	soon := false
	if a.ui.onPage(pageHelpers) {
		f, _ := a.factsOf(pageHelpers)
		open, _ = strconv.ParseInt(f.Extra["open"], 10, 64)
		soon = f.Extra["waits"] != ""
	}
	if !a.helpers.start(now, soon) {
		return
	}
	go func() {
		var read page.ShowHelpers
		read.View, read.Err = a.dispatcher.AIOverview(context.Background(), helpersLimit)
		if open > 0 && read.Err == nil {
			read.Open, read.Err = a.dispatcher.AICall(context.Background(), open)
		}
		if a.helpers.finish(read) {
			a.markDirty()
		}
	}()
}

// feedHelpers runs before each frame of the pages that list the calls.
func (a *App) feedHelpers(now time.Time) {
	if !a.ui.onPage(pageHelpers) && !a.ui.onPage(pageDashboard) {
		return
	}
	if read, ok := a.helpers.take(); ok {
		a.tell(a.ui.currentPage(), read)
	}
	a.readHelpers(now)
}

// helperToStop says in words which call it is and what happens without it.
func (g *actionGuide) helperToStop(call string) (label, meta, body string) {
	number, _ := strconv.ParseInt(call, 10, 64)
	found, err := g.dispatcher.AICall(context.Background(), number)
	if err != nil {
		return "An AI call", "", err.Error()
	}
	body = map[string]string{
		domain.AITurnSummary:  "The turn stays without a summary. It is not tried again.",
		domain.AISummary:      "The report is made without a model, from what Mabuchii knows itself.",
		domain.AITopics:       "These turns stay without a topic, unless you ask for it.",
		domain.AIMessageCheck: "The message is sent without the check, and marked for you.",
	}[found.Kind]
	return found.Title(), found.About, body
}
