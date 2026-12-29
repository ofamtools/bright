package app

import (
	"sync"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// actionRun is one action that runs on many records in the background, one after the other.
// The window takes how far it is before each frame.
type actionRun struct {
	mu      sync.Mutex
	from    page.Page // the page that started it, nil when nothing runs
	out     page.Outcome
	answers map[string]any // what it answered, by the title of the record
	warned  []string       // its warnings, with the title of the record
	news    bool
	stopped bool
}

// begin takes the records of a run. It says no while another run is not over.
func (r *actionRun) begin(from page.Page, out page.Outcome) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.from != nil {
		return false
	}
	out.Running = true
	r.from, r.out, r.news, r.stopped, r.answers, r.warned = from, out, true, false, map[string]any{}, nil
	return true
}

func (r *actionRun) isOn() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.from != nil
}

// next marks a record as running, unless the run was stopped.
func (r *actionRun) next(i int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return false
	}
	r.out.Did[i].State, r.news = page.DidStart, true
	return true
}

func (r *actionRun) did(i int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.out.Did[i].State, r.out.Did[i].Err, r.news = page.DidRun, err, true
}

// stop lets the record that is running finish, and leaves out the rest.
func (r *actionRun) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.from != nil && r.out.Running {
		r.stopped, r.out.Stopping, r.news = true, true, true
	}
}

func (r *actionRun) gave(rec domain.Record, answer any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	title := rec.Title()
	if _, same := r.answers[title]; same {
		title += " (" + rec.ID + ")"
	}
	r.answers[title] = answer
}

func (r *actionRun) warn(rec domain.Record, texts []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, text := range texts {
		r.warned = append(r.warned, rec.Title()+": "+text)
	}
}

func (r *actionRun) warnings() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.warned
}

func (r *actionRun) given() map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.answers
}

func (r *actionRun) end() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.out.Did {
		if r.out.Did[i].State == page.DidWait {
			r.out.Did[i].State = page.DidSkip
		}
	}
	r.out.Running, r.out.Stopping, r.news = false, false, true
}

// take returns how far the run is, when that changed. The next run can begin when the end of
// this one was taken.
func (r *actionRun) take() (page.Page, page.Outcome, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.news {
		return nil, page.Outcome{}, false
	}
	r.news = false
	from, out := r.from, r.out
	out.Did = append([]page.Did(nil), out.Did...)
	if !out.Running {
		r.from = nil
	}
	return from, out, true
}

// windowCalls is what a background run wants done on the window's thread.
type windowCalls struct {
	mu   sync.Mutex
	list []func()
}

// hand waits until the window has done run.
func (w *windowCalls) hand(run, wake func()) {
	done := make(chan struct{})
	w.mu.Lock()
	w.list = append(w.list, func() { defer close(done); run() })
	w.mu.Unlock()
	wake()
	<-done
}

// leave has the window do run before its next frame, without waiting for it.
func (w *windowCalls) leave(run, wake func()) {
	w.mu.Lock()
	w.list = append(w.list, run)
	w.mu.Unlock()
	wake()
}

func (w *windowCalls) waiting() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.list) > 0
}

func (w *windowCalls) take() []func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	list := w.list
	w.list = nil
	return list
}

// startRun does work on every record in the background, and reports to the page.
func (a *App) startRun(from page.Page, action, title string, recs []domain.Record, work func(domain.Record) error) {
	out := page.Outcome{Action: action, Title: title}
	for _, rec := range recs {
		out.Did = append(out.Did, page.Did{Ref: rec.Ref(), State: page.DidWait})
	}
	if !a.run.begin(from, out) {
		a.ui.stillRunning()
		return
	}
	a.markDirty()
	go func() {
		for i, rec := range recs {
			if !a.run.next(i) {
				break
			}
			a.markDirty()
			a.run.did(i, work(rec))
			a.markDirty()
		}
		a.run.end()
		a.markDirty()
	}()
}

func (u *uiState) stillRunning() {
	u.setStatus("An action still runs on the rows of the Result page. Wait for it, or stop it there with esc.", true)
}

// followRun goes before each frame: it does what the run asks of the window, and hands over
// how far it is. The end also goes to the status line, as the owner may be on another page.
func (a *App) followRun() {
	for _, do := range a.calls.take() {
		do()
	}
	a.followKept()
	from, out, ok := a.run.take()
	if !ok {
		return
	}
	a.refreshCacheIfNeeded()
	a.do(from, out)
	if out.Running {
		return
	}
	text, none := out.Verdict(), out.Failed() == len(out.Did)
	switch {
	case none:
		text += ": " + out.Did[len(out.Did)-1].Err.Error()
	case out.Failed() > 0:
		text += ". The rows say why."
	}
	a.ui.setStatus(text, none)
	res := dispatch.Result{Message: text, Warnings: a.run.warnings()}
	if answers := a.run.given(); len(answers) > 0 {
		res.Data = answers
		a.finishedLate(ranAction{ID: out.Action, Res: res, From: pageResult})
	} else {
		a.warn(out.Action, res)
	}
}
