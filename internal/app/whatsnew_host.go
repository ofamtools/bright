package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

const pageWhatsNew pageID = "whatsnew"

// stepsStrip is the steps of one What's new entry, kept on the screen after "take me there".
// It only watches the keys: it never takes one away from the page.
type stepsStrip struct {
	title string
	steps []domain.ChangeStep
	done  int      // steps before this one are ticked
	typed []string // the last keys, for steps that are two keys in a row
}

func (s *stepsStrip) shown() bool { return len(s.steps) > 0 }

func (s *stepsStrip) start(title string, steps []domain.ChangeStep) {
	s.title, s.steps, s.done, s.typed = title, steps, 0, nil
}

func (s *stepsStrip) close() { s.start("", nil) }

// next is the step whose key is waited for: steps done by hand are passed over.
func (s *stepsStrip) next() int {
	for i := s.done; i < len(s.steps); i++ {
		if s.steps[i].Key != "" {
			return i
		}
	}
	return len(s.steps)
}

// saw ticks the waiting step when key finishes one of its key rows. A letter typed into a
// text box is text, not a step.
func (s *stepsStrip) saw(key string, typing bool) {
	at := s.next()
	if at >= len(s.steps) || key == "" || typing && (utf8.RuneCountInString(key) == 1 || key == "space") {
		return
	}
	s.typed = append(s.typed, key)
	if len(s.typed) > 4 {
		s.typed = s.typed[len(s.typed)-4:]
	}
	for _, row := range s.steps[at].Keys() {
		if len(row) <= len(s.typed) && slices.Equal(s.typed[len(s.typed)-len(row):], row) {
			s.done, s.typed = at+1, nil
			return
		}
	}
}

// lines are the steps as the strip shows them: a mark, the key and what happens.
func (s *stepsStrip) lines() (title string, marks []rune, steps []domain.ChangeStep) {
	at := s.next()
	for i, st := range s.steps {
		switch {
		case st.Key == "":
			marks = append(marks, '·')
		case i < s.done:
			marks = append(marks, '■')
		case i == at:
			marks = append(marks, '▶')
		default:
			marks = append(marks, '□')
		}
	}
	return s.title, marks, s.steps
}

func (s *stepsStrip) finished() bool { return s.shown() && s.next() >= len(s.steps) }

func (d pageSnapshot) RunningVersion() string { return buildinfo.Current().RunningRelease() }
func (d pageSnapshot) DaemonVersion() string {
	if st, _ := d.app.versionStatusSnapshot(); st.DaemonRunning && st.DaemonVersion != "" {
		return st.DaemonVersion
	}
	return d.app.savedBy(d.app.ctxBG())
}

func (d pageSnapshot) KeyFor(action string) string { return d.app.normalKeyOf(action) }

func (d pageSnapshot) OwnRepo(repo domain.Record) bool {
	return buildinfo.IsOwnRemote(repo.StringProp("remote"))
}

func (a *App) normalKeyOf(action string) string { return a.keyForMode(action, "normal") }

func (a *App) keyForMode(action, mode string) string {
	if a == nil || a.keymap == nil {
		return ""
	}
	return a.keymap.KeyFor(action, mode, domain.Facts{})
}

func (u *uiState) whatsNewInNavigation() bool { return u.settingBool(domain.WhatsNewPageSetting, true) }

func (u *uiState) whatsNewInWork() bool {
	return domain.WhatsNewInWork(func(id string) bool { return u.settingBool(id, true) })
}

func (a *App) openWhatsNew() dispatch.Result {
	a.ui.leaveAbout()
	return a.openWorkTab(pageWhatsNew)
}

// newChangeCount is the number of What's new entries nobody has opened yet, memoized per
// change-noun version so top-bar drawing does not re-scan every change record each frame.
func (q *searching) newChangeCount() int {
	ver := q.ui.nounVersion("change")
	if q.newChangesReady && q.newChangesVer == ver {
		return q.newChangesCount
	}
	n := 0
	for _, rec := range q.findRecords("change", "") {
		if rec.StringProp("state") == domain.ChangeNew {
			n++
		}
	}
	q.newChangesVer, q.newChangesCount, q.newChangesReady = ver, n, true
	return n
}

// whatsNewBadge is the count for the top bar, or empty.
func (q *searching) whatsNewBadge() string {
	if !q.ui.settingBool(domain.WhatsNewCountSetting, true) {
		return ""
	}
	if n := q.newChangeCount(); n > 0 {
		return fmt.Sprintf("✦ %d", n)
	}
	return ""
}

