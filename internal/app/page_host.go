package app

import (
	"iter"
	"maps"
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page"
	"bright/internal/page/custom"
	"bright/internal/page/diff"
	"bright/internal/page/questions"
	"bright/internal/page/schedules"
	"bright/internal/page/today"
	"bright/internal/render"
)

// pageHost holds the pages that live in their own packages. The shell knows them only by
// the page contract. Every other page is still drawn by App methods.
type pageHost struct {
	pages     map[pageID]page.Page
	keys      map[pageID][]page.Key
	modals    map[overlayKind]page.Page
	modalKeys map[overlayKind][]page.Key
	first     map[pageID]bool // pages whose keys win over the shell's
}

func newPageHost() *pageHost {
	h := &pageHost{
		pages: map[pageID]page.Page{}, keys: map[pageID][]page.Key{}, first: map[pageID]bool{},
		modals: map[overlayKind]page.Page{}, modalKeys: map[overlayKind][]page.Key{},
	}
	todayPage, todayModal := today.Specs()
	for id, spec := range map[pageID]page.Spec{
		pageQuestions: questions.Spec(),
		pageToday:     todayPage,
		pageSchedules: schedules.Spec(),
		pageCustom:    custom.Spec(),
		pageDiff:      diff.Spec(),
	} {
		h.pages[id], h.keys[id], h.first[id] = spec.New(), spec.Keys, spec.KeysFirst
	}
	for kind, spec := range map[overlayKind]page.Spec{
		overlayToday: todayModal,
	} {
		h.modals[kind], h.modalKeys[kind] = spec.New(), spec.Keys
	}
	return h
}

func (h *pageHost) page(id pageID) (page.Page, bool) {
	p, ok := h.pages[id]
	return p, ok
}

func (h *pageHost) modal(kind overlayKind) (page.Page, bool) {
	p, ok := h.modals[kind]
	return p, ok
}

func (h *pageHost) keysFirst(id pageID) bool { return h.first[id] }

// intent finds the page's own key whose guard holds.
func (h *pageHost) intent(id pageID, name, mode string, guards map[string]string) (page.Intent, bool) {
	return matchKey(h.keys[id], name, mode, guards)
}

func (h *pageHost) modalIntent(kind overlayKind, name string, guards map[string]string) (page.Intent, bool) {
	return matchKey(h.modalKeys[kind], name, "normal", guards)
}

func matchKey(keys []page.Key, name, mode string, guards map[string]string) (page.Intent, bool) {
	facts := domain.Facts{Extra: guards}
	for _, k := range keys {
		if k.Name == name && k.Mode == mode && keymap.EvalWhen(k.When, facts) {
			return k.Intent, true
		}
	}
	return nil, false
}

// pageSnapshot is the page.Snapshot over the app's cache.
type pageSnapshot struct{ app *App }

func newPageSnapshot(a *App) pageSnapshot { return pageSnapshot{app: a} }

func (d pageSnapshot) Now() time.Time                 { return time.Now() }
func (d pageSnapshot) Starred(rec domain.Record) bool { return d.app.isRecordStarred(rec) }
func (d pageSnapshot) TaskTitle(id string) string     { return d.app.taskTitleByID(id) }
func (d pageSnapshot) PaneTitle(id string) string     { return d.app.paneTitleByID(id) }
func (d pageSnapshot) Search() string                 { return d.app.pageSearch() }

func (d pageSnapshot) Records(kind string) iter.Seq[domain.Record] {
	return d.app.cachedRecords(kind)
}

func (d pageSnapshot) LivePanes() iter.Seq[domain.Record] { return d.app.livePanes() }

func (d pageSnapshot) Record(ref domain.Ref) (domain.Record, bool) {
	return d.app.storedRecord(ref)
}

func (d pageSnapshot) Latest(kind string, limit int) []domain.Record {
	return d.app.latestRecords(kind, limit)
}

