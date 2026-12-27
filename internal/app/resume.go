package app

import (
	"encoding/json"
	"maps"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/form"
	"bright/internal/page/input"
	"bright/internal/page/reply"
)

// The parts that the shell keeps beside those of the pages.
const (
	keptShellPart    = "shell"
	keptSidePart     = "side"
	keptTabsPart     = "tabs"
	keptModePart     = "filterMode"
	keptStylePart    = "searchStyle"
	keptComposerPart = "composer"
	keptReplyPart    = "reply"
	keptOverlayPart  = "overlay"
	keptBranchesPart = "branches"
)

// resumeHost holds what the program before an update left, until the window opens.
type resumeHost struct{ waits *Resume }

func (h *resumeHost) hold(r *Resume) { h.waits = r }

func (h *resumeHost) take() *Resume {
	r := h.waits
	h.waits = nil
	return r
}

type keptPlace struct {
	Page   string     `json:"page"`
	Ref    domain.Ref `json:"ref"`
	At     int        `json:"at,omitempty"`
	Shown  domain.Ref `json:"shown"`
	Custom string     `json:"custom,omitempty"`
}

type keptShell struct {
	Page         string            `json:"page"`
	Back         []keptPlace       `json:"back,omitempty"`
	BackAt       int               `json:"backAt,omitempty"`
	Search       string            `json:"search,omitempty"`
	SearchCaret  int               `json:"searchCaret,omitempty"`
	Searching    bool              `json:"searching,omitempty"`
	Tag          string            `json:"tag,omitempty"`
	Project      string            `json:"project,omitempty"`
	Inspector    *bool             `json:"inspector,omitempty"`
	Pinned       bool              `json:"pinned,omitempty"`
	PinnedOn     domain.Ref        `json:"pinnedOn"`
	Layout       string            `json:"layout,omitempty"`
	FeedExpanded map[string]bool   `json:"feedExpanded,omitempty"`
	Drafts       map[string]string `json:"drafts,omitempty"` // of prompts, by their title
}

type keptMode struct {
	Mode    string `json:"mode,omitempty"`
	Setting string `json:"setting,omitempty"`
}

type keptSide struct {
	Kept   []string        `json:"kept"`
	Opened map[string]bool `json:"opened,omitempty"`
	Keys   bool            `json:"keys,omitempty"`
	On     string          `json:"on,omitempty"`
	Top    int             `json:"top,omitempty"`
}

type keptTabs struct {
	IDs  []string `json:"ids,omitempty"`
	News string   `json:"news,omitempty"`
}

func (u *uiState) keep() keptShell {
	open := u.inspectorOpen
	k := keptShell{
		Page: string(u.page), BackAt: u.navHistPos,
		Search: u.searchBuf.String(), SearchCaret: u.searchBuf.Cursor(), Searching: u.searchEditing,
		Tag: u.activeTagFilter, Project: u.activeProjectFilter,
		Inspector: &open, Pinned: u.inspectorPinned, PinnedOn: u.inspectorPinRef, Layout: u.muxLayout,
		FeedExpanded: u.feedExpanded, Drafts: u.overlayDrafts,
	}
	for _, e := range u.navHistory {
		k.Back = append(k.Back, keptPlace{Page: string(e.page), Ref: e.ref, At: e.idx, Shown: e.showRef, Custom: e.customPageID})
	}
	return k
}

func (u *uiState) resume(k keptShell) {
	u.navHistory = nil
	for _, e := range k.Back {
		u.navHistory = append(u.navHistory, navEntry{page: pageID(e.Page), ref: e.Ref, idx: max(0, e.At), showRef: e.Shown, customPageID: e.Custom})
	}
	u.navHistPos = max(0, min(k.BackAt, len(u.navHistory)))
	u.searchBuf.Set(k.Search)
	u.searchBuf.SetCursor(k.SearchCaret)
	u.searchEditing = k.Searching
	u.activeTagFilter, u.activeProjectFilter = k.Tag, k.Project
	if k.Inspector != nil {
		u.inspectorOpen = *k.Inspector
	}
	u.inspectorPinned, u.inspectorPinRef = k.Pinned && !k.PinnedOn.IsZero(), k.PinnedOn
	if isValidScopeLayout(k.Layout) {
		u.muxLayout = k.Layout
	}
	maps.Copy(u.feedExpanded, k.FeedExpanded)
	maps.Copy(u.overlayDrafts, k.Drafts)
}

func (u *uiState) keepDraft(title, text string) { u.overlayDrafts[title] = text }

// standOn goes to a page without a new step in the history.
func (u *uiState) standOn(id pageID) { u.page = id }

// stepBackTo goes back in the history to the last place that ok allows.
func (u *uiState) stepBackTo(ok func(navEntry) bool) (navEntry, bool) {
	for i := min(u.navHistPos, len(u.navHistory)) - 1; i >= 0; i-- {
		if ok(u.navHistory[i]) {
			u.navHistPos = i
			return u.navHistory[i], true
		}
	}
	return navEntry{}, false
}

func (t *sideTabs) keepAll() keptSide {
	return keptSide{Kept: t.kept[:], Opened: t.opened, Keys: t.keys, On: t.on, Top: t.top}
}

func (t *sideTabs) resume(k keptSide) {
	if len(k.Kept) == len(t.kept) {
		copy(t.kept[:], k.Kept)
		t.loaded = true
	}
	t.opened, t.keys, t.on, t.at, t.top = maps.Clone(k.Opened), k.Keys, k.On, -1, max(0, k.Top)
}

func (t *pageTabs) keep() keptTabs    { return keptTabs{IDs: t.ids, News: t.news} }
func (t *pageTabs) resume(k keptTabs) { t.ids, t.news = k.IDs, k.News }

