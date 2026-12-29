package app

import (
	"encoding/json"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/page"
)

const pagePull pageID = "pull"

const (
	pullOneEvery = time.Second // how often the open page looks at what was read
	pullOneFresh = time.Minute // a copy that is older is read again when the page opens
)

// pullHost times what the page of one pull request asks of the store. The reading itself is
// done by the daemon.
type pullHost struct {
	looked  time.Time
	epoch   int64
	fed     string            // the keys that the page got last
	fresh   string            // the count of the page's own asks for a new read
	asked   map[string]string // by key: the state in which it was asked for
	waiting bool              // a read is under way: look again soon
}

func (h *pullHost) pending() bool { return h.waiting && time.Since(h.looked) > 300*time.Millisecond }

func (h *pullHost) due(keys string, epoch int64, now time.Time) bool {
	if keys == h.fed && epoch == h.epoch && now.Sub(h.looked) < pullOneEvery {
		return false
	}
	h.looked, h.fed, h.epoch = now, keys, epoch
	return true
}

// wants reports whether to ask for a read of key: once for each time that the page opened it,
// or that the owner asked for a new one.
func (h *pullHost) wants(key, state string) bool {
	if h.asked == nil {
		h.asked = map[string]string{}
	}
	if h.asked[key] == state {
		return false
	}
	h.asked[key] = state
	return true
}

// wait notes whether a read is under way.
func (h *pullHost) wait(on bool) { h.waiting = on }

func (h *pullHost) forget() { h.asked, h.fed = nil, "" }

// openPull shows one pull request on its own page. esc there goes back to where the owner was.
func (a *App) openPull(id string) (dispatch.Result, error) {
	ref := domain.Ref{Kind: "pr", ID: strings.TrimSpace(id)}
	rec, err := a.store.Get(a.ctxBG(), ref)
	if err != nil {
		return dispatch.Result{}, err
	}
	if !a.ui.pullsInNavigation() || rec.StringProp("url") == "" || rec.StringProp("account") == "" {
		a.openRecordShow(ref) // made in Bright only, or the pages are off: its record page
		return dispatch.Result{Message: "Opened the record"}, nil
	}
	a.pushNavHistory()
	a.pull.forget()
	a.openHostedPage(pagePull, page.OpenRecord{Ref: ref, From: string(a.ui.currentPage())})
	return dispatch.Result{Message: "Pull request " + rec.StringProp("repo") + " #" + rec.StringProp("number")}, nil
}

// feedPull goes before each frame of that page: it hands over what the reader stored of the
// pull request, and of the commit that the owner opened, and asks for a read when the copy is old.
func (a *App) feedPull() {
	if !a.ui.onPage(pagePull) || a.store == nil {
		return
	}
	f, ok := a.factsOf(pagePull)
	if !ok || f.Extra["pull"] == "" {
		return
	}
	now := time.Now()
	keys := []string{f.Extra["pull"]}
	if c := f.Extra["commit"]; c != "" {
		keys = append(keys, c)
	}
	if !a.pull.due(strings.Join(keys, " ")+" "+f.Extra["fresh"], a.store.Epoch(), now) && !a.pull.pending() {
		return
	}
	waits := false
	for i, key := range keys {
		got, known, err := a.store.SourceDetail(a.ctxBG(), domain.PullsSource, key)
		if err != nil {
			continue
		}
		state := "opened"
		if i == 0 {
			state = f.Extra["fresh"]
		}
		known = known && len(got.Body) > 0
		if stale := !known || i == 0 && now.Sub(got.At) > pullOneFresh || state != "opened" && state != "0"; stale && a.pull.wants(key, state) {
			if a.store.AskSourceDetail(a.ctxBG(), domain.PullsSource, key) == nil {
				got.Asked = true
			}
		}
		waits = waits || got.Asked
		in := page.ShowPull{Key: key, At: got.At, Error: got.Error, Asked: got.Asked, Known: known}
		if known && json.Unmarshal(got.Body, &in.Detail) == nil {
			in.Diffs = map[string]domain.FileDiff{}
			for _, file := range in.Detail.Files.Files {
				in.Diffs[file.Path] = gittrack.PatchDiff(in.Detail.Files.Source, file, in.Detail.Patches[file.Path])
			}
		}
		a.tell(pagePull, in)
	}
	a.pull.wait(waits)
}