func (d pageSnapshot) Style(kind string) (icon, color string) {
	icon, _, color = d.app.nounStyle(kind, render.Palette{})
	return icon, color
}

func (d pageSnapshot) Flag(setting string, fallback bool) bool {
	return d.app.settingBool(setting, fallback)
}

func (a *App) storedRecord(ref domain.Ref) (domain.Record, bool) { return a.reads.record(ref) }

func (a *App) latestRecords(kind string, limit int) []domain.Record {
	return a.reads.latest(kind, limit)
}

// hostedFacts describes the current page. It is false for pages drawn by App methods.
func (a *App) hostedFacts() (page.Facts, bool) { return a.factsOf(a.ui.page) }

func (a *App) factsOf(id pageID) (page.Facts, bool) {
	p, ok := a.hosted.page(id)
	if !ok {
		return page.Facts{}, false
	}
	return p.Facts(newPageSnapshot(a)), true
}

// tell sends an intent to a page and carries out what it asks for. It is false when no
// hosted page has that id.
func (a *App) tell(id pageID, in page.Intent) bool {
	p, ok := a.hosted.page(id)
	if ok {
		a.do(p, in)
	}
	return ok
}

func (a *App) do(p page.Page, in page.Intent) {
	for _, effect := range p.Do(in, newPageSnapshot(a)) {
		switch e := effect.(type) {
		case page.Run:
			a.do(p, page.Finished{Action: e.Action, Err: a.runAction(e.Action, e.Args)})
		case page.Undo:
			a.do(p, a.undoChange(e))
		case page.Reapply:
			a.openEditFormFromChange(a.currentRecordForDiff(e.Change), e.Values, e.Focus)
		case page.Back:
			a.goBack(e.Else)
		case page.Mode:
			a.setInsert(e.Insert)
		case page.Status:
			a.setStatus(e.Text, e.IsErr)
		case page.Open:
			a.openFromPage(e)
		case page.GoTo:
			a.pushNavHistory()
			a.ui.page = pageID(e.Page)
		case page.Close:
			a.ui.overlay = overlayNone
		case page.Form:
			a.ui.vimCount = 0
			if !e.Record.Ref().IsZero() {
				a.openRecordForm(e.Record)
			}
		case page.Pick:
			a.openPagePicker(e)
		}
	}
}

func (a *App) openFromPage(e page.Open) {
	a.pushNavHistory()
	if e.Missing != nil {
		if _, err := a.store.Get(a.ctxBG(), e.Ref); err != nil {
			_, _ = a.store.Upsert(a.ctxBG(), e.Ref.Kind, e.Ref.ID, e.Missing)
		}
	}
	a.openRecordShow(e.Ref)
}

func (a *App) openPagePicker(e page.Pick) {
	items := make([]pickerItem, len(e.Choices))
	for i, c := range e.Choices {
		items[i] = pickerItem{id: c.ID, label: c.Label, detail: c.Detail, badge: c.Badge, color: c.Color}
	}
	a.openPicker(e.Title, e.Hint, items, func(item pickerItem) {
		a.runAction(e.Action, map[string]any{e.Arg: item.id})
	})
	a.enablePickerCreate(e.Create)
}

// A page can also be a modal: it is registered under an overlay kind, and ui.overlay says
// which one is open, as for every other overlay. It takes all keys while it is open.

func (a *App) openModal(kind overlayKind, start page.Show) {
	if p, ok := a.hosted.modal(kind); ok {
		a.ui.overlay = kind
		a.ui.overlayInsert = false
		a.do(p, start)
	}
}

// modalKey is false when no hosted modal is open.
func (a *App) modalKey(name string) bool {
	kind := a.ui.overlay
	p, ok := a.hosted.modal(kind)
	if !ok {
		return false
	}
	if in, ok := a.hosted.modalIntent(kind, name, p.Facts(newPageSnapshot(a)).Extra); ok {
		a.do(p, in)
	}
	return true
}