// repo is the one that the page shows, or that somebody asked for.
func (h *branchesHost) repo() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.at.Repo == "" {
		return h.ask.Repo
	}
	return h.at.Repo
}

// unsavedText is a text of an open dialog. Without a title it belongs to a form.
type unsavedText struct{ title, text string }

func (s *dialogStack) unsaved() []unsavedText {
	var out []unsavedText
	for _, d := range s.open {
		switch p := d.page().(type) {
		case *input.Page:
			out = append(out, unsavedText{p.Title(), p.Text()})
		case *form.Page:
			out = append(out, unsavedText{"", p.Unsaved()})
		case *form.Launch:
			out = append(out, unsavedText{"", p.Unsaved()})
		}
	}
	return out
}

func (a *App) resumesAfterUpdate() bool { return a.settingBool(domain.ResumeAfterUpdateSetting, true) }

// reloadExec ends the loop for the new program, and takes along where the owner is.
func (a *App) reloadExec(exePath string) error {
	out := &ErrReloadExec{ExePath: exePath}
	a.saveOpenTexts()
	if a.resumesAfterUpdate() {
		out.keep(a.keepPlace(time.Now()))
	}
	return out
}

func (e *ErrReloadExec) keep(r *Resume) { e.kept, _ = r.write() }

// saveOpenTexts keeps what stands in the open dialogs, as if the owner had left them: the text
// of a prompt comes back when the prompt opens again, and all of it is in the prompt history.
func (a *App) saveOpenTexts() {
	if !a.dialogOpen() {
		return
	}
	for _, u := range a.hosted.unsaved() {
		a.keepPrompt(u.text)
		if u.title != "" && u.text != "" {
			a.ui.keepDraft(u.title, u.text)
		}
	}
}

func (a *App) keepPlace(now time.Time) *Resume {
	s := newPageSnapshot(a)
	r := &Resume{at: now, db: a.store.Path(), parts: map[string]json.RawMessage{}, pages: a.hosted.keepPages(s)}
	for name, keep := range map[string]func() any{
		keptShellPart:    func() any { return a.ui.keep() },
		keptSidePart:     func() any { return a.keepSide() },
		keptTabsPart:     func() any { return a.pageTabs.keep() },
		keptModePart:     func() any { return a.chosenMode.keep() },
		keptStylePart:    func() any { return a.chosenStyle.keep() },
		keptComposerPart: func() any { return a.composer.Keep() },
		keptReplyPart:    func() any { return a.reply.Keep() },
		keptOverlayPart:  func() any { return a.hosted.keepOverlay(a.ui.currentOverlay(), s) },
		keptBranchesPart: func() any { return a.branches.repo() },
	} {
		guarded(func() { r.keep(name, keep()) })
	}
	return r
}

func (a *App) keepSide() any {
	if !a.sideTabs.isLoaded() {
		return nil
	}
	return a.sideTabs.keepAll()
}

// comeBack goes to where the owner was before an update. After any other start there is nothing
// to go back to.
func (a *App) comeBack(now time.Time) {
	r := a.resume.take()
	if r == nil || !a.resumesAfterUpdate() || !r.fits(a.store.Path(), now) {
		return
	}
	a.hosted.holdPages(r.pageParts(), func() page.Snapshot { return newPageSnapshot(a) })
	at := pageFocus
	restore(r, keptShellPart, func(k keptShell) {
		at = pageID(k.Page)
		a.ui.resume(k)
		a.reloadCache()
	})
	restore(r, keptSidePart, a.sideTabs.resume)
	restore(r, keptTabsPart, a.pageTabs.resume)
	restore(r, keptModePart, a.chosenMode.resume)
	restore(r, keptStylePart, a.chosenStyle.resume)
	restore(r, keptComposerPart, a.composer.Return)
	restore(r, keptBranchesPart, func(repo string) {
		if repo != "" {
			a.branches.want(branchesAsk{Repo: repo})
		}
	})
	guarded(func() { a.comeBackTo(a.shownPage(at)) })
	restore(r, keptOverlayPart, a.reopen)
	restore(r, keptReplyPart, func(k reply.Kept) { a.reply.Return(k, now) })
	guarded(func() {
		f, _ := a.hostedFacts()
		a.setInsert(a.reply.Editing() || f.Editing && !a.ui.hasOverlay())
	})
}

// restore reads one part and hands it on. A part that is missing or broken changes nothing.
func restore[T any](r *Resume, name string, use func(T)) {
	guarded(func() {
		var k T
		if raw := r.part(name); raw != nil && page.ReadKept(raw, &k) {
			use(k)
		}
	})
}

// comeBackTo opens a page. The page of an answer or a change is about something that only the
// program before knew, so there it goes to the place before that.
func (a *App) comeBackTo(id pageID) {
	comes := func(id pageID) bool { return id == pagePrototypes || a.hosted.keepsPlace(id) }
	if comes(id) {
		a.ui.standOn(id)
		a.factsOf(id) // it takes its own part now
		return
	}
	if e, ok := a.ui.stepBackTo(func(e navEntry) bool { return comes(e.page) }); ok {
		a.applyNavEntry(e)
	}
}

// reopen shows the modal again that was open, if what it was about is still there.
func (a *App) reopen(k keptOverlay) {
	var rec domain.Record
	if !k.About.IsZero() {
		var ok bool
		if rec, ok = a.storedRecord(k.About); !ok {
			return
		}
	}
	a.openModal(overlayKind(k.Kind), page.Show{Record: rec})
	guarded(func() { a.hosted.resumeOverlay(k, newPageSnapshot(a)) })
	if f, ok := a.modalFacts(overlayKind(k.Kind)); ok && f.Editing {
		a.ui.setOverlayInsert(true)
	}
}