func (a *App) tryChange(id string) (dispatch.Result, error) {
	rec, ok := a.lib.storedRecord(domain.Ref{Kind: "change", ID: id})
	if !ok {
		if all := a.changeRecords(""); len(all) > 0 {
			if i := slices.IndexFunc(all, func(r domain.Record) bool { return r.ID == id }); i >= 0 {
				rec, ok = all[i], true
			}
		}
	}
	if !ok {
		return dispatch.Result{}, fmt.Errorf("no change %q", id)
	}
	if a.ui.settingBool(domain.WhatsNewHereSetting, true) && buildinfo.NewerThanRunning(rec.StringProp("version")) {
		return dispatch.Result{}, fmt.Errorf("%s is not in the app you're running yet: that is %s (%s updates Mabuchii)", rec.StringProp("version"), buildinfo.Version, a.normalKeyOf("app.upgrade"))
	}
	target := strings.TrimSpace(rec.StringProp("open"))
	if target == "" {
		return dispatch.Result{}, fmt.Errorf("this change has no page of its own: see what to look for")
	}
	kind, rest, isRef := strings.Cut(target, ":")
	if !isRef && !strings.Contains(target, ".") {
		if ver, title, removed := buildinfo.PageRemovedIn(target); removed {
			return dispatch.Result{}, fmt.Errorf("%s was removed in %s", cmp.Or(title, target), ver)
		}
	}
	a.ui.leaveAbout()
	var err error
	switch {
	case isRef:
		a.openRecordShow(domain.Ref{Kind: kind, ID: rest})
	case strings.Contains(target, "."):
		err = a.runAction(target, nil)
	default:
		err = a.runAction("ui.page.goto", map[string]any{"page": target})
	}
	if err != nil {
		return dispatch.Result{}, err
	}
	steps := newPageSnapshot(a).StepsWithPageKeys(rec.StringProp("version"), domain.ChangeSteps(rec.StringProp("steps")))
	if !a.ui.settingBool(domain.WhatsNewStripSetting, true) || len(steps) == 0 {
		return dispatch.Result{Message: "You are there: " + rec.Title()}, nil
	}
	a.steps.start(rec.Title(), steps)
	return dispatch.Result{Message: "You are there. Press the keys in the strip; _ closes it"}, nil
}

// whatsNewAction runs the shell's own actions of the What's new page.
func (a *App) whatsNewAction(actionID string, args map[string]any) (dispatch.Result, bool, error) {
	switch actionID {
	case "ui.page.whatsnew":
		return a.openWhatsNew(), true, nil
	case "ui.page.release":
		res, err := a.openRelease(strings.TrimSpace(domain.FormatValue(args["version"])))
		return res, true, err
	case "ui.change.try":
		res, err := a.tryChange(domain.FormatValue(args["id"]))
		return res, true, err
	case "ui.change.steps_close":
		if !a.steps.shown() {
			return dispatch.Result{Message: "No steps are shown"}, true, nil
		}
		a.steps.close()
		return dispatch.Result{Message: "Closed the steps"}, true, nil
	}
	return dispatch.Result{}, false, nil
}

// drawStepsStrip draws the strip at the lower right, over whatever page is shown.
func (a *App) drawStepsStrip(sw, sh int, pal render.Palette) {
	if !a.steps.shown() || sw < 50 || sh < 12 {
		return
	}
	title, marks, steps := a.steps.lines()
	w := min(58, sw-4)
	rows := min(len(steps), sh-8)
	r := render.Rect{X: sw - w - 1, Y: sh - 1 - rows - 4, W: w, H: rows + 4}
	a.screen.DrawBox(r, pal.Sky, pal.Surface, true)
	x, inner := r.X+2, w-4
	a.screen.DrawTruncated(x, r.Y+1, inner, "✦ "+title, pal.Text, pal.Surface, vt.AttrBold)
	keyW := 0
	for _, st := range steps {
		keyW = max(keyW, runewidth.StringWidth(st.Key))
	}
	keyW = min(keyW, 12)
	// When not every step fits, the waiting one stays in view.
	top := max(0, min(a.steps.next()-rows+1, len(steps)-rows))
	for i := top; i < top+rows; i++ {
		y, mark := r.Y+2+i-top, marks[i]
		markFG, textFG, attr := pal.Muted, pal.TextDim, vt.Attr(0)
		switch mark {
		case '■':
			markFG = pal.Emerald
		case '▶':
			markFG, textFG, attr = pal.Amber, pal.Text, vt.AttrBold
		}
		a.screen.SetCell(x, y, vt.Cell{Rune: mark, FG: markFG, BG: pal.Surface, Width: 1})
		a.screen.DrawTruncated(x+2, y, keyW, steps[i].Key, pal.Amber, pal.Surface, attr)
		a.screen.DrawTruncated(x+3+keyW, y, inner-3-keyW, render.StripRichMarkup(steps[i].Does), textFG, pal.Surface, 0)
	}
	foot := "_ closes · the keys still go to the page"
	if a.steps.finished() {
		foot = page.JoinHints("All steps done", page.Hint("closes", "_"))
	}
	a.screen.DrawTruncated(x, r.Y+r.H-2, inner, foot, pal.Muted, pal.Surface, 0)
}