// drawHostedModal is false when no hosted modal is open.
func (a *App) drawHostedModal(r render.Rect, pal render.Palette) bool {
	p, ok := a.hosted.modal(a.ui.overlay)
	if !ok {
		return false
	}
	box := a.cardModalBox(r)
	a.ui.overlayRect = box
	a.do(p, page.Settle{W: box.W, H: box.H})
	p.Draw(page.Canvas{Screen: a.screen, Area: box, Palette: pal, Live: true}, newPageSnapshot(a))
	return true
}

func (a *App) tellShown(in page.Intent) bool { return a.tell(a.ui.page, in) }

// pageKey offers a key to the current page's own keys.
func (a *App) pageKey(name, mode string) bool {
	f, ok := a.hostedFacts()
	if !ok {
		return false
	}
	guards := a.keyGuards()
	maps.Copy(guards, f.Extra)
	in, ok := a.hosted.intent(a.ui.page, name, mode, guards)
	return ok && a.tellShown(in)
}

// pageEditing is true while typed text goes to the current page.
func (a *App) pageEditing() bool {
	if !a.pageHasText() {
		return false
	}
	f, _ := a.hostedFacts()
	return f.Editing
}

func (a *App) hostedMotion(body int) motionTarget {
	f, _ := a.hostedFacts()
	c := f.Cursor
	if c.RowHeight == 0 {
		return motionTarget{}
	}
	return motionTarget{
		get:  func() int { return c.At },
		set:  func(i int) { a.tellShown(page.Select{Index: i}) },
		size: c.Size, rows: max(1, (body-c.Chrome)/c.RowHeight), cols: 1,
	}
}

func (a *App) drawHostedPage(r render.Rect, pal render.Palette) {
	if p, ok := a.hosted.page(a.ui.page); ok {
		a.tellShown(page.Settle{W: r.W, H: r.H})
		p.Draw(page.Canvas{Screen: a.screen, Area: r, Palette: pal, Live: !a.tasksModalOpen()}, newPageSnapshot(a))
	}
}

func (a *App) openQuestionsPageFor(rec domain.Record) {
	a.ui.page = pageQuestions
	a.tellShown(page.Show{Record: rec})
}

// The rest reads uiState directly, which the encapsulation gate counts as debt, until the
// shell's own state is split out of it.

// cachedRecords is the loaded list of one noun. Add a noun here when a page needs it.
func (a *App) cachedRecords(kind string) iter.Seq[domain.Record] {
	c := a.ui.cache
	switch kind {
	case "pane":
		return slices.Values(c.savedPanes)
	case "pomodoro":
		return slices.Values(c.pomodoros)
	case "question":
		return slices.Values(c.questions)
	case "run":
		return slices.Values(c.runs)
	case "schedule":
		return slices.Values(c.schedules)
	case "service":
		return slices.Values(c.services)
	case "task":
		return slices.Values(c.tasks)
	case "turn":
		return slices.Values(c.turns)
	}
	panic("page snapshot: no cached list for noun " + kind)
}

func (a *App) livePanes() iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		if a.mux == nil {
			return
		}
		for _, p := range a.mux.List() {
			if !yield(paneToRecord(p)) {
				return
			}
		}
	}
}

func (a *App) pageSearch() string { return a.ui.searchBuf.String() }

func (a *App) setInsert(on bool) {
	a.ui.majorMode = "normal"
	if on {
		a.ui.majorMode = "insert"
	}
}

// pageHasText is false while an overlay, the search box or a task editor takes the text.
func (a *App) pageHasText() bool {
	u := a.ui
	return u.overlay == overlayNone && !u.searchEditing && u.composingTask == "" && !u.taskEditing
}

// keyGuards are the guard names the shell adds for page keys.
func (a *App) keyGuards() map[string]string {
	guards := map[string]string{}
	if a.ui.vimCount > 0 {
		guards["counting"] = "true"
	}
	if a.ui.pasting {
		guards["pasting"] = "true"
	}
	return guards
}
